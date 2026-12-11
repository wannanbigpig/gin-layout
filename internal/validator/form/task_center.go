package form

const (
	// TaskRunTimeBasisCreatedAt 按任务执行记录的创建时间筛选或统计。
	TaskRunTimeBasisCreatedAt uint8 = 1
	// TaskRunTimeBasisFinishedAt 按任务结束时间筛选或统计。
	TaskRunTimeBasisFinishedAt uint8 = 2
)

// TaskDefinitionList 任务定义列表查询参数。
type TaskDefinitionList struct {
	Paginate           // 查询页码和每页条数
	ListSort           // 列表排序字段与方向
	Code        string `form:"code" json:"code" binding:"omitempty"`                           // 任务定义编码
	Name        string `form:"name" json:"name" binding:"omitempty"`                           // 任务定义名称
	Kind        uint8  `form:"kind" json:"kind" binding:"omitempty,oneof=1 2"`                 // 任务类型，1=异步任务，2=定时任务
	Status      *uint8 `form:"status" json:"status" binding:"omitempty,oneof=0 1"`             // 定义状态，0=禁用，1=启用
	AllowManual *uint8 `form:"allow_manual" json:"allow_manual" binding:"omitempty,oneof=0 1"` // 手动触发，0=禁止，1=允许
	AllowRetry  *uint8 `form:"allow_retry" json:"allow_retry" binding:"omitempty,oneof=0 1"`   // 手动重试，0=禁止，1=允许
	IsHighRisk  *uint8 `form:"is_high_risk" json:"is_high_risk" binding:"omitempty,oneof=0 1"` // 任务风险，0=普通，1=高风险
}

// NewTaskDefinitionListQuery 创建任务定义列表的筛选参数。
func NewTaskDefinitionListQuery() *TaskDefinitionList {
	return &TaskDefinitionList{}
}

// TaskRunList 任务执行记录列表查询参数。
type TaskRunList struct {
	Paginate                // 查询页码和每页条数
	ListSort                // 列表排序字段与方向
	TaskCode         string `form:"task_code" json:"task_code" binding:"omitempty"`                                 // 任务定义的唯一编码
	Kind             uint8  `form:"kind" json:"kind" binding:"omitempty,oneof=1 2"`                                 // 任务类型，1=异步任务，2=定时任务
	Source           uint8  `form:"source" json:"source" binding:"omitempty,oneof=1 2 3"`                           // 执行来源，1=队列，2=定时调度，3=手动触发
	SourceID         string `form:"source_id" json:"source_id" binding:"omitempty"`                                 // 执行来源的标识，用于关联入队任务或调度记录
	Status           uint8  `form:"status" json:"status" binding:"omitempty,oneof=1 2 3 4 5 6 7 8 9"`               // 执行状态，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断，9=取消中
	DetailRecordMode uint8  `form:"detail_record_mode" json:"detail_record_mode" binding:"omitempty,oneof=1 2 3 4"` // 本次明细记录方式，1=全量，2=采样，3=强制记录，4=不记录
	TimeBasis        uint8  `form:"time_basis" json:"time_basis" binding:"omitempty,oneof=1 2"`                     // 筛选时间，1=记录创建时间，2=执行结束时间
	StartTime        string `form:"start_time" json:"start_time" binding:"omitempty"`                               // 按 time_basis 所选时间口径限定查询起点
	EndTime          string `form:"end_time" json:"end_time" binding:"omitempty"`                                   // 按 time_basis 所选时间口径限定查询终点
}

// NewTaskRunListQuery 创建任务执行记录的筛选参数。
func NewTaskRunListQuery() *TaskRunList {
	return &TaskRunList{}
}

// TaskRunEvents 任务执行事件查询参数。
type TaskRunEvents struct {
	RunID uint `form:"run_id" json:"run_id" binding:"required,gt=0"` // 任务执行记录 ID
}

// NewTaskRunEventsQuery 创建指定执行记录的事件查询参数。
func NewTaskRunEventsQuery() *TaskRunEvents {
	return &TaskRunEvents{}
}

// CronTaskStateList 定时任务状态列表查询参数。
type CronTaskStateList struct {
	Paginate          // 查询页码和每页条数
	ListSort          // 列表排序字段与方向
	TaskCode   string `form:"task_code" json:"task_code" binding:"omitempty"`                           // 任务定义的唯一编码
	LastStatus uint8  `form:"last_status" json:"last_status" binding:"omitempty,oneof=1 2 3 4 5 6 7 8"` // 按最近执行状态快照筛选，0=不限，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=等待重试，7=超时，8=中断。开始或收尾时更新，排队和等待重试不写入快照
}

// NewCronTaskStateListQuery 创建定时任务状态列表的查询参数。
func NewCronTaskStateListQuery() *CronTaskStateList {
	return &CronTaskStateList{}
}

// TaskTriggerForm 手动触发任务参数。
type TaskTriggerForm struct {
	TaskCode string         `form:"task_code" json:"task_code" binding:"required"`      // 任务定义的唯一编码
	Queue    string         `form:"queue" json:"queue" binding:"omitempty"`             // 消费该任务的队列名称
	TaskID   string         `form:"task_id" json:"task_id" binding:"omitempty"`         // 指定的队列任务标识
	Payload  map[string]any `form:"payload" json:"payload" binding:"omitempty"`         // 传给异步任务处理器的参数
	Confirm  string         `form:"confirm" json:"confirm" binding:"omitempty,max=120"` // 高风险任务手动触发时须填写的确认文本
	Reason   string         `form:"reason" json:"reason" binding:"omitempty,max=255"`   // 记录到任务执行历史的手动触发原因
}

