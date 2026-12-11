package service

import (
	"slices"
	"sort"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// FileAuditDiff 是同一事务内读取的业务变更前后快照。
type FileAuditDiff[T any] struct {
	Before T // 操作前用于比较的文件或目录快照
	After  T // 操作后用于比较的文件或目录快照
}

// runFileAuditTransaction 在同一事务内加锁、采集变更前后快照并执行文件或目录更新。
func runFileAuditTransaction[Result any, Snapshot any](
	service *FileResourceService,
	lock func(tx *gorm.DB) error,
	snapshot func(service *FileResourceService) (Snapshot, error),
	mutate func(service *FileResourceService) (Result, error),
	transactions ...func(*gorm.DB, func(*gorm.DB) error) error,
) (Result, FileAuditDiff[Snapshot], error) {
	var result Result
	var diff FileAuditDiff[Snapshot]
	db, err := service.dbOrDefault()
	if err != nil {
		return result, diff, err
	}
	run := access.RunInTransaction
	if len(transactions) > 0 {
		run = transactions[0]
	}
	err = run(db, func(tx *gorm.DB) error {
		if err := lock(tx); err != nil {
			return err
		}
		txService := *service
		txService.db = tx
		before, err := snapshot(&txService)
		if err != nil {
			return err
		}
		result, err = mutate(&txService)
		if err != nil {
			return err
		}
		after, err := snapshot(&txService)
		if err != nil {
			return err
		}
		diff = FileAuditDiff[Snapshot]{Before: before, After: after}
		return nil
	})
	return result, diff, err
}

// UpdateFileWithAudit 在一笔事务内更新文件并返回一致的审计快照。
func (s *FileResourceService) UpdateFileWithAudit(params *form.FileUpdate) (any, FileAuditDiff[[]FileAuditSnapshot], error) {
	ids := []uint{params.ID}
	return runFileAuditTransaction(
		s,
		func(tx *gorm.DB) error { return lockFileAuditRows(tx, ids) },
		func(txService *FileResourceService) ([]FileAuditSnapshot, error) {
			return txService.FileAuditSnapshots(ids)
		},
		func(txService *FileResourceService) (any, error) {
			return txService.UpdateFile(params)
		},
	)
}

// UpdateFolderWithAudit 在一笔事务内更新目录并返回一致的审计快照。
func (s *FileResourceService) UpdateFolderWithAudit(params *form.FileFolderUpdate, uid uint) (*resources.FileFolderResources, FileAuditDiff[*FileFolderAuditSnapshot], error) {
	var protectedIDs []uint
	return runFileAuditTransaction(
		s,
		func(tx *gorm.DB) error {
			if protectedIDs != nil {
				return nil
			}
			return lockFileFolderAuditRows(tx, params.ID)
		},
		func(txService *FileResourceService) (*FileFolderAuditSnapshot, error) {
			return txService.FileFolderAuditSnapshot(params.ID)
		},
		func(txService *FileResourceService) (*resources.FileFolderResources, error) {
			if protectedIDs == nil {
				return txService.UpdateFolder(params, uid)
			}
			name, err := normalizeFolderName(params.Name)
			if err != nil {
				return nil, err
			}
			folder, err := updateFolderMetadata(txService.db, params.ID, name, uid, protectedIDs)
			if err != nil {
				return nil, err
			}
			return txService.buildFolderResource(folder), nil
		},
		folderPathAuditTransaction(params.ID, 0, &protectedIDs),
	)
}

// MoveFolderWithAudit 在一笔事务内移动目录并返回一致的审计快照。
func (s *FileResourceService) MoveFolderWithAudit(params *form.FileFolderMove, uid uint) (*resources.FileFolderResources, FileAuditDiff[*FileFolderAuditSnapshot], error) {
	var protectedIDs []uint
	var move lockedFolderMove
	return runFileAuditTransaction(
		s,
		func(tx *gorm.DB) error {
			var err error
			move, err = loadFolderMoveRows(tx, params, protectedIDs == nil)
			return err
		},
		func(txService *FileResourceService) (*FileFolderAuditSnapshot, error) {
			return txService.FileFolderAuditSnapshot(params.ID)
		},
		func(txService *FileResourceService) (*resources.FileFolderResources, error) {
			folder, err := move.apply(txService.db, uid, protectedIDs)
			if err != nil {
				return nil, err
			}
			return txService.buildFolderResource(folder), nil
		},
		folderPathAuditTransaction(params.ID, folderMoveTargetID(params), &protectedIDs),
	)
}

// folderPathAuditTransaction 在采集审计快照前保护目录路径范围，并把已保护的主键传给写入逻辑。
func folderPathAuditTransaction(folderID, targetID uint, protectedIDs *[]uint) func(*gorm.DB, func(*gorm.DB) error) error {
	return func(db *gorm.DB, fn func(*gorm.DB) error) error {
		return runFolderPathTransaction(db, folderID, targetID, func(tx *gorm.DB, ids []uint) error {
			*protectedIDs = ids
			return fn(tx)
		})
	}
}

// MoveFilesWithAudit 在一笔事务内移动文件并返回一致的审计快照。
func (s *FileResourceService) MoveFilesWithAudit(params *form.FileMove) (*resources.FileMoveResult, FileAuditDiff[[]FileAuditSnapshot], error) {
	var orderRootNames, scopeLocked bool
	return runFileAuditTransaction(
		s,
		func(tx *gorm.DB) error {
			if scopeLocked {
				return nil
			}
			if err := lockFileFolderAuditRows(tx, params.FolderID); err != nil {
				return err
			}
			return lockFileAuditRows(tx, params.IDs)
		},
		func(txService *FileResourceService) ([]FileAuditSnapshot, error) {
			return txService.FileAuditSnapshots(params.IDs)
		},
		func(txService *FileResourceService) (*resources.FileMoveResult, error) {
			return txService.moveFiles(params, orderRootNames)
		},
		func(db *gorm.DB, fn func(*gorm.DB) error) error {
			orderRootNames = shouldOrderRootFileMove(db, params)
			scopeLocked = canPlanFileMoveScope(db)
			return runFileMoveTransaction(db, params, fn)
		},
	)
}

// lockFileAuditRows 锁定待审计的文件记录，保证变更前后快照对应同一次写入。
func lockFileAuditRows(tx *gorm.DB, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	if tx.Dialector.Name() == "mysql" {
		// 只保护有效文件的主键行，保留更新时间及审计快照的读取时机。
		return writeFileRowGuard(tx, ids, true)
	}
	var rows []model.UploadFiles
	return tx.Select("id").
		Where("id IN ?", ids).
		Order("id ASC").
		Find(&rows).Error
}

// writeFileRowGuard 在 MySQL 事务中按主键升序保护文件，activeOnly 限定为未软删除的记录。
func writeFileRowGuard(tx *gorm.DB, ids []uint, activeOnly bool) error {
	statement := "UPDATE upload_files FORCE INDEX (PRIMARY) SET id = id WHERE id IN ?"
	if activeOnly {
		statement += " AND deleted_at = 0"
	}
	for batch := range slices.Chunk(sortedPositiveUniqueIDs(ids), folderPathWriteBatchSize) {
		if err := tx.Exec(statement+" ORDER BY id ASC", batch).Error; err != nil {
			return err
		}
	}
	return nil
}

// lockFileFolderAuditRows 按统一的 ID 顺序锁定目录记录，供目录变更审计使用。
func lockFileFolderAuditRows(tx *gorm.DB, ids ...uint) error {
	ids = sortedPositiveUniqueIDs(ids)
	if len(ids) == 0 {
		return nil
	}
	if tx.Dialector.Name() == "mysql" {
		return tx.Exec(`UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id
			WHERE id IN ? AND deleted_at = 0 ORDER BY id ASC`, ids).Error
	}
	var folders []model.UploadFileFolder
	return tx.Select("id").
		Where("id IN ?", ids).
		Order("id ASC").
		Find(&folders).Error
}

// sortedPositiveUniqueIDs 去掉零值和重复 ID，并返回升序结果以统一加锁顺序。
func sortedPositiveUniqueIDs(ids []uint) []uint {
	seen := make(map[uint]struct{}, len(ids))
	result := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result
}
