package taskcenter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
)

const (
	maxPayloadBytes = 1<<24 - 1 // task_runs.payload 为 MEDIUMTEXT，存储完整重试载荷。
	// maxErrorBytes 限制持久化的任务错误说明长度，单位为字节。
	maxErrorBytes = 8 * 1024
	// FinishTimeout 限制任务结束状态落库的等待时间。
	FinishTimeout = 3 * time.Second
)

// ErrTaskCanceled 表示手动取消已经持久化，队列重投时无需再次执行。
var ErrTaskCanceled = errors.New("task run canceled")

// ErrTaskRunStatusChanged 当任务执行记录的状态已被其他操作（如取消）修改时返回此错误。
var ErrTaskRunStatusChanged = errors.New("task run status has already been changed")

// errTaskRunFinishNotClaimed 表示正常收尾未取得写入资格，需要在新事务中检查是否有取消请求。
var errTaskRunFinishNotClaimed = errors.New("task run finish was not claimed")

// IsMySQLDeadlock 判断 MySQL 是否已因死锁回滚整笔事务。
func IsMySQLDeadlock(err error) bool {
	var mysqlErr *mysql.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1213
}

// WithRunLookupTransaction 为任务认领、手动 cron 开始登记或失败收尾开启事务。
// MySQL 使用 READ COMMITTED，让锁定读继续保护已有记录，同时避免空查持有索引间隙锁。
// 调用方应传入连接池，由本函数开启独立事务。
func WithRunLookupTransaction(db *gorm.DB, write func(tx *gorm.DB) error) error {
	if db.Dialector.Name() == "mysql" {
		return db.Transaction(write, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	}
	return db.Transaction(write)
}

// RunStart 描述一次任务开始执行时的上下文。
type RunStart struct {
	TaskCode          string // 该次执行所属的任务定义编码
	Kind              uint8  // 任务种类，1=异步任务（默认），2=定时任务，可由管理员手动触发
	Source            uint8  // 触发来源，1=队列投递（默认），2=定时调度，3=手动触发或人工重试
	SourceID          string // 队列入口使用任务 ID，定时调度使用任务名；同一周期任务的多次运行可共用该名称
	Queue             string // 任务投递的队列名称
	CronSpec          string // 对应定时任务的 cron 表达式
	Attempt           int    // 队列消费使用自动重试次数加 1，普通首次入队或周期调度可为 0
	MaxRetry          int    // 自动重试次数上限
	RetryOfRunID      uint   // 触发本次人工重试的上一次运行 ID
	RetryRootRunID    uint   // 该人工重试链最初的运行 ID
	RetrySeq          int    // 本次人工重试在链内的序号
	Payload           []byte // 任务收到的原始载荷
	TriggerUserID     uint   // 发起本次执行的管理员 ID
	TriggerAccount    string // 人工触发该次执行的管理员账号
	TriggerConfirm    string // 触发者提供的确认内容，写入任务事件元数据
	TriggerReason     string // 人工触发的原因，写入任务事件元数据
	ParentRunID       uint   // 发起业务提交的本轮定时扫描 ID，与人工重试链无关
	CheckExportStatus bool   // 从业务页面提交新导出时，在登记事务内检查定义是否启用
}

// RunFinish 描述一次任务执行结束时的结果。
type RunFinish struct {
	Dispatch          *DispatchStats      // 本次扫描的子任务登记与投递数量，其他任务为空
	Status            uint8               // 本次执行结果，0=按 Error 推导，3=成功，4=失败，5=已取消，6=等待重试，7=超时，8=中断
	Error             error               // 执行错误；未显式指定 Status 时用于推导结束状态
	FinishedAt        time.Time           // 任务实际结束时间，零值使用本次收尾时间；补写结果时沿用原结束时间计算耗时和统计窗口
	RecordDeadline    time.Time           // 收尾记账重试共用的截止时间，零值使用单次写入限时
	NextRunAt         *time.Time          // 已安排的下次尝试时间
	CanceledBy        uint                // 发起取消操作的管理员 ID
	CanceledByAccount string              // 发起取消的管理员账号
	CancelReason      string              // 发起人填写的取消原因
	QueueHandler      *QueueHandlerResult // 仅异步处理器实际返回或退出时提供，Asynq 失败回调不设置
}

// QueueHandlerResult 保存实际的异步处理结果，独立于 Asynq 提前触发的超时或取消回调。
type QueueHandlerResult struct {
	Err        error // 实际处理器返回的错误，nil 表示业务成功
	CancelOnly bool  // 仅确认取消，非取消时由 Asynq 错误回调负责收尾
}

// Recorder 持久化任务执行记录。
type Recorder interface {
	// Enqueue 登记等待调度的任务执行并返回执行记录。
	Enqueue(ctx context.Context, input RunStart) (*model.TaskRun, error)
	// Start 登记任务开始执行，返回供后续记录结果使用的运行记录。
	Start(ctx context.Context, input RunStart) (*model.TaskRun, error)
	// Finish 根据执行结果完成任务记录，保存结束状态及运行信息。
	Finish(ctx context.Context, run *model.TaskRun, input RunFinish) error
}

// recorder 将任务执行、事件和统计记录写入任务中心。
type recorder struct {
	db *gorm.DB // 任务运行记录的数据库连接
}

var (
	// factoryMu 保护默认执行记录器工厂的读取、替换和恢复。
	factoryMu sync.RWMutex
	// recorderFactory 创建任务中心使用的默认执行记录器。
	recorderFactory = func() Recorder {
		return NewRecorder()
	}
)

// NewRecorder 创建使用全局数据库连接的任务执行记录器。
func NewRecorder() Recorder {
	return &recorder{}
}

// NewRecorderWithDB 创建使用指定数据库连接的任务执行记录器，主要用于测试。
func NewRecorderWithDB(db *gorm.DB) Recorder {
	return &recorder{db: db}
}

// NewRunRecorder 返回当前默认记录器。
func NewRunRecorder() Recorder {
	factoryMu.RLock()
	defer factoryMu.RUnlock()
	return recorderFactory()
}

// SetRecorderForTesting 临时替换默认记录器。
func SetRecorderForTesting(next Recorder) func() {
	factoryMu.Lock()
	previous := recorderFactory
	recorderFactory = func() Recorder {
		return next
	}
	factoryMu.Unlock()

	return func() {
		factoryMu.Lock()
		recorderFactory = previous
		factoryMu.Unlock()
	}
}

// Start 为周期调度创建新的运行记录，队列投递及人工重试可沿用已有排队记录。
func (r *recorder) Start(ctx context.Context, input RunStart) (*model.TaskRun, error) {
	if len(input.Payload) > maxPayloadBytes {
		return nil, errors.New("task payload exceeds MEDIUMTEXT size limit")
	}
	if strings.TrimSpace(input.TaskCode) == "" {
		return nil, errors.New("task code is required")
	}
	if input.Kind == 0 {
		input.Kind = model.TaskKindAsync
	}
	if input.Source == 0 {
		input.Source = model.TaskSourceQueue
	}

	db, err := r.dbWithContext(ctx)
	if err != nil {
		return nil, err
	}

	now := utils.FormatDate{Time: time.Now()}
	run := model.NewTaskRun()
	run.TaskCode = input.TaskCode
	run.Kind = input.Kind
	run.Source = input.Source
	run.SourceID = input.SourceID
	run.Queue = input.Queue
	run.TriggerUserID = input.TriggerUserID
	run.TriggerAccount = input.TriggerAccount
	run.Status = model.TaskRunStatusRunning
	run.Attempt = input.Attempt
	run.MaxRetry = input.MaxRetry
	run.RetryOfRunID = input.RetryOfRunID
	run.RetryRootRunID = input.RetryRootRunID
	run.RetrySeq = input.RetrySeq
	run.Payload = string(input.Payload)
	run.StartedAt = &now

	// 周期调度的 source_id 是固定任务名，每次触发独立执行；仅其他来源需要加锁查找可复用的投递。
	periodicCron := input.Kind == model.TaskKindCron && input.Source == model.TaskSourceCron
	var readyToCommit bool
	start := func(tx *gorm.DB, lookup DeliveryRunLookup) error {
		if input.SourceID != "" && !periodicCron {
			var existing model.TaskRun
			statuses := []any{model.TaskRunStatusPending, model.TaskRunStatusRetrying}
			query := tx.Where("task_code = ? AND source_id = ?", input.TaskCode, input.SourceID)
			managed := input.Source == model.TaskSourceQueue && taskkit.Managed(input.SourceID)
			exportDelivery := input.Source == model.TaskSourceQueue && input.Attempt > 0 && IsExportTaskCode(input.TaskCode)
			if input.Source == model.TaskSourceQueue {
				statuses = append(statuses, model.TaskRunStatusCanceled, model.TaskRunStatusCanceling)
				if exportDelivery || managed {
					// 回调可能先于本次领取完成。队列重投复用已提交的文件，迟到执行不得重开终态。
					statuses = append(statuses, model.TaskRunStatusSuccess, model.TaskRunStatusFailed, model.TaskRunStatusTimeout, model.TaskRunStatusInterrupted)
				}
				if input.Queue != "" {
					// Asynq 的自定义任务 ID 仅在队列内唯一。兼容未记录队列的历史任务。
					query = query.Where("queue = ? OR queue = '' OR queue IS NULL", input.Queue)
				}
			}
			claimCondition := "status IN ? OR (status = ? AND attempt < ?)"
			if input.Source == model.TaskSourceQueue {
				// 取消信号可能已使队列安排重投。即使原处理器随后成功或失败，也不能重新执行。
				claimCondition += " OR cancel_requested_at IS NOT NULL"
			}
			findErr := lookup.Find(query.Where(claimCondition, statuses, model.TaskRunStatusRunning, input.Attempt), &existing)
			if findErr == nil {
				if existing.Status == model.TaskRunStatusCanceled || existing.Status == model.TaskRunStatusCanceling || existing.CancelRequestedAt != nil {
					return ErrTaskCanceled
				}
				run = &existing
				if run.Status == model.TaskRunStatusSuccess {
					if managed {
						return ErrTaskRunStatusChanged
					}
					return nil
				}
				if model.IsFailedTaskStatus(run.Status) || ((managed || exportDelivery) && run.Status == model.TaskRunStatusRetrying && input.Attempt <= run.Attempt) {
					return ErrTaskRunStatusChanged
				}
				retryOfRunID := input.RetryOfRunID
				if retryOfRunID == 0 {
					retryOfRunID = existing.RetryOfRunID
				}
				retryRootRunID := input.RetryRootRunID
				if retryRootRunID == 0 {
					retryRootRunID = existing.RetryRootRunID
				}
				retrySeq := input.RetrySeq
				if retrySeq == 0 {
					retrySeq = existing.RetrySeq
				}
				source := input.Source
				if existing.Source != 0 {
					source = existing.Source
				}
				eventInput := input
				eventInput.Source = source
				eventInput.RetryOfRunID = retryOfRunID
				eventInput.RetryRootRunID = retryRootRunID
				eventInput.RetrySeq = retrySeq

				run.Kind = input.Kind
				run.Source = source
				run.Queue = input.Queue
				run.Status = model.TaskRunStatusRunning
				run.Attempt = input.Attempt
				run.MaxRetry = input.MaxRetry
				run.RetryOfRunID = retryOfRunID
				run.RetryRootRunID = retryRootRunID
				run.RetrySeq = retrySeq
				run.ErrorMessage = ""
				run.Payload = string(input.Payload)
				run.StartedAt = &now
				run.FinishedAt = nil
				run.DurationMS = 0
				run.DetailRecordMode = model.TaskDetailRecordUndecided
				if err := tx.Model(&model.TaskRun{}).Where("id = ?", run.ID).Updates(map[string]any{
					"kind":               run.Kind,
					"source":             run.Source,
					"queue":              run.Queue,
					"status":             run.Status,
					"attempt":            run.Attempt,
					"max_retry":          run.MaxRetry,
					"retry_of_run_id":    run.RetryOfRunID,
					"retry_root_run_id":  run.RetryRootRunID,
					"retry_seq":          run.RetrySeq,
					"error_message":      run.ErrorMessage,
					"payload":            run.Payload,
					"started_at":         run.StartedAt,
					"finished_at":        run.FinishedAt,
					"duration_ms":        run.DurationMS,
					"detail_record_mode": run.DetailRecordMode,
				}).Error; err != nil {
					return err
				}
				if err := tx.Create(newEvent(run.ID, model.TaskEventStart, "task started", inputMeta(eventInput))).Error; err != nil {
					return err
				}
				if input.Source == model.TaskSourceCron {
					return upsertCronState(tx, run, input.CronSpec, "", true, time.Time{})
				}
				return nil
			}
			if !errors.Is(findErr, gorm.ErrRecordNotFound) {
				return findErr
			}
			// 受管消息只能领取已有记录。相同尝试正在执行或成功明细已采样清理时都不得再建运行。
			if managed {
				return ErrTaskRunStatusChanged
			}
		}

		if err := tx.Create(run).Error; err != nil {
			return err
		}
		if err := tx.Create(newEvent(run.ID, model.TaskEventStart, "task started", inputMeta(input))).Error; err != nil {
			return err
		}
		if input.Source == model.TaskSourceCron {
			if err := upsertCronState(tx, run, input.CronSpec, "", true, time.Time{}); err != nil {
				return err
			}
		}
		readyToCommit = true
		return nil
	}
	queueDelivery := input.Kind == model.TaskKindAsync && input.Source == model.TaskSourceQueue
	manualCron := input.Kind == model.TaskKindCron && input.Source == model.TaskSourceManual
	startWithoutQueueLookup := func(tx *gorm.DB) error { return start(tx, DeliveryRunLookup{}) }
	if input.SourceID != "" && queueDelivery {
		err = WithQueueRunTransaction(db, input.TaskCode, input.SourceID, start)
	} else if input.SourceID != "" && manualCron {
		err = WithRunLookupTransaction(db, startWithoutQueueLookup)
	} else {
		err = db.Transaction(startWithoutQueueLookup)
	}
	if err == nil {
		return run, nil
	}
	if !periodicCron || !readyToCommit || IsMySQLDeadlock(err) {
		return nil, err
	}

	// 开始事务的提交回执可能丢失。只核实本轮的主键，避免另插一条或复用同名历史记录。
	verifyErr := db.Where("id = ? AND task_code = ? AND kind = ? AND source = ? AND source_id = ? AND status = ?",
		run.ID, run.TaskCode, run.Kind, run.Source, run.SourceID, model.TaskRunStatusRunning).Take(&model.TaskRun{}).Error
	if verifyErr != nil {
		return nil, fmt.Errorf("提交定时任务开始记录失败: %w，核实运行 ID %d 失败: %v", err, run.ID, verifyErr)
	}
	return run, nil
}

// Enqueue 创建排队状态的任务运行记录和相应事件。
func (r *recorder) Enqueue(ctx context.Context, input RunStart) (*model.TaskRun, error) {
	if len(input.Payload) > maxPayloadBytes {
		return nil, errors.New("task payload exceeds MEDIUMTEXT size limit")
	}
	if strings.TrimSpace(input.TaskCode) == "" {
		return nil, errors.New("task code is required")
	}
	if input.Kind == 0 {
		input.Kind = model.TaskKindAsync
	}
	if input.Source == 0 {
		input.Source = model.TaskSourceQueue
	}

	db, err := r.dbWithContext(ctx)
	if err != nil {
		return nil, err
	}

	run := model.NewTaskRun()
	run.TaskCode = input.TaskCode
	run.Kind = input.Kind
	run.Source = input.Source
	run.SourceID = input.SourceID
	run.Queue = input.Queue
	run.TriggerUserID = input.TriggerUserID
	run.TriggerAccount = input.TriggerAccount
	run.Status = model.TaskRunStatusPending
	run.Attempt = input.Attempt
	run.MaxRetry = input.MaxRetry
	run.RetryOfRunID = input.RetryOfRunID
	run.RetryRootRunID = input.RetryRootRunID
	run.RetrySeq = input.RetrySeq
	run.Payload = string(input.Payload)

	if err := db.Transaction(func(tx *gorm.DB) error {
		if input.CheckExportStatus {
			// 与启停更新使用同一行锁，并允许多个新提交并发登记。
			var definition model.TaskDefinition
			err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("status").
				Where("code = ? AND deleted_at = 0", input.TaskCode).Take(&definition).Error
			if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && definition.Status != model.TaskStatusEnabled {
				return e.NewBusinessError(e.ExportTaskDisabled)
			}
			if err != nil {
				return err
			}
		}
		if err := tx.Create(run).Error; err != nil {
			return err
		}
		meta := inputMeta(input)
		if input.ParentRunID != 0 {
			meta["parent_run_id"] = input.ParentRunID
		}
		message := "task enqueued"
		if taskkit.Managed(input.SourceID) {
			message = "task registered"
		}
		return tx.Create(newEvent(run.ID, model.TaskEventEnqueue, message, meta)).Error
	}); err != nil {
		return nil, err
	}
	return run, nil
}

// Finish 记录任务结束状态，并按记录策略更新事件、统计和定时任务状态。
func (r *recorder) Finish(ctx context.Context, run *model.TaskRun, input RunFinish) error {
	return r.finish(ctx, run, input, nil)
}

// finish 收尾并在同一事务中登记取消结果。直接取消排队任务时传入本事务已受理的快照。
func (r *recorder) finish(ctx context.Context, run *model.TaskRun, input RunFinish, direct *cancelSnapshot) error {
	if run == nil || run.ID == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// 执行已超时或取消时仍须落库终态，独立超时避免停机被数据库拖住。
	finishParent := context.WithoutCancel(ctx)
	if run.Kind == model.TaskKindCron && run.Source == model.TaskSourceCron && !input.FinishedAt.IsZero() {
		// 周期调度已剥离业务取消，所有记账尝试共用调度器给出的截止时间。
		finishParent = ctx
	}
	deadline := time.Now().Add(FinishTimeout)
	if !input.RecordDeadline.IsZero() && input.RecordDeadline.Before(deadline) {
		deadline = input.RecordDeadline
	}
	finishCtx, cancel := context.WithDeadline(finishParent, deadline)
	defer cancel()
	db, err := r.dbWithContext(finishCtx)
	if err != nil {
		return err
	}

	if input.FinishedAt.IsZero() {
		input.FinishedAt = time.Now()
	}

	finish := func(tx *gorm.DB, conditional bool) error {
		input := input
		snapshot, actor := direct, input
		originalStatus := run.Status
		allowedStatuses := []any{model.TaskRunStatusRunning, model.TaskRunStatusPending}
		if input.QueueHandler != nil {
			if !conditional {
				// Asynq 可以先调用 ErrorHandler。只有实际处理器收尾才可认领取消中的记录。
				var current model.TaskRun
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "task_code", "status", "cancel_requested_at").
					Where("id = ? AND attempt = ?", run.ID, run.Attempt).Take(&current).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return ErrTaskRunStatusChanged
					}
					return err
				}
				if current.Status == model.TaskRunStatusCanceling {
					var err error
					actor, snapshot, err = loadRunCancellation(tx, &current)
					if err != nil {
						return err
					}
					input = finishRequestedCancellation(input, actor, snapshot)
					run.CancelRequestedAt = current.CancelRequestedAt
					allowedStatuses = []any{model.TaskRunStatusCanceling}
				} else if input.QueueHandler.CancelOnly {
					return nil
				}
			}
		} else if input.Status == model.TaskRunStatusCanceled {
			allowedStatuses = append(allowedStatuses, model.TaskRunStatusRetrying)
		}
		status := input.Status
		if status == 0 {
			status = model.TaskResultStatus(input.Error)
		}
		input.Status = status
		eventType, eventMessage := resolveFinishEvent(status)
		run.ErrorMessage = ""
		if input.Error != nil {
			run.ErrorMessage = truncateString(input.Error.Error(), maxErrorBytes)
			eventMessage = run.ErrorMessage
		}
		// 等待重试时取消没有新的执行，保留上次尝试的实际耗时。
		if run.Status != model.TaskRunStatusRetrying || status != model.TaskRunStatusCanceled {
			run.DurationMS = 0
			if run.StartedAt != nil && !run.StartedAt.IsZero() {
				durationMS := float64(input.FinishedAt.Sub(run.StartedAt.Time).Nanoseconds()) / 1000000.0
				run.DurationMS = float64(int(durationMS*10000+0.5)) / 10000.0
			}
		}
		run.Status = status
		// 明细与统计使用同一个 DATETIME 秒精度时刻，避免小时边界两侧归属不一致。
		run.FinishedAt = &utils.FormatDate{Time: input.FinishedAt.Round(time.Second)}
		updates := map[string]any{
			"status":        run.Status,
			"error_message": run.ErrorMessage,
			"finished_at":   run.FinishedAt,
			"duration_ms":   run.DurationMS,
		}
		var detail detailDecision
		if !conditional {
			detail = resolveDetailDecision(tx, run)
			run.DetailRecordMode = detail.Mode
			updates["detail_record_mode"] = detail.Mode
		}
		// 用尝试序号及原状态认领这次收尾，迟到的旧消费者不能覆盖新一轮执行结果或重复计入统计。
		result := tx.Model(&model.TaskRun{}).Where("id = ? AND attempt = ? AND status IN ?", run.ID, run.Attempt, allowedStatuses).Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			if conditional {
				return errTaskRunFinishNotClaimed
			}
			return ErrTaskRunStatusChanged
		}
		if conditional {
			// 取得写入资格后再读明细策略，避免在等待并发写入期间提前固定读取快照。
			detail = resolveDetailDecision(tx, run)
			run.DetailRecordMode = detail.Mode
			if detail.Keep {
				if err := tx.Model(&model.TaskRun{}).Where("id = ?", run.ID).
					UpdateColumn("detail_record_mode", detail.Mode).Error; err != nil {
					return err
				}
			}
		}
		if status == model.TaskRunStatusCanceled && snapshot == nil && run.CancelRequestedAt == nil {
			// 旧队列任务删除消息后直接收尾，在取得写入资格后首次执行取消策略。
			previous := *run
			previous.Status = originalStatus
			var err error
			snapshot, err = acceptCancellation(finishCtx, tx, &previous, actor, false)
			if err != nil {
				return err
			}
		}
		meta := finishMeta(input)
		if run.CancelRequestedAt != nil {
			meta["attempt"] = run.Attempt
		}
		if direct != nil {
			meta["cancel_policy"] = direct
			meta["attempt"] = run.Attempt
		}
		event := newEvent(run.ID, eventType, eventMessage, meta)
		if err := tx.Create(event).Error; err != nil {
			return err
		}
		if status == model.TaskRunStatusRetrying {
			return nil
		}
		if snapshot != nil && len(snapshot.SubscriberNames) > 0 {
			result := taskkit.CancelResult{CancelRequest: snapshot.request(run, actor), FinalStatus: status,
				EventID: event.ID, FinishedAt: run.FinishedAt.Time, SubscriberNames: snapshot.SubscriberNames}
			if err := enqueueCancelResult(tx, result); err != nil {
				return err
			}
		}
		// 先完成任务明细写入和清理，再锁定共享的统计窗口，避免等待其他任务索引时阻塞其统计写入。
		if !detail.Keep {
			if err := deleteRunDetail(tx, run.ID); err != nil {
				return err
			}
		}
		statsWindowStart, err := recordTaskRunStat(tx, run, detail.Keep)
		if err != nil {
			return err
		}
		if run.Source == model.TaskSourceCron {
			if err := upsertCronState(tx, run, "", run.ErrorMessage, detail.Keep, statsWindowStart); err != nil {
				return err
			}
		}
		return nil
	}
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); !nested && input.QueueHandler != nil && !input.QueueHandler.CancelOnly {
		originalRun := *run
		err := db.Transaction(func(tx *gorm.DB) error { return finish(tx, true) })
		if !errors.Is(err, errTaskRunFinishNotClaimed) {
			return err
		}
		// 条件更新失败时结束本次事务，重新判断同一尝试是否已进入取消流程。
		*run = originalRun
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return finish(tx, false)
	})
}

