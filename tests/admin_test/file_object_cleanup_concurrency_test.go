package admin_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestLastReferenceDestroySerializesWithSameContentUpload 验证永久删除与同内容上传竞争时不会在对象索引之间互等。
func TestLastReferenceDestroySerializesWithSameContentUpload(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	base := t.TempDir()
	previousBase := config.Config.BasePath
	config.Config.BasePath = base
	t.Cleanup(func() { config.Config.BasePath = previousBase })
	cfg := filestorage.DefaultConfig()
	driver := filestorage.NewLocalDriver(cfg.Local, filepath.Join(base, "storage/public"), filepath.Join(base, "storage/private"))
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	svc := func(conn *gorm.DB) *service.FileResourceService {
		return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{
			DB: conn.WithContext(ctx),
			ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
				return driver, cfg, model.StorageDriverLocal, nil
			},
		})
	}
	content := uniqueTestName("object_index_order")
	oldName, newName := uniqueTestName("object_old")+".txt", uniqueTestName("object_new")+".txt"
	oldHeader := sameContentFileHeader(t, oldName, content)
	newHeader := sameContentFileHeader(t, newName, content)
	params := &form.FileLocalUpload{IsPublic: global.Yes}
	original, err := svc(db).UploadLocal([]*multipart.FileHeader{oldHeader}, params, 1)
	require.NoError(t, err)
	require.Len(t, original.Items, 1)
	oldFile := original.Items[0]
	var oldObject model.UploadFileObject
	require.NoError(t, db.First(&oldObject, oldFile.FileObjectID).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("id = ? OR origin_name = ?", oldFile.ID, newName).Delete(&model.UploadFiles{}).Error)
		require.NoError(t, db.Where("hash = ?", oldObject.Hash).Delete(&model.UploadFileObject{}).Error)
		require.NoError(t, db.Where("object_key = ?", oldObject.ObjectKey).Delete(&model.FileObjectDeletion{}).Error)
	})
	// 历史逻辑文件可能保有不同的存储副本信息，索引查找应优先采用对象本身的去重键。
	require.NoError(t, db.Model(&model.UploadFiles{}).Where("id = ?", oldFile.ID).UpdateColumn("hash", "legacy-file-hash").Error)
	cleaner, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	require.NoError(t, err)
	uploader, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	require.NoError(t, err)
	locked, release := make(chan struct{}), make(chan struct{})
	started := make(chan struct{})
	var lockOnce, releaseOnce, startOnce sync.Once
	resume := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(resume)
	require.NoError(t, cleaner.Callback().Query().After("gorm:query").Register("test:destroy_object_locked", func(tx *gorm.DB) {
		query := tx.Statement.SQL.String()
		if tx.Error == nil && strings.Contains(query, "upload_file_objects") && strings.Contains(query, "FOR UPDATE") {
			lockOnce.Do(func() {
				close(locked)
				select {
				case <-release:
				case <-ctx.Done():
					_ = tx.AddError(ctx.Err())
				}
			})
		}
	}))
	observeUploadObject := func(tx *gorm.DB) {
		if tx.Statement.Table == "upload_file_objects" {
			startOnce.Do(func() { close(started) })
		}
	}
	require.NoError(t, uploader.Callback().Create().Before("gorm:create").Register("test:upload_object_inserting", observeUploadObject))
	require.NoError(t, uploader.Callback().Query().Before("gorm:query").Register("test:upload_existing_object_locking", func(tx *gorm.DB) {
		if _, locking := tx.Statement.Clauses["FOR"]; locking {
			observeUploadObject(tx)
		}
	}))
	destroyed, uploaded := make(chan error, 1), make(chan error, 1)
	go func() { destroyed <- svc(cleaner).Destroy(oldFile.ID) }()
	awaitFileQuery(t, locked)
	go func() {
		result, err := svc(uploader).UploadLocal([]*multipart.FileHeader{newHeader}, params, 1)
		if err == nil && (result == nil || len(result.Items) != 1) {
			err = fmt.Errorf("upload did not register one file: %+v", result)
		}
		uploaded <- err
	}()
	awaitFileQuery(t, started)
	assertFileMutationWaits(t, uploaded)
	resume()
	awaitFileMutation(t, destroyed)
	awaitFileMutation(t, uploaded)

	var newFile model.UploadFiles
	require.NoError(t, db.Where("origin_name = ?", newName).Take(&newFile).Error)
	require.NotZero(t, newFile.FileObjectID)
	require.NotEqual(t, oldObject.ID, newFile.FileObjectID)
	require.NotEqual(t, oldObject.ObjectKey, newFile.ObjectKey)
	require.NoError(t, db.First(&model.UploadFileObject{}, newFile.FileObjectID).Error)
	require.ErrorIs(t, db.First(&model.UploadFileObject{}, oldObject.ID).Error, gorm.ErrRecordNotFound)
	oldExists, err := driver.Exists(t.Context(), "public", oldObject.ObjectKey)
	require.NoError(t, err)
	require.False(t, oldExists)
	newExists, err := driver.Exists(t.Context(), "public", newFile.ObjectKey)
	require.NoError(t, err)
	require.True(t, newExists)
}

