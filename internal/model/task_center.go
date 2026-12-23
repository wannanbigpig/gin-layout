package model

import (
	"context"
	"errors"

	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

const (
	TaskKindAsync uint8 = 1 // 队列异步任务
	TaskKindCron  uint8 = 2 // 定时任务

	TaskStatusEnabled  uint8 = 1 // 任务定义已启用
	TaskStatusDisabled uint8 = 0 // 任务定义已停用

	TaskManualAllowed    uint8 = 1 // 允许手动触发任务
	TaskManualNotAllowed uint8 = 0 // 禁止手动触发任务

	TaskRetryAllowed    uint8 = 1 // 允许人工重试
	TaskRetryNotAllowed uint8 = 0 // 禁止人工重试

	TaskHighRisk    uint8 = 1 // 高风险任务
	TaskNotHighRisk uint8 = 0 // 常规风险任务

	TaskSourceQueue  uint8 = 1 // 队列投递
	TaskSourceCron   uint8 = 2 // 定时调度
	TaskSourceManual uint8 = 3 // 手工触发

	TaskRunStatusPending     uint8 = 1 // 待执行
	TaskRunStatusRunning     uint8 = 2 // 执行中
	TaskRunStatusSuccess     uint8 = 3 // 成功
	TaskRunStatusFailed      uint8 = 4 // 失败
	TaskRunStatusCanceled    uint8 = 5 // 已取消
	TaskRunStatusRetrying    uint8 = 6 // 重试中
	TaskRunStatusTimeout     uint8 = 7 // 超时
	TaskRunStatusInterrupted uint8 = 8 // 中断
	TaskRunStatusCanceling   uint8 = 9 // 已请求取消，等待异步处理器退出

	TaskEventEnqueue       uint8 = 1  // 入队
	TaskEventStart         uint8 = 2  // 开始
	TaskEventSuccess       uint8 = 3  // 成功
	TaskEventFail          uint8 = 4  // 失败
	TaskEventCancel        uint8 = 5  // 取消
	TaskEventRetry         uint8 = 6  // 重试
	TaskEventTimeout       uint8 = 7  // 超时
	TaskEventInterrupted   uint8 = 8  // 中断
	TaskEventCancelRequest uint8 = 9  // 请求取消
	TaskEventResult        uint8 = 10 // 导出文件结果

	TaskRecordSuccessAll      uint8 = 1 // 全量
	TaskRecordSuccessSample   uint8 = 2 // 按比例采样
	TaskRecordSuccessInterval uint8 = 3 // 按间隔记录
	TaskRecordSuccessNone     uint8 = 4 // 不记录成功明细

	TaskDetailRecordUndecided uint8 = 0 // 当前尝试尚未收尾，明细保留策略待判定
	TaskDetailRecordAll       uint8 = 1 // 全量
	TaskDetailRecordSampled   uint8 = 2 // 采样命中
	TaskDetailRecordForced    uint8 = 3 // 强制保留
	TaskDetailRecordNone      uint8 = 4 // 不保留明细

	TaskRunStatsWindowHour uint8 = 1 // 按小时
	TaskRunStatsWindowDay  uint8 = 2 // 按天
)

// TaskResultStatus 将执行错误映射为任务与导出共用的终态，人工取消由任务中心另行确认。
func TaskResultStatus(err error) uint8 {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return TaskRunStatusTimeout
	case errors.Is(err, context.Canceled):
		return TaskRunStatusInterrupted
	case err != nil:
		return TaskRunStatusFailed
	default:
		return TaskRunStatusSuccess
	}
}

// IsFailedTaskStatus 判断任务是否因失败、超时或中断结束，这三种结果均可进入人工重试判定。
func IsFailedTaskStatus(status uint8) bool {
	return status == TaskRunStatusFailed || status == TaskRunStatusTimeout || status == TaskRunStatusInterrupted
}

// TaskDefinition 描述一个可被后台管理识别的任务。
type TaskDefinition struct {
	ContainsDeleteBaseModel             // 记录主键、时间戳和软删除标记
	Code                         string `json:"code"`                            // 任务唯一编码
	Name                         string `json:"name"`                            // 任务名称
	Kind                         uint8  `json:"kind"`                            // 任务类型，0=未指定，1=队列异步任务，2=定时任务
	Queue                        string `json:"queue"`                           // 队列名称
	CronSpec                     string `json:"cron_spec"`                       // Cron 表达式
	Handler                      string `json:"handler"`                         // 处理器标识
	Status                       uint8  `json:"status"`                          // 状态，0=禁用，1=启用
	AllowManual                  uint8  `json:"allow_manual"`                    // 允许手动触发，0=否，1=是
	AllowRetry                   uint8  `json:"allow_retry"`                     // 允许手动重试，0=否，1=是
	IsHighRisk                   uint8  `json:"is_high_risk"`                    // 高风险任务标志，0=否，1=是
	RecordSuccessMode            uint8  `json:"record_success_mode"`             // 成功明细策略，1=全量，2=按比例采样，3=按间隔记录，4=不记录成功明细
	RecordSuccessRate            uint8  `json:"record_success_rate"`             // 成功采样比例 0-100
	RecordSuccessIntervalSeconds int    `json:"record_success_interval_seconds"` // 按间隔保留成功明细时，两次保留之间的最少秒数
	RecordDetailOnManual         uint8  `json:"record_detail_on_manual"`         // 手动触发时是否强制记录明细，0=否，1=是
	RecordDetailOnFailure        uint8  `json:"record_detail_on_failure"`        // 执行失败时是否强制记录明细，0=否，1=是
	Remark                       string `json:"remark"`                          // 备注
}