// finishRequestedCancellation 以申请时的撤销策略或处理器实际退出结果确定终态。
func finishRequestedCancellation(input, intent RunFinish, snapshot *cancelSnapshot) RunFinish {
	if (snapshot != nil && snapshot.Mode == taskkit.RevokeOnAccept) || errors.Is(input.QueueHandler.Err, context.Canceled) {
		intent.Status = model.TaskRunStatusCanceled
		intent.FinishedAt = input.FinishedAt
		return intent
	}
	input.Status = model.TaskResultStatus(input.QueueHandler.Err)
	input.Error = input.QueueHandler.Err
	return input
}

// resolveFinishEvent 将执行结束状态映射为事件类型和事件消息。
func resolveFinishEvent(status uint8) (eventType uint8, message string) {
	switch status {
	case model.TaskRunStatusFailed:
		return model.TaskEventFail, "task failed"
	case model.TaskRunStatusCanceled:
		return model.TaskEventCancel, "task canceled"
	case model.TaskRunStatusTimeout:
		return model.TaskEventTimeout, "task timeout"
	case model.TaskRunStatusInterrupted:
		return model.TaskEventInterrupted, "task interrupted"
	case model.TaskRunStatusRetrying:
		return model.TaskEventRetry, "task retrying"
	default:
		return model.TaskEventSuccess, "task succeeded"
	}
}