// TestDestroyWithOlderObjectSnapshot 验证外层旧快照里的新文件可以删除，且已有文件不会误删同键重建的对象。
func TestDestroyWithOlderObjectSnapshot(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	for _, tc := range []struct {
		name       string
		copyBucket string
		uniqueKey  bool
	}{
		{name: "newly_linked_file", copyBucket: "legacy-local", uniqueKey: true},
		{name: "older_file_without_matching_key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := uniqueTestName("object_since_snapshot")
			object := model.UploadFileObject{StorageDriver: model.StorageDriverLocal, Bucket: "legacy-local", Hash: key, OwnerUID: 1, Status: model.StorageStatusStored}
			t.Cleanup(func() { require.NoError(t, db.Delete(&object).Error) })
			conn, err := db.DB()
			require.NoError(t, err)
			outer, err := gorm.Open(mysql.New(mysql.Config{Conn: conn}), &gorm.Config{SkipDefaultTransaction: true})
			require.NoError(t, err)
			usedUniqueKey := false
			require.NoError(t, outer.Callback().Query().After("gorm:query").Register("test:object_lock_after_old_snapshot", func(tx *gorm.DB) {
				if tx.RowsAffected == 1 && strings.Contains(tx.Statement.SQL.String(), "FORCE INDEX (`uniq_driver_bucket_hash_owner_scope`)") {
					usedUniqueKey = true
				}
			}))
			require.NoError(t, outer.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
				var previous int64
				if err := tx.Model(&model.UploadFileObject{}).Where("hash = ?", key).Count(&previous).Error; err != nil {
					return err
				}
				if err := db.WithContext(t.Context()).Create(&object).Error; err != nil {
					return err
				}
				file := model.UploadFiles{UUID: fmt.Sprintf("%x", [16]byte(uuid.New())), OriginName: key, UID: 1,
					FileObjectID: object.ID, StorageDriver: object.StorageDriver, Bucket: tc.copyBucket, Hash: key}
				if err := tx.Create(&file).Error; err != nil {
					return err
				}
				return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx}).Destroy(file.ID)
			}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}))
			require.Equal(t, tc.uniqueKey, usedUniqueKey)
			require.ErrorIs(t, db.First(&model.UploadFileObject{}, object.ID).Error, gorm.ErrRecordNotFound)
		})
	}
	t.Run("key_recreated_with_new_id", func(t *testing.T) {
		key := uniqueTestName("object_recreated")
		object := model.UploadFileObject{StorageDriver: model.StorageDriverLocal, Hash: key, OwnerUID: 1, Status: model.StorageStatusStored}
		require.NoError(t, db.Create(&object).Error)
		file := model.UploadFiles{UUID: fmt.Sprintf("%x", [16]byte(uuid.New())), OriginName: key, UID: 1,
			FileObjectID: object.ID, StorageDriver: object.StorageDriver, Hash: key}
		require.NoError(t, db.Create(&file).Error)
		replacement := model.UploadFileObject{StorageDriver: object.StorageDriver, Hash: key, OwnerUID: object.OwnerUID, Status: object.Status}
		t.Cleanup(func() {
			require.NoError(t, db.Unscoped().Delete(&file).Error)
			require.NoError(t, db.Where("hash = ?", key).Delete(&model.UploadFileObject{}).Error)
		})
		err := db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
			var original model.UploadFileObject
			if err := tx.First(&original, object.ID).Error; err != nil {
				return err
			}
			if err := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db}).Destroy(file.ID); err != nil {
				return err
			}
			if err := db.WithContext(t.Context()).Create(&replacement).Error; err != nil {
				return err
			}
			return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx}).Destroy(file.ID)
		}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		require.NotZero(t, replacement.ID)
		require.NotEqual(t, object.ID, replacement.ID)
		require.ErrorIs(t, err, gorm.ErrRecordNotFound)
		require.NoError(t, db.First(&model.UploadFileObject{}, replacement.ID).Error)
	})
}

