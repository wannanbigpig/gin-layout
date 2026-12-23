package taskcenter

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
)

// CancelTask 从任务中心申请取消，遵守业务声明的入口限制。
func (s *TaskCenterService) CancelTask(ctx context.Context, runID, triggerUserID uint, triggerAccount, cancelReason string) (map[string]any, error) {
	return s.cancelTask(ctx, runID, triggerUserID, triggerAccount, cancelReason, false)
}

// CancelBusinessTask 供业务入口在完成鉴权和运行归属校验后调用，调用方须提供非事务连接。
func (s *TaskCenterService) CancelBusinessTask(ctx context.Context, runID, triggerUserID uint, triggerAccount, cancelReason string) (map[string]any, error) {
	return s.cancelTask(ctx, runID, triggerUserID, triggerAccount, cancelReason, true)
}

// cancelTask 对受管任务以数据库认领为准，历史队列任务沿用原来的删除和活跃投递检查。
func (s *TaskCenterService) cancelTask(ctx context.Context, runID, triggerUserID uint, triggerAccount, cancelReason string, businessEntry bool) (map[string]any, error) {
	run, err := s.loadCancelRun(ctx, runID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && (run == nil || run.ID == 0)) {
		return nil, e.NewBusinessError(e.NotFound)
	}
	if err != nil {
		return nil, err
	}
	if run.Kind != model.TaskKindAsync {
		return nil, e.NewBusinessError(e.InvalidParameter, "仅异步任务支持取消")
	}
	if strings.TrimSpace(run.SourceID) == "" {
		return nil, e.NewBusinessError(e.InvalidParameter, "任务缺少 source_id，无法取消")
	}
	if reason := cancelRestriction(run, businessEntry); reason != "" {
		return nil, e.NewBusinessError(e.InvalidParameter, reason)
	}
	if s.db != nil {
		if _, nested := s.db.Statement.ConnPool.(gorm.TxCommitter); nested {
			return nil, errors.New("task cancellation requires a non-transactional connection")
		}
	}
	input := RunFinish{Status: model.TaskRunStatusCanceled, CanceledBy: triggerUserID, CanceledByAccount: triggerAccount, CancelReason: strings.TrimSpace(cancelReason)}
	var activeAttempt int
	switch run.Status {
	case model.TaskRunStatusRunning, model.TaskRunStatusCanceling, model.TaskRunStatusCanceled:
	case model.TaskRunStatusPending, model.TaskRunStatusRetrying:
		if taskkit.Managed(run.SourceID) {
			break
		}
		queueName := strings.TrimSpace(run.Queue)
		if queueName == "" {
			queueName = queue.DefaultQueue
		}
		deleteErr := queue.DeleteTask(ctx, queueName, run.SourceID)
		if deleteErr == nil {
			recorder := NewRunRecorder()
			if s.db != nil {
				recorder = NewRecorderWithDB(s.db)
			}
			if err := recorder.Finish(ctx, run, input); err != nil {
				return nil, cancelRunStatusError(err)
			}
			return cancelTaskResult(run, input), nil
		}
		// 读取任务状态后队列可能已经领取。只在队列确认相同任务处于活跃投递时申请取消。
		activeAttempt, _ = queue.GetActiveTaskAttempt(ctx, queueName, run.SourceID, run.TaskCode)
		if activeAttempt == 0 {
			return nil, taskQueueCancellationError(deleteErr)
		}
	case model.TaskRunStatusSuccess, model.TaskRunStatusFailed:
		if run.CancelRequestedAt == nil {
			return nil, e.NewBusinessError(e.InvalidParameter, "已结束任务不支持取消")
		}
	default:
		if run.CancelRequestedAt == nil {
			return nil, e.NewBusinessError(e.InvalidParameter, "当前任务状态不支持取消")
		}
	}
	input, err = s.requestRunCancellation(ctx, run, activeAttempt, input, businessEntry)
	if err != nil {
		return nil, cancelRunStatusError(err)
	}
	if input.Status != model.TaskRunStatusCanceling {
		return cancelTaskResult(run, input), nil
	}

	// 信号仅是尽力投递。读取 Worker 可能刚提交的终态，仍在取消中时让调用方获知信号错误。
	signalErr := queue.CancelProcessing(ctx, run.SourceID)
	current, loadErr := s.loadCancelRun(ctx, run.ID)
	if loadErr == nil && current != nil && current.CancelRequestedAt != nil {
		input.Status = current.Status
	}
	result := cancelTaskResult(run, input)
	if signalErr != nil && input.Status == model.TaskRunStatusCanceling {
		return result, taskQueueCancellationError(signalErr)
	}
	return result, nil
}

