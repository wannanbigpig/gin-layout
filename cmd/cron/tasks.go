package cron

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/robfig/cron/v3"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/data"
	taskcron "github.com/wannanbigpig/gin-layout/internal/cron"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/cronexpr"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/redisutil"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/service/taskcenter"
)

// loadCronTaskDefinitions 为调度器读取数据库中的定时任务定义，测试时可替换读取函数。
var loadCronTaskDefinitions = loadCronTaskDefinitionsFromDB

// cronDefinitionSyncInterval 定义调度器从数据库核对任务配置的周期。
const cronDefinitionSyncInterval = 5 * time.Second

// cronRuntimeCacheMaxAge 限制高风险任务可继续使用的本地定义快照年龄。
const cronRuntimeCacheMaxAge = cronDefinitionSyncInterval * 3

const (
	// 最近一次任务定义同步成功。
	cronRuntimeSyncSuccess = model.TaskRunStatusSuccess
	// 最近一次任务定义同步失败。
	cronRuntimeSyncFailed = model.TaskRunStatusFailed
)

// cronTaskDefinition 是调度器从任务定义表加载的运行配置。
type cronTaskDefinition struct {
	// 任务中心用来关联定义和执行记录的编码。
	TaskCode string
	// 调度日志中的任务名称。
	TaskName string
	// 数据库保存的触发表达式。
	CronSpec string
	// 用于从内置处理器注册表定位执行函数的名称。
	Handler string
	// 任务定义状态，1=启用，0=停用。
	Status uint8
	// 风险标记，1=高风险，0=普通。
	IsHighRisk uint8
}

// runtimeCronTask 记录本实例已注册的任务条目及最近一次定义同步情况。
type runtimeCronTask struct {
	// 本次注册实际使用的任务定义快照。
	definition cronTaskDefinition
	// 本地 cron 注册条目的 ID，用于替换或移除该条目。
	entryID cron.EntryID
	// 最近一次成功加载该定义的时间，用于检查高风险任务是否过期。
	loadedAt time.Time
	// 最近一次加载或应用定义的错误，空值表示无错误。
	syncErr string
}

// runtimeStateUpdate 保存一次需要写回数据库的调度状态变化。
type runtimeStateUpdate struct {
	// 本次写回状态所对应的任务定义。
	definition cronTaskDefinition
	// 注册状态，1=本实例保有调度条目，0=没有条目。最近一次同步结果由 syncStatus 单独记录。
	activeStatus uint8
	// 当前条目实际使用的表达式。登记新配置失败时仍指向之前的条目。
	activeCronSpec string
	// 当前调度器计划的下次触发时间。零值表示没有下一次调度。
	nextRunAt time.Time
	// 本次同步结果，3=成功，4=失败。
	syncStatus uint8
	// 需要一并写入运行状态的错误原因。
	syncErr error
}

// runtimeCronRegistry 管理本实例的 cron 条目，使其与数据库中的任务定义保持同步。
type runtimeCronRegistry struct {
	reconcileMu sync.Mutex // 串行读取、应用和记录定义，避免旧查询覆盖新状态。
	// 保护任务快照和已写入的状态键。
	mu sync.RWMutex
	// 当前进程的调度器。
	crontab *cron.Cron
	// 本实例调度任务共享的运行上下文。
	ctx context.Context
	// 记录调度器及任务执行信息。
	logger *cronLogger
	// 按任务编码索引本实例的调度条目。
	tasks map[string]runtimeCronTask
	// 最近已落库的状态，用于跳过重复写入。
	stateKeys map[string]string
	// 区分不同调度进程写入的实例标识。
	instance string
	// 读取写回调度状态所使用的数据库。
	stateDB func() (*gorm.DB, error)
}

// startRuntimeDefinitionSync 首次加载定时任务定义，并启动周期同步和变更订阅。
func startRuntimeDefinitionSync(ctx context.Context, crontab *cron.Cron) {
	registry := newRuntimeCronRegistry(ctx, crontab, &cronLogger{})
	registry.reconcileOnce(ctx)
	go registry.loop(ctx, cronDefinitionSyncInterval)
	go registry.subscribeTaskDefinitionChanges(ctx)
}

