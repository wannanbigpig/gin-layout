package service

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
)

// TestCreateFromReaderCleansUploadedObjectWhenLogicalFileCreationFails 物理上传完成后若目标目录缺失，清理已上传的对象及其数据库记录。
func TestCreateFromReaderCleansUploadedObjectWhenLogicalFileCreationFails(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	deleteCalls := 0
	driver := fakeFileResourceDriver{
		name: model.StorageDriverAliyunOSS,
		onDelete: func(_, _ string) {
			deleteCalls++
		},
	}
	svc := newGeneratedFileTestService(db, driver)

	_, err := svc.CreateFromReader(context.Background(), ServerGeneratedFileInput{
		UID:         7,
		FolderID:    999,
		OriginName:  "report.csv",
		MimeType:    "text/csv",
		UploadScene: "export",
		Reader:      bytes.NewBufferString("id,name\n1,test\n"),
	})
	if err == nil {
		t.Fatal("expected missing target folder to fail after upload")
	}
	if deleteCalls != 1 {
		t.Fatalf("expected uploaded object cleanup, got %d delete calls", deleteCalls)
	}
	var objectCount int64
	if err := db.Model(&model.UploadFileObject{}).Count(&objectCount).Error; err != nil {
		t.Fatalf("count file objects failed: %v", err)
	}
	if objectCount != 0 {
		t.Fatalf("expected cleaned object row, got %d", objectCount)
	}
}

// TestCreateFromReaderMarksObjectWhenCompensationDeleteFails 文件登记失败且补偿删除也失败时，对象记录标记为待重试的删除失败状态。
func TestCreateFromReaderMarksObjectWhenCompensationDeleteFails(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	driver := fakeFileResourceDriver{
		name:      model.StorageDriverAliyunOSS,
		deleteErr: errors.New("object store unavailable"),
	}
	svc := newGeneratedFileTestService(db, driver)

	_, err := svc.CreateFromReader(context.Background(), ServerGeneratedFileInput{
		UID:         7,
		FolderID:    999,
		OriginName:  "report.csv",
		MimeType:    "text/csv",
		UploadScene: "export",
		Reader:      bytes.NewBufferString("id,name\n1,test\n"),
	})
	if err == nil {
		t.Fatal("expected missing target folder to fail after upload")
	}
	var object model.UploadFileObject
	if err := db.First(&object).Error; err != nil {
		t.Fatalf("expected failed cleanup marker: %v", err)
	}
	if object.Status != model.StorageStatusDeleteFailed {
		t.Fatalf("expected delete_failed marker, got %#v", object)
	}
}

func newGeneratedFileTestService(db *gorm.DB, driver filestorage.Driver) *FileResourceService {
	config := filestorage.DefaultConfig()
	config.AliyunOSS.Bucket = "private-test"
	return NewFileResourceServiceWithDeps(FileResourceServiceDeps{
		DB: db,
		ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
			return driver, config, model.StorageDriverAliyunOSS, nil
		},
		StorageDriverResolver: func(context.Context, string) (filestorage.Driver, filestorage.Config, error) {
			return driver, config, nil
		},
	})
}

