package asynqx

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/notification"
	"github.com/wannanbigpig/gin-layout/internal/service/taskcenter"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
)

// init 将 Asynq 的发布器和队列检查器工厂注册到队列层。
func init() {
	queue.RegisterPublisherFactory(NewPublisher)
	queue.RegisterInspectorFactory(NewInspector)
}

// publisher 将项目任务和选项转换为 Asynq 投递请求。
type publisher struct {
	// 实际投递任务的 Asynq 客户端。
	client *asynq.Client
	// 发布器持有的 Redis 连接池，投递与就绪探针共用。
	broker *redis.Client
	probe  func() error // 检查发布器实际使用的 Redis 连接是否就绪。
	// 应用的队列命名空间，用于隔离共享 Redis 的不同应用。
	namespace string
}

// inspectorBackend 是队列管理和统计依赖的 Asynq 查询、删除与取消接口。
type inspectorBackend interface {
	// Close 关闭 Asynq 检查器持有的连接池。
	Close() error
	// Queues 列出 Asynq 后端中的实际队列名称。
	Queues() ([]string, error)
	// GetQueueInfo 读取指定 Asynq 队列的状态和任务计数。
	GetQueueInfo(string) (*asynq.QueueInfo, error)
	// GetTaskInfo 按实际队列名和任务 ID 读取本次投递的状态与次数。
	GetTaskInfo(string, string) (*asynq.TaskInfo, error)
	// DeleteTask 按实际队列名和任务 ID 删除后端任务。
	DeleteTask(string, string) error
	// CancelProcessing 向 Asynq 请求取消指定 ID 的正在执行任务。
	CancelProcessing(string) error
}

// inspector 将 Asynq 的任务管理和队列指标适配为当前命名空间的业务接口。
type inspector struct {
	// 读取队列状态及操作任务的 Asynq 检查接口。
	raw inspectorBackend
	// 队列查询和结果展示使用的应用命名空间。
	namespace string
}

// Ping 探测当前发布器实际使用的 Redis 连接。
func (p *publisher) Ping() error { return p.probe() }

// Close 关闭由发布器持有的 Redis 池，Asynq 不会关闭传入的外部客户端。
func (p *publisher) Close() error { return p.broker.Close() }

// Close 通过 Asynq 关闭检查器持有的 Redis 池。
func (i *inspector) Close() error { return i.raw.Close() }

// NewPublisher 创建 Asynq publisher。
func NewPublisher(cfg *config.Conf) (queue.Publisher, error) {
	if cfg == nil {
		cfg = config.GetConfig()
	}
	if cfg == nil || !cfg.Queue.Enable {
		return nil, nil
	}

	redisOpt, err := newRedisConnOpt(cfg)
	if err != nil {
		return nil, err
	}

	broker := redisOpt.MakeRedisClient().(*redis.Client)
	return &publisher{
		client:    asynq.NewClientFromRedisClient(broker),
		broker:    broker,
		probe:     data.NewRedisReadinessProbe(broker),
		namespace: strings.TrimSpace(cfg.Queue.Namespace),
	}, nil
}

// NewInspector 创建 Asynq inspector。
func NewInspector(cfg *config.Conf) (queue.Inspector, error) {
	if cfg == nil {
		cfg = config.GetConfig()
	}
	if cfg == nil || !cfg.Queue.Enable {
		return nil, nil
	}

	redisOpt, err := newRedisConnOpt(cfg)
	if err != nil {
		return nil, err
	}

	return &inspector{
		raw:       asynq.NewInspector(redisOpt),
		namespace: strings.TrimSpace(cfg.Queue.Namespace),
	}, nil
}