// sameContentFileHeader 准备由真实本地上传入口接收的 multipart 文件。
func sameContentFileHeader(t *testing.T, name, content string) *multipart.FileHeader {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("files", name)
	require.NoError(t, err)
	_, err = part.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	req, err := http.NewRequest(http.MethodPost, "/", &body)
	require.NoError(t, err)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	require.NoError(t, req.ParseMultipartForm(1<<20))
	t.Cleanup(func() { require.NoError(t, req.MultipartForm.RemoveAll()) })
	return req.MultipartForm.File["files"][0]
}

// TestGeneratedCleanupWaitsForObjectReference 验证文件登记失败时，补偿清理等待同对象的引用写入结果。
func TestGeneratedCleanupWaitsForObjectReference(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	base := t.TempDir()
	previousBase := config.Config.BasePath
	config.Config.BasePath = base
	t.Cleanup(func() { config.Config.BasePath = previousBase })
	cfg := filestorage.DefaultConfig()
	driver := filestorage.NewLocalDriver(cfg.Local, filepath.Join(base, "storage/public"), filepath.Join(base, "storage/private"))
	for _, tc := range []struct {
		name      string
		isolation sql.IsolationLevel
		keep      bool
	}{
		{name: "committed_reference_is_preserved", isolation: sql.LevelReadCommitted, keep: true},
		{name: "rolled_back_reference_allows_cleanup", isolation: sql.LevelRepeatableRead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := uniqueTestName("generated_cleanup")
			folder := model.UploadFileFolder{Name: name, LogicalPath: "/" + name}
			require.NoError(t, db.Create(&folder).Error)
			t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&folder).Error) })
			hash := fmt.Sprintf("%x", sha256.Sum256([]byte(name)))
			workerDB, reached, resume := pauseFileQuery(t, db, "upload_file_folders")
			t.Cleanup(resume)
			svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{
				DB: workerDB,
				ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
					return driver, cfg, model.StorageDriverLocal, nil
				},
			})
			done := make(chan error, 1)
			go func() {
				expires := time.Now().Add(time.Hour)
				_, err := svc.CreateFromReader(t.Context(), service.ServerGeneratedFileInput{
					UID: 1, IsPublic: global.Yes, FolderID: folder.ID, OriginName: "report.txt",
					MimeType: "text/plain", Reader: strings.NewReader(name), ExpiresAt: &expires,
				})
				done <- err
			}()
			awaitFileQuery(t, reached)
			var object model.UploadFileObject
			require.NoError(t, db.Where("hash = ?", hash).First(&object).Error)
			t.Cleanup(func() {
				require.NoError(t, db.Unscoped().Where("file_object_id = ?", object.ID).Delete(&model.UploadFiles{}).Error)
				require.NoError(t, db.Delete(&object).Error)
			})
			// 本地对象用空桶去重，落盘位置由公开性和实际存储目录决定。
			require.Empty(t, object.Bucket)
			require.Equal(t, driver.BasePath("public"), object.StorageBase)
			require.FileExists(t, filepath.Join(object.StorageBase, object.ObjectKey))
			// 文件最终登记时目录已删除，触发补偿。另一事务同时在对象行下登记回收站引用。
			require.NoError(t, db.Delete(&folder).Error)
			writer := db.WithContext(t.Context()).Begin(&sql.TxOptions{Isolation: tc.isolation})
			require.NoError(t, writer.Error)
			defer writer.Rollback()
			require.NoError(t, writer.Model(&object).UpdateColumn("status", gorm.Expr("status")).Error)
			ref := model.UploadFiles{FileObjectID: object.ID, OriginName: name, UUID: fmt.Sprintf("%x", [16]byte(uuid.New()))}
			ref.DeletedAt = 1
			require.NoError(t, writer.Create(&ref).Error)
			resume()
			assertFileMutationWaits(t, done)
			if tc.keep {
				require.NoError(t, writer.Commit().Error)
			} else {
				require.NoError(t, writer.Rollback().Error)
			}
			select {
			case err := <-done:
				require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			case <-time.After(5 * time.Second):
				t.Fatal("object cleanup did not finish")
			}
			var count int64
			require.NoError(t, db.Model(&model.UploadFileObject{}).Where("id = ?", object.ID).Count(&count).Error)
			exists, err := driver.Exists(t.Context(), "public", object.ObjectKey)
			require.NoError(t, err)
			require.Equal(t, tc.keep, count == 1)
			require.Equal(t, tc.keep, exists)
			require.NoFileExists(t, filepath.Join(driver.BasePath("private"), object.ObjectKey))
			if tc.keep {
				var stored model.UploadFileObject
				require.NoError(t, db.First(&stored, object.ID).Error)
				require.Equal(t, object.UpdatedAt, stored.UpdatedAt)
				require.Equal(t, model.StorageStatusStored, stored.Status)
			}
			require.NoError(t, db.Model(&model.FileObjectDeletion{}).Where("object_key = ?", object.ObjectKey).Count(&count).Error)
			require.Zero(t, count)
		})
	}
}

