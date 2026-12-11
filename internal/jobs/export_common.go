package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/notification"
)

const (
	// 指定异步导出任务共用的逻辑队列。
	ExportQueueName = "export"
)

// ErrExportExecutionInProgress 表示本次投递未取得导出执行权，且没有可复用的成功结果。
var ErrExportExecutionInProgress = errors.New("export execution is already in progress")

// exportRecordLifecycle 定义导出执行权认领、重试和最终结果提交的持久化边界。
type exportRecordLifecycle interface {
	// ClaimExecution 用执行令牌认领导出任务，返回当前记录以及本次是否取得执行权。
	ClaimExecution(context.Context, uint, string, ...string) (*model.SysExportRecord, bool, error)
	// CommitSuccess 提交导出文件信息，返回最终记录以及本次结果是否被采用。
	CommitSuccess(context.Context, uint, service.ExportRecordSuccessInput) (*model.SysExportRecord, bool, error)
	// CompletedRecordForTaskRun 查找可供重复投递复用的成功结果，未找到时返回 nil。
	CompletedRecordForTaskRun(context.Context, uint) (*model.SysExportRecord, error)
	// MarkFailed 记录最终失败原因，提供令牌时只结束与该令牌匹配的执行。
	MarkFailed(context.Context, uint, uint8, error, ...string) error
	// MarkRetrying 记录本次失败并将导出置为待重试状态。
	MarkRetrying(context.Context, uint, error, ...string) error
}

// generatedExportFileCleaner 清理竞争提交中未被最终导出记录采用的文件。
type generatedExportFileCleaner interface {
	// Destroy 按文件 ID 清理未被最终导出结果采用的文件。
	Destroy(uint) error
}

// exportRecordUploadFile 从已完成的导出记录还原通知所需的文件信息。
func exportRecordUploadFile(record *model.SysExportRecord) *model.UploadFiles {
	if record == nil || record.FileID == 0 {
		return nil
	}
	file := model.NewUploadFiles()
	file.ID = record.FileID
	file.UUID = record.FileUUID
	file.OriginName = record.FileName
	file.Size = uint(record.FileSize)
	return file
}

// shouldFinalizeExportFailure 根据队列上下文中的重试次数，判断本次失败是否需要标记为最终失败。
func shouldFinalizeExportFailure(ctx context.Context) bool {
	retryCount, retryOK := asynq.GetRetryCount(ctx)
	maxRetry, maxRetryOK := asynq.GetMaxRetry(ctx)
	return isFinalExportAttempt(retryCount, maxRetry, retryOK && maxRetryOK)
}

// isFinalExportAttempt 判断重试次数是否已达上限，缺少重试信息时按最后一次执行处理。
func isFinalExportAttempt(retryCount, maxRetry int, hasRetryMetadata bool) bool {
	if !hasRetryMetadata {
		return true
	}
	return retryCount >= maxRetry
}

// beginExportExecution 为本次投递尝试取得导出执行权，并返回关联记录和认领结果。
func beginExportExecution(ctx context.Context, lifecycle exportRecordLifecycle, taskRunID uint) (*model.SysExportRecord, bool, error) {
	executionToken := ExportExecutionToken(ctx, taskRunID)
	var previousTokens []string
	if taskID, ok := asynq.GetTaskID(ctx); ok && taskID != "" {
		if retryCount, ok := asynq.GetRetryCount(ctx); ok && retryCount > 0 {
			// 只有后续投递能接管同一队列任务已经结束的尝试。
			for attempt := 1; attempt <= retryCount; attempt++ {
				previousTokens = append(previousTokens, fmt.Sprintf("%s:attempt:%d", taskID, attempt))
			}
		}
	}
	record, claimed, err := lifecycle.ClaimExecution(ctx, taskRunID, executionToken, previousTokens...)
	if err != nil || claimed {
		return record, claimed, err
	}
	if record != nil && record.Status == model.TaskRunStatusSuccess {
		return record, false, nil
	}
	status := "missing"
	if record != nil {
		status = fmt.Sprint(record.Status)
	}
	return record, false, fmt.Errorf("%w: task_run_id=%d status=%s", ErrExportExecutionInProgress, taskRunID, status)
}

// ExportExecutionToken 标识单次尝试，阻止超时执行的迟到收尾覆盖下一次重试。
func ExportExecutionToken(ctx context.Context, taskRunID uint) string {
	taskID, ok := asynq.GetTaskID(ctx)
	if !ok || taskID == "" {
		return fmt.Sprintf("direct:%d", taskRunID)
	}
	retryCount, _ := asynq.GetRetryCount(ctx)
	return fmt.Sprintf("%s:attempt:%d", taskID, retryCount+1)
}