// Enqueue 序列化任务并投递到所属命名空间的 Asynq 队列，返回入队信息。
func (p *publisher) Enqueue(ctx context.Context, job queue.Job) (queue.JobInfo, error) {
	if job == nil {
		return queue.JobInfo{}, errors.New("queue job is nil")
	}
	payload, err := job.Payload()
	if err != nil {
		return queue.JobInfo{}, err
	}
	task := asynq.NewTask(job.Type(), payload)

	options := make([]asynq.Option, 0, len(job.Options())+1)
	options = append(options, asynq.Queue(prefixedQueueName(p.namespace, job.Queue())))
	options = append(options, mapOptions(p.namespace, job.Options())...)

	info, err := p.client.EnqueueContext(ctx, task, options...)
	// 仅框架生成的全局唯一 ID 可将重发冲突视作已接收，普通自定义 ID 仍报告原错误。
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		for _, option := range job.Options() {
			if option.Type == queue.JobOptionTaskID && taskkit.Managed(option.StringValue) {
				return queue.JobInfo{ID: option.StringValue, Type: job.Type(), Queue: job.Queue()}, nil
			}
		}
	}
	if err != nil {
		return queue.JobInfo{}, err
	}
	return queue.JobInfo{
		ID:    info.ID,
		Queue: unprefixQueueName(p.namespace, info.Queue),
		Type:  info.Type,
	}, nil
}

// DeleteTask 按队列名和任务 ID 删除 Asynq 任务，并将未找到等错误转换为队列层错误。
func (i *inspector) DeleteTask(ctx context.Context, queueName, taskID string) error {
	_ = ctx
	if i == nil || i.raw == nil {
		return queue.ErrInspectorUnavailable
	}
	return normalizeInspectorError(i.raw.DeleteTask(prefixedQueueName(i.namespace, queueName), taskID))
}

// CancelProcessing 请求 Asynq 取消正在处理的指定任务。
func (i *inspector) CancelProcessing(ctx context.Context, taskID string) error {
	_ = ctx
	if i == nil || i.raw == nil {
		return queue.ErrInspectorUnavailable
	}
	return normalizeInspectorError(i.raw.CancelProcessing(taskID))
}

// GetActiveTaskAttempt 核对当前命名空间的队列、任务类型和活跃状态，返回本轮投递次数。
func (i *inspector) GetActiveTaskAttempt(_ context.Context, queueName, taskID, taskType string) (int, error) {
	if i == nil || i.raw == nil {
		return 0, queue.ErrInspectorUnavailable
	}
	task, err := i.raw.GetTaskInfo(prefixedQueueName(i.namespace, queueName), taskID)
	if err != nil {
		return 0, normalizeInspectorError(err)
	}
	if task.Type != taskType || task.State != asynq.TaskStateActive || task.IsOrphaned {
		return 0, nil
	}
	return task.Retried + 1, nil
}

// GetQueueStats 读取当前命名空间内指定队列的积压、处理和失败等统计。
func (i *inspector) GetQueueStats(ctx context.Context, queueName string) (*queue.QueueStats, error) {
	_ = ctx
	if i == nil || i.raw == nil {
		return nil, queue.ErrInspectorUnavailable
	}
	info, err := i.raw.GetQueueInfo(prefixedQueueName(i.namespace, queueName))
	if err != nil {
		return nil, normalizeInspectorError(err)
	}
	return convertQueueInfo(info, i.namespace), nil
}

