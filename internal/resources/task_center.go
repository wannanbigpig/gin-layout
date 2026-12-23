package resources

import (
	"time"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/cronexpr"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
)

// TaskDefinitionResources 任务定义响应结构。
type TaskDefinitionResources struct {
	ID                           uint             `json:"id"`                              // 任务定义 ID
	Code                         string           `json:"code"`                            // 任务定义编码
	Name                         string           `json:"name"`                            // 任务定义名称
	Kind                         uint8            `json:"kind"`                            // 任务类型，0=未指定，1=异步任务，2=定时任务
	Queue                        string           `json:"queue"`                           // 消费该任务的队列名称
	CronSpec                     string           `json:"cron_spec"`                       // 任务定义中的 cron 调度表达式
	CronSpecDescription          string           `json:"cron_spec_description"`           // 由定义中的 cron 表达式生成的可读说明
	Handler                      string           `json:"handler"`                         // 处理器注册名，用于找到执行任务的函数
	Status                       uint8            `json:"status"`                          // 定义状态，0=禁用，1=启用
	AllowManual                  uint8            `json:"allow_manual"`                    // 手动触发，0=禁止，1=允许
	BusinessSubmitOnly           bool             `json:"business_submit_only,omitempty"`  // 注册型异步任务仅允许业务入口提交，优先于手动触发配置
	AllowRetry                   uint8            `json:"allow_retry"`                     // 手动重试，0=禁止，1=允许
	IsHighRisk                   uint8            `json:"is_high_risk"`                    // 任务风险，0=普通，1=高风险
	RecordSuccessMode            uint8            `json:"record_success_mode"`             // 成功明细策略，1=全量，2=按比例采样，3=按时间间隔记录，4=不记录
	RecordSuccessRate            uint8            `json:"record_success_rate"`             // 成功明细采样比例，范围为 0 至 100%
	RecordSuccessIntervalSeconds int              `json:"record_success_interval_seconds"` // 两次成功明细记录之间的最短间隔，单位为秒
	RecordDetailOnManual         uint8            `json:"record_detail_on_manual"`         // 手动触发明细，0=沿用常规策略，1=强制记录
	RecordDetailOnFailure        uint8            `json:"record_detail_on_failure"`        // 失败时强制保留明细，任务策略要求此项为 1
	Remark                       string           `json:"remark"`                          // 管理备注
	CreatedAt                    utils.FormatDate `json:"created_at"`                      // 记录创建时间
	UpdatedAt                    utils.FormatDate `json:"updated_at"`                      // 记录最近更新时间
}

// SetCustomFields 补充 Cron 表达式说明和业务任务的提交入口限制。
func (r *TaskDefinitionResources) SetCustomFields(data *model.TaskDefinition) {
	if data == nil {
		return
	}
	r.CronSpecDescription = cronexpr.Describe(data.CronSpec)
	_, r.BusinessSubmitOnly = taskkit.Async(data.Code)
}

// TaskDefinitionTransformer 任务定义资源转换器。
type TaskDefinitionTransformer struct {
	BaseResources[*model.TaskDefinition, *TaskDefinitionResources] // 提供单条记录转换和分页集合转换
}

// NewTaskDefinitionTransformer 创建任务定义的资源转换器。
func NewTaskDefinitionTransformer() TaskDefinitionTransformer {
	return TaskDefinitionTransformer{
		BaseResources: BaseResources[*model.TaskDefinition, *TaskDefinitionResources]{
			NewResource: func() *TaskDefinitionResources {
				return &TaskDefinitionResources{}
			},
		},
	}
}

