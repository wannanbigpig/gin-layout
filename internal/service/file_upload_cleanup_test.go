package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	dateutils "github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func TestDirectUploadRetainsStagedAndUnusedObjectsForCleanup(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	content := []byte("file content reused by a direct upload")
	hash := testSHA256(content)
	winner := model.UploadFileObject{
		StorageDriver: model.StorageDriverAliyunOSS, Bucket: "files", ObjectKey: "existing/object.txt",
		Hash: hash, MimeType: "text/plain", Size: uint(len(content)), IsPublic: global.Yes,
		Status: model.StorageStatusStored,
	}
	if err := db.Create(&winner).Error; err != nil {
		t.Fatal(err)
	}
	var finalKey string
	deleted := make(map[string]int)
	deleteErr := errors.New("temporary storage failure")
	resolver := func() fakeFileResourceDriver {
		return fakeFileResourceDriver{
			content: content, deleteErr: deleteErr,
			onPut:    func(_, key string) { finalKey = key },
			onDelete: func(_, key string) { deleted[key]++ },
		}
	}
	svc := NewFileResourceServiceWithDeps(FileResourceServiceDeps{
		DB: db,
		ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
			return resolver(), filestorage.Config{AliyunOSS: filestorage.AliyunOSSConfig{Bucket: "files"}}, model.StorageDriverAliyunOSS, nil
		},
		StorageDriverResolver: func(context.Context, string) (filestorage.Driver, filestorage.Config, error) {
			return resolver(), filestorage.Config{}, nil
		},
	})
	cred, err := svc.UploadCredential(&form.FileUploadCredential{
		OriginName: "new.txt", Size: int64(len(content)), Hash: hash, MimeType: "text/plain", IsPublic: global.Yes,
	}, 9)
	if err != nil {
		t.Fatal(err)
	}
	result, err := svc.CompleteDirectUpload(&form.FileUploadComplete{
		CompleteToken: cred.CompleteToken, OriginName: "new.txt", Size: uint(len(content)), Hash: hash,
		MimeType: "text/plain", IsPublic: global.Yes,
	}, 9)
	if err != nil || result.ObjectKey != winner.ObjectKey {
		t.Fatalf("expected the existing object to win: %+v, %v", result, err)
	}
	var pending []model.FileObjectDeletion
	if err := db.Order("id").Find(&pending).Error; err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 || pending[0].ObjectKey != cred.ObjectKey || pending[1].ObjectKey != finalKey {
		t.Fatalf("expected pending deletion of staging and unused final objects, got %+v", pending)
	}
	if err := svc.RetryPendingFileDeletions(context.Background()); err == nil {
		t.Fatal("failed deletion must remain visible")
	}
	if deleted[cred.ObjectKey] != 0 || deleted[finalKey] == 0 || deleted[winner.ObjectKey] != 0 {
		t.Fatalf("unexpected deletions before staging expiry: %v", deleted)
	}

	if err := db.Model(&model.FileObjectDeletion{}).Where("id = ?", pending[0].ID).
		Update("not_before", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	deleteErr = nil
	if err := svc.RetryPendingFileDeletions(context.Background()); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&model.FileObjectDeletion{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("expected all deletions to finish: count=%d, err=%v", count, err)
	}
	if deleted[cred.ObjectKey] != 1 || deleted[winner.ObjectKey] != 0 {
		t.Fatalf("expected staging to be deleted and referenced object preserved: %v", deleted)
	}
}

// TestExpiredUploadCleanupReclaimsAbandonedObjectsAndRetriesFailures 验证过期上传跨批次清理、失败留待下轮重试，并保留有效和已完成会话的对象。
func TestExpiredUploadCleanupReclaimsAbandonedObjectsAndRetriesFailures(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	now := time.Now()
	for i := 0; i < 105; i++ {
		session := model.UploadSession{
			CompleteTokenHash: fmt.Sprintf("expired-%d", i),
			Status:            model.UploadSessionStatusPending,
			StorageDriver:     model.StorageDriverAliyunOSS,
			ObjectKey:         fmt.Sprintf("expired-%d", i),
			ExpiresAt:         dateutils.FormatDate{Time: now.Add(-time.Minute)},
		}
		if i%2 == 0 {
			session.UploadType = model.UploadSessionTypeMultipart
			session.UploadID = "pending-parts"
		}
		if err := db.Create(&session).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, status := range []uint8{model.UploadSessionStatusPending, model.UploadSessionStatusCompleted} {
		session := model.UploadSession{
			CompleteTokenHash: fmt.Sprintf("keep-%d", i),
			Status:            status,
			ObjectKey:         "keep",
			ExpiresAt:         dateutils.FormatDate{Time: now.Add(time.Hour)},
		}
		if i == 1 {
			session.FileID = 10
			session.ExpiresAt = dateutils.FormatDate{Time: now.Add(-time.Minute)}
		}
		if err := db.Create(&session).Error; err != nil {
			t.Fatal(err)
		}
	}
	deleted := make(map[string]int)
	aborted := make(map[string]int)
	shouldFail := true
	svc := NewFileResourceServiceWithDeps(FileResourceServiceDeps{
		DB: db,
		StorageDriverResolver: func(context.Context, string) (filestorage.Driver, filestorage.Config, error) {
			driver := fakeFileResourceDriver{
				onDelete:         func(_, key string) { deleted[key]++ },
				onAbortMultipart: func(_, key, _ string) { aborted[key]++ },
			}
			if shouldFail {
				driver.deleteErr = errors.New("temporary storage failure")
			}
			return driver, filestorage.Config{}, nil
		},
	})
	if err := svc.CleanupExpiredUploadSessions(context.Background()); err == nil {
		t.Fatal("storage failures must remain visible")
	}
	if len(deleted) != 105 {
		t.Fatalf("cursor did not visit every failed session exactly once: %d", len(deleted))
	}
	if len(aborted) != 53 {
		t.Fatalf("abandoned multipart uploads were not aborted: %d", len(aborted))
	}
	for _, attempts := range deleted {
		if attempts != 1 {
			t.Fatal("failure caused a session to be retried in the same scan")
		}
	}
	var expired int64
	if err := db.Model(&model.UploadSession{}).
		Where("status = ?", model.UploadSessionStatusExpired).
		Count(&expired).Error; err != nil {
		t.Fatal(err)
	}
	if expired != 105 {
		t.Fatalf("failed sessions were not retained: count=%d", expired)
	}
	shouldFail = false
	if err := svc.CleanupExpiredUploadSessions(context.Background()); err != nil {
		t.Fatal(err)
	}
	var total int64
	if err := db.Model(&model.UploadSession{}).Count(&total).Error; err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Fatalf("unexpected retained sessions: total=%d", total)
	}
	if deleted["keep"] != 0 {
		t.Fatal("active or completed upload was physically deleted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := svc.CleanupExpiredUploadSessions(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation was lost: %v", err)
	}
}
