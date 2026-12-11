package admin_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// watchFolderPathFileWrite 在目录事务开始获取需要等待的目录或文件锁时通知测试。
func watchFolderPathFileWrite(t *testing.T, db *gorm.DB, ctx context.Context, descendant, waitsOnFolder bool) (*service.FileResourceService, <-chan struct{}) {
	t.Helper()
	pool, err := db.DB()
	require.NoError(t, err)
	worker, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
	require.NoError(t, err)
	reached := make(chan struct{})
	var once sync.Once
	notice := func() { once.Do(func() { close(reached) }) }
	require.NoError(t, worker.Callback().Raw().Before("gorm:raw").Register("observe_folder_path_file_lock", func(tx *gorm.DB) {
		statement := strings.ReplaceAll(tx.Statement.SQL.String(), "`", "")
		if waitsOnFolder && strings.HasPrefix(statement, "UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id") ||
			strings.HasPrefix(statement, "UPDATE upload_files ") || strings.Contains(statement, "JOIN upload_files AS file") {
			notice()
		}
	}))
	if !descendant {
		require.NoError(t, worker.Callback().Update().Before("gorm:update").Register("observe_direct_folder_path_write", func(tx *gorm.DB) {
			if tx.Statement.Table == "upload_files" {
				notice()
			}
		}))
	}
	return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: worker.WithContext(ctx)}), reached
}

// TestFolderPathUpdateSerializesWithFileMutation 验证目录路径更新与文件变更按同一顺序保护文件。
func TestFolderPathUpdateSerializesWithFileMutation(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	// 保留足够多的全局文件，使旧路径写入选择名称二级索引。
	fillers := make([]model.UploadFiles, 800)
	prefix := uniqueTestName("path_file_lock")
	for i := range fillers {
		fillers[i] = model.UploadFiles{
			UUID:       fmt.Sprintf("%x", [16]byte(uuid.New())),
			OriginName: fmt.Sprintf("%s_%03d", prefix, i),
		}
	}
	require.NoError(t, db.CreateInBatches(&fillers, 100).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&fillers).Error) })

	for _, scenario := range []struct {
		name       string
		mutation   string
		rename     bool
		descendant bool
	}{
		{name: "directory_move_and_direct_file_delete", mutation: "delete"},
		{name: "directory_rename_and_descendant_file_delete", mutation: "delete", rename: true, descendant: true},
		{name: "directory_move_and_file_move_out", mutation: "move_out"},
		{name: "directory_rename_and_file_rename", mutation: "rename", rename: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			name := uniqueTestName("path_file_source")
			source := createRestoreTestFolder(t, db, name, "/"+name, 0, false)
			folder := source
			if scenario.descendant {
				folder = createRestoreTestFolder(t, db, "child", source.LogicalPath+"/child", source.ID, false)
			}
			targetName := uniqueTestName("path_file_destination")
			target := createRestoreTestFolder(t, db, targetName, "/"+targetName, 0, false)
			file := createRestoreTestFile(t, db, folder, "contested.txt", "contested.txt", false)
			survivor := createRestoreTestFile(t, db, folder, "stays.txt", "stays.txt", false)
			moveTo := model.UploadFileFolder{}
			if scenario.mutation == "move_out" {
				moveToName := uniqueTestName("path_file_other_folder")
				moveTo = createRestoreTestFolder(t, db, moveToName, "/"+moveToName, 0, false)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			editor, fileLocked, resumeFile := watchFileMutationWrite(t, db, ctx, "upload_files", true, true)
			defer resumeFile()
			mover, beginsPathWrite := watchFolderPathFileWrite(t, db, ctx, scenario.descendant, scenario.mutation == "move_out")
			fileDone, folderDone := make(chan error, 1), make(chan error, 1)
			const deletedReason = "concurrent file deletion"
			const newFileName = "renamed.txt"
			go func() {
				var err error
				switch scenario.mutation {
				case "delete":
					err = editor.Delete(file.ID, 1, deletedReason, false)
				case "move_out":
					result, _, moveErr := editor.MoveFilesWithAudit(&form.FileMove{FolderID: moveTo.ID, IDs: []uint{file.ID}})
					err = moveErr
					if err == nil && (result == nil || result.Moved != 1 || result.Skipped != 0) {
						err = fmt.Errorf("expected one moved file, got %+v", result)
					}
				case "rename":
					_, _, err = editor.UpdateFileWithAudit(&form.FileUpdate{ID: file.ID, OriginName: newFileName})
				}
				fileDone <- err
			}()
			awaitFileQuery(t, fileLocked)

			newFolderName := source.Name + "_renamed"
			wantFolderPath := target.LogicalPath + "/" + source.Name
			if scenario.rename {
				wantFolderPath = "/" + newFolderName
			}
			if scenario.descendant {
				wantFolderPath += "/" + folder.Name
			}
			go func() {
				if scenario.rename {
					_, _, err := mover.UpdateFolderWithAudit(&form.FileFolderUpdate{ID: source.ID, Name: newFolderName}, 1)
					folderDone <- err
					return
				}
				_, _, err := mover.MoveFolderWithAudit(&form.FileFolderMove{ID: source.ID, TargetParentID: target.ID}, 1)
				folderDone <- err
			}()
			awaitFileQuery(t, beginsPathWrite)
			assertFileMutationWaits(t, folderDone)
			resumeFile()
			awaitFileMutation(t, fileDone)
			awaitFileMutation(t, folderDone)

			var stored model.UploadFiles
			require.NoError(t, db.First(&stored, survivor.ID).Error)
			require.Equal(t, folder.ID, stored.FolderID)
			require.Equal(t, wantFolderPath, stored.LogicalPath)
			stored = model.UploadFiles{}
			require.NoError(t, db.Unscoped().First(&stored, file.ID).Error)
			switch scenario.mutation {
			case "delete":
				require.NotZero(t, stored.DeletedAt)
				require.Equal(t, deletedReason, stored.DeletedReason)
				require.Equal(t, folder.LogicalPath, stored.LogicalPath)
			case "move_out":
				require.Equal(t, moveTo.ID, stored.FolderID)
				require.Equal(t, moveTo.LogicalPath, stored.LogicalPath)
			case "rename":
				require.Equal(t, newFileName, stored.OriginName)
				require.Equal(t, wantFolderPath, stored.LogicalPath)
			}
		})
	}
}