// TestFileObjectCleanupUsesCurrentReferences 验证外层事务的旧快照不影响物理对象和删除任务的判定。
func TestFileObjectCleanupUsesCurrentReferences(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, hasNewReference := range []bool{true, false} {
		name := "remaining_reference_removed"
		if hasNewReference {
			name = "trashed_reference_added"
		}
		t.Run(name, func(t *testing.T) {
			key := "test/cleanup/" + uuid.NewString()
			object := model.UploadFileObject{
				StorageDriver: model.StorageDriverLocal, ObjectKey: key, Hash: key, Status: model.StorageStatusStored,
			}
			if err := db.Create(&object).Error; err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				for _, err := range []error{
					db.Where("object_key = ?", key).Delete(&model.FileObjectDeletion{}).Error,
					db.Unscoped().Where("file_object_id = ?", object.ID).Delete(&model.UploadFiles{}).Error,
					db.Delete(&object).Error,
				} {
					if err != nil {
						t.Error(err)
					}
				}
			})
			addFile := func(tx *gorm.DB) (model.UploadFiles, error) {
				file := model.UploadFiles{
					UUID: fmt.Sprintf("%x", [16]byte(uuid.New())), OriginName: uniqueTestName("object_ref"),
					FileObjectID: object.ID, StorageDriver: model.StorageDriverLocal, ObjectKey: key,
				}
				file.DeletedAt = 1
				err := tx.Create(&file).Error
				return file, err
			}
			first, err := addFile(db)
			if err != nil {
				t.Fatal(err)
			}
			var removed model.UploadFiles
			var removedRef model.UploadFileReference
			if !hasNewReference {
				removed, err = addFile(db)
				if err != nil {
					t.Fatal(err)
				}
				require.NoError(t, db.Unscoped().Model(&removed).UpdateColumn("deleted_at", 0).Error)
				removedRef = model.UploadFileReference{FileID: removed.ID, UUID: removed.UUID, OwnerType: "test", OwnerID: removed.ID, OwnerField: "attachment"}
				require.NoError(t, db.Create(&removedRef).Error)
				t.Cleanup(func() { require.NoError(t, db.Delete(&removedRef).Error) })
			}
			err = db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
				var snapshotCount int64
				fileQuery := tx.Unscoped().Model(&model.UploadFiles{}).Where("file_object_id = ?", object.ID)
				if err := fileQuery.Count(&snapshotCount).Error; err != nil {
					return err
				}
				if hasNewReference {
					// 另一事务提交新的回收站文件，外层事务的普通读仍只看得到原文件。
					if _, err := addFile(db.WithContext(t.Context())); err != nil {
						return err
					}
				} else {
					// 另一事务清掉旧引用，此时原文件仍保住物理对象。
					other := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(t.Context())})
					if err := other.Destroy(removed.ID); err != nil {
						return err
					}
				}
				var staleCount int64
				if err := fileQuery.Count(&staleCount).Error; err != nil {
					return err
				}
				if staleCount != snapshotCount {
					return fmt.Errorf("expected the outer read view to stay stale: %d -> %d", snapshotCount, staleCount)
				}
				svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx})
				return svc.DestroyFromTrash(first.ID)
			}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
			if err != nil {
				t.Fatal(err)
			}
			var objects, deletions int64
			if err := db.Model(&model.UploadFileObject{}).Where("id = ?", object.ID).Count(&objects).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&model.FileObjectDeletion{}).Where("object_key = ?", key).Count(&deletions).Error; err != nil {
				t.Fatal(err)
			}
			if (hasNewReference && (objects != 1 || deletions != 0)) || (!hasNewReference && (objects != 0 || deletions != 1)) {
				t.Fatalf("unexpected result for new reference %v: objects=%d deletions=%d", hasNewReference, objects, deletions)
			}
			if removedRef.ID != 0 {
				require.ErrorIs(t, db.First(&removedRef, removedRef.ID).Error, gorm.ErrRecordNotFound)
			}
		})
	}
}