// newRuntimeCronRegistry 为当前调度实例建立任务注册表和运行状态缓存。
func newRuntimeCronRegistry(ctx context.Context, crontab *cron.Cron, logger *cronLogger) *runtimeCronRegistry {
	if ctx == nil {
		ctx = context.Background()
	}
	return &runtimeCronRegistry{
		crontab:   crontab,
		ctx:       ctx,
		logger:    logger,
		tasks:     make(map[string]runtimeCronTask),
		stateKeys: make(map[string]string),
		instance:  cronSchedulerInstanceID(),
		stateDB:   func() (*gorm.DB, error) { return model.GetDB() },
	}
}

// loop 按指定间隔同步任务定义，收到上下文取消信号后退出。
func (r *runtimeCronRegistry) loop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = cronDefinitionSyncInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.reconcileOnce(ctx)
		}
	}
}

// reconcileOnce 对比数据库定义和已注册任务，串行调整调度条目并写回运行状态。
func (r *runtimeCronRegistry) reconcileOnce(ctx context.Context) {
	if r == nil || r.crontab == nil {
		return
	}
	r.reconcileMu.Lock()
	defer r.reconcileMu.Unlock()
	definitions, err := loadCronTaskDefinitions(ctx)
	if err != nil {
		log.Logger.Warn("同步定时任务定义失败", zap.Error(err))
		r.markSyncFailure(ctx, err)
		return
	}

	now := time.Now()
	next := make(map[string]cronTaskDefinition, len(definitions))
	for _, definition := range definitions {
		code := strings.TrimSpace(definition.TaskCode)
		if code == "" {
			continue
		}
		definition.TaskCode = code
		if definition.TaskName == "" {
			definition.TaskName = taskNameFromCode(code)
		}
		next[code] = definition
	}

	updates := make([]runtimeStateUpdate, 0, len(next))

	r.mu.Lock()
	for code, current := range r.tasks {
		definition, ok := next[code]
		if !ok || definition.Status != model.TaskStatusEnabled || strings.TrimSpace(definition.CronSpec) == "" {
			r.crontab.Remove(current.entryID)
			delete(r.tasks, code)
			if ok {
				updates = r.appendRuntimeStateUpdateIfChanged(updates, definition, model.TaskStatusDisabled, cronRuntimeSyncSuccess, nil)
			} else {
				updates = r.appendRuntimeStateUpdateIfChanged(updates, current.definition, model.TaskStatusDisabled, cronRuntimeSyncSuccess, nil)
			}
			log.Logger.Info("定时任务已从运行调度移除", zap.String("task_code", code))
		}
	}

	for code, definition := range next {
		if definition.Status != model.TaskStatusEnabled || strings.TrimSpace(definition.CronSpec) == "" {
			updates = r.appendRuntimeStateUpdateIfChanged(updates, definition, model.TaskStatusDisabled, cronRuntimeSyncSuccess, nil)
			continue
		}
		current, exists := r.tasks[code]
		if exists && current.definition.CronSpec == definition.CronSpec && current.definition.Handler == definition.Handler && current.definition.IsHighRisk == definition.IsHighRisk {
			current.definition = definition
			current.loadedAt = now
			current.syncErr = ""
			updates = r.appendRuntimeStateUpdateIfChanged(updates, definition, model.TaskStatusEnabled, cronRuntimeSyncSuccess, nil)
			r.tasks[code] = current
			continue
		}
		entryID, err := r.addTask(definition)
		if err != nil {
			log.Logger.Warn("定时任务运行配置注册失败",
				zap.String("task_code", code),
				zap.String("schedule", definition.CronSpec),
				zap.Error(err))
			if exists {
				// 新定义注册失败时保留旧条目，记录失败状态供高风险任务在触发前检查。
				current.syncErr = err.Error()
				r.tasks[code] = current
				updates = r.appendRuntimeStateUpdateIfChanged(updates, definition, model.TaskStatusEnabled, cronRuntimeSyncFailed, err)
			} else {
				updates = r.appendRuntimeStateUpdateIfChanged(updates, definition, model.TaskStatusDisabled, cronRuntimeSyncFailed, err)
			}
			continue
		}
		if exists {
			r.crontab.Remove(current.entryID)
		}
		r.tasks[code] = runtimeCronTask{
			definition: definition,
			entryID:    entryID,
			loadedAt:   now,
		}
		updates = r.appendRuntimeStateUpdateIfChanged(updates, definition, model.TaskStatusEnabled, cronRuntimeSyncSuccess, nil)
	}
	r.mu.Unlock()

	recorded := make([]runtimeStateUpdate, 0, len(updates))
	for _, update := range updates {
		if r.recordRuntimeState(ctx, update) {
			recorded = append(recorded, update)
		}
	}
	r.markRuntimeStatesRecorded(recorded)
}

