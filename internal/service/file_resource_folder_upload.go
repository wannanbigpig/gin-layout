package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"uuid"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	pkgErrors "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	dateutils "github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
	fileutils "github.com/wannanbigpig/gin-layout/pkg/utils"
)

// FolderStatsResult 目录统计信息（供删除前确认使用）。
type FolderStatsResult struct {
	FileCount        int64 `json:"file_count"`         // 当前目录及所有后代目录中的文件总数
	ChildFolderCount int64 `json:"child_folder_count"` // 所有后代目录的数量，不计当前目录
	TotalSize        int64 `json:"total_size"`         // 当前目录及所有后代目录的文件总字节数
}

// hiddenFileFolderIDs 从每个隐藏目录出发枚举全树，供目录和文件查询复用。
const hiddenFileFolderIDs = `WITH RECURSIVE hidden_file_folders (id) AS (
	SELECT id FROM upload_file_folders WHERE is_hidden = 1
	UNION
	SELECT child.id FROM upload_file_folders child JOIN hidden_file_folders parent ON child.parent_id = parent.id
) SELECT id FROM hidden_file_folders`

// FolderTree 构建带文件统计的目录树，可选择是否包含隐藏目录。
func (s *FileResourceService) FolderTree(includeHidden bool) ([]*resources.FileFolderResources, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	query := db.Order("sort DESC, id ASC")
	if !includeHidden {
		query = query.Where("id NOT IN (" + hiddenFileFolderIDs + ")")
	}
	var folders []*model.UploadFileFolder
	if err := query.Find(&folders).Error; err != nil {
		return nil, err
	}
	stats, err := s.folderStats()
	if err != nil {
		return nil, err
	}
	creatorNames := s.queryFolderCreatorNames(folders)
	transformer := resources.NewFileFolderTransformer()
	nodes := make(map[uint]*resources.FileFolderResources, len(folders))
	roots := make([]*resources.FileFolderResources, 0)
	for _, folder := range folders {
		node := transformer.ToStruct(folder)
		if stat, ok := stats[folder.ID]; ok {
			node.FileCount = stat.FileCount
			node.TotalSize = stat.TotalSize
		}
		fillFolderCreatorName(node, creatorNames)
		nodes[folder.ID] = node
		if folder.ParentID == 0 {
			roots = append(roots, node)
		}
	}
	for _, folder := range folders {
		if folder.ParentID == 0 {
			continue
		}
		parent := nodes[folder.ParentID]
		if parent == nil {
			roots = append(roots, nodes[folder.ID])
			continue
		}
		parent.Children = append(parent.Children, nodes[folder.ID])
	}
	return roots, nil
}

// CreateFolder 校验同级目录名称并在指定父目录下创建文件夹。
func (s *FileResourceService) CreateFolder(params *form.FileFolderCreate, uid uint) (*resources.FileFolderResources, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	name, err := normalizeFolderName(params.Name)
	if err != nil {
		return nil, err
	}
	var folder model.UploadFileFolder
	err = access.RunInTransaction(db, func(tx *gorm.DB) error {
		parentPath, err := currentUploadFolderPath(tx, params.ParentID)
		if err != nil {
			return err
		}
		if err := ensureFolderNameUnique(tx, 0, params.ParentID, name); err != nil {
			return err
		}
		folder = model.UploadFileFolder{
			ParentID:    params.ParentID,
			Name:        name,
			LogicalPath: joinLogicalPath(parentPath, name),
			CreatedBy:   uid,
			UpdatedBy:   uid,
		}
		return tx.Create(&folder).Error
	})
	if err != nil {
		return nil, err
	}
	return s.buildFolderResource(&folder), nil
}

