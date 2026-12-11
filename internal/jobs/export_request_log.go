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
	auditsvc "github.com/wannanbigpig/gin-layout/internal/service/audit"
	"github.com/wannanbigpig/gin-layout/internal/service/notification"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

const (
	// 标识导出请求日志的异步任务。
	TypeExportRequestLog = "export:request-log"
	// 请求日志导出投递到共用的导出队列。
	ExportRequestLogQueue = ExportQueueName
	// 请求日志导出写入任务执行事件的结果类型。
	exportRequestLogResultType = model.TaskEventResult
)

// ExportRequestLogPayload 表示异步导出请求日志任务 payload。
type ExportRequestLogPayload struct {
	// 面向用户的导出记录标识。
	PublicID string `json:"public_id"`
	// 1=仅导出带有效变更明细的日志，0=不限。
	HasChangeDiff uint8 `json:"has_change_diff"`
	// 任务中心本次执行记录的 ID。
	TaskRunID uint `json:"task_run_id"`
	// 发起导出并接收结果通知的管理员 ID。
	TriggerUserID uint `json:"trigger_user_id"`
	// 按审计请求标识筛选。
	RequestID string `json:"request_id"`
	// 按发起原操作的管理员 ID 筛选。
	OperatorID uint `json:"operator_id"`
	// 按发起原操作的账号筛选。
	OperatorAccount string `json:"operator_account"`
	// 结果筛选，0=成功，1=所有非零操作结果（含未包装响应的 HTTP 错误），nil=不限。
	OperationStatus *int `json:"operation_status"`
	// 风险筛选，0=普通，1=高风险，nil=不限。
	IsHighRisk *uint8 `json:"is_high_risk"`
	// 协议筛选，1=普通 HTTP 请求，2=WebSocket 连接。
	RequestKind uint8 `json:"request_kind"`
	// 耗时口径筛选，1=请求处理，2=连接存续，4=无耗时。
	ExecutionTimeScope uint8 `json:"execution_time_scope"`
	// 按原请求的 HTTP 方法筛选。
	Method string `json:"method"`
	// 按被访问的接口路径筛选。
	BaseURL string `json:"base_url"`
	// 按审计操作名称筛选。
	OperationName string `json:"operation_name"`
	// 按原请求的客户端 IP 筛选。
	IP string `json:"ip"`
	// 日志创建时间的筛选下界。
	StartTime string `json:"start_time"`
	// 日志创建时间的筛选上界。
	EndTime string `json:"end_time"`
	// 本次导出的最大记录数。
	Limit int `json:"limit"`
}

// handleExportRequestLog 处理异步导出请求日志任务。
// 任务状态生命周期由 worker 中间件管理（pending -> running -> success/failed），
// handler 只负责业务逻辑和写入结果。
func handleExportRequestLog(ctx context.Context, payload ExportRequestLogPayload) error {
	exportService := service.NewExportCenterService()
	completed, claimed, err := beginExportExecution(ctx, exportService, payload.TaskRunID)
	if err != nil {
		return err
	}
	if !claimed {
		notifyExportSuccess(ctx, completed)
		return nil
	}

	params := &form.RequestLogExport{
		HasChangeDiff:      payload.HasChangeDiff,
		RequestID:          payload.RequestID,
		OperatorID:         payload.OperatorID,
		OperatorAccount:    payload.OperatorAccount,
		OperationStatus:    payload.OperationStatus,
		IsHighRisk:         payload.IsHighRisk,
		RequestKind:        payload.RequestKind,
		ExecutionTimeScope: payload.ExecutionTimeScope,
		Method:             payload.Method,
		BaseURL:            payload.BaseURL,
		OperationName:      payload.OperationName,
		IP:                 payload.IP,
		StartTime:          payload.StartTime,
		EndTime:            payload.EndTime,
		Limit:              payload.Limit,
	}

	// 使用 io.Pipe 将 StreamExportCSV 的 writer 端与 CreateFromReader 的 reader 端串接，
	// 避免在内存中一次性持有完整 CSV：内存峰值 ≈ batch × 单行大小，而不是导出行数 × 单行大小。
	pipeReader, pipeWriter := io.Pipe()
	progressStarted := false
	notifier := notification.NewService()
	// fileName 在主 goroutine 内完成生成，作为 OriginName 传给 CreateFromReader，避免
	// 与 StreamExportCSV 返回值产生跨 goroutine 共享写。
	fileName := "request_logs_" + time.Now().Format("20060102150405") + ".csv"

	// writer 协程：流式生成 CSV，结束时通过 CloseWithError 将错误传递给 reader 端，
	// 这样下游 CreateFromReader 在读取过程中能立刻拿到原始错误而不是 io.EOF。
	streamErrCh := make(chan error, 1)
	go func() {
		_, err := auditsvc.StreamExportCSV(ctx, params, pipeWriter, func(processed, total int) error {
			err := updateExportProgress(ctx, exportService, notifier,
				payload.TriggerUserID, model.ExportSceneRequestLog, completed.PublicID, payload.TaskRunID,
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

	fileService := service.NewFileResourceService()
	uploadFile, err := fileService.CreateFromReader(ctx, service.ServerGeneratedFileInput{
		UID:         payload.TriggerUserID,
		OriginName:  fileName,
		MimeType:    "text/csv; charset=utf-8",
		IsPublic:    0,
		UploadScene: service.ExportUploadScene,
		Reader:      pipeReader,
	})
	// reader 端关闭：成功路径下 io.Copy 已读到 EOF，Close 是幂等收尾；
	// 失败路径下 CloseWithError 会让仍在写入的 writer 收到 ErrClosedPipe 并退出，
	// 避免 writer 协程永久阻塞在 Write 上。
	if err != nil {
		_ = pipeReader.CloseWithError(err)
	} else {
		_ = pipeReader.Close()
	}
	// 等待 writer 协程结束并采集其错误：writer 端错误优先级最高，因为 reader 看到的
	// 可能是被 CloseWithError 注入的同一错误，也可能是 EOF。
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
		recordExportRequestLogResult(ctx, payload.TaskRunID, winnerFile, completed.FileName)
	}
	notifyExportSuccess(ctx, completed)

	return nil
}

// recordExportRequestLogResult 为本次任务执行追加请求日志导出结果事件。
func recordExportRequestLogResult(ctx context.Context, taskRunID uint, uploadFile *model.UploadFiles, fileName string) {
	if taskRunID == 0 || uploadFile == nil {
		return
	}
	db, err := model.GetDB()
	if err != nil {
		log.Error("Export request log: get db for result event failed",
			zap.Uint("task_run_id", taskRunID),
			zap.Error(err))
		return
	}
	if err := recordExportRequestLogResultWithDB(ctx, db, taskRunID, uploadFile, fileName); err != nil {
		log.Error("Export request log: write result event failed",
			zap.Uint("task_run_id", taskRunID),
			zap.Error(err))
	}
}

// recordExportRequestLogResultWithDB 使用指定连接追加请求日志导出结果事件，在事件元数据中保存文件标识、名称和大小。
func recordExportRequestLogResultWithDB(ctx context.Context, db *gorm.DB, taskRunID uint, uploadFile *model.UploadFiles, fileName string) error {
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
		EventType: exportRequestLogResultType,
		Message:   "export file generated",
		Meta:      string(meta),
	}).Error
}
