package admin_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/service"
)

// TestDirectoryCascadeUsesFolderIndex 验证大目录级联删除只等待目标范围内正在提交的恢复。
func TestDirectoryCascadeUsesFolderIndex(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	for _, layout := range []string{"current", "legacy"} {
		t.Run(layout, func(t *testing.T) {
			if layout == "legacy" {
				useLegacyCascadeFolderIndex(t, db)
			}
			folder := createLargeCascadeDirectory(t, db)
			file := createRestoreTestFile(t, db, folder, "pending.txt", "pending.txt", true)
			fileWithoutTime := createRestoreTestFile(t, db, folder, "pending-legacy.txt", "pending-legacy.txt", true)
			require.NoError(t, db.Exec("UPDATE upload_files SET created_at = NULL WHERE id = ?", fileWithoutTime.ID).Error)
			purgedFile := createRestoreTestFile(t, db, folder, "purged.txt", "purged.txt", true)
			name := uniqueTestName("cascade_unrelated")
			unrelated := createRestoreTestFolder(t, db, name, "/"+name, 0, false)
			unrelatedFile := createRestoreTestFile(t, db, unrelated, "pending.txt", "pending.txt", true)

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			owner := holdCascadeRestore(t, db.WithContext(ctx), file.ID)
			ownerWithoutTime := holdCascadeRestore(t, db.WithContext(ctx), fileWithoutTime.ID)
			unrelatedOwner := holdCascadeRestore(t, db.WithContext(ctx), unrelatedFile.ID)
			purge := db.WithContext(ctx).Begin()
			require.NoError(t, purge.Error)
			defer purge.Rollback()
			purger := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: purge})
			require.NoError(t, purger.DestroyFromTrash(purgedFile.ID))

			deleter, started, _ := watchFileMutationWrite(t, db, ctx, "upload_files", false, false)
			deleted := make(chan error, 1)
			const reason = "cascade after restore"
			go func() { deleted <- deleter.DeleteFolder(folder.ID, 1, reason) }()
			awaitFileQuery(t, started)
			assertFileMutationWaits(t, deleted)
			require.NoError(t, owner.Commit().Error)
			assertFileMutationWaits(t, deleted)
			require.NoError(t, ownerWithoutTime.Commit().Error)
			// 级联删除可以与无关目录的恢复及同目录回收站文件的彻底删除并行完成。
			awaitFileMutation(t, deleted)
			require.NoError(t, unrelatedOwner.Commit().Error)
			require.NoError(t, purge.Commit().Error)

			require.ErrorIs(t, db.First(&model.UploadFileFolder{}, folder.ID).Error, gorm.ErrRecordNotFound)
			for _, restored := range []model.UploadFiles{file, fileWithoutTime} {
				var stored model.UploadFiles
				require.NoError(t, db.Unscoped().First(&stored, restored.ID).Error)
				require.NotZero(t, stored.DeletedAt)
				require.Equal(t, folder.ID, stored.FolderID)
				require.Equal(t, reason, stored.DeletedReason)
			}
			require.ErrorIs(t, db.Unscoped().First(&model.UploadFiles{}, purgedFile.ID).Error, gorm.ErrRecordNotFound)
			require.NoError(t, db.First(&model.UploadFileFolder{}, unrelated.ID).Error)
			require.NoError(t, db.First(&model.UploadFiles{}, unrelatedFile.ID).Error)
		})
	}
}

// useLegacyCascadeFolderIndex 仅在当前测试进程的隔离库中切换旧目录索引布局。
func useLegacyCascadeFolderIndex(t *testing.T, db *gorm.DB) {
	t.Helper()
	var schema string
	require.NoError(t, db.Raw("SELECT DATABASE()").Scan(&schema).Error)
	require.True(t, strings.HasPrefix(schema, "go_layout_test_"))
	require.NoError(t, db.Exec(`ALTER TABLE upload_files
		DROP INDEX idx_folder_deleted_created_at, ADD INDEX idx_folder_created_at (folder_id, created_at)`).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Exec(`ALTER TABLE upload_files
			DROP INDEX idx_folder_created_at, ADD INDEX idx_folder_deleted_created_at (folder_id, deleted_at, created_at, id)`).Error)
	})
}

// createLargeCascadeDirectory 创建足以触发 MySQL 变更访问计划的目录和文件数据。
func createLargeCascadeDirectory(t *testing.T, db *gorm.DB) model.UploadFileFolder {
	t.Helper()
	name := uniqueTestName("cascade_large")
	root := createRestoreTestFolder(t, db, name, "/"+name, 0, false)
	children := make([]model.UploadFileFolder, 129)
	for i := range children {
		name := fmt.Sprintf("child-%d", i)
		children[i] = model.UploadFileFolder{Name: name, ParentID: root.ID, LogicalPath: root.LogicalPath + "/" + name}
	}
	require.NoError(t, db.CreateInBatches(&children, 100).Error)
	childIDs := make([]uint, 0, len(children))
	for _, child := range children {
		childIDs = append(childIDs, child.ID)
	}
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("id IN ?", childIDs).Delete(&model.UploadFileFolder{}).Error)
	})
	files := make([]model.UploadFiles, len(children)*12)
	for i := range files {
		child := children[i%len(children)]
		files[i] = model.UploadFiles{
			FolderID: child.ID, LogicalPath: child.LogicalPath, OriginName: fmt.Sprintf("active-%d.txt", i),
			UUID: strings.ReplaceAll(uuid.NewString(), "-", ""),
		}
	}
	require.NoError(t, db.CreateInBatches(&files, 100).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("folder_id IN ?", childIDs).Delete(&model.UploadFiles{}).Error)
	})
	return root
}

// holdCascadeRestore 在已建立读快照的外层事务中完成恢复并保留其未提交状态。
func holdCascadeRestore(t *testing.T, db *gorm.DB, fileID uint) *gorm.DB {
	t.Helper()
	owner := db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	require.NoError(t, owner.Error)
	t.Cleanup(func() { _ = owner.Rollback() })
	var snapshot model.UploadFiles
	require.NoError(t, owner.Unscoped().First(&snapshot, fileID).Error)
	require.NotZero(t, snapshot.DeletedAt)
	restorer := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: owner})
	require.NoError(t, restorer.Restore(fileID))
	return owner
}
