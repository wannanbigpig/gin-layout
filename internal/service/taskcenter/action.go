package taskcenter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/data"
	taskcron "github.com/wannanbigpig/gin-layout/internal/cron"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/cronexpr"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	baseservice "github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
	"github.com/wannanbigpig/gin-layout/internal/taskoutbox"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// loadTaskRunByID 按执行记录 ID 读取任务运行信息，供重试和取消操作使用。
var loadTaskRunByID = func(runID uint) (*model.TaskRun, error) {
	runModel := model.NewTaskRun()
	if err := runModel.GetById(runID); err != nil {
		return nil, err
	}
	return runModel, nil
}

// loadTaskDefinitionByCode 按任务编码读取未删除的任务定义。
var loadTaskDefinitionByCode = func(taskCode string) (*model.TaskDefinition, error) {
	definition := model.NewTaskDefinition()
	if err := definition.GetDetail("code = ? AND deleted_at = 0", taskCode); err != nil {
		return nil, err
	}
	return definition, nil
}

// executeCronHandler 将手动触发或重试的定时任务交给已注册的处理器执行。
var executeCronHandler = func(ctx context.Context, handler string, payload map[string]any) error {
	return taskcron.ExecuteHandler(ctx, handler, payload)
}

// notifyTaskDefinitionChanged 在运行配置更新后发布任务定义变更通知，供调度进程刷新。
var notifyTaskDefinitionChanged = NotifyTaskDefinitionChanged

// taskLockReleaseTimeout 限制任务操作完成后释放互斥锁的等待时间。
const taskLockReleaseTimeout = 3 * time.Second

// taskLock 表示任务中心持有的互斥锁，操作结束后由持有方释放。
type taskLock interface {
	// Release 释放本次任务操作持有的锁。
	Release(context.Context) error
}

// acquireTaskLock 获取高风险任务分布式锁。Redis 不可用时 fail-closed（拒绝执行）。
var acquireTaskLock = func(ctx context.Context, taskCode string) (taskLock, error) {
	client := data.RedisClient()
	if client == nil {
		return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "Redis 不可用，无法获取高危任务锁")
	}
	lock := NewTaskLock(client, taskCode)
	if err := lock.Acquire(ctx); err != nil {
		if errors.Is(err, ErrTaskLockHeld) {
			return nil, e.NewBusinessError(e.InvalidParameter, "该高危任务正在其他实例执行中，请稍后重试")
		}
		return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "Redis 不可用，无法获取高危任务锁")
	}
	return lock, nil
}

// releaseTaskLock 为释放任务锁单独设置超时，即使原请求已取消也执行释放。
func releaseTaskLock(ctx context.Context, lock taskLock, taskCode string) {
	if ctx == nil {
		ctx = context.Background()
	}
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), taskLockReleaseTimeout)
	defer cancel()
	if err := lock.Release(releaseCtx); err != nil {
		log.Logger.Error("高危任务释放分布式锁失败",
			zap.String("task_code", taskCode),
			zap.Error(err))
	}
}

// exportTaskService 提供任务触发、重试和取消所需的导出记录操作。
type exportTaskService interface {
	// CreateRecordForTask 为导出任务建立导出记录，布尔值表示任务编码是否属于支持的导出场景。
	CreateRecordForTask(ctx context.Context, input baseservice.ExportTaskBootstrapInput) (*model.SysExportRecord, bool, error)
	// HasRecordForTaskRun 检查指定任务执行是否已关联导出记录。
	HasRecordForTaskRun(ctx context.Context, taskRunID uint) (bool, error)
	// ReassignTaskRun 将导出记录重新关联到新执行并重置为待处理，返回是否更新了记录。
	ReassignTaskRun(ctx context.Context, oldTaskRunID, newTaskRunID uint, queueName string) (bool, error)
	// MarkFailed 记录导出失败原因，可传执行令牌限定允许更新的执行。
	MarkFailed(ctx context.Context, taskRunID uint, status uint8, taskErr error, executionTokens ...string) error
}

