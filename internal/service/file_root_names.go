package service

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// rootNamePosition 表示一个输入名称在 MySQL 活动名称索引排序中的位置。
type rootNamePosition struct {
	Ordinal int // 名称在原输入中的位置，从 1 开始
	Rank    int `gorm:"column:name_rank"` // MySQL 认为相等的名称使用同一排序位次
}

// rootFileNameOrder 使用与 upload_files.origin_name 一致的 MySQL 排序规则排列名称。
func rootFileNameOrder(tx *gorm.DB, names []string) ([]rootNamePosition, error) {
	var ordered []rootNamePosition
	payload, err := json.Marshal(names)
	if err != nil {
		return nil, err
	}
	err = tx.Raw(`
		SELECT ordinal, DENSE_RANK() OVER (ORDER BY file_name COLLATE utf8mb4_unicode_ci) AS name_rank
		FROM JSON_TABLE(?, '$[*]' COLUMNS (
			ordinal FOR ORDINALITY, file_name VARCHAR(255) CHARACTER SET utf8mb4 PATH '$'
		)) AS names
		ORDER BY name_rank, ordinal`, string(payload)).
		Scan(&ordered).Error
	return ordered, err
}

// restoreFilesWithNameOrder 保留恢复的分配优先级，并统一独立 MySQL 批量恢复根目录文件的写入顺序。
func restoreFilesWithNameOrder(tx *gorm.DB, files []model.UploadFiles, writeFirst bool) error {
	var originals []string
	if writeFirst {
		for _, file := range files {
			if file.FolderID == 0 {
				originals = append(originals, file.OriginName)
			}
		}
	}
	if len(originals) < 2 {
		for _, file := range files {
			if err := restoreFile(tx, file, tx.Dialector.Name() == "mysql" && !writeFirst); err != nil {
				return err
			}
		}
		return nil
	}

	ordered, err := rootFileNameOrder(tx, originals)
	if err != nil {
		return err
	}
	ranks := make([]int, len(originals))
	for _, item := range ordered {
		ranks[item.Ordinal-1] = item.Rank
	}
	occupiedRanks := make(map[int]bool)
	pending := make([]int, 0, len(originals))
	var allocated, numbered []string
	for i, file := range files {
		if file.FolderID != 0 {
			if err := restoreFile(tx, file, false); err != nil {
				return err
			}
			continue
		}
		// 先按原文件主键顺序分配名称，其中手工填写的编号名也参与同一批的查重。
		rank := ranks[len(pending)]
		name, err := allocateRootRestoreName(tx, file.OriginName, occupiedRanks[rank], numbered, allocated)
		if err != nil {
			return err
		}
		if name == file.OriginName {
			occupiedRanks[rank] = true
		} else {
			numbered = append(numbered, name)
		}
		pending = append(pending, i)
		allocated = append(allocated, name)
	}

	if len(numbered) > 0 {
		ordered, err = rootFileNameOrder(tx, allocated)
		if err != nil {
			return err
		}
	}
	// 已分配的名称被并发占用时，外层沿用原有的回滚整批并重新分配逻辑。
	for _, item := range ordered {
		i := item.Ordinal - 1
		if err := writeRestoredFile(tx, files[pending[i]], allocated[i], "/"); err != nil {
			return err
		}
	}
	return nil
}

// allocateRootRestoreName 优先保留原名，依次检查现有记录及本批已分配的编号名。
func allocateRootRestoreName(tx *gorm.DB, original string, originalUsed bool, numbered, allocated []string) (string, error) {
	if !originalUsed {
		available, err := rootRestoreNameAvailable(tx, original, numbered)
		if err != nil || available {
			return original, err
		}
	}
	ext := filepath.Ext(original)
	base := strings.TrimSuffix(original, ext)
	for sequence := 1; sequence <= maxAutoRenameRetries; sequence++ {
		name, err := numberedResourceName(base, ext, sequence, 255)
		if err != nil {
			return "", err
		}
		available, err := rootRestoreNameAvailable(tx, name, allocated)
		if err != nil || available {
			return name, err
		}
	}
	return "", e.NewBusinessError(e.FileNameExists)
}

// rootRestoreNameAvailable 检查活动文件和本批保留的名称，两个来源都按数据库排序规则比较。
func rootRestoreNameAvailable(tx *gorm.DB, name string, allocated []string) (bool, error) {
	const stored = `SELECT NOT EXISTS (
		SELECT 1 FROM upload_files WHERE folder_id = 0 AND deleted_at = 0 AND origin_name = ?
	)`
	var available bool
	if len(allocated) == 0 {
		err := tx.Raw(stored, name).Row().Scan(&available)
		return available, err
	}
	payload, err := json.Marshal(allocated)
	if err != nil {
		return false, err
	}
	err = tx.Raw(stored+` AND NOT EXISTS (
		SELECT 1 FROM JSON_TABLE(?, '$[*]' COLUMNS (file_name VARCHAR(255) CHARACTER SET utf8mb4 PATH '$')) AS names
		WHERE file_name COLLATE utf8mb4_unicode_ci = CONVERT(? USING utf8mb4) COLLATE utf8mb4_unicode_ci
	)`, name, string(payload), name).Row().Scan(&available)
	return available, err
}
