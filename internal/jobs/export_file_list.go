package jobs

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/notification"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

const (
	// 标识导出文件资源列表的异步任务。
	TypeExportFileList = "export:file-list"
	// 文件列表导出投递到共用的导出队列。
	ExportFileListQueue = ExportQueueName
	// 文件列表导出写入任务执行事件的结果类型。
	exportFileListResultType = model.TaskEventResult

	// exportFileListMaxLimit 上限 50000，避免任务跑飞。
	exportFileListMaxLimit = 50000
)

// ExportFileListPayload 表示异步导出文件资源任务 payload。
// 字段来自 form.FileResourceList 的过滤条件。
type ExportFileListPayload struct {
	// 面向用户的导出记录标识。
	PublicID string `json:"public_id"`
	// 任务中心本次执行记录的 ID。
	TaskRunID uint `json:"task_run_id"`
	// 发起导出并接收结果通知的管理员 ID。
	TriggerUserID uint `json:"trigger_user_id"`
	// 按原始文件名模糊筛选。
	OriginName string `json:"origin_name"`
	// 按资源 UUID 精确筛选。
	UUID string `json:"uuid"`
	// 按 MIME 类型模糊筛选。
	MimeType string `json:"mime_type"`
	// 文件分类筛选，数字数组可指定多个分类。1=图片，2=PDF，3=Word，4=表格，5=演示文稿，6=压缩包，7=文本，8=音频，9=视频，10=其他。
	FileType form.FileTypeFilter `json:"file_type"`
	// 可见性筛选，0=私有，1=公开，nil=不限。
	IsPublic *uint8 `json:"is_public"`
	// 目标目录 ID，未指定时不限目录。
	FolderID *uint `json:"folder_id"`
	// 指定目录时，1=含其子孙目录，0=仅该目录。
	IncludeSubfolder uint8 `json:"include_subfolder"`
	// 1=包含隐藏目录中的文件，0 或 nil=排除这类文件。
	IncludeHidden *uint8 `json:"include_hidden"`
	// 存储驱动名，内置 local=本地文件系统、aliyun_oss=阿里云 OSS。
	StorageDriver string `json:"storage_driver"`
	// 物理存储状态筛选，3=已存储，4=删除失败。
	StorageStatus uint8 `json:"storage_status"`
	// 引用筛选，1=存在引用，0=无引用，nil=不限。
	IsReferenced *uint8 `json:"is_referenced"`
	// 1=只导出回收站中的文件，0 或 nil=只导出未删除文件。
	IsDeleted *uint8 `json:"is_deleted"`
	// 按文件上传者 ID 筛选，0=不限。
	UID uint `json:"uid"`
	// 创建时间的筛选下界。
	StartTime string `json:"start_time"`
	// 创建时间的筛选上界。
	EndTime string `json:"end_time"`
	// 本次导出的最大记录数。
	Limit int `json:"limit"`
}