// UpdateFolder 更新目录属性，改名时同步目录树中的逻辑路径。
func (s *FileResourceService) UpdateFolder(params *form.FileFolderUpdate, uid uint) (*resources.FileFolderResources, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	name, err := normalizeFolderName(params.Name)
	if err != nil {
		return nil, err
	}
	var updated *model.UploadFileFolder
	err = runFolderPathTransaction(db, params.ID, 0, func(tx *gorm.DB, protectedIDs []uint) error {
		var err error
		updated, err = updateFolderMetadata(tx, params.ID, name, uid, protectedIDs)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.buildFolderResource(updated), nil
}

// updateFolderMetadata 更新目录及路径快照，protectedIDs 为 nil 时沿用调用方事务的当前读。
func updateFolderMetadata(tx *gorm.DB, id uint, name string, uid uint, protectedIDs []uint) (*model.UploadFileFolder, error) {
	var folder model.UploadFileFolder
	query := tx
	if protectedIDs == nil {
		query = tx.Clauses(clauseLockForUpdate())
	}
	if err := query.First(&folder, id).Error; err != nil {
		return nil, err
	}
	if err := ensureFolderNameUnique(tx, folder.ID, folder.ParentID, name); err != nil {
		return nil, err
	}
	oldPath := folder.LogicalPath
	parentPath, err := folderLogicalPathTx(tx, folder.ParentID)
	if err != nil {
		return nil, err
	}
	folder.Name = name
	folder.LogicalPath = joinLogicalPath(parentPath, name)
	folder.UpdatedBy = uid
	if err := tx.Model(&folder).Select("Name", "LogicalPath", "UpdatedBy", "UpdatedAt").Updates(&folder).Error; err != nil {
		return nil, err
	}
	if err := updateLogicalPathSnapshots(tx, folder.ID, oldPath, folder.LogicalPath, protectedIDs); err != nil {
		return nil, err
	}
	return &folder, nil
}

// FolderStats 查询目录下的文件数和子目录数（供删除前确认使用）。
func (s *FileResourceService) FolderStats(id uint) (*FolderStatsResult, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	var folder model.UploadFileFolder
	if err := db.First(&folder, id).Error; err != nil {
		return nil, pkgErrors.NewBusinessError(pkgErrors.NotFound)
	}
	allFolderIDs, err := collectDescendantFolderIDs(db, id)
	if err != nil {
		return nil, err
	}
	var fileCount int64
	if err := db.Model(&model.UploadFiles{}).Where("folder_id IN ?", allFolderIDs).Count(&fileCount).Error; err != nil {
		return nil, err
	}
	var totalSize int64
	if err := db.Model(&model.UploadFiles{}).Where("folder_id IN ?", allFolderIDs).Select("COALESCE(SUM(size), 0)").Scan(&totalSize).Error; err != nil {
		return nil, err
	}
	childFolderCount := int64(len(allFolderIDs) - 1)
	return &FolderStatsResult{FileCount: fileCount, ChildFolderCount: childFolderCount, TotalSize: totalSize}, nil
}

// DeleteFolder 级联删除目录及其所有子目录和文件。
// 子目录递归删除，文件走软删除（进入回收站）。
func (s *FileResourceService) DeleteFolder(id uint, deletedBy uint, reason string) error {
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	if db.Dialector.Name() == "mysql" && !nested {
		return deleteFolderWithCurrentScope(db, id, deletedBy, reason)
	}
	// 调用方的事务可能已有旧快照，保留当前读以发现刚提交的子目录、文件和引用。
	return access.RunInTransaction(db, func(tx *gorm.DB) error {
		if tx.Dialector.Name() == "mysql" {
			folders, err := readCurrentFileFolders(tx, []uint{id})
			if err != nil || len(folders) == 0 || folders[0].DeletedAt != 0 {
				return pkgErrors.NewBusinessError(pkgErrors.NotFound)
			}
		} else {
			var folder model.UploadFileFolder
			if err := tx.First(&folder, id).Error; err != nil {
				return pkgErrors.NewBusinessError(pkgErrors.NotFound)
			}
		}
		allFolderIDs, err := collectDescendantFolderIDs(tx.Clauses(clauseLockForUpdate()), id)
		if err != nil {
			return err
		}
		if len(allFolderIDs) > 0 {
			var fileIDs []uint
			if err := tx.Clauses(clauseLockForUpdate()).Model(&model.UploadFiles{}).
				Where("folder_id IN ?", allFolderIDs).Order("id ASC").Pluck("id", &fileIDs).Error; err != nil {
				return err
			}
			if err := checkFolderFileReferences(tx, fileIDs, !nested); err != nil {
				return err
			}
			updates := map[string]any{
				"deleted_at":     time.Now().Unix(),
				"deleted_by":     deletedBy,
				"deleted_reason": reason,
			}
			if err := tx.Model(&model.UploadFiles{}).Where("folder_id IN ?", allFolderIDs).Updates(updates).Error; err != nil {
				return err
			}
		}
		if err := tx.Delete(&model.UploadFileFolder{}, allFolderIDs).Error; err != nil {
			return err
		}
		return nil
	})
}

// deleteFolderWithCurrentScope 先按主键保护目录，再保护仍在范围内的活动文件并执行级联软删除。
func deleteFolderWithCurrentScope(db *gorm.DB, id, deletedBy uint, reason string) error {
	fileIndex, err := folderFileScopeIndex(db)
	if err != nil {
		return err
	}
	for {
		candidates, err := collectDescendantFolderIDs(db, id)
		if err != nil {
			return err
		}
		err = db.Transaction(func(tx *gorm.DB) error {
			if err := writeFolderPathGuard(tx, candidates); err != nil {
				return err
			}
			var folder model.UploadFileFolder
			if err := tx.Select("id").First(&folder, id).Error; err != nil {
				return pkgErrors.NewBusinessError(pkgErrors.NotFound)
			}
			folders, err := collectDescendantFolderIDs(tx, id)
			if err != nil {
				return err
			}
			// 目录范围扩大时退出事务，再按完整的主键顺序取锁。
			planned := make(map[uint]struct{}, len(candidates))
			for _, candidate := range candidates {
				planned[candidate] = struct{}{}
			}
			for _, folderID := range folders {
				if _, ok := planned[folderID]; !ok {
					return errFolderPathScopeChanged
				}
			}
			var fileIDs []uint
			if err := tx.Model(&model.UploadFiles{}).Where("folder_id IN ?", folders).
				Order("id ASC").Pluck("id", &fileIDs).Error; err != nil {
				return err
			}
			if err := writeFileRowGuard(tx, fileIDs, true); err != nil {
				return err
			}
			// 外层旧快照的恢复可能已写入活动版本、还未提交。已知文件由主键保护；
			// 再用活动状态条件等待这类恢复提交，发现新文件就退出事务并重新取完整范围。
			for batch := range slices.Chunk(folders, folderPathWriteBatchSize) {
				if err := waitForCascadeFileRestores(tx, batch, fileIndex); err != nil {
					return err
				}
			}
			var remaining []uint
			if err := tx.Model(&model.UploadFiles{}).Where("folder_id IN ?", folders).
				Order("id ASC").Pluck("id", &remaining).Error; err != nil {
				return err
			}
			for _, fileID := range remaining {
				if _, known := slices.BinarySearch(fileIDs, fileID); !known {
					return errFolderPathScopeChanged
				}
			}
			if err := checkFolderFileReferences(tx, remaining, true); err != nil {
				return err
			}
			if len(remaining) > 0 {
				if err := tx.Exec(`UPDATE upload_files FORCE INDEX (PRIMARY)
					SET deleted_at = ?, deleted_by = ?, deleted_reason = ?, updated_at = ?
					WHERE id IN ? AND deleted_at = 0 ORDER BY id ASC`,
					time.Now().Unix(), deletedBy, reason, tx.NowFunc(), remaining).Error; err != nil {
					return err
				}
			}
			return tx.Delete(&model.UploadFileFolder{}, folders).Error
		}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if !errors.Is(err, errFolderPathScopeChanged) {
			return err
		}
		if err := db.Statement.Context.Err(); err != nil {
			return err
		}
	}
}

// folderFileScopeIndex 返回当前表可用的目录前导索引，优先选择可以同时限定活动状态的索引。
func folderFileScopeIndex(db *gorm.DB) (string, error) {
	var index string
	err := db.Raw(`SELECT INDEX_NAME FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'upload_files'
			AND SEQ_IN_INDEX = 1 AND COLUMN_NAME = 'folder_id' AND IS_VISIBLE = 'YES'
		ORDER BY (INDEX_NAME = 'idx_folder_deleted_created_at') DESC,
			(INDEX_NAME = 'idx_folder_created_at') DESC, INDEX_NAME
		LIMIT 1`).Row().Scan(&index)
	if err != nil {
		return "", fmt.Errorf("find upload_files folder index: %w", err)
	}
	return "`" + strings.ReplaceAll(index, "`", "``") + "`", nil
}

// waitForCascadeFileRestores 等待目标目录中尚未提交的活动版本，并保留回收站彻底删除的并发行为。
func waitForCascadeFileRestores(tx *gorm.DB, folderIDs []uint, folderIndex string) error {
	if folderIndex == "`idx_folder_deleted_created_at`" {
		return tx.Exec(`UPDATE upload_files FORCE INDEX (`+folderIndex+`)
			SET id = id WHERE folder_id IN ? AND deleted_at = 0`, folderIDs).Error
	}

	// 旧目录索引不含删除状态。先读目录内已提交的软删记录，再只探测这些文件可能出现的活动索引键。
	// 活动键包含二级索引隐式追加的主键，即使其他目录有相同的创建时间也不需要等待。
	var trashed []struct {
		ID        uint                 // 活动索引隐式追加的文件主键
		CreatedAt dateutils.FormatDate // 文件创建时间，历史记录可为空
	}
	if err := tx.Raw(`SELECT id, created_at FROM upload_files FORCE INDEX (`+folderIndex+`)
		WHERE folder_id IN ? AND deleted_at <> 0`, folderIDs).Scan(&trashed).Error; err != nil {
		return err
	}
	for batch := range slices.Chunk(trashed, folderPathWriteBatchSize) {
		var activeKeys [][]any
		var noCreationTime []uint
		for _, file := range batch {
			if file.CreatedAt.IsZero() {
				noCreationTime = append(noCreationTime, file.ID)
			} else {
				activeKeys = append(activeKeys, []any{0, file.CreatedAt, file.ID})
			}
		}
		if len(activeKeys) > 0 {
			if err := tx.Exec(`UPDATE upload_files FORCE INDEX (idx_deleted_at_created_at)
				SET id = id WHERE (deleted_at, created_at, id) IN ? AND folder_id IN ?`, activeKeys, folderIDs).Error; err != nil {
				return err
			}
		}
		// 旧数据可能没有创建时间，使用 IS NULL 命中同一索引中的空时间键。
		if len(noCreationTime) > 0 {
			if err := tx.Exec(`UPDATE upload_files FORCE INDEX (idx_deleted_at_created_at)
				SET id = id WHERE deleted_at = 0 AND created_at IS NULL AND id IN ? AND folder_id IN ?`,
				noCreationTime, folderIDs).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// checkFolderFileReferences 在文件主键保护后读取当前引用，并按原顺序返回阻止级联删除的明细。
func checkFolderFileReferences(tx *gorm.DB, fileIDs []uint, canReadFresh bool) error {
	if len(fileIDs) == 0 {
		return nil
	}
	refsQuery, err := referenceRowsForFileDeletion(tx, fileIDs, canReadFresh, "id ASC")
	if err != nil {
		return err
	}
	var refs []*model.UploadFileReference
	if err := refsQuery.Where("file_id IN ?", fileIDs).Order("id ASC").Find(&refs).Error; err != nil {
		return err
	}
	if len(refs) > 0 {
		return NewFileReferencedDeleteError(buildFileReferenceResources(refs))
	}
	return nil
}

// collectDescendantFolderIDs 递归收集目录及其所有后代目录 ID。
func collectDescendantFolderIDs(db *gorm.DB, rootID uint) ([]uint, error) {
	db = db.Session(&gorm.Session{}) // 每层独立添加 WHERE，保留传入的行锁和软删除范围。
	ids := []uint{rootID}
	current := []uint{rootID}
	for len(current) > 0 {
		var children []uint
		if err := db.Model(&model.UploadFileFolder{}).Where("parent_id IN ?", current).Pluck("id", &children).Error; err != nil {
			return nil, err
		}
		if len(children) == 0 {
			break
		}
		ids = append(ids, children...)
		current = children
	}
	return ids, nil
}

// MoveFolder 移动目录并同步其后代的逻辑路径。
func (s *FileResourceService) MoveFolder(params *form.FileFolderMove, uid uint) (*resources.FileFolderResources, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	var moved *model.UploadFileFolder
	err = runFolderPathTransaction(db, params.ID, folderMoveTargetID(params), func(tx *gorm.DB, protectedIDs []uint) error {
		move, err := loadFolderMoveRows(tx, params, protectedIDs == nil)
		if err != nil {
			return err
		}
		moved, err = move.apply(tx, uid, protectedIDs)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.buildFolderResource(moved), nil
}

// folderPathWriteBatchSize 限制每条目录写语句绑定的主键个数。
const folderPathWriteBatchSize = 500

// errFolderPathScopeChanged 表示目录或文件范围在保护主键前扩大，需要重新规划写入范围。
var errFolderPathScopeChanged = errors.New("folder path write scope changed before locking")

// runFolderPathTransaction 在独立的 MySQL 事务中以主键保护路径变更范围，外层事务沿用其原有读法。
func runFolderPathTransaction(db *gorm.DB, folderID, targetID uint, mutate func(*gorm.DB, []uint) error) error {
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); db.Dialector.Name() != "mysql" || nested {
		return access.RunInTransaction(db, func(tx *gorm.DB) error { return mutate(tx, nil) })
	}
	endpoints := folderPathEndpoints(folderID, targetID)
	known := make(map[uint]struct{}, len(endpoints))
	for _, id := range endpoints {
		known[id] = struct{}{}
	}
	for {
		discovered, err := findFolderPathDescendantIDs(db, folderID)
		if err != nil {
			return err
		}
		for _, id := range discovered {
			known[id] = struct{}{}
		}
		candidates := make([]uint, 0, len(known))
		for id := range known {
			candidates = append(candidates, id)
		}
		err = db.Transaction(func(tx *gorm.DB) error {
			protected, err := protectFolderPathRows(tx, endpoints, candidates, known, folderID)
			if err != nil {
				return err
			}
			return mutate(tx, protected)
		}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		if !errors.Is(err, errFolderPathScopeChanged) {
			return err
		}
		if err := db.Statement.Context.Err(); err != nil {
			return err
		}
	}
}

// folderPathEndpoints 返回去重后按主键排列的源目录和目标目录；零值目标表示根目录。
func folderPathEndpoints(folderID, targetID uint) []uint {
	if targetID == 0 || targetID == folderID {
		return []uint{folderID}
	}
	if folderID < targetID {
		return []uint{folderID, targetID}
	}
	return []uint{targetID, folderID}
}

// folderMoveTargetID 按照兼容请求字段确定实际目标目录。
func folderMoveTargetID(params *form.FileFolderMove) uint {
	if params.TargetParentID > 0 {
		return params.TargetParentID
	}
	return params.ParentID
}

// findFolderPathDescendantIDs 使用原有路径匹配规则发现活跃后代，不取得行锁。
func findFolderPathDescendantIDs(db *gorm.DB, folderID uint) ([]uint, error) {
	var folder model.UploadFileFolder
	if err := db.Select("logical_path").First(&folder, folderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	var ids []uint
	err := db.Model(&model.UploadFileFolder{}).
		Where("logical_path LIKE ? ESCAPE '!'", escapeLikePattern(folder.LogicalPath)+"/%").Pluck("id", &ids).Error
	return ids, err
}

// protectFolderPathRows 按同一主键顺序保护端点和后代，并确认首个读快照中没有漏掉后代。
func protectFolderPathRows(tx *gorm.DB, endpoints, candidates []uint, known map[uint]struct{}, folderID uint) ([]uint, error) {
	if err := writeFolderPathGuard(tx, candidates); err != nil {
		return nil, err
	}
	// 事务内首次一致性读在所有候选主键取得后建立快照，可看到等待期间已提交的范围变化。
	current, err := findFolderPathDescendantIDs(tx, folderID)
	if err != nil {
		return nil, err
	}
	ids := slices.Clone(endpoints)
	scopeChanged := false
	for _, id := range current {
		if _, ok := known[id]; !ok {
			// 每次重做都保留新发现的主键，避免相同记录进出子树时反复丢失候选。
			known[id] = struct{}{}
			scopeChanged = true
		}
		if !slices.Contains(endpoints, id) {
			ids = append(ids, id)
		}
	}
	if scopeChanged {
		return nil, errFolderPathScopeChanged
	}
	return ids, nil
}

// writeFolderPathGuard 按主键升序取得目录写锁，避免持有目录二级索引锁时等待目录主键。
func writeFolderPathGuard(tx *gorm.DB, ids []uint) error {
	ordered := slices.Clone(ids)
	slices.Sort(ordered)
	for batch := range slices.Chunk(slices.Compact(ordered), folderPathWriteBatchSize) {
		if err := tx.Exec("UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id WHERE id IN ? ORDER BY id ASC", batch).Error; err != nil {
			return err
		}
	}
	return nil
}

// lockedFolderMove 保存当前事务中锁定的目录行，供后续移动写入使用。
type lockedFolderMove struct {
	source   *model.UploadFileFolder // 源目录，未找到时为 nil
	target   *model.UploadFileFolder // 目标父目录，移动到根、移入自身或未找到时为 nil
	targetID uint                    // 目标父目录 ID，0 表示根目录
}

// loadFolderMoveRows 读取移动端点，外层事务需要当前读时同时取得目录行锁。
func loadFolderMoveRows(tx *gorm.DB, params *form.FileFolderMove, currentRead bool) (lockedFolderMove, error) {
	move := lockedFolderMove{targetID: folderMoveTargetID(params)}
	ids := folderPathEndpoints(params.ID, move.targetID)
	var rows []model.UploadFileFolder
	query := tx.Where("id IN ?", ids).Order("id ASC")
	if currentRead {
		query = query.Clauses(clauseLockForUpdate())
	}
	if err := query.Find(&rows).Error; err != nil {
		return lockedFolderMove{}, err
	}
	for i := range rows {
		if rows[i].ID == params.ID {
			move.source = &rows[i]
		} else {
			move.target = &rows[i]
		}
	}
	return move, nil
}

// apply 使用同一事务内已锁定的目录行校验并写入移动结果，同步子树路径。
func (move lockedFolderMove) apply(tx *gorm.DB, uid uint, protectedIDs []uint) (*model.UploadFileFolder, error) {
	folder := move.source
	if folder == nil || (move.targetID != 0 && move.targetID != folder.ID && move.target == nil) {
		return nil, gorm.ErrRecordNotFound
	}
	parentPath := "/"
	if move.target != nil {
		parentPath = move.target.LogicalPath
	}
	if move.targetID == folder.ID || (move.targetID > 0 && (parentPath == folder.LogicalPath || strings.HasPrefix(parentPath, folder.LogicalPath+"/"))) {
		return nil, pkgErrors.NewBusinessError(pkgErrors.FolderMoveInvalid)
	}
	if err := ensureFolderNameUnique(tx, folder.ID, move.targetID, folder.Name); err != nil {
		return nil, err
	}
	oldPath := folder.LogicalPath
	folder.ParentID = move.targetID
	folder.LogicalPath = joinLogicalPath(parentPath, folder.Name)
	folder.UpdatedBy = uid
	if err := tx.Model(folder).Select("ParentID", "LogicalPath", "UpdatedBy", "UpdatedAt").Updates(folder).Error; err != nil {
		return nil, err
	}
	if protectedIDs == nil && tx.Dialector.Name() == "mysql" {
		// 先取得所有受影响的目录行，再更新文件路径，避免持有文件行时等待正在登记上传的后代目录。
		if err := tx.Exec(`UPDATE upload_file_folders FORCE INDEX (idx_logical_path) SET id = id
			WHERE deleted_at = 0 AND logical_path LIKE ? ESCAPE '!'`, escapeLikePattern(oldPath)+"/%").Error; err != nil {
			return nil, err
		}
	}
	if err := updateLogicalPathSnapshots(tx, folder.ID, oldPath, folder.LogicalPath, protectedIDs); err != nil {
		return nil, err
	}
	return folder, nil
}

// buildFolderResource 将目录记录转换为响应资源，并填充创建者的展示信息。
func (s *FileResourceService) buildFolderResource(folder *model.UploadFileFolder) *resources.FileFolderResources {
	node := resources.NewFileFolderTransformer().ToStruct(folder)
	fillFolderCreatorName(node, s.queryFolderCreatorNames([]*model.UploadFileFolder{folder}))
	return node
}

// queryFolderCreatorNames 批量获取目录创建者的用户名和昵称。
func (s *FileResourceService) queryFolderCreatorNames(folders []*model.UploadFileFolder) map[uint]uploaderInfo {
	if len(folders) == 0 {
		return nil
	}
	uidSet := make(map[uint]struct{})
	uids := make([]uint, 0, len(folders))
	for _, folder := range folders {
		if folder == nil || folder.CreatedBy == 0 {
			continue
		}
		if _, exists := uidSet[folder.CreatedBy]; exists {
			continue
		}
		uidSet[folder.CreatedBy] = struct{}{}
		uids = append(uids, folder.CreatedBy)
	}
	return s.queryUploaderNames(uids)
}

// fillFolderCreatorName 将创建者名称和账号填入目录响应的创建者与上传者字段。
func fillFolderCreatorName(node *resources.FileFolderResources, creatorNames map[uint]uploaderInfo) {
	if node == nil || node.CreatedBy == 0 {
		return
	}
	info, exists := creatorNames[node.CreatedBy]
	if !exists {
		return
	}
	node.CreatorName = info.Nickname
	node.CreatorUsername = info.Username
	node.UploaderName = info.Nickname
	node.UploaderUsername = info.Username
}

// MoveFiles 批量移动文件到目标目录，跳过同名冲突并返回移动和跳过数量。
func (s *FileResourceService) MoveFiles(params *form.FileMove) (*resources.FileMoveResult, error) {
	return s.moveFiles(params, false)
}

// moveFiles 执行逐项移动。orderRootNames 表示审计事务允许按活动文件名顺序写入根目录。
func (s *FileResourceService) moveFiles(params *form.FileMove, orderRootNames bool) (*resources.FileMoveResult, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	orderRootNames = orderRootNames || shouldOrderRootFileMove(db, params)
	// 逐文件移动：唯一索引 uniq_folder_name_active 下，目标目录已有同名活跃记录时单条 UPDATE 会冲突，
	// 跳过该文件而非让整批失败。整体包裹在事务中保证原子性。
	var moved int64
	err = runFileMoveTransaction(db, params, func(tx *gorm.DB) error {
		logicalPath, err := currentUploadFolderPath(tx, params.FolderID)
		if err != nil {
			return err
		}
		ids := params.IDs
		if orderRootNames {
			ids, err = rootFileMoveOrder(tx, ids)
			if err != nil {
				return err
			}
		}
		for _, id := range ids {
			res := tx.Model(&model.UploadFiles{}).Where("id = ?", id).Updates(map[string]any{
				"folder_id":    params.FolderID,
				"logical_path": logicalPath,
				"updated_at":   time.Now(),
			})
			if res.Error != nil {
				if isUploadNameDuplicateErr(res.Error) {
					continue // 目标目录已存在同名文件，跳过
				}
				return res.Error
			}
			moved += res.RowsAffected
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	total := int64(len(params.IDs))
	return &resources.FileMoveResult{Total: total, Moved: moved, Skipped: total - moved}, nil
}

// errFileMoveScopeChanged 表示锁定文件后发现尚未保护的源目录，需要重开事务。
var errFileMoveScopeChanged = errors.New("file move folder scope changed")

// fileMoveMaxAttempts 限制独立 MySQL 文件移动重开事务的次数，含首次尝试。
const fileMoveMaxAttempts = 5

// canPlanFileMoveScope 判断能否自行回滚 MySQL 事务并重新保护移动范围。
func canPlanFileMoveScope(db *gorm.DB) bool {
	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	return db.Dialector.Name() == "mysql" && !nested
}

// runFileMoveTransaction 按主键先保护源和目标目录，再保护文件。并发移动改变源目录时重开事务。
func runFileMoveTransaction(db *gorm.DB, params *form.FileMove, move func(*gorm.DB) error) error {
	if !canPlanFileMoveScope(db) {
		return access.RunInTransaction(db, move)
	}
	folderIDs, err := fileMoveSourceFolders(db, params.IDs)
	if err != nil {
		return err
	}
	folderIDs = append(folderIDs, params.FolderID)
	retryRootBatch := params.FolderID == 0 && len(params.IDs) > 1
	for range fileMoveMaxAttempts {
		planned := sortedPositiveUniqueIDs(folderIDs)
		err = access.RunInTransaction(db, func(tx *gorm.DB) error {
			// 同名冲突会保留目标名称索引上的锁。相向移动以相同目录顺序进入文件写操作。
			if err := lockFileFolderAuditRows(tx, planned...); err != nil {
				return err
			}
			if err := writeFileRowGuard(tx, params.IDs, true); err != nil {
				return err
			}
			// 首次一致性读在取得文件写锁后建立，能看到等待期间提交的移动与恢复。
			current, err := fileMoveSourceFolders(tx, params.IDs)
			if err != nil {
				return err
			}
			for _, id := range current {
				if _, protected := slices.BinarySearch(planned, id); !protected {
					folderIDs = append(folderIDs, current...)
					return errFileMoveScopeChanged
				}
			}
			return move(tx)
		})
		if errors.Is(err, errFileMoveScopeChanged) {
			continue
		}
		// 根目录没有可锁定的目录行。保留重复 ID 或已在根目录的请求写入顺序；
		// 遇到 InnoDB 已回滚整笔事务的死锁时，重新执行移动及审计。
		var mysqlErr *mysqlDriver.MySQLError
		if retryRootBatch && errors.As(err, &mysqlErr) && mysqlErr.Number == 1213 {
			continue
		}
		return err
	}
	return err
}

// fileMoveSourceFolders 读取活动请求文件的非根目录，根目录没有可锁定的记录。
func fileMoveSourceFolders(db *gorm.DB, fileIDs []uint) ([]uint, error) {
	var folderIDs []uint
	err := db.Model(&model.UploadFiles{}).Where("id IN ? AND folder_id <> 0", fileIDs).
		Distinct("folder_id").Pluck("folder_id", &folderIDs).Error
	return folderIDs, err
}

// shouldOrderRootFileMove 判断自建的 MySQL 根目录批量移动能否在主键保护后读取当前名称。
func shouldOrderRootFileMove(db *gorm.DB, params *form.FileMove) bool {
	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	if db.Dialector.Name() != "mysql" || nested || params.FolderID != 0 || len(params.IDs) < 2 {
		return false
	}
	// 重复 ID 后续写入可能只改变更新时间，其受影响行数取决于原请求的写入顺序。
	seen := make(map[uint]struct{}, len(params.IDs))
	for _, id := range params.IDs {
		if _, exists := seen[id]; exists {
			return false
		}
		seen[id] = struct{}{}
	}
	return true
}

// rootFileMoveOrder 按文件名称列的数据库排序顺序排列移入写操作，同名文件保留请求顺序。
func rootFileMoveOrder(tx *gorm.DB, ids []uint) ([]uint, error) {
	requestIDs, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	var ranked []struct {
		FileID      uint // 请求中的文件主键
		AlreadyRoot bool // 活动文件当前已在根目录
	}
	err = tx.Raw(`SELECT requested.file_id, COALESCE(file.folder_id = 0, FALSE) AS already_root
		FROM JSON_TABLE(?, '$[*]' COLUMNS (position FOR ORDINALITY, file_id BIGINT UNSIGNED PATH '$')) AS requested
		LEFT JOIN upload_files AS file ON file.id = requested.file_id AND file.deleted_at = 0
		ORDER BY file.origin_name, requested.position`, string(requestIDs)).Scan(&ranked).Error
	if err != nil {
		return nil, err
	}
	ordered := make([]uint, 0, len(ranked))
	for _, file := range ranked {
		// 已在根目录的文件可能只更新修改时间，保持原请求顺序及其受影响行数语义。
		if file.AlreadyRoot {
			return ids, nil
		}
		ordered = append(ordered, file.FileID)
	}
	return ordered, nil
}

// UploadLocal 接收经本服务上传的一批文件，汇总逐文件的处理结果。
func (s *FileResourceService) UploadLocal(files []*multipart.FileHeader, params *form.FileLocalUpload, uid uint) (*resources.FileLocalUploadBatchResult, error) {
	result := &resources.FileLocalUploadBatchResult{
		Total: int64(len(files)),
		Items: make([]*resources.FileResourceResources, 0, len(files)),
	}
	for idx, file := range files {
		item, err := s.uploadLocalOne(file, params, uid)
		if err != nil {
			if len(files) <= 1 {
				return nil, err
			}
			result.Failures = append(result.Failures, buildLocalUploadFailureItem(idx, file, err))
			continue
		}
		result.Items = append(result.Items, item)
	}
	result.Success = int64(len(result.Items))
	result.Failed = int64(len(result.Failures))
	return result, nil
}

// buildLocalUploadFailureItem 将经服务端上传的失败文件转换为含原始文件名和序号的失败明细。
func buildLocalUploadFailureItem(index int, file *multipart.FileHeader, err error) *resources.FileUploadBatchFailure {
	genericErr := pkgErrors.NewBusinessError(pkgErrors.ServerErr)
	item := &resources.FileUploadBatchFailure{
		Index:   index,
		Code:    genericErr.GetCode(),
		Message: genericErr.GetMessage(),
	}
	if file != nil {
		item.OriginName = file.Filename
	}
	var businessErr *pkgErrors.BusinessError
	if errors.As(err, &businessErr) {
		item.Code = businessErr.GetCode()
		item.Message = businessErr.GetMessage()
	} else {
		log.Error("本地批量上传失败", zap.Int("index", index), zap.String("origin_name", item.OriginName), zap.Error(err))
	}
	return item
}

// UploadCredential 初始化直传会话，返回上传所需的凭证和完成令牌。
func (s *FileResourceService) UploadCredential(params *form.FileUploadCredential, uidArg ...uint) (*resources.FileUploadCredentialResources, error) {
	uid := firstUint(uidArg...)
	fileName := firstNonEmpty(params.FileName, params.OriginName)
	if err := s.validateFileLimit(fileName, params.Size, params.MimeType); err != nil {
		return nil, err
	}
	if strings.TrimSpace(params.Hash) == "" {
		return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "hash is required")
	}
	if params.Size <= 0 {
		return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "size is required")
	}
	if strings.TrimSpace(params.MimeType) == "" {
		return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "mime_type is required")
	}
	_, cfg, activeDriver, err := s.activeStorageDriver(context.Background())
	if err != nil {
		return nil, err
	}
	if params.Driver != "" {
		activeDriver = params.Driver
	}
	if activeDriver == model.StorageDriverLocal {
		return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "当前存储驱动不支持直传，请使用本地上传接口")
	}
	bucket := bucketForDriver(activeDriver, cfg, params.IsPublic)
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	ttl := time.Duration(cfg.SignedURLTTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	// 客户端 hash 只用于声明完整性，不能在上传前据此复用服务端对象。
	// 完成阶段校验真实内容后，ensureFileObject 才执行可信去重。
	driver, _, err := s.storageDriverByName(context.Background(), activeDriver)
	if err != nil {
		return nil, err
	}
	objectKey := buildUploadObjectKey(fileName)
	directDriver, ok := driver.(filestorage.DirectUploadCapable)
	if !ok {
		return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "当前存储驱动不支持直传，请使用服务端上传接口")
	}
	presigned, err := directDriver.PresignUpload(context.Background(), bucket, objectKey, params.MimeType, ttl)
	if err != nil {
		return nil, err
	}
	completeToken, _, err := createUploadSession(db, uploadSessionInput{
		UploadType:    model.UploadSessionTypeDirect,
		StorageDriver: activeDriver,
		Bucket:        bucket,
		ObjectKey:     objectKey,
		OwnerUID:      uid,
		FolderID:      params.FolderID,
		OriginName:    firstNonEmpty(params.OriginName, params.FileName),
		Size:          uint(params.Size),
		Hash:          params.Hash,
		MimeType:      params.MimeType,
		IsPublic:      params.IsPublic,
		UploadScene:   params.UploadScene,
		ExpiresAt:     time.Now().Add(ttl),
	})
	if err != nil {
		return nil, err
	}
	return &resources.FileUploadCredentialResources{
		StorageDriver:   activeDriver,
		Driver:          activeDriver,
		Bucket:          bucket,
		ObjectKey:       objectKey,
		UploadURL:       presigned.URL,
		URL:             presigned.URL,
		Method:          presigned.Method,
		Headers:         presigned.Headers,
		FormData:        presigned.FormData,
		ExpireAt:        dateutils.FormatDate{Time: time.Now().Add(ttl)},
		Reuse:           false,
		Size:            uint(params.Size),
		Hash:            params.Hash,
		MimeType:        params.MimeType,
		CompleteToken:   completeToken,
		CompletePayload: buildCredentialCompletePayload(completeToken),
	}, nil
}

// buildCredentialCompletePayload 构造直传完成请求的参数，其中只携带服务端签发的完成令牌。
func buildCredentialCompletePayload(completeToken string) map[string]any {
	return map[string]any{
		"complete_token": completeToken,
	}
}

// normalizeCredentialItem 将批量上传的公共默认值与单项覆盖值合成为凭证申请参数。
func normalizeCredentialItem(parent *form.FileUploadCredentialBatch, item form.FileUploadCredentialBatchItem) *form.FileUploadCredential {
	isPublic := parent.IsPublic
	if item.IsPublic != nil {
		isPublic = *item.IsPublic
	}
	return &form.FileUploadCredential{
		FolderID:    item.FolderID,
		FileName:    item.FileName,
		OriginName:  item.OriginName,
		MimeType:    item.MimeType,
		Size:        item.Size,
		Hash:        item.Hash,
		IsPublic:    isPublic,
		UploadScene: firstNonEmpty(item.UploadScene, parent.UploadScene),
		Driver:      firstNonEmpty(item.Driver, parent.Driver),
	}
}

// buildBatchFailure 将上传错误转换为带条目序号和客户端标识的批量失败结果。
func buildBatchFailure(index int, clientID string, err error) *resources.FileUploadBatchFailure {
	genericErr := pkgErrors.NewBusinessError(pkgErrors.ServerErr)
	failure := &resources.FileUploadBatchFailure{
		ClientID: clientID,
		Index:    index,
		Code:     genericErr.GetCode(),
		Message:  genericErr.GetMessage(),
	}
	var businessErr *pkgErrors.BusinessError
	if errors.As(err, &businessErr) {
		failure.Code = businessErr.GetCode()
		failure.Message = businessErr.GetMessage()
	} else {
		log.Error("批量文件处理失败", zap.Int("index", index), zap.String("client_id", clientID), zap.Error(err))
	}
	return failure
}

// uploadBatchConcurrency 限制单次批量上传同时处理的文件数。
const uploadBatchConcurrency = 8

// UploadCredentialBatch 逐项申请上传凭证并返回每个条目的结果。
func (s *FileResourceService) UploadCredentialBatch(params *form.FileUploadCredentialBatch, uidArg ...uint) (*resources.FileUploadCredentialBatchResult, error) {
	uid := firstUint(uidArg...)
	total := len(params.Items)
	result := &resources.FileUploadCredentialBatchResult{
		Total: int64(total),
		Items: make([]*resources.FileUploadCredentialBatchItemResult, total),
	}
	if total == 0 {
		return result, nil
	}
	concurrency := uploadBatchConcurrency
	if concurrency > total {
		concurrency = total
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex
	success, failed := 0, 0
	for index, item := range params.Items {
		wg.Add(1)
		sem <- struct{}{}
		go func(index int, it form.FileUploadCredentialBatchItem) {
			defer wg.Done()
			defer func() { <-sem }()
			data, err := s.UploadCredential(normalizeCredentialItem(params, it), uid)
			var itemResult *resources.FileUploadCredentialBatchItemResult
			if err != nil {
				itemResult = &resources.FileUploadCredentialBatchItemResult{
					ClientID: it.ClientID,
					Success:  false,
					Error:    buildBatchFailure(index, it.ClientID, err),
				}
			} else {
				itemResult = &resources.FileUploadCredentialBatchItemResult{
					ClientID: it.ClientID,
					Success:  true,
					Data:     data,
				}
			}
			mu.Lock()
			result.Items[index] = itemResult
			if itemResult.Success {
				success++
			} else {
				failed++
			}
			mu.Unlock()
		}(index, item)
	}
	wg.Wait()
	result.Success = int64(success)
	result.Failed = int64(failed)
	return result, nil
}

// CompleteDirectUpload 使用完成令牌确认当前用户的直传文件并返回文件资源。
func (s *FileResourceService) CompleteDirectUpload(params *form.FileUploadComplete, uid uint) (*resources.FileResourceResources, error) {
	return s.CompleteDirectUploadWithContext(context.Background(), params, uid)
}

// CompleteDirectUploadWithContext 在调用方上下文中核验并完成当前用户的单个直传会话。
func (s *FileResourceService) CompleteDirectUploadWithContext(ctx context.Context, params *form.FileUploadComplete, uid uint) (*resources.FileResourceResources, error) {
	return s.completeDirectUpload(ctx, params, uid)
}

// completeDirectUpload 认领直传会话、校验存储对象后，在事务内登记文件并完成会话。
func (s *FileResourceService) completeDirectUpload(ctx context.Context, params *form.FileUploadComplete, uid uint) (*resources.FileResourceResources, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	sniffTarget, err := s.claimDirectUploadMimeSniffTarget(ctx, params, uid)
	if err != nil {
		return nil, err
	}
	restoreSession := true
	defer func() {
		if restoreSession {
			restoreUploadSessionPending(context.Background(), db, sniffTarget.sessionID)
		}
	}()
	if err := s.validateUploadObjectMime(
		ctx, "direct upload", sniffTarget.storageDriver, sniffTarget.bucket,
		sniffTarget.objectKey, sniffTarget.mimeType, sniffTarget.declaredSize,
	); err != nil {
		return nil, err
	}
	// 事务外校验实际文件大小：防止攻击者伪造小 size 上传超限文件
	if err := s.validateActualObjectSize(ctx, sniffTarget.storageDriver, sniffTarget.bucket, sniffTarget.objectKey, sniffTarget.declaredSize); err != nil {
		return nil, err
	}
	if sniffTarget.requiresHashValidation {
		var rejectUpload bool
		sniffTarget, rejectUpload, err = s.finalizeDirectUploadObject(ctx, db, sniffTarget)
		if err != nil {
			s.terminateExpiredUploadSession(db, err)
			if rejectUpload {
				s.rejectUploadedObject(context.Background(), db, sniffTarget)
				restoreSession = false
			}
			return nil, err
		}
	}
	trustedParams := *params
	trustedParams.Bucket = ""
	trustedParams.ObjectKey = ""
	var uploadFile *model.UploadFiles
	var pendingDeletionID uint
	err = runUploadTransaction(db, func(tx *gorm.DB) error {
		session, err := findCompletingUploadSession(tx, sniffTarget.sessionID, uid, model.UploadSessionTypeDirect)
		if err != nil {
			return err
		}
		if err := validateDirectCompleteSession(session, &trustedParams, uid); err != nil {
			return err
		}
		if err := requireUploadSessionObject(session); err != nil {
			return err
		}
		session.MimeType = canonicalOfficeUploadMIME(session.MimeType, session.OriginName)
		storageDriver := session.StorageDriver
		if _, _, err := s.storageDriverByName(context.Background(), storageDriver); err != nil {
			return err
		}
		logicalPath, err := currentUploadFolderPath(tx, session.FolderID)
		if err != nil {
			return err
		}
		var object *model.UploadFileObject
		var reused bool
		if session.FileObjectID > 0 {
			object, err = findFileObjectByID(tx, session.FileObjectID)
			if err != nil {
				return err
			}
			if err := validateFileObjectMatchesSession(object, session); err != nil {
				return err
			}
		} else {
			object, reused, err = ensureUploadRegistrationObject(tx, uploadFileObjectInput{
				StorageDriver: storageDriver,
				StorageBase:   storageBaseForDriver(storageDriver, session.IsPublic == global.Yes, session.Bucket),
				Bucket:        session.Bucket,
				StoragePath:   session.ObjectKey,
				ObjectKey:     session.ObjectKey,
				OwnerUID:      uid,
				IsPublic:      session.IsPublic,
				Size:          session.Size,
				Hash:          session.Hash,
				MimeType:      session.MimeType,
				ETag:          session.ETag,
				Status:        model.StorageStatusStored,
			})
			if err != nil {
				return err
			}
		}
		objectKey := object.ObjectKey
		bucket := object.Bucket
		size := session.Size
		hash := session.Hash
		mimeType := session.MimeType
		etag := object.ETag
		fileUUID := params.UUID
		if fileUUID == "" {
			fileUUID = strings.ReplaceAll(uuid.New().String(), "-", "")
		}

		fileType, err := resolveUploadFileType(params.FileType, mimeType)
		if err != nil {
			return err
		}

		if session.FileObjectID > 0 {
			if err := checkUploadObjectForRegistration(tx, object.ID); err != nil {
				return err
			}
		}
		created, existing, err := s.writeUploadFileWithConflict(tx, session.FolderID, logicalPath, session.OriginName, hash, uid, session.IsPublic, true, func(resolved *uploadFileConflictResult) *model.UploadFiles {
			originName := resolved.FinalName
			uf := &model.UploadFiles{
				UID:           uid,
				FolderID:      session.FolderID,
				DisplayName:   firstNonEmpty(params.DisplayName, originName),
				OriginName:    originName,
				Name:          firstNonEmpty(params.Name, filepath.Base(objectKey)),
				Path:          objectKey,
				Size:          size,
				Ext:           firstNonEmpty(params.Ext, filepath.Ext(originName), filepath.Ext(objectKey)),
				Hash:          hash,
				UUID:          fileUUID,
				MimeType:      mimeType,
				FileType:      fileType,
				IsPublic:      session.IsPublic,
				StorageDriver: storageDriver,
				StorageBase:   bucket,
				Bucket:        bucket,
				StoragePath:   objectKey,
				ObjectKey:     objectKey,
				ETag:          etag,
				StorageStatus: model.StorageStatusStored,
				UploadSource:  model.UploadSourceDirect,
				UploadScene:   session.UploadScene,
				UploadStatus:  model.UploadStatusUploaded,
			}
			applyObjectToUploadFile(uf, object)
			return uf
		})
		if err != nil {
			return err
		}
		uploadFile = created
		pendingDeletionID, err = finishUploadRegistration(tx, session, created, object, reused, existing)
		return err
	})
	if err != nil {
		s.terminateExpiredUploadSession(db, err)
		return nil, err
	}
	restoreSession = false
	s.tryUploadObjectDeletion(ctx, db, pendingDeletionID)
	s.fillObjectReuseCounts([]*model.UploadFiles{uploadFile})
	return resources.NewFileResourceTransformer().ToStruct(uploadFile), nil
}

// normalizeCompleteItem 将批量确认的公共默认值与单项覆盖值合成为直传完成参数。
func normalizeCompleteItem(parent *form.FileUploadCompleteBatch, item form.FileUploadCompleteBatchItem) *form.FileUploadComplete {
	isPublic := parent.IsPublic
	if item.IsPublic != nil {
		isPublic = *item.IsPublic
	}
	driver := firstNonEmpty(item.Driver, item.StorageDriver, parent.Driver)
	return &form.FileUploadComplete{
		CompleteToken: item.CompleteToken,
		FolderID:      item.FolderID,
		Reuse:         item.Reuse,
		FileObjectID:  item.FileObjectID,
		OriginName:    item.OriginName,
		DisplayName:   item.DisplayName,
		Name:          item.Name,
		Size:          item.Size,
		Ext:           item.Ext,
		Hash:          item.Hash,
		UUID:          item.UUID,
		MimeType:      item.MimeType,
		FileType:      item.FileType,
		IsPublic:      isPublic,
		StorageDriver: driver,
		Driver:        driver,
		Bucket:        item.Bucket,
		ObjectKey:     item.ObjectKey,
		ETag:          item.ETag,
		UploadScene:   firstNonEmpty(item.UploadScene, parent.UploadScene),
	}
}

// CompleteDirectUploadBatch 逐项确认当前用户的一批直传文件并汇总结果。
func (s *FileResourceService) CompleteDirectUploadBatch(params *form.FileUploadCompleteBatch, uid uint) (*resources.FileUploadCompleteBatchResult, error) {
	return s.CompleteDirectUploadBatchWithContext(context.Background(), params, uid)
}

// CompleteDirectUploadBatchWithContext 在调用方上下文中批量确认直传，按条目返回成功结果和失败原因。
func (s *FileResourceService) CompleteDirectUploadBatchWithContext(ctx context.Context, params *form.FileUploadCompleteBatch, uid uint) (*resources.FileUploadCompleteBatchResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	total := len(params.Items)
	result := &resources.FileUploadCompleteBatchResult{
		Total: int64(total),
		Items: make([]*resources.FileUploadCompleteBatchItemResult, total),
	}
	if total == 0 {
		return result, nil
	}
	concurrency := uploadBatchConcurrency
	if concurrency > total {
		concurrency = total
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex
	success, failed := 0, 0
	for index, item := range params.Items {
		wg.Add(1)
		sem <- struct{}{}
		go func(index int, it form.FileUploadCompleteBatchItem) {
			defer wg.Done()
			defer func() { <-sem }()
			data, err := s.completeDirectUpload(ctx, normalizeCompleteItem(params, it), uid)
			var itemResult *resources.FileUploadCompleteBatchItemResult
			if err != nil {
				itemResult = &resources.FileUploadCompleteBatchItemResult{
					ClientID: it.ClientID,
					Success:  false,
					Error:    buildBatchFailure(index, it.ClientID, err),
				}
			} else {
				itemResult = &resources.FileUploadCompleteBatchItemResult{
					ClientID: it.ClientID,
					Success:  true,
					Data:     data,
				}
			}
			mu.Lock()
			result.Items[index] = itemResult
			if itemResult.Success {
				success++
			} else {
				failed++
			}
			mu.Unlock()
		}(index, item)
	}
	wg.Wait()
	result.Success = int64(success)
	result.Failed = int64(failed)
	return result, nil
}

// CreateFromReader 把服务端提供的输入流写入存储，并登记逻辑文件与物理对象。
func (s *FileResourceService) CreateFromReader(ctx context.Context, input ServerGeneratedFileInput) (*model.UploadFiles, error) {
	return s.createFromReader(ctx, input, model.UploadSourceSystem)
}

// createFromReader 将服务端提供的数据流写入对象存储并建立上传文件记录，返回已持久化的文件。
func (s *FileResourceService) createFromReader(ctx context.Context, input ServerGeneratedFileInput, source uint8) (*model.UploadFiles, error) {
	driver, cfg, activeDriver, err := s.activeStorageDriver(ctx)
	if err != nil {
		return nil, err
	}
	temporary := source == model.UploadSourceSystem && input.FolderID == 0
	if source == model.UploadSourceSystem && (temporary || input.ExpiresAt == nil) {
		folderID, folderErr := s.ensureExportTempFolder(ctx)
		if folderErr == nil {
			if temporary {
				input.FolderID = folderID
			}
			temporary = input.FolderID == folderID
		} else if temporary {
			log.Warn("自动创建/寻找导出目录失败，退回到根目录", zap.Error(folderErr))
		}
	}
	var expiresAtVal time.Time
	if input.ExpiresAt != nil {
		expiresAtVal = *input.ExpiresAt
	} else if temporary {
		ttlDays := cfg.ExportTempFileTTL
		if ttlDays <= 0 {
			ttlDays = 7
		}
		expiresAtVal = time.Now().AddDate(0, 0, ttlDays)
	}

	// 通过临时文件落盘 + 边写边算 hash 的方式避免把整个 Reader 读进内存，
	// 后续 driver.Put 直接从临时文件流式上传。
	tmpFile, err := os.CreateTemp("", "upload-stream-*.tmp")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()
	closed := false
	defer func() {
		if !closed {
			if closeErr := tmpFile.Close(); closeErr != nil {
				log.Warn("关闭临时文件失败", zap.String("path", tmpPath), zap.Error(closeErr))
			}
		}
		if rmErr := os.Remove(tmpPath); rmErr != nil && !os.IsNotExist(rmErr) {
			log.Warn("清理临时文件失败", zap.String("path", tmpPath), zap.Error(rmErr))
		}
	}()
	hasher := sha256.New()
	size, err := io.Copy(io.MultiWriter(hasher, tmpFile), input.Reader)
	if err != nil {
		return nil, err
	}
	if err := tmpFile.Sync(); err != nil {
		return nil, err
	}
	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	hash := hex.EncodeToString(hasher.Sum(nil))
	fileUUID := strings.ReplaceAll(uuid.New().String(), "-", "")
	ext := filepath.Ext(input.OriginName)
	objectKey := buildUploadObjectKey(fileUUID + ext)
	bucket := bucketForDriver(activeDriver, cfg, input.IsPublic)
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	var object *model.UploadFileObject
	var reused bool
	var operationErr error
	storageBase := storageBaseForDriver(activeDriver, input.IsPublic == global.Yes, bucket)
	if source == model.UploadSourceBackend && activeDriver == model.StorageDriverLocal {
		storageBase = firstNonEmpty(cfg.Local.PrivateBasePath, cfg.Local.BasePath, storageBase)
	}
	err = access.RunInTransaction(db, func(tx *gorm.DB) error {
		object, reused, err = ensureFileObject(tx, uploadFileObjectInput{
			StorageDriver: activeDriver,
			StorageBase:   storageBase,
			Bucket:        bucket,
			StoragePath:   objectKey,
			ObjectKey:     objectKey,
			OwnerUID:      input.UID,
			IsPublic:      input.IsPublic,
			Size:          uint(size),
			Hash:          hash,
			MimeType:      input.MimeType,
			ETag:          hash,
			Status:        model.StorageStatusStored,
		})
		if err != nil {
			return err
		}
		if !reused {
			putResult, err := driver.Put(ctx, filestorage.PutInput{
				Bucket:      bucket,
				ObjectKey:   objectKey,
				Reader:      tmpFile,
				Size:        size,
				ContentType: input.MimeType,
			})
			if err != nil {
				return err
			}
			persistedBucket := object.Bucket
			object.Bucket = putResult.Bucket
			if source == model.UploadSourceBackend {
				// 本地驱动用 private 选择磁盘目录，私有对象的数据库去重键使用空桶名。
				object.Bucket = normalizeFileObjectBucket(activeDriver, object.Bucket)
			}
			object.StoragePath = putResult.ObjectKey
			object.ObjectKey = putResult.ObjectKey
			object.ETag = firstNonEmpty(putResult.ETag, hash)
			updates := map[string]any{
				"bucket":       object.Bucket,
				"storage_path": object.StoragePath,
				"object_key":   object.ObjectKey,
				"etag":         object.ETag,
				"updated_at":   time.Now(),
			}
			persist := tx.Model(object).Updates(updates)
			if persist.Error != nil {
				// 写入失败时按原去重桶名定位记录，物理清理仍使用驱动返回的坐标。
				if persist.RowsAffected > 0 {
					persistedBucket = object.Bucket
				}
				cleanupErr := s.cleanupUnreferencedFileObjectWithDriver(ctx, tx, driver, object, persistedBucket)
				operationErr = errors.Join(persist.Error, cleanupErr)
				if cleanupErr != nil {
					return tx.Model(object).Update("status", model.StorageStatusDeleteFailed).Error
				}
			}
		}
		return nil
	})
	if err != nil || operationErr != nil {
		return nil, errors.Join(err, operationErr)
	}

	// 上传完成后立即关闭临时文件句柄，defer 仍负责 Remove。
	if closeErr := tmpFile.Close(); closeErr != nil {
		log.Warn("关闭临时文件失败", zap.String("path", tmpPath), zap.Error(closeErr))
	}
	closed = true
	logicalPath, err := s.folderLogicalPath(input.FolderID)
	if err != nil {
		if !reused {
			cleanupErr := s.cleanupUnreferencedFileObjectWithDriver(ctx, db, driver, object, object.Bucket)
			return nil, errors.Join(err, cleanupErr)
		}
		return nil, err
	}

	uploadFile, existing, err := s.createUploadFileWithConflict(db, input.FolderID, input.OriginName, hash, input.UID, input.IsPublic, object.ID, input.UploadScene != ExportUploadScene, func(resolved *uploadFileConflictResult) *model.UploadFiles {
		originName := resolved.FinalName
		uf := &model.UploadFiles{
			UID:           input.UID,
			FolderID:      input.FolderID,
			LogicalPath:   logicalPath,
			DisplayName:   firstNonEmpty(input.DisplayName, originName),
			OriginName:    originName,
			Name:          fileUUID + ext,
			Path:          object.ObjectKey,
			Size:          uint(size),
			Ext:           ext,
			Hash:          hash,
			UUID:          fileUUID,
			MimeType:      input.MimeType,
			FileType:      classifyUploadFileType(input.MimeType),
			IsPublic:      input.IsPublic,
			StorageDriver: activeDriver,
			StorageBase:   object.StorageBase,
			Bucket:        object.Bucket,
			StoragePath:   object.StoragePath,
			ObjectKey:     object.ObjectKey,
			ETag:          object.ETag,
			StorageStatus: model.StorageStatusStored,
			UploadSource:  source,
			UploadScene:   input.UploadScene,
			UploadStatus:  model.UploadStatusUploaded,
			ExpiresAt:     dateutils.FormatDate{Time: expiresAtVal},
		}
		applyObjectToUploadFile(uf, object)
		return uf
	})
	if err != nil {
		if !reused {
			cleanupErr := s.cleanupUnreferencedFileObjectWithDriver(ctx, db, driver, object, object.Bucket)
			return nil, errors.Join(err, cleanupErr)
		}
		return nil, err
	}
	if existing {
		// 命中已存在记录，本次新建的物理对象成为孤儿，需清理（复用对象除外）
		if !reused {
			if cleanupErr := s.cleanupUnreferencedFileObjectWithDriver(ctx, db, driver, object, object.Bucket); cleanupErr != nil {
				log.Warn("清理孤儿 UploadFileObject 失败", zap.Uint("object_id", object.ID), zap.Error(cleanupErr))
			}
		}
		s.fillObjectReuseCounts([]*model.UploadFiles{uploadFile})
		return uploadFile, nil
	}
	return uploadFile, nil
}

// ExportUploadScene 标记任务生成的独立导出文件。
const ExportUploadScene = "export"

// ServerGeneratedFileInput 描述服务端生成的文件内容、归属、目录和过期时间。
type ServerGeneratedFileInput struct {
	UID         uint       // 文件归属的管理员 ID
	FolderID    uint       // 保存目录 ID；传 0 时优先使用临时导出目录，获取失败时回退根目录
	OriginName  string     // 上传时的原始文件名
	DisplayName string     // 文件管理中使用的展示名称
	MimeType    string     // 文件声明的 MIME 类型
	IsPublic    uint8      // 文件可见性，0=私有，1=公开
	UploadScene string     // 发起上传的业务场景标识
	Reader      io.Reader  // 读取待保存内容的数据流
	ExpiresAt   *time.Time // 显式指定的文件过期时间，临时导出目录可采用系统配置的保留天数
}

// CreateFromLocalPath 读取服务端本地文件，将其作为生成文件登记到文件资源库。
func (s *FileResourceService) CreateFromLocalPath(ctx context.Context, path string, input ServerGeneratedFileInput) (*model.UploadFiles, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if input.OriginName == "" {
		input.OriginName = filepath.Base(path)
	}
	if input.MimeType == "" {
		input.MimeType = mime.TypeByExtension(filepath.Ext(path))
	}
	input.Reader = file
	return s.CreateFromReader(ctx, input)
}

// uploadLocalOne 校验单个经服务端上传的文件，写入存储并登记文件资源。
func (s *FileResourceService) uploadLocalOne(file *multipart.FileHeader, params *form.FileLocalUpload, uid uint) (*resources.FileResourceResources, error) {
	mimeType := normalizeUploadMimeType(file.Header.Get("Content-Type"), filepath.Ext(file.Filename), true)
	_, cfg, _, err := s.activeStorageDriver(context.Background())
	if err != nil {
		return nil, err
	}
	if err := validateFileUploadPolicy(cfg, file.Filename, file.Size, mimeType, true); err != nil {
		return nil, err
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	if _, err := s.folderLogicalPath(params.FolderID); err != nil {
		return nil, err
	}
	basePath := storageBasePath(params.IsPublic == global.Yes)
	uploadDir, err := resolveUploadDestination(basePath, filepath.Join("file-resource", time.Now().Format("20060102")))
	if err != nil {
		return nil, err
	}
	result, err := fileutils.SaveUploadedFileWithUUID(file, uploadDir)
	if err != nil {
		if errors.Is(err, fileutils.ErrInvalidOfficeArchive) || errors.Is(err, fileutils.ErrOfficeArchiveLimitExceeded) {
			return nil, pkgErrors.NewBusinessError(pkgErrors.FileMimeTypeNotAllowed)
		}
		return nil, err
	}
	result.MimeType = normalizeUploadMimeType(result.MimeType, firstNonEmpty(result.Ext, filepath.Ext(file.Filename)), true)
	detectedMIME := normalizeUploadMimeType(result.DetectedMIME, "", false)
	if expectedOffice := officeUploadMIME(mimeType, file.Filename); expectedOffice != "" && detectedMIME != expectedOffice {
		cleanupStoredUpload(result.Path)
		return nil, pkgErrors.NewBusinessError(pkgErrors.FileMimeTypeNotAllowed)
	}
	// CSV 没有独立文件头。在扩展名指定 CSV 且内容被识别为纯文本时采用同一兼容规则。
	if detectedMIME == "text/plain" && strings.EqualFold(filepath.Ext(file.Filename), ".csv") {
		detectedMIME = "text/csv"
	}
	if err := validateFileUploadPolicy(cfg, file.Filename, result.Size, detectedMIME, false); err != nil {
		cleanupStoredUpload(result.Path)
		return nil, err
	}
	absBasePath, err := filepath.Abs(basePath)
	if err != nil {
		cleanupStoredUpload(result.Path)
		return nil, err
	}
	relPath, err := filepath.Rel(absBasePath, result.Path)
	if err != nil {
		cleanupStoredUpload(result.Path)
		return nil, err
	}
	relPath = filepath.ToSlash(relPath)
	bucket := bucketForDriver(model.StorageDriverLocal, filestorage.Config{}, params.IsPublic)
	var object *model.UploadFileObject
	var uploadFile *model.UploadFiles
	var reused, existing bool
	err = runUploadTransaction(db, func(tx *gorm.DB) error {
		logicalPath, pathErr := currentUploadFolderPath(tx, params.FolderID)
		if pathErr != nil {
			return pathErr
		}
		object, reused, err = ensureUploadRegistrationObject(tx, uploadFileObjectInput{
			StorageDriver: model.StorageDriverLocal,
			StorageBase:   basePath,
			Bucket:        bucket,
			StoragePath:   relPath,
			ObjectKey:     relPath,
			OwnerUID:      uid,
			IsPublic:      params.IsPublic,
			Size:          uint(result.Size),
			Hash:          result.Sha256,
			MimeType:      result.MimeType,
			ETag:          result.Sha256,
			Status:        model.StorageStatusStored,
		})
		if err != nil {
			return err
		}
		uploadFile, existing, err = s.writeUploadFileWithConflict(tx, params.FolderID, logicalPath, result.OriginName, result.Sha256, uid, params.IsPublic, true, func(resolved *uploadFileConflictResult) *model.UploadFiles {
			originName := resolved.FinalName
			uf := &model.UploadFiles{
				UID:           uid,
				FolderID:      params.FolderID,
				DisplayName:   originName,
				OriginName:    originName,
				Name:          result.Name,
				Path:          object.ObjectKey,
				Size:          uint(result.Size),
				Ext:           firstNonEmpty(result.Ext, filepath.Ext(originName)),
				Hash:          result.Sha256,
				UUID:          result.UUID,
				MimeType:      result.MimeType,
				FileType:      classifyUploadFileType(result.MimeType),
				IsPublic:      params.IsPublic,
				StorageDriver: model.StorageDriverLocal,
				StorageBase:   object.StorageBase,
				Bucket:        object.Bucket,
				StoragePath:   object.StoragePath,
				ObjectKey:     object.ObjectKey,
				ETag:          object.ETag,
				StorageStatus: model.StorageStatusStored,
				UploadSource:  model.UploadSourceBackend,
				UploadScene:   params.UploadScene,
				UploadStatus:  model.UploadStatusUploaded,
			}
			applyObjectToUploadFile(uf, object)
			return uf
		})
		if err != nil {
			return err
		}
		if existing && !reused {
			return tx.Delete(&model.UploadFileObject{}, object.ID).Error
		}
		return nil
	})
	if err != nil {
		cleanupStoredUpload(result.Path)
		return nil, err
	}
	if reused || existing {
		cleanupStoredUpload(result.Path)
	}

	s.fillObjectReuseCounts([]*model.UploadFiles{uploadFile})
	return resources.NewFileResourceTransformer().ToStruct(uploadFile), nil
}

// folderStat 接收按目录汇总的文件数量和字节数。
type folderStat struct {
	FolderID  uint  // 待统计的逻辑目录 ID，0=根目录
	FileCount int64 // 当前目录直属文件数，不含后代目录
	TotalSize int64 // 当前目录直属文件总字节数
}

// folderStats 按目录统计直属文件的数量和总大小。
func (s *FileResourceService) folderStats() (map[uint]folderStat, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	var rows []folderStat
	if err := db.Model(&model.UploadFiles{}).Select("folder_id, COUNT(*) AS file_count, COALESCE(SUM(size), 0) AS total_size").Group("folder_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	result := make(map[uint]folderStat, len(rows))
	for _, row := range rows {
		result[row.FolderID] = row
	}
	return result, nil
}

// folderLogicalPath 查询指定文件目录的逻辑路径，目录 ID 为零时返回根路径。
func (s *FileResourceService) folderLogicalPath(folderID uint) (string, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return "", err
	}
	return folderLogicalPathTx(db, folderID)
}

// folderLogicalPathTx 在指定数据库连接中查询目录逻辑路径，零值目录表示根目录。
func folderLogicalPathTx(tx *gorm.DB, folderID uint) (string, error) {
	if folderID == 0 {
		return "/", nil
	}
	var folder model.UploadFileFolder
	if err := tx.First(&folder, folderID).Error; err != nil {
		return "", err
	}
	return folder.LogicalPath, nil
}

// currentUploadFolderPath 读取目录当前路径，并保护创建子目录、移动文件和上传登记使用的目标目录。
func currentUploadFolderPath(tx *gorm.DB, folderID uint) (string, error) {
	return folderLogicalPathTx(tx.Clauses(clauseLockForUpdate()), folderID)
}

// normalizeFolderName 清理目录名称并拒绝空名、特殊路径名或路径分隔符。
func normalizeFolderName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "\\") || name == "." || name == ".." {
		return "", pkgErrors.NewBusinessError(pkgErrors.FolderNameInvalid)
	}
	return name, nil
}

// ensureFolderNameUnique 检查目标父目录中是否已有同名目录，更新时排除目录自身。
func ensureFolderNameUnique(tx *gorm.DB, currentID, parentID uint, name string) error {
	query := tx.Model(&model.UploadFileFolder{}).Where("parent_id = ? AND name = ?", parentID, name)
	if currentID > 0 {
		query = query.Where("id <> ?", currentID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return pkgErrors.NewBusinessError(pkgErrors.FolderNameExists)
	}
	return nil
}

// joinLogicalPath 将目录名拼接到父目录的逻辑路径，统一路径间的斜杠。
func joinLogicalPath(parentPath, name string) string {
	parentPath = strings.TrimRight(strings.TrimSpace(parentPath), "/")
	if parentPath == "" {
		return "/" + name
	}
	return parentPath + "/" + name
}

// updateLogicalPathSnapshots 在事务内更新目录移动或改名后受影响的目录和文件路径快照。
func updateLogicalPathSnapshots(tx *gorm.DB, folderID uint, oldPath, newPath string, protectedIDs []uint) error {
	pattern := escapeLikePattern(oldPath) + "/%"
	if tx.Dialector.Name() == "mysql" && protectedIDs != nil {
		if err := guardLogicalPathFiles(tx, folderID, pattern, protectedIDs); err != nil {
			return err
		}
	}
	// 路径仍按当前活动范围更新，以包含预查时尚未提交的外层事务恢复。
	if err := tx.Model(&model.UploadFiles{}).Where("folder_id = ?", folderID).Update("logical_path", newPath).Error; err != nil {
		return err
	}
	if tx.Dialector.Name() == "mysql" {
		updatedAt := dateutils.FormatDate{Time: tx.NowFunc()}
		if protectedIDs == nil {
			return updateMySQLDescendantPaths(tx, pattern, oldPath, newPath, nil, updatedAt)
		}
		for start := 0; start < len(protectedIDs); start += folderPathWriteBatchSize {
			end := min(start+folderPathWriteBatchSize, len(protectedIDs))
			if err := updateMySQLDescendantPaths(tx, pattern, oldPath, newPath, protectedIDs[start:end], updatedAt); err != nil {
				return err
			}
		}
		return nil
	}
	var children []model.UploadFileFolder
	if err := tx.Where("logical_path LIKE ? ESCAPE '!'", pattern).Find(&children).Error; err != nil {
		return err
	}
	for _, child := range children {
		nextPath := newPath + strings.TrimPrefix(child.LogicalPath, oldPath)
		if err := tx.Model(&model.UploadFileFolder{}).Where("id = ?", child.ID).Update("logical_path", nextPath).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.UploadFiles{}).Where("folder_id = ?", child.ID).Update("logical_path", nextPath).Error; err != nil {
			return err
		}
	}
	return nil
}

// guardLogicalPathFiles 在目录写保护之后按主键保护受影响的活动文件，避免先取得文件二级索引锁。
func guardLogicalPathFiles(tx *gorm.DB, folderID uint, pattern string, protectedIDs []uint) error {
	folders := []uint{folderID}
	for batch := range slices.Chunk(protectedIDs, folderPathWriteBatchSize) {
		var descendants []uint
		if err := tx.Model(&model.UploadFileFolder{}).Where("id IN ? AND logical_path LIKE ? ESCAPE '!'", batch, pattern).
			Pluck("id", &descendants).Error; err != nil {
			return err
		}
		folders = append(folders, descendants...)
	}
	var fileIDs []uint
	for batch := range slices.Chunk(folders, folderPathWriteBatchSize) {
		var ids []uint
		if err := tx.Model(&model.UploadFiles{}).Where("folder_id IN ?", batch).Pluck("id", &ids).Error; err != nil {
			return err
		}
		fileIDs = append(fileIDs, ids...)
	}
	return writeFileRowGuard(tx, fileIDs, true)
}

// updateMySQLDescendantPaths 在同一条写入中重算后代目录及其中活跃文件的路径。
func updateMySQLDescendantPaths(tx *gorm.DB, pattern, oldPath, newPath string, protectedIDs []uint, updatedAt dateutils.FormatDate) error {
	folderTable := "upload_file_folders"
	leftTable := "upload_file_folders AS folder JOIN "
	rightTable := ""
	criteria := ""
	args := []any{newPath, oldPath, oldPath, oldPath, pattern}
	if protectedIDs != nil {
		folderTable += " FORCE INDEX (PRIMARY)"
		leftTable = ""
		rightTable = " STRAIGHT_JOIN upload_file_folders AS folder FORCE INDEX (PRIMARY)"
		criteria = " AND id IN ?"
		args = append(args, protectedIDs)
	}
	args = append(args, updatedAt, updatedAt)
	// 固定每个后代的新路径，目录和其中的所有文件都使用这一结果。二进制比较保留 TrimPrefix 的原字节语义。
	return tx.Exec(`
		UPDATE /*+ NO_MERGE(path_changes) */ `+leftTable+`(
			SELECT id, CONCAT(?, CASE
				WHEN CAST(LEFT(logical_path, CHAR_LENGTH(?)) AS BINARY) = CAST(? AS BINARY)
				THEN SUBSTRING(logical_path, CHAR_LENGTH(?) + 1)
				ELSE logical_path
			END) AS new_path
			FROM `+folderTable+`
			WHERE deleted_at = 0 AND logical_path LIKE ? ESCAPE '!'`+criteria+`
		) AS path_changes`+rightTable+` ON path_changes.id = folder.id
		LEFT JOIN upload_files AS file ON file.folder_id = folder.id AND file.deleted_at = 0
		SET folder.logical_path = path_changes.new_path, folder.updated_at = ?,
			file.logical_path = path_changes.new_path, file.updated_at = ?
		WHERE folder.deleted_at = 0`, args...).Error
}

// buildUploadObjectKey 按日期和随机 UUID 生成对象键，并保留原文件扩展名。
func buildUploadObjectKey(filename string) string {
	ext := filepath.Ext(filename)
	return "uploads/" + time.Now().Format("20060102") + "/" + strings.ReplaceAll(uuid.New().String(), "-", "") + ext
}

// MultipartInit 分片上传初始化。
func (s *FileResourceService) MultipartInit(params *form.FileMultipartInit, uidArg ...uint) (*resources.MultipartInitResource, error) {
	uid := firstUint(uidArg...)
	if err := s.validateFileLimit(params.OriginName, params.Size, params.MimeType); err != nil {
		return nil, err
	}
	_, cfg, activeDriver, err := s.activeStorageDriver(context.Background())
	if err != nil {
		return nil, err
	}
	if params.Driver != "" {
		activeDriver = params.Driver
	}
	if activeDriver == model.StorageDriverLocal {
		return nil, pkgErrors.NewBusinessError(pkgErrors.LocalStorageMultipartUnsupported)
	}
	bucket := bucketForDriver(activeDriver, cfg, params.IsPublic)
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	ttl := time.Duration(cfg.SignedURLTTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	// 分片初始化不依据客户端声明的 hash 直接复用；完成后校验真实内容再去重。
	driver, _, err := s.storageDriverByName(context.Background(), activeDriver)
	if err != nil {
		return nil, err
	}
	mp, ok := driver.(filestorage.MultipartCapable)
	if !ok {
		return nil, pkgErrors.NewBusinessError(pkgErrors.LocalStorageMultipartUnsupported)
	}
	objectKey := buildUploadObjectKey(params.OriginName)
	contentType := params.MimeType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	partCount := params.PartCount
	chunkSize := int64(params.ChunkSize)
	if partCount <= 0 {
		partCount = 1
		// 旧调用方省略数量时始终上传一个分片，兼容其未生效的分片大小。
		chunkSize = 0
	}
	if validator, ok := driver.(filestorage.MultipartLayoutValidator); ok {
		if err := validator.ValidateMultipartLayout(params.Size, chunkSize, partCount); err != nil {
			return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, err.Error())
		}
	}
	initResult, err := mp.InitMultipartUpload(context.Background(), filestorage.MultipartUploadInput{
		Bucket:      bucket,
		ObjectKey:   objectKey,
		ContentType: contentType,
		PartCount:   partCount,
	})
	if err != nil {
		return nil, err
	}
	// OSS 签名和数据库均按秒记录。整个批次与会话采用同一绝对截止时刻。
	expiresAt := time.Now().Add(ttl).Truncate(time.Second)
	parts := make([]*resources.MultipartPartResource, 0, partCount)
	for i := 1; i <= partCount; i++ {
		partResult, err := mp.PresignMultipartPart(context.Background(), filestorage.MultipartPartInput{
			Bucket:     bucket,
			ObjectKey:  objectKey,
			UploadID:   initResult.UploadID,
			PartNumber: int32(i),
			TTL:        time.Until(expiresAt),
			ExpiresAt:  expiresAt,
		})
		if err != nil {
			if abortErr := mp.AbortMultipartUpload(context.Background(), bucket, objectKey, initResult.UploadID); abortErr != nil {
				log.Warn("中止分片上传失败",
					zap.String("bucket", bucket), zap.String("object_key", objectKey),
					zap.String("upload_id", initResult.UploadID), zap.Error(abortErr))
			}
			return nil, err
		}
		parts = append(parts, &resources.MultipartPartResource{
			PartNumber: partResult.PartNumber,
			UploadURL:  partResult.UploadURL,
			Headers:    partResult.Headers,
		})
	}
	completeToken, _, err := createUploadSession(db, uploadSessionInput{
		UploadType:    model.UploadSessionTypeMultipart,
		StorageDriver: activeDriver,
		Bucket:        initResult.Bucket,
		ObjectKey:     initResult.ObjectKey,
		UploadID:      initResult.UploadID,
		OwnerUID:      uid,
		FolderID:      params.FolderID,
		OriginName:    params.OriginName,
		Size:          uint(params.Size),
		Hash:          params.Hash,
		MimeType:      params.MimeType,
		IsPublic:      params.IsPublic,
		ExpiresAt:     expiresAt,
	})
	if err != nil {
		if abortErr := mp.AbortMultipartUpload(context.Background(), initResult.Bucket, initResult.ObjectKey, initResult.UploadID); abortErr != nil {
			log.Warn("创建分片上传 session 失败后中止上传失败",
				zap.String("bucket", initResult.Bucket), zap.String("object_key", initResult.ObjectKey),
				zap.String("upload_id", initResult.UploadID), zap.Error(abortErr))
		}
		return nil, err
	}
	return &resources.MultipartInitResource{
		UploadID:        initResult.UploadID,
		Bucket:          initResult.Bucket,
		ObjectKey:       initResult.ObjectKey,
		Parts:           parts,
		Reuse:           false,
		Size:            uint(params.Size),
		Hash:            params.Hash,
		MimeType:        params.MimeType,
		CompleteToken:   completeToken,
		CompletePayload: buildMultipartCompletePayload(completeToken),
	}, nil
}

// MultipartComplete 分片上传完成。
func (s *FileResourceService) MultipartComplete(params *form.FileMultipartComplete, uid uint) (*resources.FileResourceResources, error) {
	return s.MultipartCompleteWithContext(context.Background(), params, uid)
}

// MultipartCompleteWithContext 核验当前用户的上传会话和分片，完成合并及文件登记。
func (s *FileResourceService) MultipartCompleteWithContext(ctx context.Context, params *form.FileMultipartComplete, uid uint) (*resources.FileResourceResources, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	sniffTarget, err := s.prepareMultipartCompleteObject(ctx, params, uid)
	if err != nil {
		return nil, err
	}
	if err := s.validateUploadObjectMime(
		ctx, "multipart upload", sniffTarget.storageDriver, sniffTarget.bucket,
		sniffTarget.objectKey, sniffTarget.mimeType, sniffTarget.declaredSize,
	); err != nil {
		restoreUploadSessionPending(context.Background(), db, sniffTarget.sessionID)
		return nil, err
	}
	// 事务外校验实际文件大小：防止攻击者伪造小 size 上传超限文件
	if err := s.validateActualObjectSize(ctx, sniffTarget.storageDriver, sniffTarget.bucket, sniffTarget.objectKey, sniffTarget.declaredSize); err != nil {
		restoreUploadSessionPending(context.Background(), db, sniffTarget.sessionID)
		return nil, err
	}
	if sniffTarget.requiresHashValidation {
		if err := s.validateUploadObjectHash(ctx, sniffTarget.storageDriver, sniffTarget.bucket, sniffTarget.objectKey, sniffTarget.expectedHash); err != nil {
			var mismatch *uploadHashMismatchError
			if errors.As(err, &mismatch) {
				s.rejectUploadedObject(context.Background(), db, sniffTarget)
			} else {
				restoreUploadSessionPending(context.Background(), db, sniffTarget.sessionID)
			}
			return nil, err
		}
	}
	var uploadFile *model.UploadFiles
	var pendingDeletionID uint
	err = runUploadTransaction(db, func(tx *gorm.DB) error {
		session, err := findCompletingUploadSession(tx, sniffTarget.sessionID, uid, model.UploadSessionTypeMultipart)
		if err != nil {
			return err
		}
		if err := validateMultipartCompleteSession(session, params, uid); err != nil {
			return err
		}
		if err := requireUploadSessionObject(session); err != nil {
			return err
		}
		session.MimeType = canonicalOfficeUploadMIME(session.MimeType, session.OriginName)
		storageDriver := session.StorageDriver
		logicalPath, err := currentUploadFolderPath(tx, session.FolderID)
		if err != nil {
			return err
		}
		var object *model.UploadFileObject
		var reusedObject bool
		if session.FileObjectID > 0 {
			object, err = findFileObjectByID(tx, session.FileObjectID)
			if err != nil {
				return err
			}
			if err := validateFileObjectMatchesSession(object, session); err != nil {
				return err
			}
		} else {
			object, reusedObject, err = ensureUploadRegistrationObject(tx, uploadFileObjectInput{
				StorageDriver: storageDriver,
				StorageBase:   storageBaseForDriver(storageDriver, session.IsPublic == global.Yes, session.Bucket),
				Bucket:        session.Bucket,
				StoragePath:   session.ObjectKey,
				ObjectKey:     session.ObjectKey,
				OwnerUID:      uid,
				IsPublic:      session.IsPublic,
				Size:          session.Size,
				Hash:          session.Hash,
				MimeType:      session.MimeType,
				ETag:          "",
				Status:        model.StorageStatusStored,
			})
			if err != nil {
				return err
			}
		}
		bucket := object.Bucket
		objectKey := object.ObjectKey
		size := session.Size
		hash := session.Hash
		mimeType := session.MimeType
		fileUUID := strings.ReplaceAll(uuid.New().String(), "-", "")

		fileType, err := resolveUploadFileType(params.FileType, mimeType)
		if err != nil {
			return err
		}

		if session.FileObjectID > 0 {
			if err := checkUploadObjectForRegistration(tx, object.ID); err != nil {
				return err
			}
		}
		created, existing, err := s.writeUploadFileWithConflict(tx, session.FolderID, logicalPath, session.OriginName, hash, uid, session.IsPublic, true, func(resolved *uploadFileConflictResult) *model.UploadFiles {
			originName := resolved.FinalName
			uf := &model.UploadFiles{
				UID:           uid,
				FolderID:      session.FolderID,
				DisplayName:   originName,
				OriginName:    originName,
				Name:          filepath.Base(objectKey),
				Path:          objectKey,
				Size:          size,
				Ext:           filepath.Ext(originName),
				Hash:          hash,
				UUID:          fileUUID,
				MimeType:      mimeType,
				FileType:      fileType,
				IsPublic:      session.IsPublic,
				StorageDriver: storageDriver,
				StorageBase:   storageBaseForDriver(storageDriver, session.IsPublic == global.Yes, bucket),
				Bucket:        bucket,
				StoragePath:   objectKey,
				ObjectKey:     objectKey,
				ETag:          "",
				StorageStatus: model.StorageStatusStored,
				UploadSource:  model.UploadSourceDirect,
				UploadScene:   session.UploadScene,
				UploadStatus:  model.UploadStatusUploaded,
			}
			applyObjectToUploadFile(uf, object)
			return uf
		})
		if err != nil {
			return err
		}
		uploadFile = created
		pendingDeletionID, err = finishUploadRegistration(tx, session, created, object, reusedObject, existing)
		return err
	})
	if err != nil {
		s.terminateExpiredUploadSession(db, err)
		restoreUploadSessionPending(context.Background(), db, sniffTarget.sessionID)
		return nil, err
	}
	s.tryUploadObjectDeletion(ctx, db, pendingDeletionID)
	s.fillObjectReuseCounts([]*model.UploadFiles{uploadFile})
	return resources.NewFileResourceTransformer().ToStruct(uploadFile), nil
}

// resolveUploadFileType 校验显式文件分类，未指定时按 MIME 类型推断。
func resolveUploadFileType(explicit uint8, mimeType string) (uint8, error) {
	if explicit == 0 {
		return classifyUploadFileType(mimeType), nil
	}
	if explicit < model.FileTypeImage || explicit > model.FileTypeOther {
		return 0, fmt.Errorf("unsupported file_type: %d", explicit)
	}
	return explicit, nil
}

// buildMultipartCompletePayload 构造分片上传的完成凭据，供客户端提交完成令牌。
func buildMultipartCompletePayload(completeToken string) map[string]any {
	return map[string]any{
		"complete_token": completeToken,
	}
}

// validateMultipartCompleteParts 校验分片编号、ETag 和连续性，并返回按编号排序的合并参数。
func validateMultipartCompleteParts(parts []form.MultipartCompletePart) ([]filestorage.CompletePartInfo, error) {
	if len(parts) == 0 {
		return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "parts is required")
	}
	completeParts := make([]filestorage.CompletePartInfo, 0, len(parts))
	seen := make(map[int32]struct{}, len(parts))
	for _, part := range parts {
		etag := strings.TrimSpace(part.ETag)
		if part.PartNumber <= 0 {
			return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "part_number must be greater than 0")
		}
		if etag == "" {
			return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "etag is required")
		}
		if _, ok := seen[part.PartNumber]; ok {
			return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, fmt.Sprintf("duplicate part_number: %d", part.PartNumber))
		}
		seen[part.PartNumber] = struct{}{}
		completeParts = append(completeParts, filestorage.CompletePartInfo{
			PartNumber: part.PartNumber,
			ETag:       etag,
		})
	}
	sort.Slice(completeParts, func(i, j int) bool {
		return completeParts[i].PartNumber < completeParts[j].PartNumber
	})
	for i, part := range completeParts {
		expected := int32(i + 1)
		if part.PartNumber != expected {
			return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "part_number must be continuous from 1")
		}
	}
	return completeParts, nil
}

// MultipartAbort 仅接受 session token，存储位置与 upload ID 均从服务端 session 读取。
func (s *FileResourceService) MultipartAbort(ctx context.Context, params *form.FileMultipartAbort, uid uint) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if params == nil {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter)
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	var session *model.UploadSession
	if err := access.RunInTransaction(db.WithContext(ctx), func(tx *gorm.DB) error {
		var claimErr error
		session, claimErr = claimPendingUploadSession(tx, params.CompleteToken, model.UploadSessionTypeMultipart, uid, requireUploadSessionObject)
		return claimErr
	}); err != nil {
		s.terminateExpiredUploadSession(db, err)
		return err
	}
	driver, _, err := s.storageDriverByName(ctx, session.StorageDriver)
	if err != nil {
		restoreUploadSessionPending(context.Background(), db, session.ID)
		return err
	}
	if strings.TrimSpace(session.UploadID) == "" {
		if err := driver.Delete(ctx, session.Bucket, session.ObjectKey); err != nil {
			restoreUploadSessionPending(context.Background(), db, session.ID)
			return err
		}
		expireUploadSession(context.Background(), db, session.ID)
		return nil
	}
	mp, ok := driver.(filestorage.MultipartCapable)
	if !ok {
		restoreUploadSessionPending(context.Background(), db, session.ID)
		return fmt.Errorf("storage driver %q does not support multipart upload", session.StorageDriver)
	}
	if err := mp.AbortMultipartUpload(ctx, session.Bucket, session.ObjectKey, session.UploadID); err != nil {
		restoreUploadSessionPending(context.Background(), db, session.ID)
		return err
	}
	expireUploadSession(context.Background(), db, session.ID)
	return nil
}

// validateFileLimit 验证文件大小与 MIME 类型限制。
func (s *FileResourceService) validateFileLimit(fileName string, size int64, mimeType string) error {
	_, cfg, _, err := s.activeStorageDriver(context.Background())
	if err != nil {
		return err
	}
	return validateFileUploadPolicy(cfg, fileName, size, mimeType, true)
}

// validateFileUploadPolicy 校验上传限制。只有签发凭证或预检客户端声明时才用扩展名推断未知 MIME。
func validateFileUploadPolicy(cfg filestorage.Config, fileName string, size int64, mimeType string, inferMIME bool) error {
	maxSizeMB := cfg.MaxFileSizeMB
	if maxSizeMB <= 0 {
		maxSizeMB = 10
	}
	maxSizeBytes := int64(maxSizeMB) * 1024 * 1024
	if size > maxSizeBytes {
		return pkgErrors.NewBusinessError(pkgErrors.FileTooLarge)
	}

	fileExt := strings.ToLower(filepath.Ext(fileName))
	cleanMime := normalizeUploadMimeType(mimeType, fileExt, inferMIME)
	if cleanMime == "" {
		cleanMime = "application/octet-stream"
	}
	if len(cfg.AllowedExtensions) > 0 {
		allowed := false
		matchedPattern := ""
		for _, extPattern := range cfg.AllowedExtensions {
			extPattern = strings.ToLower(strings.TrimSpace(extPattern))
			if extPattern == "" {
				continue
			}
			if extPattern == "*" {
				allowed = true
				matchedPattern = "*"
				break
			}
			if !strings.HasPrefix(extPattern, ".") {
				extPattern = "." + extPattern
			}
			if fileExt == extPattern {
				allowed = true
				matchedPattern = extPattern
				break
			}
		}
		if !allowed {
			return pkgErrors.NewBusinessError(pkgErrors.FileMimeTypeNotAllowed)
		}

		// 后缀校验通过后，如果匹配的不是通配符 "*"，自动推导标准 MIME 并强校验上传的 MIME 是否兼容
		if matchedPattern != "*" && matchedPattern != "" {
			if expectedMime := mime.TypeByExtension(matchedPattern); expectedMime != "" {
				expectedMime = strings.ToLower(strings.TrimSpace(strings.Split(expectedMime, ";")[0]))

				if !isMimeCompatible(cleanMime, expectedMime) {
					return pkgErrors.NewBusinessError(pkgErrors.FileMimeTypeNotAllowed)
				}
			}
		}
	}

	if len(cfg.AllowedMimeTypes) > 0 {
		allowed := false

		for _, pattern := range cfg.AllowedMimeTypes {
			pattern = normalizeUploadMimeType(pattern, "", false)
			if pattern == "" {
				continue
			}
			if pattern == "*" || pattern == "*/*" {
				allowed = true
				break
			}
			if strings.Contains(pattern, "*") {
				prefix := strings.ReplaceAll(pattern, "*", "")
				if strings.HasPrefix(cleanMime, prefix) {
					allowed = true
					break
				}
			} else {
				if cleanMime == pattern {
					allowed = true
					break
				}
			}
		}

		if !allowed {
			return pkgErrors.NewBusinessError(pkgErrors.FileMimeTypeNotAllowed)
		}
	}

	return nil
}

// normalizeUploadMimeType 去除 MIME 参数、统一常见别名，并在允许时由扩展名推断类型。
func normalizeUploadMimeType(mimeType, ext string, inferFromExt bool) string {
	cleanMime := strings.ToLower(strings.TrimSpace(mimeType))
	if idx := strings.Index(cleanMime, ";"); idx >= 0 {
		cleanMime = strings.TrimSpace(cleanMime[:idx])
	}
	// 与扩展名兼容检查保持一致，避免图片别名被 MIME 白名单误拒绝。
	switch cleanMime {
	case "image/jpg", "image/pjpeg":
		cleanMime = "image/jpeg"
	case "image/x-png":
		cleanMime = "image/png"
	}
	if inferFromExt && (cleanMime == "" || cleanMime == "application/octet-stream") {
		if guessedMime := mime.TypeByExtension(ext); guessedMime != "" {
			return normalizeUploadMimeType(guessedMime, "", false)
		}
	}
	return cleanMime
}

// isMimeCompatible 按支持的 MIME 别名和内容兼容规则比较探测类型与声明类型。
func isMimeCompatible(actual, expected string) bool {
	actual = strings.ToLower(strings.TrimSpace(actual))
	expected = strings.ToLower(strings.TrimSpace(expected))
	if actual == "text/plain" && expected == "text/csv" {
		// CSV 没有专用文件头，标准库会将其识别为纯文本。
		return true
	}
	if actual == expected {
		return true
	}
	if actual == "application/octet-stream" {
		return true
	}

	groups := [][]string{
		{"image/jpeg", "image/jpg", "image/pjpeg"},
		{"image/png", "image/x-png"},
		{"text/javascript", "application/javascript", "application/x-javascript"},
		{"text/xml", "application/xml"},
	}

	for _, g := range groups {
		hasActual := false
		hasExpected := false
		for _, m := range g {
			if m == actual {
				hasActual = true
			}
			if m == expected {
				hasExpected = true
			}
		}
		if hasActual && hasExpected {
			return true
		}
	}
	return false
}

// mimeSniffHeaderSize 读取前 512 字节用于 MIME 类型嗅探。
const mimeSniffHeaderSize = 512

// uploadMimeSniffTarget 保存远端上传内容检测需要的存储位置及预期元数据。
type uploadMimeSniffTarget struct {
	sessionID              uint      // 正在上传的会话 ID
	storageDriver          string    // 保存对象的存储驱动名称
	bucket                 string    // 写入对象的存储桶
	objectKey              string    // 该对象在存储桶内的键
	mimeType               string    // 上传会话声明的 MIME 类型，须与实际文件内容核对
	declaredSize           uint      // 上传会话登记的预期字节数
	expectedHash           string    // 上传会话登记的 SHA-256 摘要
	requiresHashValidation bool      // 是否需要用实际对象内容校验登记的摘要
	expiresAt              time.Time // 普通直传临时对象的客户端写入截止时间
}

// errUploadSessionClaimLost 表示分片合并后的会话状态或对象标识已变更，当前请求无法确认对象就绪。
var errUploadSessionClaimLost = errors.New("upload session claim lost")

// uploadHashMismatchError 表示读取到的文件摘要与上传会话中的期望摘要不符。
type uploadHashMismatchError struct {
	cause *pkgErrors.BusinessError // 文件内容与约定哈希不符时的底层错误
}

// Error 返回实际文件哈希与上传声明不符时的业务错误文案。
func (e *uploadHashMismatchError) Error() string {
	return e.cause.Error()
}

// Unwrap 返回哈希不匹配的底层错误，供调用方识别失败原因。
func (e *uploadHashMismatchError) Unwrap() error {
	return e.cause
}

// terminateExpiredUploadSession 仅终结已超过服务端过期时间且尚未生成文件记录的上传。
// 状态 CAS 先于物理清理；正在运行的旧请求随后无法提交，并负责清理自己刚生成的对象。
func (s *FileResourceService) terminateExpiredUploadSession(db *gorm.DB, sessionErr error) {
	var expiredErr *uploadSessionExpiredError
	if db == nil || !errors.As(sessionErr, &expiredErr) || expiredErr.session == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := s.cleanupExpiredUploadSession(ctx, db, expiredErr.session.ID); err != nil {
		log.Warn("清理过期上传会话失败", zap.Uint("session_id", expiredErr.session.ID), zap.Error(err))
	}
}

// markMultipartUploadObjectReady 记录分片已经合并并清除会话的上传标识，使重试可复用已生成的对象。
func markMultipartUploadObjectReady(ctx context.Context, db *gorm.DB, session *model.UploadSession) error {
	if db == nil || session == nil || strings.TrimSpace(session.UploadID) == "" {
		return nil
	}
	now := time.Now()
	result := db.WithContext(ctx).Model(&model.UploadSession{}).
		Where("id = ? AND status = ? AND upload_id = ? AND bucket = ? AND object_key = ? AND (expires_at IS NULL OR expires_at > ?)",
			session.ID, model.UploadSessionStatusCompleting, session.UploadID, session.Bucket, session.ObjectKey, now).
		Updates(map[string]any{"upload_id": "", "updated_at": now})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		var current model.UploadSession
		if err := db.WithContext(ctx).First(&current, session.ID).Error; err != nil {
			return err
		}
		if !current.ExpiresAt.IsZero() && !now.Before(current.ExpiresAt.Time) {
			return newUploadSessionExpiredError(&current)
		}
		return errUploadSessionClaimLost
	}
	session.UploadID = ""
	return nil
}

// validateActualObjectSize 从存储驱动读取对象的实际大小，校验：
// 1. 实际大小不超过配置上限（MaxFileSizeMB）
// 2. 实际大小与 session 中声明的大小一致
// 如果驱动不支持 Stat，则跳过校验（向后兼容）。
func (s *FileResourceService) validateActualObjectSize(ctx context.Context, storageDriver, bucket, objectKey string, declaredSize uint) error {
	driver, cfg, err := s.storageDriverByName(ctx, storageDriver)
	if err != nil {
		return fmt.Errorf("resolve storage driver for size validation: %w", err)
	}
	sc, ok := driver.(filestorage.StatCapable)
	if !ok {
		return nil // 驱动不支持 Stat，跳过校验
	}
	stat, err := sc.Stat(ctx, bucket, objectKey)
	if err != nil {
		return fmt.Errorf("stat object for size validation: %w", err)
	}
	// 校验实际大小不超过配置上限
	maxSizeMB := cfg.MaxFileSizeMB
	if maxSizeMB <= 0 {
		maxSizeMB = 10
	}
	maxSizeBytes := int64(maxSizeMB) * 1024 * 1024
	if stat.Size > maxSizeBytes {
		return pkgErrors.NewBusinessError(pkgErrors.FileTooLarge)
	}
	// 校验实际大小与声明大小一致
	if declaredSize > 0 && stat.Size != int64(declaredSize) {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "actual file size does not match declared size")
	}
	return nil
}

// claimDirectUploadMimeSniffTarget 在事务内认领待确认的直传会话，取得内容校验所需的服务端对象信息。
func (s *FileResourceService) claimDirectUploadMimeSniffTarget(ctx context.Context, params *form.FileUploadComplete, uid uint) (uploadMimeSniffTarget, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return uploadMimeSniffTarget{}, err
	}
	var target uploadMimeSniffTarget
	err = access.RunInTransaction(db.WithContext(ctx), func(tx *gorm.DB) error {
		session, err := claimPendingUploadSession(tx, params.CompleteToken, model.UploadSessionTypeDirect, uid, func(session *model.UploadSession) error {
			if err := validateDirectCompleteSession(session, params, uid); err != nil {
				return err
			}
			return requireUploadSessionObject(session)
		})
		if err != nil {
			return err
		}
		target = uploadMimeSniffTarget{
			sessionID:              session.ID,
			storageDriver:          session.StorageDriver,
			bucket:                 session.Bucket,
			objectKey:              session.ObjectKey,
			mimeType:               canonicalOfficeUploadMIME(session.MimeType, session.OriginName),
			declaredSize:           session.Size,
			expectedHash:           session.Hash,
			requiresHashValidation: session.FileObjectID == 0,
			expiresAt:              session.ExpiresAt.Time,
		}
		if session.FileObjectID > 0 {
			object, err := findFileObjectByID(tx, session.FileObjectID)
			if err != nil {
				return err
			}
			if err := validateFileObjectMatchesSession(object, session); err != nil {
				return err
			}
			target.bucket = object.Bucket
			target.objectKey = object.ObjectKey
		}
		return nil
	})
	if err != nil {
		s.terminateExpiredUploadSession(db, err)
		return uploadMimeSniffTarget{}, err
	}
	return target, nil
}