// loadCancelRun 获取用于取消或返回当前取消结果的执行记录。
func (s *TaskCenterService) loadCancelRun(ctx context.Context, runID uint) (*model.TaskRun, error) {
	if s.db == nil {
		return loadTaskRunByID(runID)
	}
	run := new(model.TaskRun)
	return run, s.db.WithContext(ctx).First(run, runID).Error
}

// cancelTaskResult 构造面向接口和审计日志的取消结果，操作人保留首次申请者。
func cancelTaskResult(run *model.TaskRun, input RunFinish) map[string]any {
	result := map[string]any{
		"run_id": run.ID, "task_id": run.SourceID, "status": input.Status,
		"canceled_by": input.CanceledBy, "canceled_by_account": input.CanceledByAccount,
	}
	if input.CancelReason != "" {
		result["cancel_reason"] = input.CancelReason
	}
	return result
}

// cancelRunStatusError 将取消时的执行状态竞争转换为业务错误。
func cancelRunStatusError(err error) error {
	if errors.Is(err, ErrTaskRunStatusChanged) {
		return e.NewBusinessError(e.InvalidParameter, "任务已完成或状态已变化，无法取消")
	}
	return err
}

// taskQueueCancellationError 转换队列取消入口的依赖错误和状态冲突。
func taskQueueCancellationError(err error) error {
	switch {
	case errors.Is(err, queue.ErrInspectorUnavailable):
		return e.NewBusinessError(e.ServiceDependencyNotReady, "队列未启用或未就绪")
	case errors.Is(err, queue.ErrTaskNotFound), errors.Is(err, queue.ErrQueueNotFound):
		return e.NewBusinessError(e.NotFound, "队列任务不存在或已结束")
	default:
		return e.NewBusinessError(e.ServerErr, "任务取消失败")
	}
}

// requestRunCancellation 锁定当前运行并受理首次申请。受管任务尚未启动时直接提交终态，再清理队列。
func (s *TaskCenterService) requestRunCancellation(ctx context.Context, requested *model.TaskRun, activeAttempt int, input RunFinish, businessEntry bool) (RunFinish, error) {
	db := s.db
	if db == nil {
		var err error
		db, err = model.GetDB()
		if err != nil {
			return RunFinish{}, err
		}
	}
	var cleanup *model.TaskRun
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var run model.TaskRun
		if requested.Status == model.TaskRunStatusRunning && !taskkit.Managed(requested.SourceID) && !IsExportTaskCode(requested.TaskCode) {
			// 条件更新取得首个取消申请资格。事务内能直接读到这次更新的尝试版本。
			claim := tx.Model(&model.TaskRun{}).
				Where("id = ? AND task_code = ? AND status = ? AND cancel_requested_at IS NULL", requested.ID, requested.TaskCode, model.TaskRunStatusRunning).
				UpdateColumn("status", model.TaskRunStatusCanceling)
			if claim.Error != nil {
				return claim.Error
			}
			if claim.RowsAffected > 0 {
				if err := tx.Select("id", "attempt").First(&run, requested.ID).Error; err != nil {
					return err
				}
				return persistRunCancellation(ctx, tx, &run, &input, 0, nil)
			}
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&run, requested.ID).Error; err != nil {
			return err
		}
		if run.CancelRequestedAt != nil || run.Status == model.TaskRunStatusCanceled {
			var err error
			input, _, err = loadRunCancellation(tx, &run)
			return err
		}
		switch run.Status {
		case model.TaskRunStatusPending, model.TaskRunStatusRetrying:
			// 人工重试建单时已写入 attempt=1，仅首投待执行时允许同序号领取，重试中仍须确认更新轮次。
			firstManualClaim := run.Status == model.TaskRunStatusPending && run.Source == model.TaskSourceManual &&
				run.RetryOfRunID > 0 && run.Attempt == 1 && activeAttempt == 1
			if !taskkit.Managed(run.SourceID) && activeAttempt <= run.Attempt && !firstManualClaim {
				return ErrTaskRunStatusChanged
			}
		case model.TaskRunStatusRunning:
			activeAttempt = 0
		default:
			return ErrTaskRunStatusChanged
		}
		snapshot, err := acceptCancellation(ctx, tx, &run, input, businessEntry)
		if err != nil {
			return err
		}
		if taskkit.Managed(run.SourceID) && run.Status != model.TaskRunStatusRunning {
			// 以数据库登记启动为界，尚未登记时即使队列已抢领，也不产生新一次尝试。
			cleanup = &run
			return (&recorder{db: tx}).finish(ctx, &run, input, snapshot)
		}
		return persistRunCancellation(ctx, tx, &run, &input, activeAttempt, snapshot)
	})
	if err == nil && cleanup != nil {
		// 队列可能未投递或已被领取，迟到的消息会被已提交的取消终态挡住。
		if deleteErr := queue.DeleteTask(ctx, cleanup.Queue, cleanup.SourceID); deleteErr != nil && !errors.Is(deleteErr, queue.ErrTaskNotFound) && !errors.Is(deleteErr, queue.ErrQueueNotFound) {
			log.Logger.Warn("取消已提交，清理队列任务失败", zap.Uint("run_id", cleanup.ID), zap.Error(deleteErr))
		}
	}
	return input, err
}