// GetAllQueueStats 枚举当前命名空间可见的队列并返回各自统计。
func (i *inspector) GetAllQueueStats(ctx context.Context) ([]*queue.QueueStats, error) {
	_ = ctx
	if i == nil || i.raw == nil {
		return nil, queue.ErrInspectorUnavailable
	}
	queueNames, err := i.raw.Queues()
	if err != nil {
		return nil, err
	}
	if namespace := strings.TrimSpace(i.namespace); namespace != "" {
		ownQueues := queueNames[:0]
		for _, name := range queueNames {
			if strings.HasPrefix(name, namespace+":") {
				ownQueues = append(ownQueues, name)
			}
		}
		queueNames = ownQueues
	}

	statsByIndex := make([]*queue.QueueStats, len(queueNames))
	errs := make([]error, len(queueNames))
	var wg sync.WaitGroup
	wg.Add(len(queueNames))
	for idx, name := range queueNames {
		idx, name := idx, name
		go func() {
			defer wg.Done()
			info, err := i.raw.GetQueueInfo(name)
			if err != nil {
				if !errors.Is(err, asynq.ErrQueueNotFound) {
					errs[idx] = fmt.Errorf("queue %s: %w", name, err)
				}
				return
			}
			statsByIndex[idx] = convertQueueInfo(info, i.namespace)
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	stats := make([]*queue.QueueStats, 0, len(queueNames))
	for _, item := range statsByIndex {
		if item != nil {
			stats = append(stats, item)
		}
	}
	return stats, nil
}

// convertQueueInfo 将 Asynq 统计转换为业务队列统计，并去除展示名称中的命名空间前缀。
func convertQueueInfo(info *asynq.QueueInfo, namespace string) *queue.QueueStats {
	return &queue.QueueStats{
		Queue:     unprefixQueueName(namespace, info.Queue),
		Size:      info.Size,
		Pending:   info.Pending,
		Active:    info.Active,
		Scheduled: info.Scheduled,
		Retry:     info.Retry,
		Archived:  info.Archived,
		Completed: info.Completed,
		Processed: info.Processed,
		Failed:    info.Failed,
		Paused:    info.Paused,
	}
}

// NewServer 创建 Asynq worker server 和 mux。
func NewServer(cfg *config.Conf, registry queue.Registry) (*asynq.Server, *asynq.ServeMux, error) {
	if cfg == nil {
		cfg = config.GetConfig()
	}
	if cfg == nil {
		return nil, nil, errors.New("queue config is nil")
	}
	if registry == nil {
		return nil, nil, errors.New("queue registry is nil")
	}

	redisOpt, err := newRedisConnOpt(cfg)
	if err != nil {
		return nil, nil, err
	}

	server := asynq.NewServer(redisOpt, asynq.Config{
		Concurrency:    cfg.Queue.Concurrency,
		Queues:         prefixedQueues(cfg.Queue.Namespace, cfg.Queue.Queues),
		StrictPriority: cfg.Queue.StrictPriority,
		ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, task *asynq.Task, err error) {
			if errors.Is(err, asynq.RevokeTask) {
				return
			}
			log.Warn("Asynq task failed",
				zap.String("task_type", task.Type()),
				zap.Error(err))
			recordAsynqTaskError(ctx, task, err)
		}),
	})

	mux := asynq.NewServeMux()
	for _, entry := range registry.Entries() {
		entry := entry
		mux.HandleFunc(entry.TaskType, func(ctx context.Context, task *asynq.Task) error {
			run, err := recordAsynqTaskStart(ctx, task)
			if errors.Is(err, taskcenter.ErrTaskCanceled) {
				return asynq.RevokeTask
			}
			if errors.Is(err, taskcenter.ErrTaskRunStatusChanged) {
				// 超时回调已关闭本次投递，迟到的 handler 无需执行。
				return nil
			}
			if err != nil {
				return err
			}
			if run != nil {
				ctx = taskkit.WithRunID(ctx, run.ID)
			}
			err, finishErr := processAsynqTaskHandler(ctx, run, entry.Handler, task.Payload())
			if finishErr == nil && run != nil && run.CancelRequestedAt != nil {
				return asynq.RevokeTask
			}
			if err == nil {
				return finishErr
			}
			if errors.Is(err, queue.ErrSkipRetry) {
				return fmt.Errorf("%w: %w", err, asynq.SkipRetry)
			}
			return err
		})
	}
	return server, mux, nil
}