// newExportTaskService 创建导出服务，供任务重试和取消时同步关联的导出记录。
var newExportTaskService = func() exportTaskService {
	return baseservice.NewExportCenterService()
}

// TriggerTask 手动触发任务（支持 async 与 cron）。
func (s *TaskCenterService) TriggerTask(ctx context.Context, params *form.TaskTriggerForm, triggerUserID uint, triggerAccount string) (map[string]any, error) {
	taskCode := strings.TrimSpace(params.TaskCode)
	if taskCode == "" {
		return nil, e.NewBusinessError(e.InvalidParameter, "task_code 不能为空")
	}

	definition, err := loadTaskDefinitionByCode(taskCode)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, e.NewBusinessError(e.ServerErr, "读取任务定义失败")
	}
	if definition.Status != 1 {
		return nil, e.NewBusinessError(e.InvalidParameter, "任务已停用，无法触发")
	}
	if _, registered := taskkit.Async(taskCode); definition.AllowManual != 1 || IsExportTaskCode(taskCode) || registered {
		return nil, e.NewBusinessError(e.InvalidParameter, "任务不允许手动触发")
	}
	if definition.IsHighRisk == model.TaskHighRisk && strings.TrimSpace(params.Confirm) == "" {
		return nil, e.NewBusinessError(e.InvalidParameter, "高危任务触发需要确认")
	}

	switch definition.Kind {
	case model.TaskKindAsync:
		return s.triggerAsyncTask(ctx, definition, params, triggerUserID, triggerAccount)
	case model.TaskKindCron:
		return s.triggerCronTask(ctx, definition, params, triggerUserID, triggerAccount)
	default:
		return nil, e.NewBusinessError(e.InvalidParameter, "当前任务类型不支持手动触发")
	}
}

// UpdateTaskRecordPolicy 更新任务成功明细记录策略。
func (s *TaskCenterService) UpdateTaskRecordPolicy(ctx context.Context, params *form.TaskRecordPolicyForm) (any, error) {
	taskCode := strings.TrimSpace(params.TaskCode)
	if taskCode == "" {
		return nil, e.NewBusinessError(e.InvalidParameter, "task_code 不能为空")
	}
	if params.RecordDetailOnFailure == 0 {
		return nil, e.NewBusinessError(e.InvalidParameter, "失败类结果必须记录明细")
	}

	definition, err := loadTaskDefinitionByCode(taskCode)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, e.NewBusinessError(e.ServerErr, "读取任务定义失败")
	}

	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	updates := map[string]any{
		"record_success_mode":             params.RecordSuccessMode,
		"record_success_rate":             params.RecordSuccessRate,
		"record_success_interval_seconds": params.RecordSuccessIntervalSeconds,
		"record_detail_on_manual":         params.RecordDetailOnManual,
		"record_detail_on_failure":        params.RecordDetailOnFailure,
	}
	if err := db.WithContext(ctx).Model(&model.TaskDefinition{}).
		Where("code = ? AND deleted_at = 0", taskCode).
		Updates(updates).Error; err != nil {
		return nil, err
	}
	definition.RecordSuccessMode = params.RecordSuccessMode
	definition.RecordSuccessRate = params.RecordSuccessRate
	definition.RecordSuccessIntervalSeconds = params.RecordSuccessIntervalSeconds
	definition.RecordDetailOnManual = params.RecordDetailOnManual
	definition.RecordDetailOnFailure = params.RecordDetailOnFailure
	return resources.NewTaskDefinitionTransformer().ToStruct(definition), nil
}