// NewTaskDefinition 创建任务定义模型，并将通用模型方法绑定到该实例。
func NewTaskDefinition() *TaskDefinition {
	return BindModel(&TaskDefinition{})
}

// TableName 指定任务定义对应的数据库表名。
func (m *TaskDefinition) TableName() string {
	return "task_definitions"
}

// TaskRun 表示一次任务执行记录。
type TaskRun struct {
	BaseModel                           // 记录主键、创建及更新时间
	TaskCode          string            `json:"task_code"`                    // 任务唯一编码
	Kind              uint8             `json:"kind"`                         // 任务类型，0=未指定，1=队列异步任务，2=定时任务
	Source            uint8             `json:"source"`                       // 触发来源，0=未指定，1=队列投递，2=定时调度，3=手工触发
	SourceID          string            `json:"source_id"`                    // 来源任务ID
	Queue             string            `json:"queue"`                        // 队列名称
	TriggerUserID     uint              `json:"trigger_user_id"`              // 触发人ID
	TriggerAccount    string            `json:"trigger_account"`              // 触发人账号
	Status            uint8             `json:"status"`                       // 执行状态，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断，9=取消中
	Attempt           int               `json:"attempt"`                      // 当前尝试次数
	MaxRetry          int               `json:"max_retry"`                    // 最大重试次数
	RetryOfRunID      uint              `json:"retry_of_run_id"`              // 直接重试来源执行记录ID
	RetryRootRunID    uint              `json:"retry_root_run_id"`            // 重试链路根执行记录ID
	RetrySeq          int               `json:"retry_seq"`                    // 重试链路内人工重试序号
	Payload           string            `json:"payload"`                      // 任务 payload
	ErrorMessage      string            `json:"error_message"`                // 失败原因
	StartedAt         *utils.FormatDate `json:"started_at"`                   // 开始时间
	FinishedAt        *utils.FormatDate `json:"finished_at"`                  // 结束时间
	CancelRequestedAt *utils.FormatDate `json:"cancel_requested_at"`          // 执行中首次请求取消时间，nil 表示未申请异步取消
	DurationMS        float64           `json:"duration_ms"`                  // 执行耗时毫秒
	DetailRecordMode  uint8             `json:"detail_record_mode"`           // 本次明细记录方式，0=尚未判定，1=全量，2=采样命中，3=强制保留，4=不保留明细
	CanRetry          bool              `gorm:"-" json:"can_retry"`           // 当前执行记录是否允许手动重试
	RetryBlockReason  string            `gorm:"-" json:"retry_block_reason"`  // 阻止本次人工重试的原因
	RetryCount        int               `gorm:"-" json:"retry_count"`         // 重试链路内已人工重试次数
	LatestRetryRunID  uint              `gorm:"-" json:"latest_retry_run_id"` // 最近一次人工重试执行记录ID
	LatestRetryStatus uint8             `gorm:"-" json:"latest_retry_status"` // 最近一次人工重试的执行状态，0=尚无重试，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断，9=取消中

	CanCancel         bool   `gorm:"-" json:"can_cancel"`                    // 当前管理入口能否申请取消或重发停止信号
	CancelBlockReason string `gorm:"-" json:"cancel_block_reason,omitempty"` // 无法取消的原因，允许取消时省略
	DispatchStatus    string `gorm:"-" json:"dispatch_status,omitempty"`     // 任务入队，pending=待投递，sent=已确认，failed=重试耗尽，stopped=已停止，未登记时省略
	CancelSyncStatus  string `gorm:"-" json:"cancel_sync_status,omitempty"`  // 取消结果通知，pending=待同步，sent=已完成，failed=重试耗尽，无通知时省略
}

// NewTaskRun 创建任务执行记录模型，并将通用模型方法绑定到该实例。
func NewTaskRun() *TaskRun {
	return BindModel(&TaskRun{})
}

// TableName 指定任务执行记录对应的数据库表名。
func (m *TaskRun) TableName() string {
	return "task_runs"
}