// TaskRunBaseResources 任务执行记录公共字段。
type TaskRunBaseResources struct {
	ID                uint              `json:"id"`                  // 任务执行记录 ID
	TaskCode          string            `json:"task_code"`           // 任务定义的唯一编码
	Kind              uint8             `json:"kind"`                // 任务类型，0=未指定，1=异步任务，2=定时任务
	Source            uint8             `json:"source"`              // 执行来源，0=未指定，1=队列，2=定时调度，3=手动触发
	SourceID          string            `json:"source_id"`           // 执行来源的标识，用于关联入队任务或调度记录
	Queue             string            `json:"queue"`               // 消费该任务的队列名称
	Status            uint8             `json:"status"`              // 执行状态，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断，9=取消中
	Attempt           int               `json:"attempt"`             // 本条运行记录的执行尝试次数，含首次执行
	MaxRetry          int               `json:"max_retry"`           // 队列允许的最大自动重试次数
	RetryOfRunID      uint              `json:"retry_of_run_id"`     // 触发本次手动重试的上一次运行 ID
	RetryRootRunID    uint              `json:"retry_root_run_id"`   // 重试链中最初的运行 ID
	RetrySeq          int               `json:"retry_seq"`           // 本次手动重试在重试链中的序号
	ErrorMessage      string            `json:"error_message"`       // 任务执行的错误信息
	DurationMS        float64           `json:"duration_ms"`         // 本次运行耗时，单位为毫秒
	StartedAt         *utils.FormatDate `json:"started_at"`          // 开始执行的时间
	FinishedAt        *utils.FormatDate `json:"finished_at"`         // 执行结束时间
	CancelRequestedAt *utils.FormatDate `json:"cancel_requested_at"` // 执行中首次请求取消时间，null 表示未申请异步取消
	CreatedAt         utils.FormatDate  `json:"created_at"`          // 记录创建时间
	TriggerUserID     uint              `json:"trigger_user_id"`     // 触发任务的管理员 ID
	TriggerAccount    string            `json:"trigger_account"`     // 触发任务的管理员登录账号
	DetailRecordMode  uint8             `json:"detail_record_mode"`  // 本次明细记录方式，0=尚未判定，1=全量，2=采样，3=强制记录，4=不记录
	CanRetry          bool              `json:"can_retry"`           // 当前运行是否满足人工重试条件，由执行状态、任务定义和重试链共同决定，导出还须关联本次运行
	RetryBlockReason  string            `json:"retry_block_reason"`  // 当前无法人工重试的原因，允许重试时为空
	RetryCount        int               `json:"retry_count"`         // 同一重试链中已发生的人工重试次数，按最大重试序号统计
	LatestRetryRunID  uint              `json:"latest_retry_run_id"` // 最近一次手动重试对应的运行 ID
	LatestRetryStatus uint8             `json:"latest_retry_status"` // 最近一次手动重试的状态，0=尚无重试，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断，9=取消中

	CanCancel         bool   `json:"can_cancel"`                    // 当前管理入口能否申请取消或重发停止信号，仍需取消权限
	CancelBlockReason string `json:"cancel_block_reason,omitempty"` // 无法取消的原因，允许取消时省略
	DispatchStatus    string `json:"dispatch_status,omitempty"`     // 任务入队，pending=待投递，sent=已确认，failed=重试耗尽，stopped=已停止，未登记时省略
	CancelSyncStatus  string `json:"cancel_sync_status,omitempty"`  // 取消结果通知，pending=待同步，sent=已完成，failed=重试耗尽，无通知时省略
}

// TaskRunListResources 任务执行记录列表响应。
type TaskRunListResources struct {
	TaskRunBaseResources // 执行来源、状态、耗时及时间信息
}

// TaskRunResources 任务执行记录详情响应。
type TaskRunResources struct {
	TaskRunBaseResources                     // 执行来源、状态、耗时及时间信息
	Payload              string              `json:"payload"`                   // 排查或重试任务时使用的原始任务参数（JSON）
	UpdatedAt            utils.FormatDate    `json:"updated_at"`                // 记录最近更新时间
	RecordIncident       *CronRecordIncident `json:"record_incident,omitempty"` // 执行中且已有结束记账异常时提供排查信息
}

// CronRecordIncident 表示一次周期任务开始或结束记账异常。
type CronRecordIncident struct {
	ID         string    `json:"id"`                   // 与 cron 日志关联的异常 ID
	TaskCode   string    `json:"task_code"`            // 任务定义的唯一编码
	Phase      string    `json:"phase"`                // start=登记失败已跳过，finish=结束记账异常
	RunID      uint      `json:"run_id,omitempty"`     // 已登记的执行记录 ID，未登记时省略
	Attempts   int       `json:"attempts"`             // 本次记账阶段的写入尝试次数
	OccurredAt time.Time `json:"occurred_at"`          // 异常发生时间，带时区
	Reason     string    `json:"reason"`               // 脱敏原因代码，由客户端翻译
	MySQLCode  uint16    `json:"mysql_code,omitempty"` // 可用时提供 MySQL 错误号
}