// UpdateTaskOperationConfig 更新任务启停、手动触发/重试开关和 cron 调度表达式。
func (s *TaskCenterService) UpdateTaskOperationConfig(ctx context.Context, params *form.TaskOperationConfigForm) (any, error) {
	taskCode := strings.TrimSpace(params.TaskCode)
	if taskCode == "" {
		return nil, e.NewBusinessError(e.InvalidParameter, "task_code 不能为空")
	}

	definition, err := loadTaskDefinitionByCode(taskCode)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, e.NewBusinessError(e.ServerErr, "读取任务定义失败")
	}

	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	if IsExportTaskCode(taskCode) && params.AllowManual == model.TaskManualAllowed {
		return nil, e.NewBusinessError(e.InvalidParameter, "请从对应业务页面发起导出")
	}
	if _, ok := taskkit.Async(taskCode); ok && params.AllowManual == model.TaskManualAllowed {
		return nil, e.NewBusinessError(e.InvalidParameter, "请从对应业务页面提交任务")
	}
	updates := map[string]any{
		"status":       params.Status,
		"allow_manual": params.AllowManual,
		"allow_retry":  params.AllowRetry,
	}
	cronSpec := strings.TrimSpace(params.CronSpec)
	if definition.Kind == model.TaskKindCron {
		if definition.IsHighRisk == model.TaskHighRisk && params.AllowRetry == model.TaskRetryAllowed {
			return nil, e.NewBusinessError(e.InvalidParameter, "高危定时任务请使用手动触发并确认")
		}
		if cronSpec == "" {
			cronSpec = strings.TrimSpace(definition.CronSpec)
		}
		if cronSpec == "" {
			return nil, e.NewBusinessError(e.InvalidParameter, "cron_spec 不能为空")
		}
		if err := cronexpr.Validate(cronSpec); err != nil {
			return nil, e.NewBusinessError(e.InvalidParameter, "cron_spec 不是合法 Cron 表达式")
		}
		updates["cron_spec"] = cronSpec
	}
	if err := db.WithContext(ctx).Model(&model.TaskDefinition{}).
		Where("code = ? AND deleted_at = 0", taskCode).
		Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := notifyTaskDefinitionChanged(taskCode); err != nil {
		log.Logger.Warn("发布任务定义变更通知失败",
			zap.String("task_code", taskCode),
			zap.Error(err))
	}
	definition.Status = params.Status
	definition.AllowManual = params.AllowManual
	definition.AllowRetry = params.AllowRetry
	if definition.Kind == model.TaskKindCron {
		definition.CronSpec = cronSpec
	}
	return resources.NewTaskDefinitionTransformer().ToStruct(definition), nil
}

// triggerAsyncTask 手动触发异步任务，确定目标队列并记录本次执行。
func (s *TaskCenterService) triggerAsyncTask(ctx context.Context, definition *model.TaskDefinition, params *form.TaskTriggerForm, triggerUserID uint, triggerAccount string) (map[string]any, error) {
	queueName := strings.TrimSpace(params.Queue)
	if queueName == "" {
		queueName = strings.TrimSpace(definition.Queue)
	}
	if queueName == "" {
		queueName = queue.DefaultQueue
	}
	taskID := strings.TrimSpace(params.TaskID)
	if taskkit.Managed(taskID) {
		return nil, e.NewBusinessError(e.InvalidParameter, "任务 ID 使用了保留前缀")
	}
	if taskID == "" {
		taskID = "manual:" + uuid.New().String()
	}

	payload := map[string]any{}
	if params.Payload != nil {
		payload = params.Payload
	}
	rawPayload, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return nil, e.NewBusinessError(e.InvalidParameter, "payload 不是合法 JSON 对象")
	}

	recorder := NewRunRecorder()
	run, err := recorder.Enqueue(ctx, RunStart{
		TaskCode:       definition.Code,
		Kind:           definition.Kind,
		Source:         model.TaskSourceManual,
		SourceID:       taskID,
		Queue:          queueName,
		Payload:        rawPayload,
		TriggerUserID:  triggerUserID,
		TriggerAccount: triggerAccount,
		TriggerConfirm: strings.TrimSpace(params.Confirm),
		TriggerReason:  strings.TrimSpace(params.Reason),
	})
	if err != nil {
		return nil, err
	}

	jobInfo, publishErr := queue.PublishJSON(ctx, definition.Code, queueName, payload, queue.WithTaskID(taskID))
	if publishErr != nil {
		finishErr := recorder.Finish(ctx, run, RunFinish{
			Status: model.TaskRunStatusFailed,
			Error:  publishErr,
		})
		if finishErr != nil {
			log.Logger.Warn("手动触发任务失败后更新执行记录失败",
				zap.Uint("run_id", run.ID),
				zap.Error(finishErr))
		}
		if errors.Is(publishErr, queue.ErrPublisherUnavailable) {
			return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "队列未启用或未就绪")
		}
		return nil, e.NewBusinessError(e.ServerErr, "任务触发失败")
	}

	return map[string]any{
		"run_id":  run.ID,
		"task_id": jobInfo.ID,
		"queue":   jobInfo.Queue,
		"type":    jobInfo.Type,
	}, nil
}

