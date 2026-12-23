package taskcron

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/jobs"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/cronexpr"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/sys_config"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
)

const (
	// 演示的任务定义编码。
	TaskCodeCronDemo = "cron:demo"
	// 重建系统数据的任务定义编码。
	retiredResetTaskCode = "cron:reset-system-data"
	// 将文件最近访问时间批量落库的任务定义编码。
	TaskCodeCronFileAccessFlush = "cron:file-access-flush"
	// 清理过期文件的任务定义编码。
	TaskCodeCronCleanExpiredFiles = "cron:clean-expired-files"
	// 清理审计日志的任务定义编码。
	TaskCodeCronCleanAuditLogs = "cron:clean-audit-logs"
	// 发送待办提醒的任务定义编码。
	TaskCodeCronTodoReminder = "cron:todo-reminder"

	// 演示的执行器注册名。
	HandlerCronDemo = "cron.demo"
	// 重建系统数据的执行器注册名。
	retiredResetHandler = "cron.reset-system-data"
	// 将文件最近访问时间批量落库的执行器注册名。
	HandlerCronFileAccessFlush = "cron.file-access-flush"
	// 清理过期文件的执行器注册名。
	HandlerCronCleanExpiredFiles = "cron.clean-expired-files"
	// 清理审计日志的执行器注册名。
	HandlerCronCleanAuditLogs = "cron.clean-audit-logs"
	// 发送待办提醒的执行器注册名。
	HandlerCronTodoReminder = "cron.todo-reminder"
)

// cronLogTimeFormat 定时任务日志展示本地时间的格式。
const cronLogTimeFormat = "2006-01-02 15:04:05"

// HandlerFunc 是内置定时任务的执行入口，接收本次执行上下文和参数。
type HandlerFunc func(ctx context.Context, payload map[string]any) error

// TaskDefinitionSyncReport 描述一次内置任务定义同步结果。
type TaskDefinitionSyncReport struct {
	// 是否可访问任务定义表。
	TableAvailable bool
	// 本轮检查的内置任务定义数。
	Total int
	// 数据库中新插入的定义数。
	Inserted int
	// 已存在且更新了受代码管理字段的定义数。
	Updated int
	// 本轮无需改动的定义数。
	Unchanged int
}

var (
	// handlersMu 保护定时任务处理函数的注册和查找。
	handlersMu sync.RWMutex
	// handlers 按处理器名称保存内置及运行时注册的定时任务执行函数。
	handlers = map[string]HandlerFunc{
		HandlerCronDemo: func(_ context.Context, _ map[string]any) error {
			log.Logger.Info("计划任务 demo 执行：", zap.String("time", time.Now().Format(cronLogTimeFormat)))
			return nil
		},
		HandlerCronCleanExpiredFiles: CleanExpiredFilesHandler,
		HandlerCronCleanAuditLogs:    CleanAuditLogsHandler,
		HandlerCronTodoReminder:      TodoReminderHandler,
	}
)

// RegisterHandler 将执行函数注册到指定的定时任务处理器名称下。
func RegisterHandler(handler string, fn HandlerFunc) error {
	handler = strings.TrimSpace(handler)
	if handler == "" || fn == nil {
		return fmt.Errorf("handler name and function must not be empty")
	}
	handlersMu.Lock()
	defer handlersMu.Unlock()
	if _, exists := handlers[handler]; exists || isDispatchHandler(handler) {
		return fmt.Errorf("duplicate cron handler registration: %s", handler)
	}
	handlers[handler] = fn
	return nil
}

// ExecuteHandler 按名称查找并执行定时任务处理器，未知名称返回错误。
func ExecuteHandler(ctx context.Context, handler string, payload map[string]any) error {
	handler = strings.TrimSpace(handler)
	handlersMu.RLock()
	fn, ok := handlers[handler]
	handlersMu.RUnlock()
	if !ok {
		if spec, found := taskkit.DispatchCron(handler); found {
			if !config.GetConfig().Queue.Enable {
				return queue.ErrPublisherUnavailable
			}
			submit, ok := ctx.Value(submitterKey{}).(taskkit.Submitter)
			if !ok {
				return errors.New("missing cron submitter")
			}
			return spec.Handle(ctx, payload, submit)
		}
		return fmt.Errorf("unsupported cron handler: %s", handler)
	}
	return fn(ctx, payload)
}

// RegisterBuiltinHandlers 集中注册系统内置 cron handler。
// 调用方需保证此函数仅被调用一次（通常由 bootstrap 在数据源初始化完成后触发）。
func RegisterBuiltinHandlers() error {
	return RegisterHandler(HandlerCronFileAccessFlush, func(ctx context.Context, payload map[string]any) error {
		_ = payload
		return service.FlushFileAccessPending(ctx)
	})
}