// dbWithContext 获取任务记录器使用的数据库连接并绑定调用上下文。
func (r *recorder) dbWithContext(ctx context.Context) (*gorm.DB, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if r.db != nil {
		return r.db.WithContext(ctx), nil
	}
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	return db.WithContext(ctx), nil
}

// newEvent 构造任务运行事件，并限制消息长度、编码附加信息。
func newEvent(runID uint, eventType uint8, message string, meta map[string]any) *model.TaskRunEvent {
	return &model.TaskRunEvent{
		RunID:     runID,
		EventType: eventType,
		Message:   truncateString(message, maxErrorBytes),
		Meta:      marshalMeta(meta),
	}
}

// inputMeta 提取触发来源、队列和尝试次数等任务开始事件的元数据。
func inputMeta(input RunStart) map[string]any {
	meta := map[string]any{
		"kind":            input.Kind,
		"source":          input.Source,
		"source_id":       input.SourceID,
		"queue":           input.Queue,
		"attempt":         input.Attempt,
		"max_retry":       input.MaxRetry,
		"trigger_user_id": input.TriggerUserID,
		"cron_spec":       input.CronSpec,
	}
	if strings.TrimSpace(input.TriggerAccount) != "" {
		meta["trigger_account"] = strings.TrimSpace(input.TriggerAccount)
	}
	if strings.TrimSpace(input.TriggerConfirm) != "" {
		meta["trigger_confirm"] = strings.TrimSpace(input.TriggerConfirm)
	}
	if strings.TrimSpace(input.TriggerReason) != "" {
		meta["trigger_reason"] = strings.TrimSpace(input.TriggerReason)
	}
	if input.RetryOfRunID > 0 {
		meta["retry_of_run_id"] = input.RetryOfRunID
	}
	if input.RetryRootRunID > 0 {
		meta["retry_root_run_id"] = input.RetryRootRunID
	}
	if input.RetrySeq > 0 {
		meta["retry_seq"] = input.RetrySeq
	}
	return meta
}

