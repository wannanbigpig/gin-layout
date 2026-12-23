package cron

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/cronexpr"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/service/taskcenter"
)

// Scheduler 提供链式的任务注册方式。
type Scheduler struct {
	// 写入调度日志及被捕获的任务异常。
	logger *cronLogger
	// 传播调度进程的取消信号。
	ctx context.Context
	// 等待注册到 cron 的任务集合。
	tasks []*scheduledTask
}

// scheduledTask 保存单个定时任务的触发规则、启用条件和执行函数。
type scheduledTask struct {
	// 任务定义使用的稳定编码。
	taskCode string
	// 展示和记录日志时使用的任务名称。
	name string
	// cron 调度表达式。
	spec string
	// 构造调度表达式时产生的错误，注册时返回给调用方。
	specErr error
	// 下一次触发时执行的任务逻辑。
	run func(context.Context) error
	// 触发前重新判断任务是否仍允许执行。
	enabledWhen func(context.Context) bool
	// 上一次执行尚未结束时是否跳过本次触发。
	skipIfRun bool
	// 高风险任务执行前还要求取得跨实例互斥锁。
	isHighRisk bool
}

// TaskBuilder 用于链式声明任务调度规则。
type TaskBuilder struct {
	// 本次链式配置所修改的调度条目。
	task *scheduledTask
}

// taskLockReleaseTimeout 限制高风险任务结束后释放分布式锁的等待时间。
const taskLockReleaseTimeout = 3 * time.Second

// cronRecordTimeout 限制单个记账阶段和该阶段全部重试的总耗时。
const cronRecordTimeout = 3 * time.Second

// cronRecordMaxAttempts 是同一记账阶段的最大写入次数，含首次写入。
const cronRecordMaxAttempts = 3

// cronTaskLock 表示高风险定时任务执行期间持有的跨实例互斥锁。
type cronTaskLock interface {
	// Release 释放本次执行持有的定时任务锁。
	Release(context.Context) error
}

// NewSchedule 创建任务声明器。
func NewSchedule(logger *cronLogger) *Scheduler {
	return NewScheduleWithContext(context.Background(), logger)
}

// NewScheduleWithContext 创建带运行上下文的任务声明器。
func NewScheduleWithContext(ctx context.Context, logger *cronLogger) *Scheduler {
	if ctx == nil {
		ctx = context.Background()
	}
	return &Scheduler{
		logger: logger,
		ctx:    ctx,
		tasks:  make([]*scheduledTask, 0, 4),
	}
}

// Call 注册一个函数任务，默认启用防重入。
func (s *Scheduler) Call(name string, fn func()) *TaskBuilder {
	task := &scheduledTask{
		name:      name,
		run:       func(context.Context) error { fn(); return nil },
		skipIfRun: true,
	}
	s.tasks = append(s.tasks, task)
	return &TaskBuilder{task: task}
}

// CallE 注册一个返回 error 的函数任务。
func (s *Scheduler) CallE(name string, fn func() error) *TaskBuilder {
	task := &scheduledTask{
		name:      name,
		run:       func(context.Context) error { return fn() },
		skipIfRun: true,
	}
	s.tasks = append(s.tasks, task)
	return &TaskBuilder{task: task}
}

// CallContextE 注册一个接收运行上下文并返回 error 的函数任务。
func (s *Scheduler) CallContextE(name string, fn func(context.Context) error) *TaskBuilder {
	task := &scheduledTask{
		name:      name,
		run:       fn,
		skipIfRun: true,
	}
	s.tasks = append(s.tasks, task)
	return &TaskBuilder{task: task}
}

// Cron 直接使用 cron 表达式。
func (b *TaskBuilder) Cron(spec string) *TaskBuilder {
	b.task.spec = spec
	return b
}

// EnabledWhen 在任务触发时动态判断是否执行，适合读取后台运营开关。
func (b *TaskBuilder) EnabledWhen(fn func(context.Context) bool) *TaskBuilder {
	b.task.enabledWhen = fn
	return b
}

