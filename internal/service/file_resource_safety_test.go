package service

import (
	"errors"
	"testing"
	"time"

	"gorm.io/plugin/soft_delete"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// TestTrashDestroyProtectsActiveAndReferencedFiles 单个或批量彻底删除均保护未入回收站的文件，以及回收站中仍被引用的文件。
func TestTrashDestroyProtectsActiveAndReferencedFiles(t *testing.T) {
	for _, trashed := range []bool{false, true} {
		db := newFileResourceSQLiteDB(t)
		file := model.UploadFiles{OriginName: "avatar.png", UUID: "protected-avatar"}
		if trashed {
			file.DeletedAt = soft_delete.DeletedAt(time.Now().Unix())
		}
		if err := db.Create(&file).Error; err != nil {
			t.Fatal(err)
		}
		ref := model.UploadFileReference{
			FileID:     file.ID,
			UUID:       file.UUID,
			OwnerType:  "admin_user",
			OwnerID:    1,
			OwnerField: "avatar",
		}
		if err := db.Create(&ref).Error; err != nil {
			t.Fatal(err)
		}
		svc := NewFileResourceServiceWithDeps(FileResourceServiceDeps{DB: db})
		err := svc.DestroyFromTrash(file.ID)
		var business *e.BusinessError
		if !errors.As(err, &business) {
			t.Fatalf("expected business rejection, got %v", err)
		}
		want := e.FileNotInTrash
		if trashed {
			want = e.FileReferenced
		}
		if business.GetCode() != want {
			t.Fatalf("code=%d want=%d", business.GetCode(), want)
		}
		var files, refs int64
		db.Unscoped().Model(&model.UploadFiles{}).Count(&files)
		db.Model(&model.UploadFileReference{}).Count(&refs)
		if files != 1 || refs != 1 {
			t.Fatalf("protected state changed: files=%d refs=%d", files, refs)
		}
		result, err := svc.BatchDestroy([]uint{file.ID})
		if err != nil {
			t.Fatal(err)
		}
		if result.Destroyed != 0 || result.Failed != 1 || result.Failures[0].Code != want {
			t.Fatalf("batch protection: result=%+v", result)
		}
	}
}

// TestRestoreAutoRenamesAndPreservesCustomDisplayName 恢复同名文件时分配新名称，保留自定义展示名和原有活动文件。
func TestRestoreAutoRenamesAndPreservesCustomDisplayName(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	old := model.UploadFiles{
		OriginName:  "report.csv",
		DisplayName: "report.csv",
		UUID:        "trash-one",
	}
	old.DeletedAt = soft_delete.DeletedAt(1)
	custom := model.UploadFiles{
		OriginName:  "report.csv",
		DisplayName: "Monthly report",
		UUID:        "trash-two",
	}
	custom.DeletedAt = soft_delete.DeletedAt(2)
	current := model.UploadFiles{OriginName: "report.csv", UUID: "current"}
	for _, file := range []*model.UploadFiles{&old, &custom, &current} {
		if err := db.Create(file).Error; err != nil {
			t.Fatal(err)
		}
	}
	svc := NewFileResourceServiceWithDeps(FileResourceServiceDeps{DB: db})
	if err := svc.Restore(old.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.BatchRestore([]uint{custom.ID}); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&old, old.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&custom, custom.ID).Error; err != nil {
		t.Fatal(err)
	}
	if old.OriginName != "report (1).csv" || old.DisplayName != old.OriginName || custom.OriginName != "report (2).csv" || custom.DisplayName != "Monthly report" {
		t.Fatalf("restored names: old=%+v custom=%+v", old, custom)
	}
	if err := db.First(&current, current.ID).Error; err != nil {
		t.Fatal(err)
	}
	if current.OriginName != "report.csv" {
		t.Fatal("current file was overwritten")
	}
}

// TestUploadRejectsObjectRemovedBeforeReferenceCommit 登记上传记录前若物理对象已删除，拒绝写入指向该对象的逻辑文件。
func TestUploadRejectsObjectRemovedBeforeReferenceCommit(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	object := model.UploadFileObject{Status: model.StorageStatusStored}
	if err := db.Create(&object).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&object).Error; err != nil {
		t.Fatal(err)
	}
	_, _, err := NewFileResourceService().createUploadFileWithConflict(db, 0, "report.csv", "hash", 1, 1, object.ID, true, func(r *uploadFileConflictResult) *model.UploadFiles {
		return &model.UploadFiles{
			OriginName:   r.FinalName,
			UUID:         "new-file",
			FileObjectID: object.ID,
		}
	})
	if err == nil {
		t.Fatal("upload must not succeed with a deleted physical object")
	}
	var count int64
	if err := db.Model(&model.UploadFiles{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("dangling logical file was committed")
	}
}