// BuiltinTaskDefinitions 返回系统内置任务定义（任务中心列表与 cron 注册共用此定义源）。
func BuiltinTaskDefinitions(_ *config.Conf) []model.TaskDefinition {
	return append(builtinDefinitions(), taskkit.Definitions()...)
}

// builtinDefinitions 保留框架原有定义，不向历史兼容消费者注册新业务。
func builtinDefinitions() []model.TaskDefinition {
	demoStatus := model.TaskStatusEnabled
	if !sys_config.BoolValue(sys_config.TaskCronDemoEnabledConfigKey, false) {
		demoStatus = model.TaskStatusDisabled
	}

	return []model.TaskDefinition{
		{
			Code:                         jobs.AuditLogTaskType,
			Name:                         "请求日志异步落库",
			Kind:                         model.TaskKindAsync,
			Queue:                        jobs.AuditQueueName,
			CronSpec:                     "",
			Handler:                      "jobs.audit_log.write",
			Status:                       model.TaskStatusEnabled,
			AllowManual:                  model.TaskManualNotAllowed,
			AllowRetry:                   model.TaskRetryAllowed,
			IsHighRisk:                   model.TaskNotHighRisk,
			RecordSuccessMode:            model.TaskRecordSuccessNone,
			RecordSuccessRate:            0,
			RecordSuccessIntervalSeconds: 0,
			RecordDetailOnManual:         1,
			RecordDetailOnFailure:        1,
			Remark:                       "写入 request_logs 审计日志",
		},
		{
			Code:                         jobs.TypeExportRequestLog,
			Name:                         "请求日志导出",
			Kind:                         model.TaskKindAsync,
			Queue:                        jobs.ExportRequestLogQueue,
			CronSpec:                     "",
			Handler:                      "jobs.export_request_log",
			Status:                       model.TaskStatusEnabled,
			AllowManual:                  model.TaskManualNotAllowed,
			AllowRetry:                   model.TaskRetryAllowed,
			IsHighRisk:                   model.TaskNotHighRisk,
			RecordSuccessMode:            model.TaskRecordSuccessAll,
			RecordSuccessRate:            100,
			RecordSuccessIntervalSeconds: 0,
			RecordDetailOnManual:         1,
			RecordDetailOnFailure:        1,
			Remark:                       "异步导出请求日志为 CSV 文件",
		},
		{
			Code:                         jobs.TypeExportFileList,
			Name:                         "文件资源导出",
			Kind:                         model.TaskKindAsync,
			Queue:                        jobs.ExportFileListQueue,
			CronSpec:                     "",
			Handler:                      "jobs.export_file_list",
			Status:                       model.TaskStatusEnabled,
			AllowManual:                  model.TaskManualNotAllowed,
			AllowRetry:                   model.TaskRetryAllowed,
			IsHighRisk:                   model.TaskNotHighRisk,
			RecordSuccessMode:            model.TaskRecordSuccessAll,
			RecordSuccessRate:            100,
			RecordSuccessIntervalSeconds: 0,
			RecordDetailOnManual:         1,
			RecordDetailOnFailure:        1,
			Remark:                       "异步导出文件资源为 CSV 文件",
		},
		{
			Code:                         TaskCodeCronDemo,
			Name:                         "演示定时任务",
			Kind:                         model.TaskKindCron,
			Queue:                        "",
			CronSpec:                     "0/5 * * * * *",
			Handler:                      HandlerCronDemo,
			Status:                       demoStatus,
			AllowManual:                  model.TaskManualAllowed,
			AllowRetry:                   model.TaskRetryNotAllowed,
			IsHighRisk:                   model.TaskNotHighRisk,
			RecordSuccessMode:            model.TaskRecordSuccessInterval,
			RecordSuccessRate:            100,
			RecordSuccessIntervalSeconds: 300,
			RecordDetailOnManual:         1,
			RecordDetailOnFailure:        1,
			Remark:                       "开发演示任务",
		},

		{
			Code:                         TaskCodeCronFileAccessFlush,
			Name:                         "文件访问时间聚合落库",
			Kind:                         model.TaskKindCron,
			Queue:                        "",
			CronSpec:                     "0 * * * * *",
			Handler:                      HandlerCronFileAccessFlush,
			Status:                       model.TaskStatusEnabled,
			AllowManual:                  model.TaskManualAllowed,
			AllowRetry:                   model.TaskRetryNotAllowed,
			IsHighRisk:                   model.TaskNotHighRisk,
			RecordSuccessMode:            model.TaskRecordSuccessInterval,
			RecordSuccessRate:            100,
			RecordSuccessIntervalSeconds: 900,
			RecordDetailOnManual:         1,
			RecordDetailOnFailure:        1,
			Remark:                       "每分钟将 upload_files.last_accessed_at 从 Redis ZSet 批量落库",
		},
		{
			Code:                         TaskCodeCronCleanExpiredFiles,
			Name:                         "自动清理过期临时文件",
			Kind:                         model.TaskKindCron,
			Queue:                        "",
			CronSpec:                     "0 0 3 * * *",
			Handler:                      HandlerCronCleanExpiredFiles,
			Status:                       model.TaskStatusEnabled,
			AllowManual:                  model.TaskManualAllowed,
			AllowRetry:                   model.TaskRetryNotAllowed,
			IsHighRisk:                   model.TaskNotHighRisk,
			RecordSuccessMode:            model.TaskRecordSuccessAll,
			RecordSuccessRate:            100,
			RecordSuccessIntervalSeconds: 0,
			RecordDetailOnManual:         1,
			RecordDetailOnFailure:        1,
			Remark:                       "自动物理清理系统内所有已过期的临时导出/上传文件及物理介质",
		},
		{
			Code:                         TaskCodeCronTodoReminder,
			Name:                         "待办到期提醒",
			Kind:                         model.TaskKindCron,
			Queue:                        "",
			CronSpec:                     "0 * * * * *",
			Handler:                      HandlerCronTodoReminder,
			Status:                       model.TaskStatusEnabled,
			AllowManual:                  model.TaskManualAllowed,
			AllowRetry:                   model.TaskRetryNotAllowed,
			IsHighRisk:                   model.TaskNotHighRisk,
			RecordSuccessMode:            model.TaskRecordSuccessInterval,
			RecordSuccessRate:            100,
			RecordSuccessIntervalSeconds: 3600,
			RecordDetailOnManual:         1,
			RecordDetailOnFailure:        1,
			Remark:                       "每分钟扫描临期和逾期待办；站内消息与短信 Outbox 都使用业务唯一键防重，当前仍只支持单 cron 实例",
		},
		{
			Code:                         TaskCodeCronCleanAuditLogs,
			Name:                         "自动清理过期审计日志",
			Kind:                         model.TaskKindCron,
			Queue:                        "",
			CronSpec:                     "0 0 4 * * *",
			Handler:                      HandlerCronCleanAuditLogs,
			Status:                       model.TaskStatusEnabled,
			AllowManual:                  model.TaskManualAllowed,
			AllowRetry:                   model.TaskRetryNotAllowed,
			IsHighRisk:                   model.TaskNotHighRisk,
			RecordSuccessMode:            model.TaskRecordSuccessAll,
			RecordSuccessRate:            100,
			RecordSuccessIntervalSeconds: 0,
			RecordDetailOnManual:         1,
			RecordDetailOnFailure:        1,
			Remark:                       "每天凌晨 4 点自动清理超过保留天数的请求日志和登录日志",
		},
	}
}