// triggerCronTask 按任务定义调用定时任务处理器，并记录手动触发的执行结果。
func (s *TaskCenterService) triggerCronTask(ctx context.Context, definition *model.TaskDefinition, params *form.TaskTriggerForm, triggerUserID uint, triggerAccount string) (map[string]any, error) {
	if strings.TrimSpace(definition.Handler) == "" {
		return nil, e.NewBusinessError(e.InvalidParameter, "cron 任务处理器未配置")
	}

	taskID := strings.TrimSpace(params.TaskID)
	if taskID == "" {
		taskID = "manual:" + uuid.New().String()
	}

	payload := map[string]any{}
	if params.Payload != nil {
		payload = params.Payload
	}
	rawPayload, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return nil, e.NewBusinessError(e.InvalidParameter, "payload 不是合法 JSON 对象")
	}

	// 高危 cron 任务需要获取分布式锁，防止多实例并发执行。
	if definition.IsHighRisk == model.TaskHighRisk {
		lock, lockErr := acquireTaskLock(ctx, definition.Code)
		if lockErr != nil {
			return nil, lockErr
		}
		defer releaseTaskLock(ctx, lock, definition.Code)
	}

	run, err := NewRunRecorder().Start(ctx, RunStart{
		TaskCode:       definition.Code,
		Kind:           model.TaskKindCron,
		Source:         model.TaskSourceManual,
		SourceID:       taskID,
		CronSpec:       definition.CronSpec,
		Payload:        rawPayload,
		TriggerUserID:  triggerUserID,
		TriggerAccount: triggerAccount,
		TriggerConfirm: strings.TrimSpace(params.Confirm),
		TriggerReason:  strings.TrimSpace(params.Reason),
	})
	if err != nil {
		return nil, err
	}

	stats, execErr := s.RunCron(ctx, run, func(ctx context.Context) error { return executeCronHandler(ctx, definition.Handler, payload) })
	if finishErr := NewRunRecorder().Finish(ctx, run, RunFinish{Error: execErr, Dispatch: stats}); finishErr != nil {
		log.Logger.Warn("手动触发 cron 任务后更新执行记录失败",
			zap.Uint("run_id", run.ID),
			zap.String("task_code", definition.Code),
			zap.Error(finishErr))
		return nil, e.NewBusinessError(e.ServerErr, "任务触发后更新执行记录失败")
	}

	if taskkit.IsDispatchCron(definition.Code) && errors.Is(execErr, queue.ErrPublisherUnavailable) {
		return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "队列未启用或未就绪")
	}
	if execErr != nil {
		return nil, e.NewBusinessError(e.ServerErr, "任务触发失败")
	}

	return map[string]any{
		"run_id":  run.ID,
		"task_id": taskID,
		"queue":   "",
		"type":    definition.Code,
	}, nil
}