// prepareMultipartCompleteObject 核验并认领分片上传会话，准备合并后的存储对象供内容校验。
func (s *FileResourceService) prepareMultipartCompleteObject(ctx context.Context, params *form.FileMultipartComplete, uid uint) (target uploadMimeSniffTarget, err error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return uploadMimeSniffTarget{}, err
	}
	var session *model.UploadSession
	if err := access.RunInTransaction(db.WithContext(ctx), func(tx *gorm.DB) error {
		var claimErr error
		session, claimErr = claimPendingUploadSession(tx, params.CompleteToken, model.UploadSessionTypeMultipart, uid, func(session *model.UploadSession) error {
			if err := validateMultipartCompleteSession(session, params, uid); err != nil {
				return err
			}
			return requireUploadSessionObject(session)
		})
		return claimErr
	}); err != nil {
		s.terminateExpiredUploadSession(db, err)
		return uploadMimeSniffTarget{}, err
	}
	claimedSessionID := session.ID
	defer func() {
		if err != nil && claimedSessionID > 0 {
			restoreUploadSessionPending(context.Background(), db, claimedSessionID)
		}
	}()
	target = uploadMimeSniffTarget{
		sessionID:              session.ID,
		storageDriver:          session.StorageDriver,
		bucket:                 session.Bucket,
		objectKey:              session.ObjectKey,
		mimeType:               canonicalOfficeUploadMIME(session.MimeType, session.OriginName),
		declaredSize:           session.Size,
		expectedHash:           session.Hash,
		requiresHashValidation: session.FileObjectID == 0,
	}
	if session.FileObjectID > 0 {
		object, err := findFileObjectByID(db.WithContext(ctx), session.FileObjectID)
		if err != nil {
			return uploadMimeSniffTarget{}, err
		}
		if err := validateFileObjectMatchesSession(object, session); err != nil {
			return uploadMimeSniffTarget{}, err
		}
		target.bucket = object.Bucket
		target.objectKey = object.ObjectKey
		return target, nil
	}
	// upload_id 为空表示对象已由存储服务合并完成；失败重试直接继续校验与业务登记。
	if strings.TrimSpace(session.UploadID) == "" {
		return target, nil
	}
	completeParts, err := validateMultipartCompleteParts(params.Parts)
	if err != nil {
		return uploadMimeSniffTarget{}, err
	}
	driver, _, err := s.storageDriverByName(ctx, session.StorageDriver)
	if err != nil {
		return uploadMimeSniffTarget{}, err
	}
	mp, ok := driver.(filestorage.MultipartCapable)
	if !ok {
		return uploadMimeSniffTarget{}, pkgErrors.NewBusinessError(pkgErrors.LocalStorageMultipartUnsupported)
	}
	completeErr := mp.CompleteMultipartUpload(ctx, session.Bucket, session.ObjectKey, session.UploadID, completeParts)
	if completeErr != nil {
		exists, existsErr := driver.Exists(ctx, session.Bucket, session.ObjectKey)
		if existsErr != nil {
			return uploadMimeSniffTarget{}, fmt.Errorf("complete multipart upload: %w; probe completed object: %v", completeErr, existsErr)
		}
		if !exists {
			return uploadMimeSniffTarget{}, completeErr
		}
	}
	if err := markMultipartUploadObjectReady(ctx, db, session); err != nil {
		s.terminateExpiredUploadSession(db, err)
		return uploadMimeSniffTarget{}, err
	}
	return target, nil
}