// processAsynqTaskHandler 运行实际业务处理器，返回后才确认已结束。本函数不会拦截 Asynq 的 panic 处理。
func processAsynqTaskHandler(ctx context.Context, run *model.TaskRun, handler queue.Handler, payload []byte) (error, error) {
	returned := false
	defer func() {
		if !returned {
			// 处理器异常退出时确认自己已结束，同时保留 Asynq 原有的 panic 报告和普通失败收尾。
			cause := errors.New("task handler exited unexpectedly")
			if err := taskcenter.NewRunRecorder().Finish(ctx, run, taskcenter.RunFinish{
				QueueHandler: &taskcenter.QueueHandlerResult{Err: cause, CancelOnly: true},
			}); err != nil && !errors.Is(err, taskcenter.ErrTaskRunStatusChanged) {
				log.Warn("Record task cancellation after abnormal handler exit failed", zap.Error(err))
			}
		}
	}()
	err := ctx.Err()
	if err == nil && run != nil && taskkit.Managed(run.SourceID) {
		err = taskcenter.NewTaskCenterService().CheckExecution(ctx, run)
	}
	if err == nil {
		err = handler(ctx, payload)
	}
	returned = true
	return err, recordAsynqTaskFinish(ctx, run, err)
}

// recordAsynqTaskStart 使用队列投递信息为本次执行建立任务中心记录。
func recordAsynqTaskStart(ctx context.Context, task *asynq.Task) (*model.TaskRun, error) {
	if task == nil {
		return nil, errors.New("task is nil")
	}

	taskID, _ := asynq.GetTaskID(ctx)
	retryCount, _ := asynq.GetRetryCount(ctx)
	maxRetry, _ := asynq.GetMaxRetry(ctx)
	queueName, _ := asynq.GetQueueName(ctx)

	recorder := taskcenter.NewRunRecorder()
	input := taskcenter.RunStart{
		TaskCode: task.Type(),
		Kind:     model.TaskKindAsync,
		Source:   model.TaskSourceQueue,
		SourceID: taskID,
		Queue:    unprefixQueueName(currentQueueNamespace(), queueName),
		Attempt:  retryCount + 1,
		MaxRetry: maxRetry,
		Payload:  task.Payload(),
	}
	var run *model.TaskRun
	err := retryTaskRecordOnDeadlock(ctx, func() error {
		var err error
		run, err = recorder.Start(ctx, input)
		return err
	})
	if errors.Is(err, taskcenter.ErrTaskCanceled) || errors.Is(err, taskcenter.ErrTaskRunStatusChanged) {
		return nil, err
	}
	if err != nil {
		log.Warn("Record async task start failed",
			zap.String("task_type", task.Type()),
			zap.String("task_id", taskID),
			zap.Error(err))
		return nil, err
	}
	return run, nil
}

// retryTaskRecordOnDeadlock 在 MySQL 已回滚整笔事务时重试记账，最多尝试三次。
func retryTaskRecordOnDeadlock(ctx context.Context, record func() error) error {
	const maxAttempts = 3
	for attempt := 1; ; attempt++ {
		err := record()
		if !taskcenter.IsMySQLDeadlock(err) || attempt == maxAttempts {
			return err
		}

		// 让持锁事务有时间提交，避免多个 Worker 同时重试。
		backoff := time.Duration(25*attempt+rand.IntN(25)) * time.Millisecond
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
		if ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
	}
}