func TestExportAttemptsOwnSeparateFilesAndShareContent(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	driver := fakeFileResourceDriver{name: model.StorageDriverAliyunOSS}
	svc := newGeneratedFileTestService(db, driver)
	create := func(scene string) (*model.UploadFiles, error) {
		return svc.CreateFromReader(context.Background(), ServerGeneratedFileInput{
			UID: 7, OriginName: "report.csv", MimeType: "text/csv", UploadScene: scene,
			Reader: bytes.NewBufferString("id,name\n1,test\n"),
		})
	}
	regular, err := create("report")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := create("report"); err != nil || regular.ID != again.ID {
		t.Fatalf("regular generated files lost logical reuse: %v", err)
	}
	var attempts [2]*model.UploadFiles
	var group errgroup.Group
	for i := range attempts {
		group.Go(func() error {
			file, err := create(ExportUploadScene)
			attempts[i] = file
			return err
		})
	}
	if err := group.Wait(); err != nil {
		t.Fatal(err)
	}
	winner, failed := attempts[0], attempts[1]
	if winner.ID == regular.ID || failed.ID == regular.ID || winner.ID == failed.ID ||
		regular.FileObjectID == 0 || winner.FileObjectID != regular.FileObjectID || failed.FileObjectID != winner.FileObjectID {
		t.Fatalf("unexpected generated file ownership: regular=%+v winner=%+v failed=%+v", regular, winner, failed)
	}
	if err := svc.Destroy(failed.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint{regular.ID, winner.ID} {
		if err := db.First(&model.UploadFiles{}, id).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.First(&model.UploadFileObject{}, winner.FileObjectID).Error; err != nil {
		t.Fatal(err)
	}
}

func TestDefaultExportRetainsExpiryWhenFolderUnavailable(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	if err := db.Exec("CREATE TRIGGER fail_temp_folder BEFORE INSERT ON upload_file_folders BEGIN SELECT RAISE(ABORT, 'read only folders'); END").Error; err != nil {
		t.Fatal(err)
	}
	svc := newGeneratedFileTestService(db, fakeFileResourceDriver{name: model.StorageDriverAliyunOSS})
	file, err := svc.CreateFromReader(context.Background(), ServerGeneratedFileInput{
		UID: 7, OriginName: "report.csv", MimeType: "text/csv", UploadScene: ExportUploadScene,
		Reader: bytes.NewBufferString("id\n1\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if file.FolderID != 0 || !file.ExpiresAt.After(time.Now()) {
		t.Fatalf("root fallback lost expiry: %+v", file)
	}
}

func TestEnsureExportFolderReadsConcurrentWinner(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	if err := db.Exec("CREATE UNIQUE INDEX uniq_parent_name_active ON upload_file_folders(parent_id, name, deleted_at)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Query().After("gorm:query").Register("insert_concurrent_folder", func(q *gorm.DB) {
		if q.Statement.Table == "upload_file_folders" && errors.Is(q.Error, gorm.ErrRecordNotFound) {
			if err := db.Exec("INSERT INTO upload_file_folders (parent_id,name,logical_path,is_hidden) VALUES(0,?,?,1)", SystemTempFolderName, "/"+SystemTempFolderName).Error; err != nil {
				t.Fatal(err)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	id, err := NewFileResourceServiceWithDeps(FileResourceServiceDeps{DB: db}).ensureExportTempFolder(context.Background())
	if err != nil || id == 0 {
		t.Fatalf("concurrent folder not recovered: %d / %v", id, err)
	}
}

func TestDestroyLastLocalFileRemovesThumbnailVariants(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	svc := NewFileResourceServiceWithDeps(FileResourceServiceDeps{DB: db})
	base := t.TempDir()
	key := "image.png"
	object := model.UploadFileObject{StorageDriver: model.StorageDriverLocal, StorageBase: base, ObjectKey: key, Status: model.StorageStatusStored}
	if err := db.Create(&object).Error; err != nil {
		t.Fatal(err)
	}
	files := []model.UploadFiles{{OriginName: "first.png", FileObjectID: object.ID}, {OriginName: "second.png", FileObjectID: object.ID}}
	if err := db.Create(&files).Error; err != nil {
		t.Fatal(err)
	}
	paths := []string{key, localThumbnailPath(key, "image/png"), localThumbnailPath(key, "image/jpeg"), key + ".thumb.png", key + ".thumb.jpg"}
	for _, p := range paths {
		if err := os.WriteFile(filepath.Join(base, p), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.Destroy(files[0].ID); err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if _, err := os.Stat(filepath.Join(base, p)); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.Destroy(files[1].ID); err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if _, err := os.Stat(filepath.Join(base, p)); !os.IsNotExist(err) {
			t.Fatalf("left behind %s: %v", p, err)
		}
	}
}