// finishExportAttemptFailure 按剩余重试机会将导出标记为待重试或最终失败，并保留原执行错误。
func finishExportAttemptFailure(ctx context.Context, lifecycle exportRecordLifecycle, taskRunID uint, taskErr error) error {
	var stateErr error
	executionToken := ExportExecutionToken(ctx, taskRunID)
	if shouldFinalizeExportFailure(ctx) {
		stateErr = lifecycle.MarkFailed(ctx, taskRunID, model.TaskResultStatus(taskErr), taskErr, executionToken)
	} else {
		stateErr = lifecycle.MarkRetrying(ctx, taskRunID, taskErr, executionToken)
	}
	return errors.Join(taskErr, stateErr)
}

// commitGeneratedExport 提交生成文件的导出结果，并清理未被最终记录采用的文件。
func commitGeneratedExport(
	ctx context.Context,
	lifecycle exportRecordLifecycle,
	cleaner generatedExportFileCleaner,
	taskRunID uint,
	input service.ExportRecordSuccessInput,
) (*model.SysExportRecord, bool, error) {
	input.ExecutionToken = ExportExecutionToken(ctx, taskRunID)
	record, committed, err := lifecycle.CommitSuccess(ctx, taskRunID, input)
	if err != nil {
		if input.File == nil || input.File.ID == 0 {
			return record, false, err
		}
		completed, lookupErr := lifecycle.CompletedRecordForTaskRun(ctx, taskRunID)
		if lookupErr != nil {
			// 提交结果无法确认时保留文件，避免把已写入导出记录的文件误删。
			log.Error("Export commit result lookup failed; generated file cleanup skipped",
				zap.Uint("task_run_id", taskRunID),
				zap.Uint("file_id", input.File.ID),
				zap.Error(lookupErr))
			return record, false, err
		}
		if completed != nil && completed.FileID == input.File.ID {
			return completed, false, err
		}
		cleanupGeneratedExportFile(cleaner, taskRunID, input.File.ID, exportRecordFileID(completed), "commit failure")
		return record, false, err
	}
	if committed || input.File == nil || input.File.ID == 0 || record == nil || record.FileID == input.File.ID {
		return record, committed, nil
	}
	// 另一次投递已经提交结果，只清理本次生成且未被导出记录引用的文件。
	cleanupGeneratedExportFile(cleaner, taskRunID, input.File.ID, record.FileID, "duplicate result")
	return record, false, nil
}

// notifyExportSuccess 按已提交的导出记录发送成功通知，队列执行期限不再影响完成消息。
func notifyExportSuccess(ctx context.Context, record *model.SysExportRecord) {
	notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, err := notification.NewService().NotifyExportResult(notifyCtx, notification.ExportResultInput{
		UserID: record.TriggerUserID, PublicID: record.PublicID, Scene: record.Scene,
		Status: model.TaskRunStatusSuccess, TaskRunID: record.TaskRunID,
	})
	if err != nil {
		log.Error("Notify export success failed", zap.Uint("task_run_id", record.TaskRunID), zap.Error(err))
	}
}

// exportRecordFileID 返回导出记录关联的文件 ID，缺少记录时返回零。
func exportRecordFileID(record *model.SysExportRecord) uint {
	if record == nil {
		return 0
	}
	return record.FileID
}

// updateExportProgress 更新导出的处理计数和进度，并向触发用户发送进度事件。
func updateExportProgress(
	ctx context.Context,
	exportService *service.ExportCenterService,
	notifier *notification.Service,
	userID uint,
	scene uint8,
	publicID string,
	taskRunID uint,
	processedCount uint64,
	totalCount uint64,
	started bool,
) error {
	var err error
	executionToken := ExportExecutionToken(ctx, taskRunID)
	if !started {
		err = exportService.MarkRunningWithTotal(ctx, taskRunID, totalCount, executionToken)
	} else {
		err = exportService.UpdateProgress(ctx, taskRunID, processedCount, totalCount, executionToken)
	}
	if err != nil {
		return err
	}

	normalizedProcessed, totalCount, progress := service.NormalizeExportProgressCounts(processedCount, totalCount)
	notifier.PublishExportProgress(ctx, notification.ExportProgressInput{
		UserID:         userID,
		Scene:          scene,
		PublicID:       publicID,
		Status:         model.TaskRunStatusRunning,
		Progress:       progress,
		ProcessedCount: normalizedProcessed,
		TotalCount:     totalCount,
	})
	return nil
}

// cleanupGeneratedExportFile 尝试销毁未采用的导出文件，并记录清理失败的原因。
func cleanupGeneratedExportFile(cleaner generatedExportFileCleaner, taskRunID, fileID, winnerFileID uint, reason string) {
	if cleanupErr := cleaner.Destroy(fileID); cleanupErr != nil {
		// 导出文件自带 expires_at；即时清理失败时保留记录，后续过期清理任务会重试。
		log.Error("Export generated file cleanup failed",
			zap.Uint("task_run_id", taskRunID),
			zap.Uint("file_id", fileID),
			zap.Uint("winner_file_id", winnerFileID),
			zap.String("reason", reason),
			zap.Error(cleanupErr))
	}
}