// EveryFiveSeconds 每 5 秒执行一次，适合本地测试任务。
func (b *TaskBuilder) EveryFiveSeconds() *TaskBuilder {
	return b.Cron("0/5 * * * * *")
}

// DailyAt 每天固定时间执行，支持 HH:MM 或 HH:MM:SS。
func (b *TaskBuilder) DailyAt(value string) *TaskBuilder {
	spec, err := dailyAtSpec(value)
	if err != nil {
		b.task.specErr = err
		return b
	}
	b.task.spec = spec
	return b
}

// WithoutOverlapping 表示任务执行期间跳过重入。
func (b *TaskBuilder) WithoutOverlapping() *TaskBuilder {
	b.task.skipIfRun = true
	return b
}

// AllowOverlap 允许任务重入。
func (b *TaskBuilder) AllowOverlap() *TaskBuilder {
	b.task.skipIfRun = false
	return b
}

// Register 把声明过的任务统一注册到 cron 实例中。
func (s *Scheduler) Register(crontab *cron.Cron) error {
	for _, task := range s.tasks {
		if _, err := registerScheduledTask(crontab, s.logger, s.taskContext(), task); err != nil {
			return err
		}
	}
	return nil
}

// registerScheduledTask 校验任务的调度表达式，将封装后的任务加入 cron 并返回条目 ID。
func registerScheduledTask(crontab *cron.Cron, logger *cronLogger, ctx context.Context, task *scheduledTask) (cron.EntryID, error) {
	if task.specErr != nil {
		return 0, fmt.Errorf("定时任务 %s 调度表达式无效: %w", task.name, task.specErr)
	}
	if task.spec == "" {
		return 0, fmt.Errorf("定时任务 %s 缺少调度表达式", task.name)
	}

	chain := cron.NewChain(cron.Recover(logger))
	if task.skipIfRun {
		chain = cron.NewChain(
			cron.SkipIfStillRunning(logger),
			cron.Recover(logger),
		)
	}

	entryID, err := crontab.AddJob(task.spec, chain.Then(recordedJob(ctx, task)))
	if err != nil {
		return 0, fmt.Errorf("添加定时任务失败 [%s] (schedule: %s): %w", task.name, task.spec, err)
	}

	log.Logger.Info("定时任务添加成功",
		zap.String("name", task.name),
		zap.String("schedule", task.spec),
		zap.Bool("skip_if_still_running", task.skipIfRun),
	)
	return entryID, nil
}

// recordedJob 使用调度器的上下文封装任务，使每次触发都经过执行记录流程。
func (s *Scheduler) recordedJob(task *scheduledTask) cron.Job {
	return recordedJob(s.taskContext(), task)
}