// TestFolderMoveUpdatesPendingOuterRestorePath 验证移动仍能同步外层事务刚恢复的活动文件路径。
func TestFolderMoveUpdatesPendingOuterRestorePath(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	newFolder := func(label string) model.UploadFileFolder {
		name := uniqueTestName(label)
		return createRestoreTestFolder(t, db, name, "/"+name, 0, false)
	}
	source := newFolder("pending_restore_source")
	target := newFolder("pending_restore_target")
	file := createRestoreTestFile(t, db, source, "restored.txt", "restored.txt", true)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	outer := db.WithContext(ctx).Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	require.NoError(t, outer.Error)
	defer outer.Rollback()
	var snapshot model.UploadFileFolder
	require.NoError(t, outer.First(&snapshot, source.ID).Error)
	require.NoError(t, service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: outer}).Restore(file.ID))

	mover, folderLocked, _ := watchFileMutationWrite(t, db, ctx, "upload_file_folders", true, false)
	done := make(chan error, 1)
	go func() {
		_, _, err := mover.MoveFolderWithAudit(&form.FileFolderMove{ID: source.ID, TargetParentID: target.ID}, 1)
		done <- err
	}()
	awaitFileQuery(t, folderLocked)
	assertFileMutationWaits(t, done)
	require.NoError(t, outer.Commit().Error)
	awaitFileMutation(t, done)

	var stored model.UploadFiles
	require.NoError(t, db.First(&stored, file.ID).Error)
	require.Equal(t, source.ID, stored.FolderID)
	require.Equal(t, target.LogicalPath+"/"+source.Name, stored.LogicalPath)
}