// addTask 按数据库中的执行器和调度表达式注册任务，返回 cron 条目 ID。
func (r *runtimeCronRegistry) addTask(definition cronTaskDefinition) (cron.EntryID, error) {
	if err := cronexpr.Validate(definition.CronSpec); err != nil {
		return 0, err
	}
	taskName := strings.TrimSpace(definition.TaskName)
	if taskName == "" {
		taskName = taskNameFromCode(definition.TaskCode)
	}
	taskCode := strings.TrimSpace(definition.TaskCode)
	cronSpec := strings.TrimSpace(definition.CronSpec)
	handler := strings.TrimSpace(definition.Handler)
	builder := NewScheduleWithContext(r.ctx, r.logger).
		CallContextE(taskName, func(ctx context.Context) error {
			return taskcron.ExecuteHandler(ctx, handler, nil)
		}).
		EnabledWhen(func(context.Context) bool {
			if !r.taskCanRun(taskCode, cronSpec) {
				return false
			}
			if definition.IsHighRisk == model.TaskHighRisk {
				log.Logger.Warn("高风险定时任务即将执行",
					zap.String("name", taskName),
					zap.String("schedule", cronSpec),
				)
			}
			return true
		}).
		Cron(cronSpec).
		WithoutOverlapping()
	builder.task.taskCode = taskCode
	builder.task.isHighRisk = definition.IsHighRisk == model.TaskHighRisk
	entryID, err := registerScheduledTask(r.crontab, r.logger, r.ctx, builder.task)
	if err != nil {
		return 0, err
	}
	log.Logger.Info("定时任务运行配置已生效",
		zap.String("task_code", taskCode),
		zap.String("schedule", cronSpec),
		zap.String("description", cronexpr.Describe(cronSpec)))
	return entryID, nil
}

// taskCanRun 在触发时复查任务启用状态和表达式，高风险任务还要求同步状态正常且缓存未过期。
func (r *runtimeCronRegistry) taskCanRun(taskCode, cronSpec string) bool {
	taskCode = strings.TrimSpace(taskCode)
	cronSpec = strings.TrimSpace(cronSpec)
	if taskCode == "" {
		return false
	}

	r.mu.RLock()
	current, ok := r.tasks[taskCode]
	r.mu.RUnlock()
	if !ok {
		return false
	}
	definition := current.definition
	if definition.Status != model.TaskStatusEnabled || strings.TrimSpace(definition.CronSpec) != cronSpec {
		return false
	}
	if definition.IsHighRisk == model.TaskHighRisk {
		if current.syncErr != "" {
			log.Logger.Warn("高风险定时任务同步状态异常，跳过执行",
				zap.String("task_code", taskCode),
				zap.String("sync_error", current.syncErr))
			return false
		}
		if current.loadedAt.IsZero() || time.Since(current.loadedAt) > cronRuntimeCacheMaxAge {
			log.Logger.Warn("高风险定时任务运行缓存过期，跳过执行",
				zap.String("task_code", taskCode),
				zap.Time("loaded_at", current.loadedAt))
			return false
		}
	}
	return true
}