// validateUploadObjectMime 探测存储对象的实际内容类型，确认其与上传声明兼容。
func (s *FileResourceService) validateUploadObjectMime(
	ctx context.Context, operation, storageDriver, bucket, objectKey, mimeType string, declaredSize uint,
) error {
	sniffedMIME, valid, sniffErr := s.sniffAndValidateMimeType(ctx, storageDriver, bucket, objectKey, mimeType, declaredSize)
	if sniffErr != nil {
		log.Warn(operation+" MIME sniff failed",
			zap.String("bucket", bucket),
			zap.String("object_key", objectKey),
			zap.Error(sniffErr),
		)
		return fmt.Errorf("%s MIME sniff: %w", operation, sniffErr)
	}
	if !valid {
		log.Warn(operation+" MIME mismatch: declared vs detected",
			zap.String("declared", mimeType),
			zap.String("detected", sniffedMIME),
			zap.String("object_key", objectKey),
		)
		return pkgErrors.NewBusinessError(pkgErrors.FileMimeTypeNotAllowed)
	}
	return nil
}

// validateUploadObjectHash 读取存储对象并核验其实际内容哈希是否匹配声明值。
func (s *FileResourceService) validateUploadObjectHash(ctx context.Context, storageDriver, bucket, objectKey, expectedHash string) error {
	driver, _, err := s.storageDriverByName(ctx, storageDriver)
	if err != nil {
		return fmt.Errorf("resolve storage driver for hash validation: %w", err)
	}
	reader, err := driver.Open(ctx, bucket, objectKey)
	if err != nil {
		return fmt.Errorf("open object for hash validation: %w", err)
	}
	defer reader.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, reader); err != nil {
		return fmt.Errorf("read object for hash validation: %w", err)
	}
	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualHash, strings.TrimSpace(expectedHash)) {
		return &uploadHashMismatchError{cause: pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "actual file hash does not match declared hash")}
	}
	return nil
}

