package admin_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"mime/multipart"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

type gatedAttachmentDeleteDriver struct {
	filestorage.Driver
	entered chan struct{}
	resume  chan struct{}
}

func (d *gatedAttachmentDeleteDriver) Delete(ctx context.Context, bucket, key string) error {
	close(d.entered)
	select {
	case <-d.resume:
		return d.Driver.Delete(ctx, bucket, key)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestAttachmentCompensationSerializesWithSameContentUpload(t *testing.T) {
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
	local := filestorage.NewLocalDriver(cfg.Local, filepath.Join(base, "storage/public"), filepath.Join(base, "storage/private"))
	gate := &gatedAttachmentDeleteDriver{Driver: local, entered: make(chan struct{}), resume: make(chan struct{})}
	var resumeOnce sync.Once
	resume := func() { resumeOnce.Do(func() { close(gate.resume) }) }
	defer resume()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	name := uniqueTestName("attachment_compensation")
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(name)))
	names := make([]model.UploadFiles, 0, 101)
	for i := 0; i <= 100; i++ {
		fileName := name + ".txt"
		if i > 0 {
			fileName = fmt.Sprintf("%s (%d).txt", name, i)
		}
		names = append(names, model.UploadFiles{UUID: fmt.Sprintf("%x", [16]byte(uuid.New())), OriginName: fileName})
	}
	require.NoError(t, db.Create(&names).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Delete(&names).Error)
		require.NoError(t, db.Unscoped().Where("hash = ?", hash).Delete(&model.UploadFiles{}).Error)
		require.NoError(t, db.Where("hash = ?", hash).Delete(&model.UploadFileObject{}).Error)
	})

	attachment := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{
		DB: db.WithContext(ctx),
		ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
			return gate, cfg, model.StorageDriverLocal, nil
		},
	})
	attachmentHeader := sameContentFileHeader(t, name+".txt", name)
	attachmentDone := make(chan error, 1)
	go func() {
		_, err := attachment.UploadPrivateAttachment(ctx, 1, "work_order", attachmentHeader)
		attachmentDone <- err
	}()
	// 同名编号用尽后等待物理删除。此时另一个连接仍能读到待清理的对象。
	awaitFileQuery(t, gate.entered)
	var oldObject model.UploadFileObject
	require.NoError(t, db.WithContext(ctx).Where("hash = ?", hash).Take(&oldObject).Error)
	oldExists, err := local.Exists(ctx, oldObject.Bucket, oldObject.ObjectKey)
	require.NoError(t, err)
	require.True(t, oldExists)

	uploader, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	require.NoError(t, err)
	started := make(chan struct{})
	var startOnce sync.Once
	observeObject := func(tx *gorm.DB) {
		if tx.Statement.Table == "upload_file_objects" {
			startOnce.Do(func() { close(started) })
		}
	}
	require.NoError(t, uploader.Callback().Query().Before("gorm:query").Register("test:attachment_compensation_upload_lookup", observeObject))
	require.NoError(t, uploader.Callback().Create().Before("gorm:create").Register("test:attachment_compensation_upload_insert", observeObject))
	require.NoError(t, uploader.Callback().Update().Before("gorm:update").Register("test:attachment_compensation_upload_update", observeObject))
	upload := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: uploader.WithContext(ctx)})
	newName := name + "-new.txt"
	newHeader := sameContentFileHeader(t, newName, name)
	uploadDone := make(chan error, 1)
	go func() {
		_, err := upload.UploadLocal([]*multipart.FileHeader{newHeader}, &form.FileLocalUpload{}, 1)
		uploadDone <- err
	}()
	awaitFileQuery(t, started)
	assertFileMutationWaits(t, uploadDone)
	resume()
	select {
	case err := <-attachmentDone:
		var nameErr *e.BusinessError
		require.ErrorAs(t, err, &nameErr)
		require.Equal(t, e.FileNameExists, nameErr.GetCode())
	case <-ctx.Done():
		t.Fatal("attachment compensation did not finish")
	}
	awaitFileMutation(t, uploadDone)

	var newFile model.UploadFiles
	require.NoError(t, db.Where("origin_name = ? AND hash = ?", newName, hash).Take(&newFile).Error)
	require.NotEqual(t, oldObject.ID, newFile.FileObjectID)
	var newObject model.UploadFileObject
	require.NoError(t, db.First(&newObject, newFile.FileObjectID).Error)
	require.ErrorIs(t, db.First(&model.UploadFileObject{}, oldObject.ID).Error, gorm.ErrRecordNotFound)
	oldExists, err = local.Exists(ctx, oldObject.Bucket, oldObject.ObjectKey)
	require.NoError(t, err)
	require.False(t, oldExists)
	newExists, err := local.Exists(ctx, newObject.Bucket, newObject.ObjectKey)
	require.NoError(t, err)
	require.True(t, newExists)
}

