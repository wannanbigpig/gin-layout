package service

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// Open 由业务模块在鉴权后读取关联文件的内容。每次经服务器读取，可随业务授权收回。
func (s *FileReferenceService) Open(ctx context.Context, ownerType string, ownerID uint, ownerField, uuid string) (io.ReadCloser, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	var file model.UploadFiles
	err = db.WithContext(ctx).Joins("JOIN upload_file_references ref ON ref.file_id = upload_files.id AND ref.uuid = upload_files.uuid").
		Where("ref.owner_type = ? AND ref.owner_id = ? AND ref.owner_field = ? AND ref.uuid = ?", ownerType, ownerID, ownerField, uuid).
		Where("upload_files.storage_status = ? AND upload_files.upload_status = ? AND (upload_files.expires_at IS NULL OR upload_files.expires_at > ?)", model.StorageStatusStored, model.UploadStatusUploaded, time.Now()).First(&file).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, e.NewBusinessError(e.NotFound)
	}
	if err != nil {
		return nil, err
	}
	if file.FileObjectID != 0 {
		object, err := findFileObjectByID(db.WithContext(ctx), file.FileObjectID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		if err != nil {
			return nil, err
		}
		if object.Status != model.StorageStatusStored {
			return nil, e.NewBusinessError(e.NotFound)
		}
		applyObjectToUploadFile(&file, object)
	}
	key := firstNonEmpty(file.ObjectKey, file.StoragePath, file.Path)
	var reader io.ReadCloser
	if file.StorageDriver == "" || file.StorageDriver == model.StorageDriverLocal {
		path, err := resolveUploadDestination(firstNonEmpty(file.StorageBase, storageBasePath(file.IsPublic == global.Yes)), key)
		if err != nil {
			return nil, e.NewBusinessError(e.FileAccessDenied)
		}
		reader, err = os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		if err != nil {
			return nil, err
		}
	} else {
		driver, _, err := NewStorageDriverByName(ctx, file.StorageDriver)
		if err != nil {
			return nil, err
		}
		reader, err = driver.Open(ctx, file.Bucket, key)
		if err != nil {
			return nil, err
		}
	}
	markFileAccessed(&file)
	return reader, nil
}
