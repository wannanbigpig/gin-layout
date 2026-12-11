package admin_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestFolderMoveAndUploadKeepDescendantPath 验证移动和上传登记的两种提交顺序都保留文件的目录 ID 和最新路径。
func TestFolderMoveAndUploadKeepDescendantPath(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	for _, moveFirst := range []bool{true, false} {
		name := "upload_commits_first"
		if moveFirst {
			name = "move_commits_first"
		}
		t.Run(name, func(t *testing.T) {
			basePath := t.TempDir()
			previousBasePath := config.Config.BasePath
			config.Config.BasePath = basePath
			t.Cleanup(func() { config.Config.BasePath = previousBasePath })
			prefix := uniqueTestName("folder_move_upload")
			source := model.UploadFileFolder{Name: prefix + "_source", LogicalPath: "/" + prefix + "_source"}
			target := model.UploadFileFolder{Name: prefix + "_target", LogicalPath: "/" + prefix + "_target"}
			require.NoError(t, db.Create(&source).Error)
			require.NoError(t, db.Create(&target).Error)
			child := model.UploadFileFolder{Name: "child", ParentID: source.ID, LogicalPath: source.LogicalPath + "/child"}
			require.NoError(t, db.Create(&child).Error)
			t.Cleanup(func() {
				var objectIDs []uint
				files := db.Unscoped().Model(&model.UploadFiles{}).Where("folder_id = ?", child.ID)
				require.NoError(t, files.Pluck("file_object_id", &objectIDs).Error)
				require.NoError(t, files.Delete(&model.UploadFiles{}).Error)
				if len(objectIDs) > 0 {
					require.NoError(t, db.Where("id IN ?", objectIDs).Delete(&model.UploadFileObject{}).Error)
				}
				require.NoError(t, db.Unscoped().Delete(&model.UploadFileFolder{}, []uint{child.ID, source.ID, target.ID}).Error)
			})

			moveDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
			require.NoError(t, err)
			uploadDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
			require.NoError(t, err)
			var directoryReads, objectKeyReads, objectPrimaryReads int
			require.NoError(t, uploadDB.Callback().Query().Before("gorm:query").Register("observe_upload_locking_reads", func(tx *gorm.DB) {
				if _, locking := tx.Statement.Clauses["FOR"]; !locking {
					return
				}
				switch tx.Statement.Table {
				case "upload_file_folders":
					directoryReads++
				case "upload_file_objects":
					if tx.Statement.TableExpr != nil && strings.Contains(tx.Statement.TableExpr.SQL, "uniq_driver_bucket_hash_owner_scope") {
						objectKeyReads++
					} else {
						objectPrimaryReads++
					}
				}
			}))
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			moveReady := make(chan struct{})
			uploadReady := make(chan struct{})
			release := make(chan struct{})
			var moveOnce, uploadOnce sync.Once
			require.NoError(t, moveDB.Callback().Query().After("gorm:query").Register("observe_folder_move_audit_state", func(tx *gorm.DB) {
				snapshot, ok := tx.Statement.Dest.(*service.FileFolderAuditSnapshot)
				if !ok || snapshot.ID != source.ID || tx.Error != nil || (moveFirst && snapshot.ParentID != target.ID) {
					return
				}
				moveOnce.Do(func() {
					close(moveReady)
					if moveFirst {
						select {
						case <-release:
						case <-ctx.Done():
							tx.AddError(ctx.Err())
						}
					}
				})
			}))
			if !moveFirst {
				require.NoError(t, moveDB.Callback().Raw().Before("gorm:raw").Register("observe_folder_move_primary_write", func(tx *gorm.DB) {
					if strings.Contains(tx.Statement.SQL.String(), "UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id") {
						moveOnce.Do(func() { close(moveReady) })
					}
				}))
				require.NoError(t, uploadDB.Callback().Create().After("gorm:create").Register("pause_after_upload_registration", func(tx *gorm.DB) {
					if tx.Statement.Table != "upload_files" || tx.Error != nil {
						return
					}
					uploadOnce.Do(func() {
						close(uploadReady)
						select {
						case <-release:
						case <-ctx.Done():
							tx.AddError(ctx.Err())
						}
					})
				}))
			}

			moveDone := make(chan error, 1)
			movedPath := target.LogicalPath + "/" + source.Name
			move := func() {
				svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: moveDB.WithContext(ctx)})
				folder, _, err := svc.MoveFolderWithAudit(&form.FileFolderMove{ID: source.ID, TargetParentID: target.ID}, 1)
				if err == nil && (folder.ID != source.ID || folder.ParentID != target.ID || folder.LogicalPath != movedPath) {
					err = fmt.Errorf("unexpected moved folder: %+v", folder)
				}
				moveDone <- err
			}
			type uploadResult struct {
				data *resources.FileLocalUploadBatchResult
				err  error
			}
			uploadDone := make(chan uploadResult, 1)
			content := "Upload while moving a folder: " + prefix
			header := schemaReviewUploadHeader(t, "notes.txt", content)
			upload := func() {
				svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: uploadDB.WithContext(ctx)})
				data, err := svc.UploadLocal([]*multipart.FileHeader{header}, &form.FileLocalUpload{FolderID: child.ID}, 1)
				uploadDone <- uploadResult{data: data, err: err}
			}
			if moveFirst {
				go move()
				awaitFileQuery(t, moveReady)
				go upload()
				// 移动已更新后代但仍未提交时，上传可以先完成物理文件写入。
				require.Eventually(t, func() bool {
					files, _ := filepath.Glob(filepath.Join(basePath, "storage", "private", "file-resource", "*", "*.txt"))
					for _, path := range files {
						if data, err := os.ReadFile(path); err == nil && string(data) == content {
							return true
						}
					}
					return false
				}, 3*time.Second, 10*time.Millisecond)
				var visible model.UploadFileFolder
				require.NoError(t, db.First(&visible, child.ID).Error)
				require.Equal(t, child.LogicalPath, visible.LogicalPath)
				var registered int64
				require.NoError(t, db.Model(&model.UploadFiles{}).Where("folder_id = ?", child.ID).Count(&registered).Error)
				require.Zero(t, registered)
			} else {
				go upload()
				awaitFileQuery(t, uploadReady)
				go move()
				awaitFileQuery(t, moveReady)
				assertFileMutationWaits(t, moveDone)
			}
			close(release)
			awaitFileMutation(t, moveDone)
			var result uploadResult
			select {
			case result = <-uploadDone:
			case <-ctx.Done():
				t.Fatal("upload did not finish")
			}
			require.NoError(t, result.err)
			require.NotNil(t, result.data)
			require.Equal(t, 1, directoryReads)
			require.Equal(t, 1, objectKeyReads)
			require.Zero(t, objectPrimaryReads)
			require.Len(t, result.data.Items, 1)
			item := result.data.Items[0]
			require.Equal(t, child.ID, item.FolderID)
			finalPath := movedPath + "/child"
			if moveFirst {
				require.Equal(t, finalPath, item.LogicalPath)
			} else {
				require.Equal(t, child.LogicalPath, item.LogicalPath)
			}
			var storedFolder model.UploadFileFolder
			var storedFile model.UploadFiles
			require.NoError(t, db.First(&storedFolder, child.ID).Error)
			require.NoError(t, db.First(&storedFile, item.ID).Error)
			require.Equal(t, source.ID, storedFolder.ParentID)
			require.Equal(t, child.ID, storedFile.FolderID)
			require.Equal(t, finalPath, storedFolder.LogicalPath)
			require.Equal(t, finalPath, storedFile.LogicalPath)
			storedContent, err := os.ReadFile(filepath.Join(basePath, "storage", "private", filepath.FromSlash(storedFile.Path)))
			require.NoError(t, err)
			require.Equal(t, content, string(storedContent))
		})
	}
}