// markSyncFailure 为已加载的任务记录定义同步失败的状态和原因。
func (r *runtimeCronRegistry) markSyncFailure(ctx context.Context, syncErr error) {
	if r == nil || syncErr == nil {
		return
	}
	updates := make([]runtimeStateUpdate, 0)
	r.mu.Lock()
	for code, current := range r.tasks {
		current.syncErr = syncErr.Error()
		updates = r.appendRuntimeStateUpdateIfChanged(updates, current.definition, current.definition.Status, cronRuntimeSyncFailed, syncErr)
		r.tasks[code] = current
	}
	r.mu.Unlock()
	recorded := make([]runtimeStateUpdate, 0, len(updates))
	for _, update := range updates {
		if r.recordRuntimeState(ctx, update) {
			recorded = append(recorded, update)
		}
	}
	r.markRuntimeStatesRecorded(recorded)
}

// subscribeTaskDefinitionChanges 订阅 Redis 任务变更通知，收到通知后重新核对调度表。
func (r *runtimeCronRegistry) subscribeTaskDefinitionChanges(ctx context.Context) {
	var subscription redisutil.DynamicSubscription
	defer subscription.Close()
	refresh := func() <-chan *redis.Message {
		return subscription.Refresh(ctx, data.RedisClient(), redisutil.Channel(taskcenter.TaskDefinitionChangeChannel))
	}
	messages := refresh()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			messages = refresh()
		case message, ok := <-messages:
			if !ok {
				subscription.Reset()
				messages = nil
				continue
			}
			if message == nil {
				continue
			}
			payload, valid := taskcenter.DecodeTaskDefinitionChangePayload(message.Payload)
			if !valid {
				continue
			}
			log.Logger.Info("收到任务定义变更通知", zap.String("task_code", payload.TaskCode))
			r.reconcileOnce(ctx)
		}
	}
}

// appendRuntimeStateUpdateIfChanged 比较上次写入的状态，只把有变化的任务加入待更新列表。
func (r *runtimeCronRegistry) appendRuntimeStateUpdateIfChanged(updates []runtimeStateUpdate, definition cronTaskDefinition, activeStatus uint8, syncStatus uint8, syncErr error) []runtimeStateUpdate {
	update := runtimeStateUpdate{
		definition:   definition,
		activeStatus: activeStatus,
		syncStatus:   syncStatus,
		syncErr:      syncErr,
	}
	code := strings.TrimSpace(definition.TaskCode)
	if task, ok := r.tasks[code]; ok && activeStatus == model.TaskStatusEnabled {
		update.activeCronSpec = strings.TrimSpace(task.definition.CronSpec)
		update.nextRunAt = r.crontab.Entry(task.entryID).Next
	}
	if code == "" || r.stateKeys[code] == runtimeStateKey(update) {
		return updates
	}
	return append(updates, update)
}

// markRuntimeStatesRecorded 缓存已成功写入的任务状态，供后续同步去重。
func (r *runtimeCronRegistry) markRuntimeStatesRecorded(updates []runtimeStateUpdate) {
	if len(updates) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, update := range updates {
		code := strings.TrimSpace(update.definition.TaskCode)
		if code == "" {
			continue
		}
		r.stateKeys[code] = runtimeStateKey(update)
	}
}

// runtimeStateKey 将任务定义、调度状态和同步错误组合成用于识别变化的键。
func runtimeStateKey(update runtimeStateUpdate) string {
	errText := ""
	if update.syncErr != nil {
		errText = truncateRuntimeSyncError(update.syncErr.Error())
	}
	return fmt.Sprintf("%s|%s|%d|%s|%d|%d|%s",
		strings.TrimSpace(update.definition.TaskCode),
		strings.TrimSpace(update.definition.CronSpec),
		update.activeStatus,
		update.activeCronSpec,
		update.nextRunAt.Unix(),
		update.syncStatus,
		errText)
}