type attachmentBucketRedirectDriver struct {
	filestorage.Driver
	putResult filestorage.PutResult
}

func (d *attachmentBucketRedirectDriver) Put(ctx context.Context, input filestorage.PutInput) (filestorage.PutResult, error) {
	input.Bucket = "public"
	input.ObjectKey = "redirected/" + input.ObjectKey
	result, err := d.Driver.Put(ctx, input)
	d.putResult = result
	return result, err
}

func TestAttachmentCompensationAfterStorageMetadataConflict(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	base := t.TempDir()
	cfg := filestorage.DefaultConfig()
	cfg.AliyunOSS.Bucket = "reservation-bucket"
	local := filestorage.NewLocalDriver(cfg.Local, filepath.Join(base, "public"), filepath.Join(base, "private"))
	driver := &attachmentBucketRedirectDriver{Driver: local}
	name := uniqueTestName("attachment_metadata_conflict")
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(name)))
	ctx := t.Context()
	// 驱动返回实际坐标。新对象尝试写回该桶时会撞上同一去重键的现有对象。
	existing := model.UploadFileObject{
		StorageDriver: model.StorageDriverAliyunOSS, Bucket: "public", Hash: hash, OwnerUID: 1,
		ObjectKey: "existing.txt", Status: model.StorageStatusStored,
	}
	t.Cleanup(func() { require.NoError(t, db.Where("hash = ?", hash).Delete(&model.UploadFileObject{}).Error) })
	_, err = local.Put(ctx, filestorage.PutInput{Bucket: existing.Bucket, ObjectKey: existing.ObjectKey, Reader: strings.NewReader(name)})
	require.NoError(t, err)

	outer := db.WithContext(ctx).Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	require.NoError(t, outer.Error)
	defer outer.Rollback()
	var prior int64
	require.NoError(t, outer.Model(&model.UploadFileObject{}).Where("hash = ?", hash).Count(&prior).Error)
	require.Zero(t, prior)
	// 旧快照看不到外部随后提交的对象，MySQL 写入元数据时仍会检查当前唯一键。
	require.NoError(t, db.Create(&existing).Error)
	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{
		DB: outer,
		ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
			return driver, cfg, model.StorageDriverAliyunOSS, nil
		},
	})
	file, err := svc.UploadPrivateAttachment(ctx, 1, "work_order", sameContentFileHeader(t, name+".txt", name))
	require.Nil(t, file)
	var duplicateErr *mysqlDriver.MySQLError
	require.ErrorAs(t, err, &duplicateErr)
	require.EqualValues(t, 1062, duplicateErr.Number)
	require.NoError(t, outer.Model(&model.UploadFileObject{}).Where("hash = ?", hash).Count(&prior).Error)
	require.Zero(t, prior)
	require.NoError(t, outer.Commit().Error)
	require.NotEmpty(t, driver.putResult.ObjectKey)
	require.NotEqual(t, existing.ObjectKey, driver.putResult.ObjectKey)
	var objects []model.UploadFileObject
	require.NoError(t, db.Where("hash = ?", hash).Find(&objects).Error)
	require.Len(t, objects, 1)
	require.Equal(t, existing.ID, objects[0].ID)
	newExists, err := local.Exists(ctx, driver.putResult.Bucket, driver.putResult.ObjectKey)
	require.NoError(t, err)
	require.False(t, newExists)
	existingExists, err := local.Exists(ctx, existing.Bucket, existing.ObjectKey)
	require.NoError(t, err)
	require.True(t, existingExists)
}