// NewTaskTriggerForm 创建手动触发任务的表单。
func NewTaskTriggerForm() *TaskTriggerForm {
	return &TaskTriggerForm{}
}

// TaskRetryForm 重试任务参数。
type TaskRetryForm struct {
	RunID uint `form:"run_id" json:"run_id" binding:"required,gt=0"` // 任务执行记录 ID
}

// NewTaskRetryForm 创建重试指定任务执行记录的表单。
func NewTaskRetryForm() *TaskRetryForm {
	return &TaskRetryForm{}
}

// TaskCancelForm 取消任务参数。
type TaskCancelForm struct {
	RunID  uint   `form:"run_id" json:"run_id" binding:"required,gt=0"`     // 任务执行记录 ID
	Reason string `form:"reason" json:"reason" binding:"omitempty,max=255"` // 随任务取消操作记录的原因
}

// NewTaskCancelForm 创建取消指定任务执行记录的表单。
func NewTaskCancelForm() *TaskCancelForm {
	return &TaskCancelForm{}
}

// TaskRecordPolicyForm 修改任务执行明细记录策略。
type TaskRecordPolicyForm struct {
	TaskCode                     string `form:"task_code" json:"task_code" binding:"required"`                                                    // 任务定义的唯一编码
	RecordSuccessMode            uint8  `form:"record_success_mode" json:"record_success_mode" binding:"required,oneof=1 2 3 4"`                  // 成功明细策略，1=全量，2=按比例采样，3=按时间间隔记录，4=不记录
	RecordSuccessRate            uint8  `form:"record_success_rate" json:"record_success_rate" binding:"omitempty,min=0,max=100"`                 // 成功明细采样比例，范围为 0 至 100%
	RecordSuccessIntervalSeconds int    `form:"record_success_interval_seconds" json:"record_success_interval_seconds" binding:"omitempty,min=0"` // 两次成功明细记录之间的最短间隔，单位为秒
	RecordDetailOnManual         uint8  `form:"record_detail_on_manual" json:"record_detail_on_manual" binding:"omitempty,oneof=0 1"`             // 手动触发明细，0=沿用常规策略，1=强制记录
	RecordDetailOnFailure        uint8  `form:"record_detail_on_failure" json:"record_detail_on_failure" binding:"omitempty,oneof=0 1"`           // 失败明细策略，1=强制保留，0=关闭（业务层拒绝）
}

// NewTaskRecordPolicyForm 创建更新任务记录策略的表单。
func NewTaskRecordPolicyForm() *TaskRecordPolicyForm {
	return &TaskRecordPolicyForm{}
}

// TaskOperationConfigForm 修改任务运营配置。
type TaskOperationConfigForm struct {
	TaskCode    string `form:"task_code" json:"task_code" binding:"required"`          // 任务定义的唯一编码
	Status      uint8  `form:"status" json:"status" binding:"oneof=0 1"`               // 定义状态，0=禁用，1=启用
	AllowManual uint8  `form:"allow_manual" json:"allow_manual" binding:"oneof=0 1"`   // 手动触发，0=禁止，1=允许
	AllowRetry  uint8  `form:"allow_retry" json:"allow_retry" binding:"oneof=0 1"`     // 手动重试，0=禁止，1=允许
	CronSpec    string `form:"cron_spec" json:"cron_spec" binding:"omitempty,max=120"` // 任务的定时调度表达式
}

// NewTaskOperationConfigForm 创建更新任务操作配置的表单。
func NewTaskOperationConfigForm() *TaskOperationConfigForm {
	return &TaskOperationConfigForm{}
}

// TaskRunStatsQuery 查询任务执行统计。
type TaskRunStatsQuery struct {
	TaskCode  string `form:"task_code" json:"task_code" binding:"omitempty"`       // 任务定义的唯一编码
	Kind      uint8  `form:"kind" json:"kind" binding:"omitempty,oneof=1 2"`       // 任务类型，1=异步任务，2=定时任务
	Source    uint8  `form:"source" json:"source" binding:"omitempty,oneof=1 2 3"` // 执行来源，1=队列，2=定时调度，3=手动触发
	StartTime string `form:"start_time" json:"start_time" binding:"omitempty"`     // 筛选时间范围的起点
	EndTime   string `form:"end_time" json:"end_time" binding:"omitempty"`         // 筛选时间范围的终点
}

// NewTaskRunStatsQuery 创建任务执行统计的查询参数。
func NewTaskRunStatsQuery() *TaskRunStatsQuery {
	return &TaskRunStatsQuery{}
}

// CronRecordIncidentQuery 查询周期定时任务开始或结束记账异常。
type CronRecordIncidentQuery struct {
	Paginate         // 明细分页参数
	TaskCode  string `form:"task_code" binding:"omitempty,max=120"`        // 任务编码，支持按片段筛选
	Phase     string `form:"phase" binding:"omitempty,oneof=start finish"` // start=开始登记失败，finish=结束记账异常
	StartTime string `form:"start_time" binding:"omitempty,max=40"`        // 异常时间下界
	EndTime   string `form:"end_time" binding:"omitempty,max=40"`          // 异常时间上界
}
