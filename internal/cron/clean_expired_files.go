package taskcron

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/service"
)

var (
	// cleanExpiredFilesGetDB 为过期文件扫描和存储清理取得数据库连接。
	cleanExpiredFilesGetDB = model.GetDB
	// cleanExpiredFilesDestroy 调用文件资源服务永久删除指定的过期文件。
	cleanExpiredFilesDestroy = func(id uint) error { return service.NewFileResourceService().Destroy(id) }
	// cleanExpiredFilesBatchSize 限制清理任务每批从数据库读取的过期文件数。
	cleanExpiredFilesBatchSize = 100
)

// CleanExpiredFilesHandler 重试待删除的物理对象并清理过期上传会话，再按到期时间和 ID 分批销毁过期文件。
func CleanExpiredFilesHandler(ctx context.Context, _ map[string]any) (err error) {
	log.Logger.Info("开始执行清理过期文件任务")
	db, err := cleanExpiredFilesGetDB()
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	db = db.WithContext(ctx)
	fileService := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
	cleanupErr := errors.Join(fileService.RetryPendingFileDeletions(ctx), fileService.CleanupExpiredUploadSessions(ctx))
	defer func() { err = errors.Join(err, cleanupErr) }()

	now := time.Now()
	var lastID uint
	var lastExpiry time.Time
	successCount := 0
	failCount := 0
	totalScanned := 0

	// 按过期时间与 ID 推进游标，直接扫描到期索引，失败记录留待下轮处理。
	for {
		// 响应 cron 取消/超时，及时中断长扫描
		if ctxErr := ctx.Err(); ctxErr != nil {
			log.Logger.Warn("清理过期文件任务被取消", zap.Error(ctxErr), zap.Int("scanned", totalScanned))
			return ctxErr
		}
		var files []model.UploadFiles
		query := db.Unscoped().Model(&model.UploadFiles{}).Where("expires_at <= ?", now)
		if !lastExpiry.IsZero() {
			query = query.Where("expires_at > ? OR (expires_at = ? AND id > ?)", lastExpiry, lastExpiry, lastID)
		}
		err = query.Order("expires_at ASC, id ASC").
			Limit(cleanExpiredFilesBatchSize).
			Find(&files).Error
		if err != nil {
			log.Logger.Error("查询过期文件失败", zap.Error(err))
			return err
		}

		if len(files) == 0 {
			break
		}

		totalScanned += len(files)
		for _, file := range files {
			lastID = file.ID
			lastExpiry = file.ExpiresAt.Time
			// 物理删除，联动清理关联引用与物理介质
			if destroyErr := cleanExpiredFilesDestroy(file.ID); destroyErr != nil {
				log.Logger.Error("清理过期文件失败", zap.Uint("id", file.ID), zap.String("name", file.OriginName), zap.Error(destroyErr))
				failCount++
			} else {
				log.Logger.Info("过期文件记录已清理", zap.Uint("id", file.ID), zap.String("name", file.OriginName))
				successCount++
			}
		}

		// 不足一批说明已扫描完毕
		if len(files) < cleanExpiredFilesBatchSize {
			break
		}
	}

	if totalScanned == 0 {
		log.Logger.Info("没有发现过期的临时文件")
		return nil
	}

	log.Logger.Info("清理过期文件完成", zap.Int("scanned", totalScanned), zap.Int("success", successCount), zap.Int("failed", failCount))
	if failCount > 0 {
		return fmt.Errorf("clean expired files completed with %d failures out of %d scanned files", failCount, totalScanned)
	}
	return nil
}