// CronRecordIncidentPage 包含所选时间和任务下的异常计数与当前页。
type CronRecordIncidentPage struct {
	StartCount  int                  `json:"start_count"`  // 已采集的开始登记异常数
	FinishCount int                  `json:"finish_count"` // 已采集的结束记账异常数
	Total       int                  `json:"total"`        // 应用阶段筛选后的明细总数
	Page        int                  `json:"page"`         // 当前页码，从 1 开始
	PerPage     int                  `json:"per_page"`     // 每页记录数
	Items       []CronRecordIncident `json:"items"`        // 当前页明细，按发生时间倒序
}

// CronRecordIncidentResult 返回异常数据可用状态，读取失败时省略计数及明细。
type CronRecordIncidentResult struct {
	Available bool                    `json:"available"`           // 能否读取异常记录源
	Partial   bool                    `json:"partial,omitempty"`   // 查询范围部分超出保留窗口或容量
	Incidents *CronRecordIncidentPage `json:"incidents,omitempty"` // 可用时返回计数和明细
}

// TaskRunEventResources 任务执行事件响应。
type TaskRunEventResources struct {
	ID        uint             `json:"id"`         // 执行事件 ID
	RunID     uint             `json:"run_id"`     // 任务执行记录 ID
	EventType uint8            `json:"event_type"` // 执行事件，0=未指定，1=入队，2=开始，3=成功，4=失败，5=取消，6=重试，7=超时，8=中断，9=请求取消，10=导出文件结果
	Message   string           `json:"message"`    // 本次任务事件的说明
	Meta      string           `json:"meta"`       // 该次事件的附加元数据（JSON），具体字段取决于 EventType
	CreatedAt utils.FormatDate `json:"created_at"` // 记录创建时间
}

// TaskRunTransformer 任务执行记录资源转换器。
type TaskRunTransformer struct {
	BaseResources[*model.TaskRun, *TaskRunResources] // 提供单条记录转换和分页集合转换
}

// NewTaskRunTransformer 创建任务执行记录的资源转换器。
func NewTaskRunTransformer() TaskRunTransformer {
	return TaskRunTransformer{
		BaseResources: BaseResources[*model.TaskRun, *TaskRunResources]{
			NewResource: func() *TaskRunResources {
				return &TaskRunResources{}
			},
		},
	}
}

// buildTaskRunBaseResources 提取执行详情和列表共用的运行状态、重试及耗时信息。
func buildTaskRunBaseResources(data *model.TaskRun) TaskRunBaseResources {
	return TaskRunBaseResources{
		ID:                data.ID,
		TaskCode:          data.TaskCode,
		Kind:              data.Kind,
		Source:            data.Source,
		SourceID:          data.SourceID,
		Queue:             data.Queue,
		Status:            data.Status,
		Attempt:           data.Attempt,
		MaxRetry:          data.MaxRetry,
		RetryOfRunID:      data.RetryOfRunID,
		RetryRootRunID:    data.RetryRootRunID,
		RetrySeq:          data.RetrySeq,
		ErrorMessage:      data.ErrorMessage,
		DurationMS:        data.DurationMS,
		StartedAt:         data.StartedAt,
		FinishedAt:        data.FinishedAt,
		CancelRequestedAt: data.CancelRequestedAt,
		CreatedAt:         data.CreatedAt,
		TriggerUserID:     data.TriggerUserID,
		TriggerAccount:    data.TriggerAccount,
		DetailRecordMode:  data.DetailRecordMode,
		CanCancel:         data.CanCancel,
		CancelBlockReason: data.CancelBlockReason,
		DispatchStatus:    data.DispatchStatus,
		CancelSyncStatus:  data.CancelSyncStatus,
		CanRetry:          data.CanRetry,
		RetryBlockReason:  data.RetryBlockReason,
		RetryCount:        data.RetryCount,
		LatestRetryRunID:  data.LatestRetryRunID,
		LatestRetryStatus: data.LatestRetryStatus,
	}
}