// recordAsynqTaskFinish 将本次 Asynq 执行的结束状态和错误写回任务中心。
func recordAsynqTaskFinish(ctx context.Context, run *model.TaskRun, taskErr error) error {
	if run == nil {
		return nil
	}
	finish := resolveAsynqRunFinish(ctx, taskErr)
	isExport := taskcenter.IsExportTaskCode(run.TaskCode)
	var cancelOnly bool
	if isExport {
		// 导出错误交给 Asynq 的失败回调，在同一事务中核对文件和任务状态。
		// handler 正常返回时文件已经提交，即使此刻队列截止也应计作成功。
		if run.Status == model.TaskRunStatusSuccess {
			return nil
		}
		cancelOnly = taskErr != nil
		finish = taskcenter.RunFinish{}
	}
	finish.QueueHandler = &taskcenter.QueueHandlerResult{Err: taskErr, CancelOnly: cancelOnly}
	finish.FinishedAt = time.Now()
	finish.RecordDeadline = finish.FinishedAt.Add(taskcenter.FinishTimeout)
	finishCtx, cancel := context.WithDeadline(context.WithoutCancel(ctx), finish.RecordDeadline)
	defer cancel()
	recorder := taskcenter.NewRunRecorder()
	initialRun := *run
	err := retryTaskRecordOnDeadlock(finishCtx, func() error {
		// 回滚前记录器可能已修改运行状态，每次记账都从相同的运行快照开始。
		attemptRun := initialRun
		err := recorder.Finish(finishCtx, &attemptRun, finish)
		if attemptRun.CancelRequestedAt != nil {
			// 已持久化的取消请求在记账回滚后依然有效，并决定是否向队列返回错误。
			run.CancelRequestedAt = attemptRun.CancelRequestedAt
		}
		if err == nil {
			attemptRun.CancelRequestedAt = run.CancelRequestedAt
			*run = attemptRun
		}
		return err
	})
	if err != nil && !errors.Is(err, taskcenter.ErrTaskRunStatusChanged) {
		log.Warn("Record async task finish failed",
			zap.String("task_type", run.TaskCode),
			zap.String("task_id", run.SourceID),
			zap.Error(err))
		// 文件已提交但任务记账失败时保留队列重试机会，下次投递可复用已生成的文件。
		if isExport || run.CancelRequestedAt != nil {
			return err
		}
	}
	return nil
}

// resolveAsynqRunFinish 综合处理错误、上下文和剩余重试次数确定本次执行的结束状态。
func resolveAsynqRunFinish(ctx context.Context, taskErr error) taskcenter.RunFinish {
	if taskErr == nil && ctx.Err() != nil {
		taskErr = ctx.Err()
	}
	finish := taskcenter.RunFinish{Error: taskErr}
	if taskErr == nil || errors.Is(taskErr, queue.ErrSkipRetry) {
		return finish
	}
	retryCount, retryOK := asynq.GetRetryCount(ctx)
	maxRetry, maxRetryOK := asynq.GetMaxRetry(ctx)
	if retryOK && maxRetryOK && retryCount < maxRetry {
		finish.Status = model.TaskRunStatusRetrying
	}
	return finish
}

// recordAsynqTaskError 在 Asynq 的失败回调中补记执行状态，因为超时处理不会等待业务处理器返回。
func recordAsynqTaskError(ctx context.Context, task *asynq.Task, taskErr error) {
	if task == nil {
		return
	}
	taskID, ok := asynq.GetTaskID(ctx)
	if !ok || taskID == "" {
		return
	}
	db, err := model.GetDB()
	if err == nil {
		retryCount, _ := asynq.GetRetryCount(ctx)
		err = finishActiveAsynqTask(ctx, db, task.Type(), taskID, retryCount+1, resolveAsynqRunFinish(ctx, taskErr))
	}
	if err != nil {
		log.Warn("Finalize async task failure failed", zap.String("task_type", task.Type()), zap.String("task_id", taskID), zap.Error(err))
	}
}