// finalizeDirectUploadObject 将浏览器可写的临时对象流式复制到新的最终 key，
// 并对同一字节流计算 SHA-256。旧签名即使仍有效，也只能覆盖不再被引用的临时 key。
func (s *FileResourceService) finalizeDirectUploadObject(ctx context.Context, db *gorm.DB, target uploadMimeSniffTarget) (uploadMimeSniffTarget, bool, error) {
	driver, _, err := s.storageDriverByName(ctx, target.storageDriver)
	if err != nil {
		return target, false, fmt.Errorf("resolve storage driver for upload finalization: %w", err)
	}
	reader, err := driver.Open(ctx, target.bucket, target.objectKey)
	if err != nil {
		return target, false, fmt.Errorf("open object for upload finalization: %w", err)
	}
	defer reader.Close()

	finalObjectKey := buildUploadObjectKey(filepath.Base(target.objectKey))
	hasher := sha256.New()
	putResult, err := driver.Put(ctx, filestorage.PutInput{
		Bucket:      target.bucket,
		ObjectKey:   finalObjectKey,
		Reader:      io.TeeReader(reader, hasher),
		Size:        int64(target.declaredSize),
		ContentType: target.mimeType,
	})
	if err != nil {
		_ = driver.Delete(context.Background(), target.bucket, finalObjectKey)
		return target, false, fmt.Errorf("copy direct upload to final object: %w", err)
	}
	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualHash, strings.TrimSpace(target.expectedHash)) {
		_ = driver.Delete(context.Background(), putResult.Bucket, putResult.ObjectKey)
		return target, true, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "actual file hash does not match declared hash")
	}
	if err := s.validateUploadObjectMime(
		ctx, "final direct upload", target.storageDriver, putResult.Bucket,
		putResult.ObjectKey, target.mimeType, target.declaredSize,
	); err != nil {
		_ = driver.Delete(context.Background(), putResult.Bucket, putResult.ObjectKey)
		return target, false, err
	}
	if err := s.validateActualObjectSize(ctx, target.storageDriver, putResult.Bucket, putResult.ObjectKey, target.declaredSize); err != nil {
		_ = driver.Delete(context.Background(), putResult.Bucket, putResult.ObjectKey)
		return target, false, err
	}

	now := time.Now()
	readyToCommit := false
	err = access.RunInTransaction(db.WithContext(ctx), func(tx *gorm.DB) error {
		result := tx.Model(&model.UploadSession{}).
			Where("id = ? AND status = ? AND bucket = ? AND object_key = ? AND (expires_at IS NULL OR expires_at > ?)",
				target.sessionID, model.UploadSessionStatusCompleting, target.bucket, target.objectKey, now).
			Updates(map[string]any{
				"bucket":       normalizeFileObjectBucket(target.storageDriver, putResult.Bucket),
				"storage_path": putResult.ObjectKey,
				"object_key":   putResult.ObjectKey,
				"etag":         putResult.ETag,
				"updated_at":   now,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			var current model.UploadSession
			if err := tx.First(&current, target.sessionID).Error; err != nil {
				return err
			}
			if !current.ExpiresAt.IsZero() && !now.Before(current.ExpiresAt.Time) {
				return newUploadSessionExpiredError(&current)
			}
			return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "upload session changed during finalization")
		}
		// 会话切换到最终对象时同时登记临时对象。客户写入凭证过期前仍需保留清理记录。
		if _, err := queueUploadObjectDeletion(tx, target.storageDriver, target.bucket, target.objectKey, target.expiresAt); err != nil {
			return err
		}
		readyToCommit = true
		return nil
	})
	if err != nil {
		// 提交回执丢失时，会话可能已经引用新对象，保留物理对象由当前会话决定后续清理。
		if !readyToCommit {
			_ = driver.Delete(context.Background(), putResult.Bucket, putResult.ObjectKey)
		}
		return target, false, err
	}
	target.bucket = normalizeFileObjectBucket(target.storageDriver, putResult.Bucket)
	target.objectKey = putResult.ObjectKey
	target.requiresHashValidation = false
	return target, false, nil
}