// RetryTask 重试失败类任务，重试时会创建一条新的执行记录并挂到同一重试链路下。
func (s *TaskCenterService) RetryTask(ctx context.Context, runID uint, triggerUserID uint, triggerAccount string) (map[string]any, error) {
	runModel, err := loadTaskRunByID(runID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	if runModel == nil || runModel.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	if !model.IsFailedTaskStatus(runModel.Status) {
		return nil, e.NewBusinessError(e.InvalidParameter, "仅失败、超时或中断任务允许重试")
	}
	if strings.TrimSpace(runModel.TaskCode) == "" {
		return nil, e.NewBusinessError(e.InvalidParameter, "任务编码为空，无法重试")
	}

	// 校验当前任务定义是否允许重试。
	definition, err := loadTaskDefinitionByCode(runModel.TaskCode)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound, "任务定义不存在")
		}
		return nil, e.NewBusinessError(e.ServerErr, "读取任务定义失败")
	}
	if definition.Status != 1 {
		return nil, e.NewBusinessError(e.InvalidParameter, "任务已停用，无法重试")
	}
	if definition.AllowRetry != 1 {
		return nil, e.NewBusinessError(e.InvalidParameter, "任务不允许重试")
	}
	if definition.Kind != runModel.Kind {
		return nil, e.NewBusinessError(e.InvalidParameter, "任务类型与当前定义不一致，无法重试")
	}
	if definition.Kind == model.TaskKindCron {
		if definition.IsHighRisk == model.TaskHighRisk {
			return nil, e.NewBusinessError(e.InvalidParameter, "高危定时任务请使用手动触发并确认")
		}
		if strings.TrimSpace(definition.Handler) == "" {
			return nil, e.NewBusinessError(e.InvalidParameter, "cron 任务处理器未配置")
		}
	}
	rootRunID := retryRootRunID(runModel)

	payloadAny := map[string]any{}
	if strings.TrimSpace(runModel.Payload) != "" {
		decoder := json.NewDecoder(strings.NewReader(runModel.Payload))
		if runModel.Kind == model.TaskKindAsync {
			decoder.UseNumber()
		}
		if !json.Valid([]byte(runModel.Payload)) || decoder.Decode(&payloadAny) != nil || payloadAny == nil {
			return nil, e.NewBusinessError(e.InvalidParameter, "任务 payload 非法，无法重试")
		}
	}

	queueName := strings.TrimSpace(runModel.Queue)
	if runModel.Kind == model.TaskKindCron {
		queueName = ""
	} else if queueName == "" {
		queueName = queue.DefaultQueue
	}
	rawPayload, _ := json.Marshal(payloadAny)

	exportService := newExportTaskService()
	shouldUpdateExportRecord := IsExportTaskCode(runModel.TaskCode)
	if shouldUpdateExportRecord {
		exists, err := exportService.HasRecordForTaskRun(ctx, runModel.ID)
		if err != nil {
			if errors.Is(err, baseservice.ErrExportRecordTableMissing) {
				return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "导出记录表未初始化")
			}
			return nil, err
		}
		if !exists {
			return nil, e.NewBusinessError(e.NotFound, "导出记录不存在，无法重试")
		}
	}

	retryRun, retrySeq, taskID, err := s.enqueueRetryRunWithChainGuard(ctx, runModel, definition, rootRunID, queueName, rawPayload, triggerUserID, triggerAccount)
	if err != nil {
		return nil, err
	}
	if definition.Kind == model.TaskKindCron {
		return s.retryCronTask(ctx, definition, runModel, retryRun, retrySeq, taskID, payloadAny, triggerUserID, triggerAccount)
	}

	if taskkit.Managed(taskID) {
		return map[string]any{"run_id": retryRun.ID, "task_id": taskID, "queue": queueName, "type": runModel.TaskCode,
			"retry_from_run": runModel.ID, "retry_root_run": rootRunID, "retry_seq": retrySeq, "dispatch_status": retryRun.DispatchStatus}, nil
	}

	if shouldUpdateExportRecord {
		reassigned, err := exportService.ReassignTaskRun(ctx, runModel.ID, retryRun.ID, queueName)
		if err != nil {
			_ = NewRunRecorder().Finish(ctx, retryRun, RunFinish{
				Status: model.TaskRunStatusFailed,
				Error:  err,
			})
			if errors.Is(err, baseservice.ErrExportRecordTableMissing) {
				return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "导出记录表未初始化")
			}
			return nil, err
		}
		if !reassigned {
			reassignErr := e.NewBusinessError(e.NotFound, "导出记录不存在，无法重试")
			_ = NewRunRecorder().Finish(ctx, retryRun, RunFinish{
				Status: model.TaskRunStatusFailed,
				Error:  reassignErr,
			})
			return nil, reassignErr
		}
		payloadAny["task_run_id"] = retryRun.ID
	}

	options := []queue.JobOption{queue.WithTaskID(taskID)}
	if shouldUpdateExportRecord {
		options = queue.ExportJobOptions(taskID)
	} else if runModel.MaxRetry > 0 {
		options = append(options, queue.WithMaxRetry(runModel.MaxRetry))
	}
	jobInfo, publishErr := queue.PublishJSON(ctx, runModel.TaskCode, queueName, payloadAny, options...)
	if publishErr != nil {
		finishErr := NewRunRecorder().Finish(ctx, retryRun, RunFinish{
			Status: model.TaskRunStatusFailed,
			Error:  publishErr,
		})
		if finishErr != nil {
			log.Logger.Warn("重试任务发布失败后更新执行记录失败",
				zap.Uint("run_id", retryRun.ID),
				zap.Error(finishErr))
		}
		if shouldUpdateExportRecord {
			_ = exportService.MarkFailed(ctx, retryRun.ID, model.TaskRunStatusFailed, publishErr)
		}
		if errors.Is(publishErr, queue.ErrPublisherUnavailable) {
			return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "队列未启用或未就绪")
		}
		return nil, e.NewBusinessError(e.ServerErr, "任务重试失败")
	}

	return map[string]any{
		"run_id":         retryRun.ID,
		"task_id":        jobInfo.ID,
		"queue":          jobInfo.Queue,
		"type":           jobInfo.Type,
		"retry_from_run": runModel.ID,
		"retry_root_run": rootRunID,
		"retry_seq":      retrySeq,
	}, nil
}