// TaskRunEvent 表示任务执行过程中的状态事件。
type TaskRunEvent struct {
	BaseModel        // 记录主键、创建及更新时间
	RunID     uint   `json:"run_id"`     // 任务执行记录ID
	EventType uint8  `json:"event_type"` // 事件类型，0=未指定，1=入队，2=开始，3=成功，4=失败，5=取消，6=重试，7=超时，8=中断，9=请求取消，10=导出文件结果
	Message   string `json:"message"`    // 事件说明
	Meta      string `json:"meta"`       // 事件元数据 JSON
}

// NewTaskRunEvent 创建任务执行事件模型，并将通用模型方法绑定到该实例。
func NewTaskRunEvent() *TaskRunEvent {
	return BindModel(&TaskRunEvent{})
}

// TableName 指定任务执行事件对应的数据库表名。
func (m *TaskRunEvent) TableName() string {
	return "task_run_events"
}

// CronTaskState 保存定时任务最近一次执行状态。
type CronTaskState struct {
	BaseModel                              // 记录主键、创建及更新时间
	TaskCode             string            `json:"task_code"`               // 任务唯一编码
	CronSpec             string            `json:"cron_spec"`               // Cron 表达式
	ActiveStatus         uint8             `json:"active_status"`           // 当前调度状态，0=未启用，1=启用
	ActiveCronSpec       string            `json:"active_cron_spec"`        // 当前调度进程实际生效的 Cron 表达式
	LastSyncAt           *utils.FormatDate `json:"last_sync_at"`            // 最近调度同步时间
	LastSyncStatus       uint8             `json:"last_sync_status"`        // 最近同步结果，3=成功，4=失败，0=尚未同步
	LastSyncError        string            `json:"last_sync_error"`         // 最近调度同步错误
	SchedulerInstance    string            `json:"scheduler_instance"`      // 调度进程实例标识
	LastRunID            uint              `json:"last_run_id"`             // 最近执行记录ID
	LastStatus           uint8             `json:"last_status"`             // 最近执行状态快照，0=尚无记录，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=等待重试，7=超时，8=中断。开始或收尾时更新，排队和等待重试不写入快照
	LastStartedAt        *utils.FormatDate `json:"last_started_at"`         // 最近开始时间
	LastFinishedAt       *utils.FormatDate `json:"last_finished_at"`        // 最近结束时间
	NextRunAt            *utils.FormatDate `json:"next_run_at"`             // 下次执行时间
	LastSuccessAt        *utils.FormatDate `json:"last_success_at"`         // 最近成功时间
	LastFailedAt         *utils.FormatDate `json:"last_failed_at"`          // 最近失败时间
	LastStatsWindowStart *utils.FormatDate `json:"last_stats_window_start"` // 最近统计窗口
	LastError            string            `json:"last_error"`              // 最近失败原因
}

// NewCronTaskState 创建定时任务运行状态模型，并将通用模型方法绑定到该实例。
func NewCronTaskState() *CronTaskState {
	return BindModel(&CronTaskState{})
}

// TableName 指定定时任务运行状态对应的数据库表名。
func (m *CronTaskState) TableName() string {
	return "cron_task_states"
}

// TaskRunStat 保存任务执行的全量聚合统计。
type TaskRunStat struct {
	BaseModel                            // 记录主键、创建及更新时间
	TaskCode            string           `json:"task_code"`             // 任务唯一编码
	Kind                uint8            `json:"kind"`                  // 任务类型，0=未指定，1=队列异步任务，2=定时任务
	Source              uint8            `json:"source"`                // 触发来源，0=未指定，1=队列投递，2=定时调度，3=手工触发
	WindowStart         utils.FormatDate `json:"window_start"`          // 统计窗口开始时间
	WindowSize          uint8            `json:"window_size"`           // 统计窗口，1=按小时，2=按天
	TotalCount          uint64           `json:"total_count"`           // 总执行次数
	SuccessCount        uint64           `json:"success_count"`         // 成功次数
	FailedCount         uint64           `json:"failed_count"`          // 失败次数
	CanceledCount       uint64           `json:"canceled_count"`        // 取消次数
	TimeoutCount        uint64           `json:"timeout_count"`         // 超时次数
	InterruptedCount    uint64           `json:"interrupted_count"`     // 中断次数
	SampledSuccessCount uint64           `json:"sampled_success_count"` // 成功明细记录次数
	DurationTotalMS     float64          `json:"duration_total_ms"`     // 总耗时毫秒
	DurationMaxMS       float64          `json:"duration_max_ms"`       // 最大耗时毫秒
}

// NewTaskRunStat 创建任务运行统计模型，并将通用模型方法绑定到该实例。
func NewTaskRunStat() *TaskRunStat {
	return BindModel(&TaskRunStat{})
}

// TableName 指定任务运行统计对应的数据库表名。
func (m *TaskRunStat) TableName() string {
	return "task_run_stats"
}