// SyncBuiltinDefinitionsIfAvailable 在任务定义表存在时同步内置任务定义。
func SyncBuiltinDefinitionsIfAvailable(cfg *config.Conf) error {
	_, err := SyncBuiltinDefinitionsWithReportIfAvailable(cfg)
	return err
}

// SyncBuiltinDefinitionsWithReportIfAvailable 在任务定义表存在时同步内置任务定义并返回结果摘要。
func SyncBuiltinDefinitionsWithReportIfAvailable(cfg *config.Conf) (TaskDefinitionSyncReport, error) {
	db, err := model.GetDB()
	if err != nil {
		return TaskDefinitionSyncReport{}, err
	}
	if !db.Migrator().HasTable(model.NewTaskDefinition().TableName()) {
		return TaskDefinitionSyncReport{}, nil
	}
	report, err := syncBuiltinDefinitionsWithReport(db, cfg)
	report.TableAvailable = true
	return report, err
}

// syncBuiltinDefinitionsWithReport 将内置任务定义同步到数据库，并统计各类变更。
func syncBuiltinDefinitionsWithReport(db *gorm.DB, cfg *config.Conf) (TaskDefinitionSyncReport, error) {
	definitions := BuiltinTaskDefinitions(cfg)
	report := TaskDefinitionSyncReport{Total: len(definitions)}
	if db == nil {
		return report, nil
	}

	// 已有部署可能保留启用状态。退役定义和运行态一起更新，历史执行记录继续留存。
	if err := db.Transaction(func(tx *gorm.DB) error {
		var codes []string
		if err := tx.Model(&model.TaskDefinition{}).Where("code = ? OR handler = ?", retiredResetTaskCode, retiredResetHandler).
			Pluck("code", &codes).Error; err != nil || len(codes) == 0 {
			return err
		}
		if err := tx.Where("code IN ?", codes).Delete(&model.TaskDefinition{}).Error; err != nil {
			return err
		}
		return tx.Model(&model.CronTaskState{}).Where("task_code IN ?", codes).Updates(map[string]any{
			"active_status": model.TaskStatusDisabled, "active_cron_spec": "", "next_run_at": nil,
		}).Error
	}); err != nil {
		return report, err
	}
	for _, definition := range definitions {
		result, err := syncOneBuiltinDefinition(db, definition)
		if err != nil {
			return report, err
		}
		switch result {
		case taskDefinitionSyncInserted:
			report.Inserted++
		case taskDefinitionSyncUpdated:
			report.Updated++
		case taskDefinitionSyncUnchanged:
			report.Unchanged++
		}
	}
	return report, nil
}