// finishUploadRegistration 将会话关联到实际采用的文件，并为未采用的物理对象登记清理。
func finishUploadRegistration(tx *gorm.DB, session *model.UploadSession, file *model.UploadFiles, object *model.UploadFileObject, reused, existing bool) (uint, error) {
	if err := markUploadSessionCompleted(tx, session, file.ID, file.FileObjectID); err != nil {
		return 0, err
	}
	if session.FileObjectID != 0 || (!reused && !existing) ||
		(session.StorageDriver == file.StorageDriver && session.Bucket == file.Bucket && session.ObjectKey == file.ObjectKey) {
		return 0, nil
	}
	if existing && !reused {
		// 本次新登记的物理对象未被逻辑文件采用，原子移除对象记录并登记删除。
		if err := tx.Delete(&model.UploadFileObject{}, object.ID).Error; err != nil {
			return 0, err
		}
	}
	return queueUploadObjectDeletion(tx, session.StorageDriver, session.Bucket, session.ObjectKey, time.Time{})
}

// queueUploadObjectDeletion 保存上传对象的清理位置及最早执行时间，随会话状态一同提交。
func queueUploadObjectDeletion(tx *gorm.DB, driver, bucket, key string, notBefore time.Time) (uint, error) {
	pending := model.FileObjectDeletion{
		StorageDriver: driver,
		Bucket:        bucket,
		ObjectKey:     key,
		NotBefore:     dateutils.FormatDate{Time: notBefore},
	}
	err := tx.Create(&pending).Error
	return pending.ID, err
}