// recordedJob 检查启用条件后执行并记录任务，高风险任务先获取分布式锁。
func recordedJob(ctx context.Context, task *scheduledTask) cron.Job {
	return cron.FuncJob(func() {
		if task == nil || task.run == nil {
			return
		}

		triggeredAt := time.Now()
		if ctx == nil {
			ctx = context.Background()
		}
		taskCode := task.taskCode
		if taskCode == "" {
			taskCode = "cron:" + task.name
		}
		if task.enabledWhen != nil && !task.enabledWhen(ctx) {
			log.Logger.Info("定时任务已停用，跳过执行", zap.String("name", task.name))
			return
		}

		// 高危 cron 任务需要获取分布式锁，防止多实例并发执行。
		if task.isHighRisk {
			lock, lockErr := acquireCronTaskLock(ctx, taskCode)
			if lockErr != nil {
				log.Logger.Error("高危定时任务获取分布式锁失败，跳过执行",
					zap.String("name", task.name),
					zap.String("task_code", taskCode),
					zap.Error(lockErr))
				return
			}
			defer releaseCronTaskLock(ctx, lock, task.name, taskCode)
		}

		recorder := taskcenter.NewRunRecorder()
		taskLogger := log.Logger.With(zap.String("name", task.name), zap.String("task_code", taskCode))
		startInput := taskcenter.RunStart{
			TaskCode: taskCode,
			Kind:     model.TaskKindCron,
			Source:   model.TaskSourceCron,
			SourceID: task.name,
			CronSpec: task.spec,
		}
		var run *model.TaskRun
		startLogger := taskLogger.With(zap.Time("triggered_at", triggeredAt))
		startCtx, cancelStart := context.WithTimeout(ctx, cronRecordTimeout)
		attempts, recordErr := retryCronRecord(startCtx, startLogger, "开始", taskcenter.IsMySQLDeadlock, func() error {
			var err error
			run, err = recorder.Start(startCtx, startInput)
			if err == nil && (run == nil || run.ID == 0) {
				return errors.New("开始记录未返回有效的运行 ID")
			}
			return err
		})
		cancelStart()
		if recordErr != nil {
			// 先取得已提交的运行记录，业务执行后才能按该 ID 追踪和记账。
			incidentID := reportCronRecordIncident(ctx, startLogger, taskcenter.CronIncidentStart, taskCode, 0, attempts, recordErr)
			startLogger.Error("记录定时任务开始失败，跳过本轮",
				zap.String("incident_id", incidentID),
				zap.Int("attempts", attempts),
				zap.Error(recordErr))
			return
		}

		var err error
		var stats *taskcenter.DispatchStats
		defer func() {
			finishedAt := time.Now()
			runLogger := taskLogger.With(zap.Uint("run_id", run.ID))
			if err != nil {
				runLogger.Error("定时任务执行失败", zap.Error(err))
			}

			finishInput := taskcenter.RunFinish{Error: err, FinishedAt: finishedAt, Dispatch: stats}
			nextRunAt, nextRunErr := calculateNextRunAt(task.spec, finishedAt)
			if nextRunErr != nil {
				log.Logger.Warn("计算定时任务下次执行时间失败",
					zap.String("name", task.name),
					zap.String("schedule", task.spec),
					zap.Error(nextRunErr))
			}
			finishInput.NextRunAt = nextRunAt

			// 停机取消业务后仍尝试落终态。重试沿用同一运行 ID 和业务结果。
			finishCtx, cancelFinish := context.WithTimeout(context.WithoutCancel(ctx), cronRecordTimeout)
			defer cancelFinish()
			finishLogger := runLogger.With(zap.Time("finished_at", finishedAt))
			attempts, recordErr := retryCronRecord(finishCtx, finishLogger, "结束", func(err error) bool {
				return !errors.Is(err, taskcenter.ErrTaskRunStatusChanged)
			}, func() error {
				return recorder.Finish(finishCtx, run, finishInput)
			})
			if recordErr != nil {
				incidentID := reportCronRecordIncident(ctx, finishLogger, taskcenter.CronIncidentFinish, taskCode, run.ID, attempts, recordErr)
				finishLogger.Error("记录定时任务结束失败，统计结果待确认",
					zap.String("incident_id", incidentID),
					zap.Int("attempts", attempts),
					zap.NamedError("execution_error", err),
					zap.Error(recordErr))
			}
		}()
		defer func() {
			if failure := recover(); failure != nil {
				err = fmt.Errorf("cron handler panic: %v", failure)
				panic(failure) // 先执行上述收尾，再交给外层 cron.Recover 记录堆栈。
			}
		}()
		stats, err = taskcenter.NewTaskCenterService().RunCron(ctx, run, task.run)
	})
}

// reportCronRecordIncident 尝试上报供后台查看的异常，并保留 Redis 写入失败原因。
func reportCronRecordIncident(ctx context.Context, logger *zap.Logger, phase, taskCode string, runID uint, attempts int, cause error) string {
	id, err := taskcenter.ReportCronRecordIncident(ctx, phase, taskCode, runID, attempts, cause)
	if err != nil {
		logger.Warn("写入定时任务记录异常失败", zap.String("incident_id", id), zap.Error(err))
	}
	return id
}