// recordRuntimeState 将任务在当前调度实例上的运行状态写入数据库并返回是否成功。
func (r *runtimeCronRegistry) recordRuntimeState(ctx context.Context, update runtimeStateUpdate) bool {
	code := strings.TrimSpace(update.definition.TaskCode)
	if r == nil || code == "" {
		return false
	}
	db, err := r.stateDB()
	if err != nil {
		return false
	}
	if !db.Migrator().HasTable(model.NewCronTaskState().TableName()) {
		return false
	}
	if !db.Migrator().HasColumn(model.NewCronTaskState(), "active_status") {
		return false
	}

	now := utils.FormatDate{Time: time.Now()}
	state := model.NewCronTaskState()
	state.TaskCode = code
	state.CronSpec = strings.TrimSpace(update.definition.CronSpec)
	state.ActiveStatus = update.activeStatus
	state.ActiveCronSpec = update.activeCronSpec
	if !update.nextRunAt.IsZero() {
		state.NextRunAt = &utils.FormatDate{Time: update.nextRunAt}
	}
	state.LastSyncAt = &now
	state.LastSyncStatus = update.syncStatus
	state.SchedulerInstance = r.instance
	if update.syncErr != nil {
		state.LastSyncError = truncateRuntimeSyncError(update.syncErr.Error())
	}

	assignments := []string{
		"cron_spec",
		"active_status",
		"active_cron_spec",
		"next_run_at",
		"last_sync_at",
		"last_sync_status",
		"last_sync_error",
		"scheduler_instance",
		"updated_at",
	}
	if err := db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "task_code"}},
		DoUpdates: clause.AssignmentColumns(assignments),
	}).Create(state).Error; err != nil {
		log.Logger.Warn("记录定时任务运行同步状态失败",
			zap.String("task_code", code),
			zap.Error(err))
		return false
	}
	return true
}

// truncateRuntimeSyncError 截短过长的调度同步错误，限制写入状态记录的文本长度。
func truncateRuntimeSyncError(raw string) string {
	// 最多保留 8 KiB 原始错误内容，超出部分用截断标记代替。
	const limit = 8 * 1024
	if len(raw) <= limit {
		return raw
	}
	return raw[:limit] + "...(truncated)"
}

// cronSchedulerInstanceID 组合主机名、进程号和启动时的时间戳以区分调度实例。
func cronSchedulerInstanceID() string {
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	return fmt.Sprintf("%s:%d:%d", host, os.Getpid(), time.Now().UnixNano())
}

// loadCronTaskDefinitionsFromDB 从任务定义表加载定时任务，并转换为调度器使用的结构。
func loadCronTaskDefinitionsFromDB(ctx context.Context) ([]cronTaskDefinition, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}

	rows := make([]struct {
		Code       string // 调度定义的唯一编码。
		CronSpec   string // 含秒的 cron 表达式。
		Handler    string // 注册到调度器的处理器标识。
		Status     uint8  // 定义状态，0=停用，1=启用。
		IsHighRisk uint8  // 执行风险，0=普通，1=高风险。
	}, 0)
	if err := db.WithContext(ctx).Model(&model.TaskDefinition{}).
		Select("code", "cron_spec", "handler", "status", "is_high_risk").
		Where("kind = ? AND deleted_at = 0", model.TaskKindCron).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	definitions := make([]cronTaskDefinition, 0, len(rows))
	for _, row := range rows {
		definitions = append(definitions, cronTaskDefinition{
			TaskCode:   strings.TrimSpace(row.Code),
			TaskName:   taskNameFromCode(row.Code),
			CronSpec:   strings.TrimSpace(row.CronSpec),
			Handler:    strings.TrimSpace(row.Handler),
			Status:     row.Status,
			IsHighRisk: row.IsHighRisk,
		})
	}
	return definitions, nil
}

// taskNameFromCode 从任务编码提取展示名，在存在时去除 cron: 前缀。
func taskNameFromCode(code string) string {
	code = strings.TrimSpace(code)
	if strings.HasPrefix(code, "cron:") {
		trimmed := strings.TrimPrefix(code, "cron:")
		if trimmed != "" {
			return trimmed
		}
	}
	return code
}
