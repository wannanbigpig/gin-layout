package service

import (
	"context"
	"errors"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

// TestCleanupUnreferencedFileObjectDeletesPhysicalObjectAndRow 无引用的文件对象清理成功后，同时删除存储文件和对象记录。
func TestCleanupUnreferencedFileObjectDeletesPhysicalObjectAndRow(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	object := &model.UploadFileObject{
		StorageDriver: "custom_remote",
		Bucket:        "assets",
		StoragePath:   "generated/report.csv",
		ObjectKey:     "generated/report.csv",
		Status:        model.StorageStatusStored,
	}
	if err := db.Create(object).Error; err != nil {
		t.Fatal(err)
	}
	deleted := false
	driver := fakeFileResourceDriver{name: "custom_remote", onDelete: func(bucket, objectKey string) {
		deleted = bucket == "assets" && objectKey == "generated/report.csv"
	}}
	service := NewFileResourceServiceWithDeps(FileResourceServiceDeps{DB: db})
	if err := service.cleanupUnreferencedFileObjectWithDriver(context.Background(), db, driver, object, object.Bucket); err != nil {
		t.Fatal(err)
	}
	if !deleted {
		t.Fatal("physical object was not deleted")
	}
	var count int64
	if err := db.Model(&model.UploadFileObject{}).Where("id = ?", object.ID).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("orphan object row was not deleted: %d", count)
	}
}

// TestCleanupUnreferencedFileObjectKeepsFailedDeletionForReconciliation 存储端删除失败时保留对象记录并标记删除失败，供后续重试。
func TestCleanupUnreferencedFileObjectKeepsFailedDeletionForReconciliation(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	object := &model.UploadFileObject{
		StorageDriver: "custom_remote",
		Bucket:        "assets",
		StoragePath:   "generated/report.csv",
		ObjectKey:     "generated/report.csv",
		Status:        model.StorageStatusStored,
	}
	if err := db.Create(object).Error; err != nil {
		t.Fatal(err)
	}
	driver := fakeFileResourceDriver{name: "custom_remote", deleteErr: errors.New("provider unavailable")}
	service := NewFileResourceServiceWithDeps(FileResourceServiceDeps{DB: db})
	if err := service.cleanupUnreferencedFileObjectWithDriver(context.Background(), db, driver, object, object.Bucket); err == nil {
		t.Fatal("expected provider deletion failure")
	}
	var stored model.UploadFileObject
	if err := db.First(&stored, object.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.StorageStatusDeleteFailed {
		t.Fatalf("unexpected cleanup status %q", stored.Status)
	}
}