// finishActiveAsynqTask 锁定指定投递次数对应的运行记录，在事务中完成失败回调的状态写入。
func finishActiveAsynqTask(ctx context.Context, db *gorm.DB, taskCode, taskID string, attempt int, finish taskcenter.RunFinish) error {
	// 队列可能因原上下文超时才调用此处，收尾写库使用独立且有时限的上下文。
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	var export model.SysExportRecord
	finalize := func(tx *gorm.DB, lookup taskcenter.DeliveryRunLookup) error {
		// 通知只使用本次已提交事务读取的导出状态。
		export = model.SysExportRecord{}
		var run model.TaskRun
		// 锁住已有运行记录，避免迟到的失败回调覆盖下一次重投或管理员取消。
		isExport := taskcenter.IsExportTaskCode(taskCode)
		query := tx.Where("task_code = ? AND source_id = ? AND status IN ?", taskCode, taskID, []any{
			model.TaskRunStatusPending, model.TaskRunStatusRunning, model.TaskRunStatusRetrying,
			model.TaskRunStatusFailed, model.TaskRunStatusTimeout, model.TaskRunStatusInterrupted, model.TaskRunStatusCanceling,
		})
		if queueName, ok := asynq.GetQueueName(ctx); ok {
			query = query.Where("queue = ? OR queue = '' OR queue IS NULL", unprefixQueueName(currentQueueNamespace(), queueName))
		}
		if isExport || taskkit.Managed(taskID) {
			// Start 也可能超时。预先创建的排队记录或上一轮重试记录仍属于本次投递。
			query = query.Where("attempt = ? OR (attempt < ? AND status IN ?)", attempt, attempt,
				[]any{model.TaskRunStatusPending, model.TaskRunStatusRetrying})
		} else {
			query = query.Where("attempt = ?", attempt)
		}
		err := lookup.Find(query, &run)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if run.Status == model.TaskRunStatusCanceling || run.CancelRequestedAt != nil {
			// ctx.Done 可以早于业务处理器实际返回，取消只能由实际处理器所在协程收尾。
			return nil
		}
		if run.Attempt < attempt {
			// 本次投递未登记启动，清掉上一轮的开始时间，避免 Finish 将退避等待计入执行耗时。
			run.Attempt, run.Status, run.StartedAt = attempt, model.TaskRunStatusPending, nil
			if err := tx.Model(&run).Updates(map[string]any{"attempt": attempt, "status": run.Status, "started_at": nil}).Error; err != nil {
				return err
			}
		}
		if isExport {
			// 文件可能已落库而 handler 尚未返回。锁住导出记录，使失败收尾与该次成功提交互斥。
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("task_run_id = ?", run.ID).First(&export).Error; err != nil {
				return err
			}
			switch {
			case export.Status == model.TaskRunStatusSuccess:
				finish = taskcenter.RunFinish{}
			case model.IsFailedTaskStatus(export.Status):
				finish.Status = export.Status
				if export.ErrorMessage != "" {
					finish.Error = errors.New(export.ErrorMessage)
				}
			}
		}
		if run.Status == model.TaskRunStatusPending || run.Status == model.TaskRunStatusRunning {
			if err := taskcenter.NewRecorderWithDB(tx).Finish(finishCtx, &run, finish); err != nil {
				return err
			}
		}
		// 已记账的任务无需重复统计，仍可补齐与它关联的导出记录。
		if !isExport || run.Status == model.TaskRunStatusSuccess {
			return nil
		}
		svc := service.NewExportCenterServiceWithDeps(service.ExportCenterServiceDeps{DB: tx})
		token := fmt.Sprintf("%s:attempt:%d", taskID, attempt)
		// 行锁已核实当前投递次数，领取前失败时允许匹配初始空令牌或上一轮已释放的令牌。
		tokens := []string{token, ""}
		if export.Status == model.TaskRunStatusRetrying {
			tokens = append(tokens, export.ExecutionToken)
		}
		export.Status = run.Status
		if run.Status == model.TaskRunStatusRetrying {
			return svc.MarkRetrying(finishCtx, run.ID, finish.Error, tokens...)
		}
		return svc.MarkFailed(finishCtx, run.ID, run.Status, finish.Error, tokens...)
	}
	finishDB := db.WithContext(finishCtx)
	err := retryTaskRecordOnDeadlock(finishCtx, func() error {
		return taskcenter.WithQueueRunTransaction(finishDB, taskCode, taskID, finalize)
	})
	if err != nil || export.TriggerUserID == 0 {
		return err
	}
	// 实时事件与结果通知只采用事务提交后的状态。超时后仍在退出的 worker 不单独投递失败通知。
	notifier := notification.NewServiceWithDeps(notification.ServiceDeps{DB: db})
	if export.Status == model.TaskRunStatusRetrying {
		notifier.PublishExportProgress(finishCtx, notification.ExportProgressInput{
			UserID: export.TriggerUserID, PublicID: export.PublicID, Scene: export.Scene, Status: export.Status,
			Progress: export.Progress, ProcessedCount: export.ProcessedCount, TotalCount: export.TotalCount,
		})
	} else if _, err := notifier.NotifyExportResult(finishCtx, notification.ExportResultInput{
		UserID: export.TriggerUserID, PublicID: export.PublicID, Scene: export.Scene, Status: export.Status, TaskRunID: export.TaskRunID,
	}); err != nil {
		log.Warn("Notify export result failed", zap.Uint("task_run_id", export.TaskRunID), zap.Error(err))
	}
	return nil
}