// finishMeta 提取结束状态、下次运行时间及取消人等任务结束事件的元数据。
func finishMeta(input RunFinish) map[string]any {
	meta := map[string]any{
		"status": input.Status,
	}
	if input.Dispatch != nil {
		meta["dispatch"] = input.Dispatch
	}
	if input.NextRunAt != nil {
		meta["next_run_at"] = input.NextRunAt.Format("2006-01-02 15:04:05")
	}
	if input.CanceledBy > 0 {
		meta["canceled_by"] = input.CanceledBy
	}
	if strings.TrimSpace(input.CanceledByAccount) != "" {
		meta["canceled_by_account"] = strings.TrimSpace(input.CanceledByAccount)
	}
	if input.CancelReason != "" {
		meta["cancel_reason"] = strings.TrimSpace(input.CancelReason)
	}
	return meta
}

// marshalMeta 将任务事件元数据编码为 JSON，空数据或编码失败时返回空对象。
func marshalMeta(meta map[string]any) string {
	if len(meta) == 0 {
		return "{}"
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// upsertCronState 保存定时任务最近运行结果及明细引用，已有调度配置和时间由调度器同步。
func upsertCronState(tx *gorm.DB, run *model.TaskRun, cronSpec string, lastError string, keepDetail bool, statsWindowStart time.Time) error {
	if run.TaskCode == "" {
		return nil
	}

	state := model.NewCronTaskState()
	state.TaskCode = run.TaskCode
	state.CronSpec = cronSpec
	if keepDetail {
		state.LastRunID = run.ID
	}
	state.LastStatus = run.Status
	state.LastStartedAt = run.StartedAt
	state.LastFinishedAt = run.FinishedAt
	state.LastError = truncateString(lastError, maxErrorBytes)
	if run.Status == model.TaskRunStatusSuccess {
		state.LastSuccessAt = run.FinishedAt
	} else if model.IsFailedTaskStatus(run.Status) {
		state.LastFailedAt = run.FinishedAt
	}
	if !statsWindowStart.IsZero() {
		state.LastStatsWindowStart = &utils.FormatDate{Time: statsWindowStart}
	}

	assignments := []string{
		"last_status",
		"last_started_at",
		"last_finished_at",
		"last_stats_window_start",
		"last_error",
		"updated_at",
		"last_run_id",
	}
	if state.LastSuccessAt != nil {
		assignments = append(assignments, "last_success_at")
	}
	if state.LastFailedAt != nil {
		assignments = append(assignments, "last_failed_at")
	}
	return tx.Omit(
		"active_status",
		"active_cron_spec",
		"next_run_at",
		"last_sync_at",
		"last_sync_status",
		"last_sync_error",
		"scheduler_instance",
	).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "task_code"}},
		DoUpdates: clause.AssignmentColumns(assignments),
	}).Create(state).Error
}

// truncateString 按字节限制任务记录文本的长度，并为截断结果追加标记。
func truncateString(raw string, limit int) string {
	if len(raw) <= limit {
		return raw
	}
	return raw[:limit] + "...(truncated)"
}