// ToStruct 将任务执行记录转换为包含任务载荷的详情。
func (r TaskRunTransformer) ToStruct(data *model.TaskRun) *TaskRunResources {
	base := buildTaskRunBaseResources(data)
	return &TaskRunResources{
		TaskRunBaseResources: base,
		Payload:              data.Payload,
		UpdatedAt:            data.UpdatedAt,
	}
}

// ToCollection 将任务执行记录转换为分页列表。
func (r TaskRunTransformer) ToCollection(page, perPage int, total int64, data []*model.TaskRun) *Collection {
	response := make([]any, 0, len(data))
	for _, v := range data {
		base := buildTaskRunBaseResources(v)
		response = append(response, &TaskRunListResources{
			TaskRunBaseResources: base,
		})
	}
	return NewCollection().SetPaginate(page, perPage, total).ToCollection(response)
}

// TaskRunEventTransformer 任务执行事件转换器。
type TaskRunEventTransformer struct {
	BaseResources[*model.TaskRunEvent, *TaskRunEventResources] // 提供单条记录转换和分页集合转换
}

// NewTaskRunEventTransformer 创建任务执行事件的资源转换器。
func NewTaskRunEventTransformer() TaskRunEventTransformer {
	return TaskRunEventTransformer{
		BaseResources: BaseResources[*model.TaskRunEvent, *TaskRunEventResources]{
			NewResource: func() *TaskRunEventResources {
				return &TaskRunEventResources{}
			},
		},
	}
}

// CronTaskStateResources 定时任务最近状态响应结构。
type CronTaskStateResources struct {
	ID                   uint              `json:"id"`                           // 定时任务状态记录 ID
	TaskCode             string            `json:"task_code"`                    // 任务定义的唯一编码
	CronSpec             string            `json:"cron_spec"`                    // 任务定义中的 cron 调度表达式
	CronSpecDescription  string            `json:"cron_spec_description"`        // 由定义中的 cron 表达式生成的可读说明
	ActiveStatus         uint8             `json:"active_status"`                // 当前调度状态，0=未启用，1=启用
	ActiveCronSpec       string            `json:"active_cron_spec"`             // 最近一次同步时记录的生效调度表达式
	ActiveCronSpecDesc   string            `json:"active_cron_spec_description"` // 由生效调度表达式生成的可读说明
	LastSyncAt           *utils.FormatDate `json:"last_sync_at"`                 // 调度状态最近同步时间
	LastSyncStatus       uint8             `json:"last_sync_status"`             // 最近同步结果，0=尚未同步，3=成功，4=失败
	LastSyncError        string            `json:"last_sync_error"`              // 调度器最近一次同步任务定义时记录的错误
	SchedulerInstance    string            `json:"scheduler_instance"`           // 最近写入调度状态的实例标识
	LastRunID            uint              `json:"last_run_id"`                  // 最近一次执行的记录 ID
	LastStatus           uint8             `json:"last_status"`                  // 最近执行状态快照，0=尚无记录，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=等待重试，7=超时，8=中断。开始或收尾时更新，排队和等待重试不写入快照
	LastStartedAt        *utils.FormatDate `json:"last_started_at"`              // 最近一次执行的开始时间
	LastFinishedAt       *utils.FormatDate `json:"last_finished_at"`             // 最近一次执行的结束时间
	NextRunAt            *utils.FormatDate `json:"next_run_at"`                  // 下次计划调度时间
	LastSuccessAt        *utils.FormatDate `json:"last_success_at"`              // 最近一次成功的时间
	LastFailedAt         *utils.FormatDate `json:"last_failed_at"`               // 最近一次失败的时间
	LastStatsWindowStart *utils.FormatDate `json:"last_stats_window_start"`      // 最近更新的运行统计窗口起始时间
	LastError            string            `json:"last_error"`                   // 最近一次失败的原因
	UpdatedAt            utils.FormatDate  `json:"updated_at"`                   // 记录最近更新时间
}

// SetCustomFields 为定时任务状态补充配置和实际生效的 Cron 表达式说明。
func (r *CronTaskStateResources) SetCustomFields(data *model.CronTaskState) {
	if data == nil {
		return
	}
	r.CronSpecDescription = cronexpr.Describe(data.CronSpec)
	r.ActiveCronSpecDesc = cronexpr.Describe(data.ActiveCronSpec)
}