// retryCronTask 重新执行指定定时任务，将本次运行与原有重试链关联。
func (s *TaskCenterService) retryCronTask(ctx context.Context, definition *model.TaskDefinition, original, queued *model.TaskRun, retrySeq int, taskID string, payload map[string]any, userID uint, account string) (map[string]any, error) {
	recorder := NewRunRecorder()
	run, err := recorder.Start(ctx, RunStart{
		TaskCode:       definition.Code,
		Kind:           model.TaskKindCron,
		Source:         model.TaskSourceManual,
		SourceID:       taskID,
		CronSpec:       definition.CronSpec,
		Attempt:        1,
		MaxRetry:       original.MaxRetry,
		RetryOfRunID:   original.ID,
		RetryRootRunID: retryRootRunID(original),
		RetrySeq:       retrySeq,
		Payload:        []byte(queued.Payload),
		TriggerUserID:  userID,
		TriggerAccount: account,
	})
	if err != nil {
		if finishErr := recorder.Finish(ctx, queued, RunFinish{Error: err}); finishErr != nil {
			log.Logger.Warn("启动 cron 重试失败后更新执行记录失败", zap.Uint("run_id", queued.ID), zap.Error(finishErr))
		}
		return nil, err
	}
	stats, execErr := s.RunCron(ctx, run, func(ctx context.Context) error { return executeCronHandler(ctx, definition.Handler, payload) })
	if finishErr := recorder.Finish(ctx, run, RunFinish{Error: execErr, Dispatch: stats}); finishErr != nil {
		return nil, finishErr
	}
	if taskkit.IsDispatchCron(definition.Code) && errors.Is(execErr, queue.ErrPublisherUnavailable) {
		return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "队列未启用或未就绪")
	}
	if execErr != nil {
		return nil, e.NewBusinessError(e.ServerErr, "任务重试失败")
	}
	return map[string]any{
		"run_id":         run.ID,
		"task_id":        taskID,
		"queue":          "",
		"type":           definition.Code,
		"retry_from_run": original.ID,
		"retry_root_run": retryRootRunID(original),
		"retry_seq":      retrySeq,
	}, nil
}