func TestLocalUploadUsesCurrentFolderInOuterTransaction(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	previousBasePath := config.Config.BasePath
	config.Config.BasePath = t.TempDir()
	t.Cleanup(func() { config.Config.BasePath = previousBasePath })
	name := uniqueTestName("upload_outer_snapshot")
	folder := model.UploadFileFolder{Name: name, LogicalPath: "/" + name}
	require.NoError(t, db.Create(&folder).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&folder).Error) })
	header := schemaReviewUploadHeader(t, "notes.txt", name)
	rollback := errors.New("rollback outer upload transaction")
	var fileID uint
	err = db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		var snapshot model.UploadFileFolder
		require.NoError(t, tx.First(&snapshot, folder.ID).Error)
		require.Equal(t, folder.LogicalPath, snapshot.LogicalPath)
		outside := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
		_, err := outside.UpdateFolder(&form.FileFolderUpdate{ID: folder.ID, Name: name + "_renamed"}, 1)
		require.NoError(t, err)
		inside := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx})
		result, err := inside.UploadLocal([]*multipart.FileHeader{header}, &form.FileLocalUpload{FolderID: folder.ID}, 1)
		require.NoError(t, err)
		require.Len(t, result.Items, 1)
		require.Equal(t, folder.ID, result.Items[0].FolderID)
		require.Equal(t, "/"+name+"_renamed", result.Items[0].LogicalPath)
		fileID = result.Items[0].ID
		return rollback
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	require.ErrorIs(t, err, rollback)
	require.ErrorIs(t, db.First(&model.UploadFiles{}, fileID).Error, gorm.ErrRecordNotFound)
}