// CronTaskStateTransformer 定时任务状态资源转换器。
type CronTaskStateTransformer struct {
	BaseResources[*model.CronTaskState, *CronTaskStateResources] // 提供单条记录转换和分页集合转换
}

// NewCronTaskStateTransformer 创建定时任务状态的资源转换器。
func NewCronTaskStateTransformer() CronTaskStateTransformer {
	return CronTaskStateTransformer{
		BaseResources: BaseResources[*model.CronTaskState, *CronTaskStateResources]{
			NewResource: func() *CronTaskStateResources {
				return &CronTaskStateResources{}
			},
		},
	}
}

// TaskRunStatsResources 任务执行全量统计响应结构。
type TaskRunStatsResources struct {
	TaskCode            string           `json:"task_code"`             // 任务定义的唯一编码
	Kind                uint8            `json:"kind"`                  // 本次统计的任务类型筛选，0=不限，1=异步任务，2=定时任务
	Source              uint8            `json:"source"`                // 本次统计的来源筛选，0=不限，1=队列，2=定时调度，3=手动触发
	DetailTimeBasis     uint8            `json:"detail_time_basis"`     // 统计下钻时间依据，2=执行结束时间
	DetailStartTime     utils.FormatDate `json:"detail_start_time"`     // 对应运行明细的开始时间，无统计窗口时返回 null
	DetailEndTime       utils.FormatDate `json:"detail_end_time"`       // 对应运行明细的结束时间，无统计窗口时返回 null
	DetailStartAt       *time.Time       `json:"detail_start_at"`       // RFC3339 格式的明细开始时刻，无统计窗口时为 nil
	DetailEndAt         *time.Time       `json:"detail_end_at"`         // RFC3339 格式的明细结束时刻，无统计窗口时为 nil
	TotalCount          uint64           `json:"total_count"`           // 此统计范围的执行总次数
	SuccessCount        uint64           `json:"success_count"`         // 执行成功次数
	FailedCount         uint64           `json:"failed_count"`          // 执行失败次数
	CanceledCount       uint64           `json:"canceled_count"`        // 已取消次数
	TimeoutCount        uint64           `json:"timeout_count"`         // 执行超时次数
	InterruptedCount    uint64           `json:"interrupted_count"`     // 执行中断次数
	SampledSuccessCount uint64           `json:"sampled_success_count"` // 统计窗口内实际保留了执行明细的成功运行数，含全量、采样及强制保留
	DurationTotalMS     float64          `json:"duration_total_ms"`     // 统计窗口内执行耗时总和，单位为毫秒
	DurationMaxMS       float64          `json:"duration_max_ms"`       // 统计窗口内最长执行耗时，单位为毫秒
	DurationAvgMS       float64          `json:"duration_avg_ms"`       // 统计窗口内平均执行耗时，单位为毫秒
	SuccessRate         float64          `json:"success_rate"`          // 筛选范围内成功次数占全部执行次数的百分比
}

// TaskRunTrendPointResources 任务执行统计趋势单点。
type TaskRunTrendPointResources struct {
	WindowStart         utils.FormatDate `json:"window_start"`          // 当前统计窗口的起始时间
	WindowSize          uint8            `json:"window_size"`           // 统计窗口，1=按小时，2=按天
	TotalCount          uint64           `json:"total_count"`           // 此统计范围的执行总次数
	SuccessCount        uint64           `json:"success_count"`         // 执行成功次数
	FailedCount         uint64           `json:"failed_count"`          // 执行失败次数
	CanceledCount       uint64           `json:"canceled_count"`        // 已取消次数
	TimeoutCount        uint64           `json:"timeout_count"`         // 执行超时次数
	InterruptedCount    uint64           `json:"interrupted_count"`     // 执行中断次数
	SampledSuccessCount uint64           `json:"sampled_success_count"` // 统计窗口内实际保留了执行明细的成功运行数，含全量、采样及强制保留
	DurationTotalMS     float64          `json:"duration_total_ms"`     // 统计窗口内执行耗时总和，单位为毫秒
	DurationMaxMS       float64          `json:"duration_max_ms"`       // 统计窗口内最长执行耗时，单位为毫秒
}