// enqueueRetryRunWithChainGuard 协调同一重试链上的并发操作，校验后创建排队中的重试记录。
func (s *TaskCenterService) enqueueRetryRunWithChainGuard(ctx context.Context, runModel *model.TaskRun, definition *model.TaskDefinition, rootRunID uint, queueName string, rawPayload []byte, triggerUserID uint, triggerAccount string) (*model.TaskRun, int, string, error) {
	db, dbErr := s.dbOrDefault()
	if dbErr != nil {
		return enqueueRetryRunAfterChainCheck(ctx, nil, NewRunRecorder(), runModel, definition, rootRunID, queueName, rawPayload, triggerUserID, triggerAccount)
	}

	var retryRun *model.TaskRun
	var retrySeq int
	var taskID string
	var item model.TaskOutbox
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked model.TaskRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id").
			Where("id = ?", rootRunID).
			First(&locked).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.NotFound, "重试根记录不存在")
			}
			log.Logger.Warn("锁定任务重试链路失败",
				zap.Uint("run_id", runModel.ID),
				zap.Uint("retry_root_run_id", rootRunID),
				zap.Error(err))
			return e.NewBusinessError(e.ServerErr, "锁定任务重试链路失败")
		}

		var err error
		retryRun, retrySeq, taskID, err = enqueueRetryRunAfterChainCheck(ctx, tx, NewRecorderWithDB(tx), runModel, definition, rootRunID, queueName, rawPayload, triggerUserID, triggerAccount)
		if err == nil && taskkit.Managed(taskID) {
			item, err = bindRetry(ctx, tx, retryRun)
		}
		return err
	})
	if err != nil {
		return nil, 0, "", err
	}
	if item.ID != 0 {
		retryRun.DispatchStatus = dispatchNow(ctx, db, item)
	}
	return retryRun, retrySeq, taskID, nil
}

// enqueueRetryRunAfterChainCheck 读取并检查重试链的当前状态，分配重试序号并记录新运行。
func enqueueRetryRunAfterChainCheck(ctx context.Context, db *gorm.DB, recorder Recorder, runModel *model.TaskRun, definition *model.TaskDefinition, rootRunID uint, queueName string, rawPayload []byte, triggerUserID uint, triggerAccount string) (*model.TaskRun, int, string, error) {
	summary, err := loadTaskRetryChainSummary(ctx, db, rootRunID)
	if err != nil {
		log.Logger.Warn("读取任务重试链路失败",
			zap.Uint("run_id", runModel.ID),
			zap.Uint("retry_root_run_id", rootRunID),
			zap.Error(err))
		return nil, 0, "", e.NewBusinessError(e.ServerErr, "读取任务重试链路失败")
	}
	if canRetry, reason := evaluateTaskRunRetryState(runModel, definition, summary); !canRetry {
		return nil, 0, "", e.NewBusinessError(e.InvalidParameter, reason)
	}
	retrySeq := summary.MaxSeq + 1
	taskID := fmt.Sprintf("retry:%d:%d:%s", rootRunID, retrySeq, uuid.New().String())
	managed := taskkit.Managed(runModel.SourceID)
	if !managed && db != nil && IsExportTaskCode(runModel.TaskCode) {
		managed, err = taskoutbox.Available(db.WithContext(ctx))
		if err != nil {
			return nil, 0, "", err
		}
	}
	if runModel.Kind == model.TaskKindAsync && managed {
		if err := checkDispatchQueue(queueName); err != nil {
			return nil, 0, "", err
		}
		taskID = taskkit.NewTaskID()
	}
	retryRun, err := recorder.Enqueue(ctx, RunStart{
		TaskCode:       runModel.TaskCode,
		Kind:           runModel.Kind,
		Source:         model.TaskSourceManual,
		SourceID:       taskID,
		Queue:          queueName,
		Attempt:        1,
		MaxRetry:       runModel.MaxRetry,
		RetryOfRunID:   runModel.ID,
		RetryRootRunID: rootRunID,
		RetrySeq:       retrySeq,
		Payload:        rawPayload,
		TriggerUserID:  triggerUserID,
		TriggerAccount: triggerAccount,
	})
	if err != nil {
		return nil, 0, "", err
	}
	return retryRun, retrySeq, taskID, nil
}