// currentQueueNamespace 读取生效配置中的队列命名空间，无配置时返回空串。
func currentQueueNamespace() string {
	cfg := config.GetConfig()
	if cfg == nil {
		return ""
	}
	return cfg.Queue.Namespace
}

// newRedisConnOpt 根据入口已确认非空的队列配置，构建共享或独立 Redis 的连接选项。
func newRedisConnOpt(cfg *config.Conf) (asynq.RedisClientOpt, error) {
	// 保留队列原有的三秒读写超时，避免随 go-redis 默认值变化。
	const ioTimeout = 3 * time.Second
	broker := cfg.QueueBroker()
	if !broker.Enabled {
		return asynq.RedisClientOpt{}, errors.New("queue uses default redis, but redis.enable is false")
	}
	host, port := strings.TrimSpace(broker.Host), strings.TrimSpace(broker.Port)
	if host == "" || port == "" {
		return asynq.RedisClientOpt{}, errors.New("queue redis host/port is required")
	}
	return asynq.RedisClientOpt{
		Addr:     host + ":" + port,
		Password: broker.Password, DB: broker.Database,
		ReadTimeout: ioTimeout, WriteTimeout: ioTimeout,
	}, nil
}

// normalizeInspectorError 将 Asynq 的队列和任务查找错误映射为队列层错误。
func normalizeInspectorError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, asynq.ErrQueueNotFound) {
		return queue.ErrQueueNotFound
	}
	if errors.Is(err, asynq.ErrTaskNotFound) {
		return queue.ErrTaskNotFound
	}
	return err
}

// mapOptions 将项目的重试、队列、超时、保留期及任务 ID 转换为 Asynq 选项。
func mapOptions(namespace string, options []queue.JobOption) []asynq.Option {
	mapped := make([]asynq.Option, 0, len(options))
	for _, option := range options {
		switch option.Type {
		case queue.JobOptionMaxRetry:
			mapped = append(mapped, asynq.MaxRetry(option.IntValue))
		case queue.JobOptionQueue:
			mapped = append(mapped, asynq.Queue(prefixedQueueName(namespace, option.StringValue)))
		case queue.JobOptionTimeout:
			mapped = append(mapped, asynq.Timeout(option.DurationValue))
		case queue.JobOptionRetention:
			mapped = append(mapped, asynq.Retention(option.DurationValue))
		case queue.JobOptionTaskID:
			mapped = append(mapped, asynq.TaskID(option.StringValue))
		}
	}
	return mapped
}

// prefixedQueues 为配置的消费者队列添加命名空间。队列表为空时返回权重为 1 的无前缀 default 队列。
func prefixedQueues(namespace string, queues map[string]int) map[string]int {
	if len(queues) == 0 {
		return map[string]int{"default": 1}
	}

	prefixed := make(map[string]int, len(queues))
	for name, priority := range queues {
		prefixed[prefixedQueueName(namespace, name)] = priority
	}
	return prefixed
}

// prefixedQueueName 为队列名添加当前命名空间，空队列名按默认队列处理。
func prefixedQueueName(namespace, name string) string {
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		trimmedName = "default"
	}
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return trimmedName
	}
	return namespace + ":" + trimmedName
}

// unprefixQueueName 去除指定命名空间的队列前缀，供任务记录和统计展示。
func unprefixQueueName(namespace, name string) string {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return name
	}

	prefix := namespace + ":"
	if strings.HasPrefix(name, prefix) {
		return strings.TrimPrefix(name, prefix)
	}
	return name
}