// taskDefinitionSyncResult 区分内置任务同步时的新增、更新及无变化结果。
type taskDefinitionSyncResult string

const (
	// inserted 表示首次写入内置任务定义。
	taskDefinitionSyncInserted taskDefinitionSyncResult = "inserted"
	// updated 表示更新了由代码维护的任务字段。
	taskDefinitionSyncUpdated taskDefinitionSyncResult = "updated"
	// unchanged 表示已存定义无需更新。
	taskDefinitionSyncUnchanged taskDefinitionSyncResult = "unchanged"
)

// syncOneBuiltinDefinition 按任务编码新增或更新一条内置定义，保留运营侧管理的配置。
func syncOneBuiltinDefinition(db *gorm.DB, definition model.TaskDefinition) (taskDefinitionSyncResult, error) {
	var current model.TaskDefinition
	err := db.Where("code = ? AND deleted_at = 0", definition.Code).First(&current).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return taskDefinitionSyncInserted, db.Create(&definition).Error
	}
	if err != nil {
		return "", err
	}
	if taskDefinitionManagedFieldsEqual(current, definition) {
		return taskDefinitionSyncUnchanged, nil
	}

	updates := map[string]any{
		"name":         definition.Name,
		"kind":         definition.Kind,
		"queue":        definition.Queue,
		"handler":      definition.Handler,
		"is_high_risk": definition.IsHighRisk,
		"remark":       definition.Remark,
	}
	if err := db.Model(&current).Updates(updates).Error; err != nil {
		return "", err
	}
	return taskDefinitionSyncUpdated, nil
}

// taskDefinitionManagedFieldsEqual 比较由代码维护的任务字段，判断是否需要更新内置定义。
func taskDefinitionManagedFieldsEqual(current, next model.TaskDefinition) bool {
	return current.Name == next.Name &&
		current.Kind == next.Kind &&
		current.Queue == next.Queue &&
		current.Handler == next.Handler &&
		current.IsHighRisk == next.IsHighRisk &&
		current.Remark == next.Remark
}

// submitterKey 隔离本次定时扫描的提交器，避免定时包反向依赖任务中心。
type submitterKey struct{}

// WithSubmitter 为手动和自动触发的处理器注入同一提交契约。
func WithSubmitter(ctx context.Context, submit taskkit.Submitter) context.Context {
	return context.WithValue(ctx, submitterKey{}, submit)
}

// isDispatchHandler 判断处理器名称是否已被投递型定时任务占用。
func isDispatchHandler(name string) bool {
	_, ok := taskkit.DispatchCron(name)
	return ok
}

// ValidateApplicationTasks 在命令启动前拒绝覆盖框架已有的任务和处理器。
func ValidateApplicationTasks() error {
	defs := taskkit.Definitions()
	if len(defs) == 0 {
		return nil
	}
	builtins := builtinDefinitions()
	handlersMu.RLock()
	defer handlersMu.RUnlock()
	for _, d := range defs {
		for _, b := range builtins {
			if b.Code == d.Code || (d.Kind == model.TaskKindCron && d.Handler == b.Handler) {
				return fmt.Errorf("duplicate built-in task code or handler: %s", d.Code)
			}
		}
		if d.Kind == model.TaskKindCron {
			if handlers[d.Handler] != nil {
				return fmt.Errorf("duplicate cron handler: %s", d.Handler)
			}
			if err := cronexpr.Validate(d.CronSpec); err != nil {
				return fmt.Errorf("invalid schedule for %s: %w", d.Code, err)
			}
		}
	}
	return nil
}