// tryUploadObjectDeletion 在独立事务提交后尝试清理，失败记录由定时任务继续处理。
func (s *FileResourceService) tryUploadObjectDeletion(ctx context.Context, db *gorm.DB, id uint) {
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); id == 0 || nested {
		return
	}
	if err := s.finishFileObjectDeletion(context.WithoutCancel(ctx), db, id); err != nil {
		log.Warn("清理未采用的上传对象失败", zap.Uint("deletion_id", id), zap.Error(err))
	}
}

// rejectUploadedObject 尝试将校验失败的上传会话标为过期，并清理上传对象。
func (s *FileResourceService) rejectUploadedObject(ctx context.Context, db *gorm.DB, target uploadMimeSniffTarget) {
	expireUploadSession(ctx, db, target.sessionID)
	s.cleanupUploadedObject(ctx, target)
}

// cleanupUploadedObject 尝试删除完成校验时发现无效的上传对象，并记录清理错误。
func (s *FileResourceService) cleanupUploadedObject(ctx context.Context, target uploadMimeSniffTarget) {
	driver, _, err := s.storageDriverByName(ctx, target.storageDriver)
	if err != nil {
		log.Warn("清理上传对象时解析存储驱动失败", zap.Uint("session_id", target.sessionID), zap.Error(err))
		return
	}
	if err := driver.Delete(ctx, target.bucket, target.objectKey); err != nil {
		log.Warn("清理上传对象失败", zap.Uint("session_id", target.sessionID), zap.String("object_key", target.objectKey), zap.Error(err))
	}
}

// sniffAndValidateMimeType 读取文件头识别普通类型；Office 文件还需有界读取并验证 OOXML 包结构。
// 返回值：
//   - sniffedMIME: 嗅探到的 MIME 类型（失败时返回空串）
//   - valid: 声明 MIME 与嗅探结果是否兼容
//   - err: 非 nil 表示读取对象失败（调用方应拒绝完成上传）
func (s *FileResourceService) sniffAndValidateMimeType(ctx context.Context, storageDriver, bucket, objectKey, declaredMIME string, declaredSizes ...uint) (sniffedMIME string, valid bool, err error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	driver, cfg, err := s.storageDriverByName(ctx, storageDriver)
	if err != nil {
		return "", false, fmt.Errorf("resolve storage driver for MIME sniff: %w", err)
	}
	reader, err := driver.Open(ctx, bucket, objectKey)
	if err != nil {
		return "", false, fmt.Errorf("open object for MIME sniff: %w", err)
	}
	defer reader.Close()
	buf := make([]byte, mimeSniffHeaderSize)
	// io.ReadFull 返回 io.EOF 或 io.ErrUnexpectedEOF 表示文件不足 512 字节，这不算错误。
	n, readErr := io.ReadFull(reader, buf)
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return "", false, fmt.Errorf("read object for MIME sniff: %w", readErr)
	}
	if n == 0 {
		return "", false, fmt.Errorf("empty object for MIME sniff")
	}
	buf = buf[:n]
	sniffedMIME = http.DetectContentType(buf)

	// 有些检测结果会带 charset 参数，只取 MIME 部分
	if idx := strings.Index(sniffedMIME, ";"); idx >= 0 {
		sniffedMIME = strings.TrimSpace(sniffedMIME[:idx])
	}

	if expectedOffice := officeUploadMIME(declaredMIME, objectKey); expectedOffice != "" {
		// Office 不能走未知二进制兼容分支，也不能仅凭 ZIP 文件头放行。
		if sniffedMIME != "application/zip" {
			return sniffedMIME, false, nil
		}
		officeMIME, officeErr := sniffOfficeArchive(ctx, io.MultiReader(bytes.NewReader(buf), reader), cfg.MaxFileSizeMB, firstUint(declaredSizes...))
		if errors.Is(officeErr, fileutils.ErrInvalidOfficeArchive) || errors.Is(officeErr, fileutils.ErrOfficeArchiveLimitExceeded) {
			return sniffedMIME, false, nil
		}
		if officeErr != nil {
			return "", false, officeErr
		}
		return officeMIME, officeMIME == expectedOffice, nil
	}
	if declaredMIME == "" {
		return sniffedMIME, true, nil
	}
	valid = isMimeCompatible(sniffedMIME, declaredMIME)
	return sniffedMIME, valid, nil
}

