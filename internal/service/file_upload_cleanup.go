package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/model"
)

// CleanupExpiredUploadSessions 清理无人继续请求的过期上传，失败记录留待下轮重试。
func (s *FileResourceService) CleanupExpiredUploadSessions(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	db = db.WithContext(ctx)
	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	now := time.Now()
	var lastID uint
	var firstError error
	failed := 0
	for {
		var sessions []model.UploadSession
		if err := db.Where("id > ? AND file_id = 0 AND expires_at <= ? AND status IN ?", lastID, now,
			[]any{model.UploadSessionStatusPending, model.UploadSessionStatusCompleting, model.UploadSessionStatusExpired}).
			Order("id ASC").Limit(100).Find(&sessions).Error; err != nil {
			return errors.Join(firstError, err)
		}
		for _, session := range sessions {
			lastID = session.ID
			cleaned, err := s.cleanupExpiredUploadSession(ctx, db, session.ID)
			if err == nil && cleaned {
				if db.Dialector.Name() == "mysql" && !nested {
					// 旧快照可能只能按令牌当前读。独立删除也先经过令牌唯一索引，再锁主键。
					err = db.Exec(`DELETE upload_sessions FROM upload_sessions FORCE INDEX (uniq_complete_token_hash)
						WHERE complete_token_hash = ? AND id = ? AND status = ? AND file_id = 0`,
						session.CompleteTokenHash, session.ID, model.UploadSessionStatusExpired).Error
				} else {
					// 调用方提供事务时，标记过期后已持主键锁，保留原条件删除。
					err = db.Where("id = ? AND status = ? AND file_id = 0", session.ID, model.UploadSessionStatusExpired).
						Delete(&model.UploadSession{}).Error
				}
			}
			if err != nil {
				failed++
				if firstError == nil {
					firstError = err
				}
			}
		}
		if len(sessions) < 100 {
			break
		}
	}
	if failed > 0 {
		return fmt.Errorf("cleanup %d expired upload sessions failed: %w", failed, firstError)
	}
	return nil
}

// cleanupExpiredUploadSession 将到期且未生成文件的会话标为过期，保留已关联的物理对象。对未关联对象尝试中止分片上传并清除残留内容。
func (s *FileResourceService) cleanupExpiredUploadSession(ctx context.Context, db *gorm.DB, id uint) (bool, error) {
	now := time.Now()
	db = db.WithContext(ctx)
	if err := db.Model(&model.UploadSession{}).
		Where("id = ? AND file_id = 0 AND expires_at <= ? AND status IN ?", id, now,
			[]any{model.UploadSessionStatusPending, model.UploadSessionStatusCompleting, model.UploadSessionStatusExpired}).
		Updates(map[string]any{"status": model.UploadSessionStatusExpired, "updated_at": now}).Error; err != nil {
		return false, err
	}
	var session model.UploadSession
	if err := db.Where("id = ? AND status = ? AND file_id = 0 AND expires_at <= ?", id, model.UploadSessionStatusExpired, now).First(&session).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	// 关联物理对象可能已被其他逻辑文件复用，清理过期会话时保留对象。
	if session.FileObjectID > 0 || strings.TrimSpace(session.ObjectKey) == "" {
		return true, nil
	}
	driver, _, err := s.storageDriverByName(ctx, session.StorageDriver)
	if err != nil {
		return false, err
	}
	var abortErr error
	if session.UploadType == model.UploadSessionTypeMultipart && strings.TrimSpace(session.UploadID) != "" {
		if multipart, ok := driver.(filestorage.MultipartCapable); ok {
			abortErr = multipart.AbortMultipartUpload(ctx, session.Bucket, session.ObjectKey, session.UploadID)
		}
	}
	if err := errors.Join(abortErr, driver.Delete(ctx, session.Bucket, session.ObjectKey)); err != nil {
		return false, err
	}
	return true, nil
}