// persistRunCancellation 在已取得执行行写入资格的事务中保存取消请求。activeAttempt 大于零时直接结束尚未登记的领取。
func persistRunCancellation(ctx context.Context, tx *gorm.DB, run *model.TaskRun, input *RunFinish, activeAttempt int, snapshot *cancelSnapshot) error {
	input.Status = model.TaskRunStatusCanceling
	requestedAt := utils.FormatDate{Time: time.Now()}
	updates := map[string]any{"status": input.Status, "cancel_requested_at": &requestedAt}
	if activeAttempt > 0 {
		// 取消申请先于本次领取到达，保持本轮未启动并封住后续领取。上一轮的开始时间不属于这次取消。
		run.Attempt, run.StartedAt = activeAttempt, nil
		updates["attempt"], updates["started_at"] = activeAttempt, nil
	}
	if err := tx.Model(run).Updates(updates).Error; err != nil {
		return err
	}
	meta := finishMeta(*input)
	meta["attempt"] = run.Attempt
	if snapshot != nil {
		meta["cancel_policy"] = snapshot
	}
	event := newEvent(run.ID, model.TaskEventCancelRequest, "task cancellation requested", meta)
	event.CreatedAt = requestedAt
	if err := tx.Create(event).Error; err != nil {
		return err
	}
	if activeAttempt > 0 {
		if err := NewRecorderWithDB(tx).Finish(ctx, run, RunFinish{
			QueueHandler: &QueueHandlerResult{Err: context.Canceled},
		}); err != nil {
			return err
		}
		input.Status = model.TaskRunStatusCanceled
	}
	return nil
}

// loadRunCancellation 读取首次人工请求的操作人和原因，重试发信号及最终取消沿用该凭据。
func loadRunCancellation(tx *gorm.DB, run *model.TaskRun) (RunFinish, *cancelSnapshot, error) {
	eventType := model.TaskEventCancelRequest
	if run.Status == model.TaskRunStatusCanceled {
		eventType = model.TaskEventCancel
	}
	var event model.TaskRunEvent
	if err := tx.Where("run_id = ? AND event_type = ?", run.ID, eventType).Order("id DESC").First(&event).Error; err != nil {
		return RunFinish{}, nil, err
	}
	var actor struct {
		ID       uint            `json:"canceled_by"`         // 首次请求取消的管理员 ID
		Account  string          `json:"canceled_by_account"` // 首次请求取消的管理员账号
		Reason   string          `json:"cancel_reason"`       // 首次提交的取消原因
		Snapshot *cancelSnapshot `json:"cancel_policy"`       // 新版请求记录的取消策略
	}
	if err := json.Unmarshal([]byte(event.Meta), &actor); err != nil {
		return RunFinish{}, nil, err
	}
	if actor.Snapshot == nil && IsExportTaskCode(run.TaskCode) {
		// 旧版本在申请时已撤销导出提交资格，请求事件尚无策略快照。
		actor.Snapshot = &cancelSnapshot{Mode: taskkit.RevokeOnAccept, Status: model.TaskRunStatusRunning}
	}
	return RunFinish{Status: run.Status, CanceledBy: actor.ID, CanceledByAccount: actor.Account, CancelReason: actor.Reason}, actor.Snapshot, nil
}