// handleExportFileList 处理异步导出文件资源任务。
// 任务状态生命周期由 worker 中间件管理（pending -> running -> success/failed），
// handler 只负责业务逻辑和写入结果。
func handleExportFileList(ctx context.Context, payload ExportFileListPayload) error {
	exportService := service.NewExportCenterService()
	completed, claimed, err := beginExportExecution(ctx, exportService, payload.TaskRunID)
	if err != nil {
		return err
	}
	if !claimed {
		notifyExportSuccess(ctx, completed)
		return nil
	}

	limit := payload.Limit
	if limit > exportFileListMaxLimit {
		limit = exportFileListMaxLimit
	}

	params := &form.FileResourceList{
		OriginName:       payload.OriginName,
		UUID:             payload.UUID,
		MimeType:         payload.MimeType,
		FileType:         payload.FileType,
		IsPublic:         payload.IsPublic,
		FolderID:         payload.FolderID,
		IncludeSubfolder: payload.IncludeSubfolder,
		IncludeHidden:    payload.IncludeHidden,
		StorageDriver:    payload.StorageDriver,
		StorageStatus:    payload.StorageStatus,
		IsReferenced:     payload.IsReferenced,
		IsDeleted:        payload.IsDeleted,
		UID:              payload.UID,
		StartTime:        payload.StartTime,
		EndTime:          payload.EndTime,
		Limit:            limit,
	}

	fileService := service.NewFileResourceService()

	pipeReader, pipeWriter := io.Pipe()
	fileName := "file_resources_" + time.Now().Format("20060102150405") + ".csv"
	progressStarted := false
	notifier := notification.NewService()
	streamErrCh := make(chan error, 1)
	go func() {
		err := fileService.StreamFileListExportCSV(ctx, params, pipeWriter, func(processed, total int) error {
			err := updateExportProgress(ctx, exportService, notifier,
				payload.TriggerUserID, model.ExportSceneFileList, completed.PublicID, payload.TaskRunID,
				uint64(processed), uint64(total), progressStarted,
			)
			progressStarted = true
			return err
		})
		if err != nil {
			_ = pipeWriter.CloseWithError(err)
			streamErrCh <- err
			return
		}
		_ = pipeWriter.Close()
		streamErrCh <- nil
	}()
	uploadFile, err := fileService.CreateFromReader(ctx, service.ServerGeneratedFileInput{
		UID:         payload.TriggerUserID,
		OriginName:  fileName,
		MimeType:    "text/csv; charset=utf-8",
		IsPublic:    0,
		UploadScene: service.ExportUploadScene,
		Reader:      pipeReader,
	})
	if err != nil {
		_ = pipeReader.CloseWithError(err)
	} else {
		_ = pipeReader.Close()
	}
	streamErr := <-streamErrCh
	if streamErr != nil {
		return finishExportAttemptFailure(ctx, exportService, payload.TaskRunID, streamErr)
	}
	if err != nil {
		return finishExportAttemptFailure(ctx, exportService, payload.TaskRunID, err)
	}

	completed, committed, err := commitGeneratedExport(ctx, exportService, fileService, payload.TaskRunID, service.ExportRecordSuccessInput{
		File:     uploadFile,
		FileName: fileName,
	})
	if err != nil {
		return finishExportAttemptFailure(ctx, exportService, payload.TaskRunID, err)
	}

	winnerFile := exportRecordUploadFile(completed)
	if committed {
		recordExportFileListResult(ctx, payload.TaskRunID, winnerFile, completed.FileName)
	}
	notifyExportSuccess(ctx, completed)

	return nil
}

// recordExportFileListResult 为本次任务执行追加文件列表导出结果事件。
func recordExportFileListResult(ctx context.Context, taskRunID uint, uploadFile *model.UploadFiles, fileName string) {
	if taskRunID == 0 || uploadFile == nil {
		return
	}
	db, err := model.GetDB()
	if err != nil {
		log.Error("Export file list: get db for result event failed",
			zap.Uint("task_run_id", taskRunID),
			zap.Error(err))
		return
	}
	if err := recordExportFileListResultWithDB(ctx, db, taskRunID, uploadFile, fileName); err != nil {
		log.Error("Export file list: write result event failed",
			zap.Uint("task_run_id", taskRunID),
			zap.Error(err))
	}
}

// recordExportFileListResultWithDB 使用指定连接追加文件列表导出结果事件，在事件元数据中保存文件标识、名称和大小。
func recordExportFileListResultWithDB(ctx context.Context, db *gorm.DB, taskRunID uint, uploadFile *model.UploadFiles, fileName string) error {
	if taskRunID == 0 || uploadFile == nil || db == nil {
		return nil
	}
	meta, err := json.Marshal(map[string]any{
		"file_id":   uploadFile.ID,
		"file_name": fileName,
		"file_size": uploadFile.Size,
		"file_uuid": uploadFile.UUID,
	})
	if err != nil {
		return err
	}
	return db.WithContext(ctx).Create(&model.TaskRunEvent{
		RunID:     taskRunID,
		EventType: exportFileListResultType,
		Message:   "export file generated",
		Meta:      string(meta),
	}).Error
}