// retryCronRecord 在当前记账阶段的期限内有限重试，并保留导致本轮失败的原始错误。
func retryCronRecord(ctx context.Context, logger *zap.Logger, stage string, retryable func(error) bool, write func() error) (int, error) {
	var causes []error
	for attempt := 1; ; attempt++ {
		err := write()
		if err == nil {
			return attempt, nil
		}
		causes = append(causes, err)
		if attempt == cronRecordMaxAttempts || !retryable(err) {
			return attempt, errors.Join(causes...)
		}

		// 给已持有锁的事务留出提交时间，并错开同一秒触发的任务。
		backoff := time.Duration(25*attempt+rand.IntN(25)) * time.Millisecond
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
		if ctx.Err() != nil {
			return attempt, errors.Join(append(causes, ctx.Err())...)
		}
		logger.Warn("定时任务记录写入失败，正在重试",
			zap.String("stage", stage),
			zap.Int("attempt", attempt),
			zap.Error(err))
	}
}

// taskContext 返回调度器的执行上下文，未设置时使用后台上下文。
func (s *Scheduler) taskContext() context.Context {
	if s == nil || s.ctx == nil {
		return context.Background()
	}
	return s.ctx
}

// calculateNextRunAt 根据调度表达式计算基准时间之后的下一次触发时间。
func calculateNextRunAt(spec string, base time.Time) (*time.Time, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}

	schedule, err := cronexpr.Parse(spec)
	if err != nil {
		return nil, err
	}

	nextRunAt := schedule.Next(base)
	if nextRunAt.IsZero() {
		return nil, nil
	}
	return &nextRunAt, nil
}

// dailyAtSpec 将每天执行的时分或时分秒转换为 cron 表达式。
func dailyAtSpec(value string) (string, error) {
	parts := strings.Split(value, ":")
	switch len(parts) {
	case 2:
		hour, err := parseTimePart("hour", parts[0], 0, 23)
		if err != nil {
			return "", err
		}
		minute, err := parseTimePart("minute", parts[1], 0, 59)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("0 %d %d * * *", minute, hour), nil
	case 3:
		hour, err := parseTimePart("hour", parts[0], 0, 23)
		if err != nil {
			return "", err
		}
		minute, err := parseTimePart("minute", parts[1], 0, 59)
		if err != nil {
			return "", err
		}
		second, err := parseTimePart("second", parts[2], 0, 59)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d %d %d * * *", second, minute, hour), nil
	default:
		return "", fmt.Errorf("invalid daily time format: %s", value)
	}
}

// parseTimePart 解析每日执行时间中的一个数字，并检查该时间分量是否在允许范围内。
func parseTimePart(name, raw string, min, max int) (int, error) {
	raw = strings.TrimSpace(raw)
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid %s value %q", name, raw)
	}
	if value < min || value > max {
		return 0, fmt.Errorf("%s value out of range [%d,%d]: %d", name, min, max, value)
	}
	return value, nil
}

// acquireCronTaskLock 获取高风险定时任务分布式锁。
// Redis 不可用时返回 error（fail-closed）。
var acquireCronTaskLock = func(ctx context.Context, taskCode string) (cronTaskLock, error) {
	client := data.RedisClient()
	if client == nil {
		return nil, fmt.Errorf("redis 不可用，无法获取高危任务锁")
	}
	lock := taskcenter.NewTaskLock(client, taskCode)
	if err := lock.Acquire(ctx); err != nil {
		return nil, err
	}
	return lock, nil
}

// releaseCronTaskLock 在独立的超时上下文中释放执行锁，使任务取消后仍有机会解锁。
func releaseCronTaskLock(ctx context.Context, lock cronTaskLock, taskName, taskCode string) {
	if ctx == nil {
		ctx = context.Background()
	}
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), taskLockReleaseTimeout)
	defer cancel()
	if err := lock.Release(releaseCtx); err != nil {
		log.Logger.Error("高危定时任务释放分布式锁失败",
			zap.String("name", taskName),
			zap.String("task_code", taskCode),
			zap.Error(err))
	}
}