// SystemTempFolderName 系统临时文件夹常量，对前端隐藏。
const SystemTempFolderName = "system_temp"

// SystemAvatarsFolderName 系统头像文件夹常量，对前端隐藏。
const SystemAvatarsFolderName = "system_avatars"

// ensureExportTempFolder 查找或创建用于临时导出文件的隐藏目录。
func (s *FileResourceService) ensureExportTempFolder(ctx context.Context) (uint, error) {
	return s.ensureHiddenRootFolder(ctx, SystemTempFolderName)
}

// EnsureAvatarFolder 查找或创建供头像上传使用的目录并返回其 ID。
func (s *FileResourceService) EnsureAvatarFolder(ctx context.Context) (uint, error) {
	return s.ensureHiddenRootFolder(ctx, SystemAvatarsFolderName)
}

// ensureHiddenRootFolder 查找或创建系统隐藏目录，唯一键冲突时读取并发创建者的记录。
func (s *FileResourceService) ensureHiddenRootFolder(ctx context.Context, name string) (uint, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return 0, err
	}

	if ctx != nil {
		db = db.WithContext(ctx)
	}
	var folder model.UploadFileFolder
	err = db.Where("parent_id = 0 AND name = ?", name).First(&folder).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			folder = model.UploadFileFolder{
				ParentID:    0,
				Name:        name,
				LogicalPath: "/" + name,
				IsHidden:    1,
				CreatedBy:   0,
				UpdatedBy:   0,
			}
			if err := db.Create(&folder).Error; err != nil {
				if !isFolderNameDuplicateErr(err) {
					return 0, err
				}
				folder = model.UploadFileFolder{}
				if err := db.Where("parent_id = 0 AND name = ?", name).First(&folder).Error; err != nil {
					return 0, err
				}
			}
		} else {
			return 0, err
		}
	}

	// 自愈：历史上可能存在同名但 is_hidden=0 的目录
	if folder.IsHidden == 0 {
		if err := db.Model(&model.UploadFileFolder{}).Where("id = ?", folder.ID).Update("is_hidden", 1).Error; err != nil {
			return 0, err
		}
	}

	return folder.ID, nil
}

// maxAutoRenameRetries 限制同目录文件名冲突时尝试新名称的次数。
const maxAutoRenameRetries = 100

// uploadFileConflictResult 描述同名文件冲突检查的结果。
// Existing 非 nil 时表示应跳过（同目录同名同 hash），直接返回已存在记录。
// Existing 为 nil 时，FinalName 为最终应使用的文件名（可能自动加了序号后缀）。
type uploadFileConflictResult struct {
	Existing  *model.UploadFiles // 非 nil 表示应跳过，指向已存在的记录
	FinalName string             // 最终应使用的文件名
}

// resolveUploadFileConflict 检查同目录下同名文件冲突。
//
// 规则：
//  1. 普通文件在同目录、同名、同内容、同上传者及相同公开状态时可复用。
//     导出任务始终独占逻辑记录，重名时自动编号。
//  2. 同 folder_id + 同 origin_name，但内容或归属/公开状态不同 → 自动加序号后缀 (1), (2), ...
//  3. 无冲突 → 返回原名称
func (s *FileResourceService) resolveUploadFileConflict(tx *gorm.DB, folderID uint, originName string, hash string, uid uint, isPublic uint8, allowReuse bool) (*uploadFileConflictResult, error) {
	var existing model.UploadFiles
	err := tx.Where("folder_id = ? AND origin_name = ?", folderID, originName).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &uploadFileConflictResult{FinalName: originName}, nil
	}
	if err != nil {
		return nil, err
	}
	if allowReuse && canReuseUploadFile(&existing, hash, uid, isPublic) {
		current, err := readUploadFileForReuse(tx, existing.ID, folderID, originName)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return &uploadFileConflictResult{FinalName: originName}, nil
		}
		if err != nil {
			return nil, err
		}
		if canReuseUploadFile(current, hash, uid, isPublic) {
			return &uploadFileConflictResult{Existing: current, FinalName: originName}, nil
		}
	}

	name, err := nextAvailableFileName(tx, folderID, originName)
	return &uploadFileConflictResult{FinalName: name}, err
}

// readUploadFileForReuse 取得已选候选行的写保护，并按数据库的名称比较规则读取当前可用记录。
func readUploadFileForReuse(tx *gorm.DB, fileID, folderID uint, originName string) (*model.UploadFiles, error) {
	current := new(model.UploadFiles)
	if tx.Dialector.Name() != "mysql" {
		err := tx.Where("folder_id = ? AND origin_name = ?", folderID, originName).First(current, fileID).Error
		return current, err
	}
	// 先按已选主键取得外层写锁。仅靠保存点内的实际更新，回滚后可能丢失行锁。
	if err := tx.Exec("UPDATE upload_files FORCE INDEX (PRIMARY) SET id = id WHERE id = ?", fileID).Error; err != nil {
		return nil, err
	}
	if uploadRegistrationReadsCurrent(tx) {
		err := tx.Where("folder_id = ? AND origin_name = ?", folderID, originName).First(current, fileID).Error
		return current, err
	}
	savepoint := "reuse_upload_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	if err := tx.SavePoint(savepoint).Error; err != nil {
		return nil, err
	}
	// 外层可重复读事务可能已有旧快照。临时反转非索引列的最低位，使普通读看到本事务写入的当前行。
	matched := tx.Exec(`UPDATE upload_files FORCE INDEX (PRIMARY) SET deleted_by = deleted_by ^ 1
		WHERE id = ? AND folder_id = ? AND origin_name = ? AND deleted_at = 0`, fileID, folderID, originName)
	if matched.Error != nil {
		return nil, matched.Error
	}
	if matched.RowsAffected > 0 {
		if err := tx.First(current, fileID).Error; err != nil {
			return nil, err
		}
		current.DeletedBy ^= 1
	}
	if err := tx.RollbackTo(savepoint).Error; err != nil {
		return nil, err
	}
	if matched.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return current, nil
}

// canReuseUploadFile 判断已有文件是否与本次上传的内容、归属和公开状态一致，导出记录独占。
func canReuseUploadFile(file *model.UploadFiles, hash string, uid uint, isPublic uint8) bool {
	exportFile := file.UploadSource == model.UploadSourceSystem && file.UploadScene == ExportUploadScene
	return !exportFile && file.Hash == hash && file.UID == uid && file.IsPublic == isPublic
}

// nextAvailableFileName 在目标目录中查找带编号的可用文件名，避免重复占用原名称。
func nextAvailableFileName(tx *gorm.DB, folderID uint, originName string) (string, error) {
	ext := filepath.Ext(originName)
	base := strings.TrimSuffix(originName, ext)
	for i := 1; i <= maxAutoRenameRetries; i++ {
		candidate, err := numberedResourceName(base, ext, i, 255)
		if err != nil {
			return "", err
		}
		// 使用数据库列的比较规则，覆盖大小写、重音与尾随空格等 collation 语义。
		var existing model.UploadFiles
		err = tx.Select("id").
			Where("folder_id = ? AND origin_name = ?", folderID, candidate).Take(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", pkgErrors.NewBusinessError(pkgErrors.FileNameExists)
}

// numberedResourceName 在保留扩展名和编号后缀的前提下按字符数截短名称。
func numberedResourceName(base, ext string, sequence, maxCharacters int) (string, error) {
	suffix := fmt.Sprintf(" (%d)%s", sequence, ext)
	capacity := maxCharacters - utf8.RuneCountInString(suffix)
	if capacity < 1 {
		return "", pkgErrors.NewBusinessError(pkgErrors.InvalidParameter)
	}
	name := []rune(base)
	if len(name) > capacity {
		name = name[:capacity]
	}
	return string(name) + suffix, nil
}

// escapeLikePattern 转义 SQL LIKE 通配符及 !，配合 ESCAPE '!' 使用。
func escapeLikePattern(s string) string {
	replacer := strings.NewReplacer(`!`, `!!`, `%`, `!%`, `_`, `!_`)
	return replacer.Replace(s)
}

// maxUploadConflictRetries 并发插入命中唯一索引时的重试次数。
// 每次重试都会重新解析冲突（可能转为复用或重命名），覆盖并发窗口内被其他请求抢先插入的场景。
const maxUploadConflictRetries = 5

// uploadFileNameConflict 携带原始名称和数据库错误，供外层上传事务完整回滚后重新分配名称。
type uploadFileNameConflict struct {
	originName string // 首选文件名，重试用尽时用于错误说明。
	cause      error  // 数据库名称唯一约束错误。
}

// Error 返回数据库名称冲突错误。
func (e *uploadFileNameConflict) Error() string { return e.cause.Error() }

// Unwrap 保留原始数据库错误，供调用方识别冲突。
func (e *uploadFileNameConflict) Unwrap() error { return e.cause }

// uploadFileConflictBuilder 根据冲突解析结果构造待插入记录。
// resolved.Existing 非 nil 时跳过插入直接复用；否则用 resolved.FinalName 作为最终文件名。
type uploadFileConflictBuilder func(resolved *uploadFileConflictResult) *model.UploadFiles

// uploadRegistrationReadCommittedKey 标记由服务显式开启的 MySQL READ COMMITTED 上传事务。
type uploadRegistrationReadCommittedKey struct{}

// uploadRegistrationReadsCurrent 判断本事务的普通查询是否能读到前一条写入取得行锁后的提交版本。
func uploadRegistrationReadsCurrent(tx *gorm.DB) bool {
	return tx.Statement.Context.Value(uploadRegistrationReadCommittedKey{}) == true
}

// errUploadObjectCreatedConcurrently 表示新对象由其他事务抢先登记，需释放重复键检查取得的锁。
var errUploadObjectCreatedConcurrently = errors.New("upload file object was created concurrently")

// runUploadTransaction 开启上传登记事务，独立事务可在冲突时完整回滚后重做对象和名称判定。
func runUploadTransaction(db *gorm.DB, write func(tx *gorm.DB) error) error {
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested {
		return access.RunInTransaction(db, write)
	}
	var options []*sql.TxOptions
	register := write
	if db.Dialector.Name() == "mysql" {
		// 复用预读后文件可能已被删除，按主键复核的空查也不应持有间隙锁。
		options = append(options, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		write = func(tx *gorm.DB) error {
			ctx := context.WithValue(tx.Statement.Context, uploadRegistrationReadCommittedKey{}, true)
			return register(tx.WithContext(ctx))
		}
	}
	var conflict *uploadFileNameConflict
	for attempt := 0; attempt < maxUploadConflictRetries; attempt++ {
		err := db.Transaction(write, options...)
		if errors.Is(err, errUploadObjectCreatedConcurrently) {
			err = db.Transaction(write, options...)
			if errors.Is(err, errUploadObjectCreatedConcurrently) {
				// 若再次发生创建竞争，沿用原有冲突裁定和错误处理。
				err = db.Transaction(register, options...)
			}
		}
		if !errors.As(err, &conflict) {
			return err
		}
	}
	return fmt.Errorf("unable to create upload file for '%s' after %d attempts due to name conflict", conflict.originName, maxUploadConflictRetries)
}

// createUploadFileWithConflict 在事务内原子地完成「解析同名冲突 → 插入记录」，
// 由 DB 唯一索引 uniq_folder_name_active 兜底并发竞态：检查与插入间被其他请求抢先插入时，
// 重新进入下一轮解析（转为复用或继续重命名），避免两个请求占用同一名称。
//
// 返回值 existing 为 true 表示命中已存在记录（复用，未新建）；此时调用方需自行清理本次新建的物理对象/文件。
func (s *FileResourceService) createUploadFileWithConflict(
	db *gorm.DB,
	folderID uint,
	originName string,
	hash string,
	uid uint,
	isPublic uint8,
	objectID uint,
	allowReuse bool,
	build uploadFileConflictBuilder,
) (file *model.UploadFiles, existing bool, err error) {
	err = runUploadTransaction(db, func(tx *gorm.DB) error {
		logicalPath, err := currentUploadFolderPath(tx, folderID)
		if err != nil {
			return err
		}
		if err := checkUploadObjectForRegistration(tx, objectID); err != nil {
			return err
		}
		var writeErr error
		file, existing, writeErr = s.writeUploadFileWithConflict(tx, folderID, logicalPath, originName, hash, uid, isPublic, allowReuse, build)
		return writeErr
	})
	if err != nil {
		return nil, false, err
	}
	return file, existing, nil
}

// checkUploadObjectForRegistration 保护已在其他事务建档的对象，避免登记期间对象被清理。
func checkUploadObjectForRegistration(tx *gorm.DB, objectID uint) error {
	if objectID == 0 {
		return nil
	}
	object, err := lockFileObjectByID(tx, objectID)
	if err != nil {
		return err
	}
	if object.Status != model.StorageStatusStored {
		return pkgErrors.NewBusinessError(pkgErrors.NotFound)
	}
	return nil
}

// writeUploadFileWithConflict 登记文件并按规则复用同名文件，调用方须在同一事务中保护目录和对象。
func (s *FileResourceService) writeUploadFileWithConflict(
	tx *gorm.DB,
	folderID uint,
	logicalPath, originName, hash string,
	uid uint,
	isPublic uint8,
	allowReuse bool,
	build uploadFileConflictBuilder,
) (*model.UploadFiles, bool, error) {
	resolved, err := s.resolveUploadFileConflict(tx, folderID, originName, hash, uid, isPublic, allowReuse)
	if err != nil {
		return nil, false, err
	}
	if resolved.Existing != nil {
		return resolved.Existing, true, nil
	}
	file := build(resolved)
	file.LogicalPath = logicalPath
	if err := tx.Create(file).Error; err != nil {
		if isUploadNameDuplicateErr(err) {
			return nil, false, &uploadFileNameConflict{originName: originName, cause: err}
		}
		return nil, false, err
	}
	return file, false, nil
}

// isUploadNameDuplicateErr 识别 upload_files 同目录同名唯一索引冲突（MySQL 1062 / SQLite UNIQUE constraint）。
func isUploadNameDuplicateErr(err error) bool {
	if err == nil {
		return false
	}
	var mysqlErr *mysqlDriver.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062 && strings.Contains(mysqlErr.Message, "uniq_folder_name_active")
	}
	msg := err.Error()
	if strings.Contains(msg, "Duplicate entry") && strings.Contains(msg, "uniq_folder_name_active") {
		return true
	}
	// SQLite：UNIQUE constraint failed: upload_files.folder_id, upload_files.origin_name, upload_files.deleted_at
	return strings.Contains(msg, "UNIQUE constraint failed") && strings.Contains(msg, "upload_files.origin_name")
}

// isFolderNameDuplicateErr 识别同一父目录下有效目录名称冲突的数据库错误。
func isFolderNameDuplicateErr(err error) bool {
	var mysqlErr *mysqlDriver.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062 && strings.Contains(mysqlErr.Message, "uniq_parent_name_active")
	}
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") &&
		strings.Contains(err.Error(), "upload_file_folders.name")
}
