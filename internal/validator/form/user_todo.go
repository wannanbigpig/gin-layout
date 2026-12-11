package form

const (
	TodoDueOverdue     uint8 = 1 // 活跃且已过截止时间
	TodoDueToday       uint8 = 2 // 活跃且在当天到期
	TodoDueUpcoming    uint8 = 3 // 活跃且在明天及以后到期
	TodoDueUnscheduled uint8 = 4 // 未设截止时间
)

// UserTodoList 表示个人待办列表查询。
type UserTodoList struct {
	Paginate          // 查询页码和每页条数
	ListSort          // 列表排序字段与方向
	Status     uint8  `form:"status" json:"status" binding:"omitempty,oneof=1 2 3 5"`       // 待办状态，1=待处理，2=处理中，3=已完成，5=已取消
	Priority   uint8  `form:"priority" json:"priority" binding:"omitempty,oneof=1 2 3 4"`   // 优先级，1=低，2=普通，3=高，4=紧急
	SourceType string `form:"source_type" json:"source_type" binding:"omitempty,max=40"`    // 待办来源，manual=手动创建，product_activation=产品启用，业务模块可扩展其他来源
	DueScope   uint8  `form:"due_scope" json:"due_scope" binding:"omitempty,oneof=1 2 3 4"` // 截止范围，1=已逾期，2=今天到期，3=明天及以后到期，4=无截止时间
	Keyword    string `form:"keyword" json:"keyword" binding:"omitempty,max=100"`           // 搜索待办内容的关键词
	GroupID    *uint  `form:"group_id" json:"group_id" binding:"omitempty"`                 // 待办分组 ID，0=未分组。省略时不指定分组
}

// NewUserTodoListQuery 创建个人待办列表的筛选参数。
func NewUserTodoListQuery() *UserTodoList {
	return &UserTodoList{}
}

// UserTodoSummaryQuery 查询当前用户待办统计时使用的分组条件。
type UserTodoSummaryQuery struct {
	GroupID *uint `form:"group_id" json:"group_id" binding:"omitempty"` // 待办分组 ID，0=未分组。省略时不指定分组
}

// UserTodoCreate 创建当前用户的手工待办。source_type 固定为 manual。
type UserTodoCreate struct {
	SourceKey   string `form:"source_key" json:"source_key" binding:"omitempty,max=128"`    // 同一待办来源内区分业务事项的键
	Title       string `form:"title" json:"title" binding:"required,max=255"`               // 待办标题
	Description string `form:"description" json:"description" binding:"omitempty,max=5000"` // 待办描述
	Priority    uint8  `form:"priority" json:"priority" binding:"omitempty,oneof=1 2 3 4"`  // 优先级，1=低，2=普通，3=高，4=紧急
	ActionURL   string `form:"action_url" json:"action_url" binding:"omitempty,max=500"`    // 点击后跳转的地址
	DueAt       string `form:"due_at" json:"due_at" binding:"omitempty,max=35"`             // 待办的截止时间
	GroupID     uint   `form:"group_id" json:"group_id"`                                    // 待办分组 ID，0=未分组
}

// NewUserTodoCreateForm 创建新增个人待办的表单。
func NewUserTodoCreateForm() *UserTodoCreate {
	return &UserTodoCreate{}
}

// UserTodoUpdate 只用于编辑当前用户自己的 manual 待办核心信息。
type UserTodoUpdate struct {
	ID          uint    `form:"id" json:"id" binding:"required,gt=0"`                        // 待办 ID
	Title       *string `form:"title" json:"title" binding:"omitempty,min=1,max=255"`        // 待办标题
	Description *string `form:"description" json:"description" binding:"omitempty,max=5000"` // 待办描述
	Priority    *uint8  `form:"priority" json:"priority" binding:"omitempty,oneof=1 2 3 4"`  // 优先级，1=低，2=普通，3=高，4=紧急
	ActionURL   *string `form:"action_url" json:"action_url" binding:"omitempty,max=500"`    // 点击后跳转的地址
	DueAt       *string `form:"due_at" json:"due_at" binding:"omitempty,max=35"`             // 待办的截止时间
	GroupID     *uint   `form:"group_id" json:"group_id"`                                    // 待办分组 ID，0=未分组。省略时不指定分组
}

// UserTodoGroupCreate 创建个人待办分组的请求。
type UserTodoGroupCreate struct {
	Name string `form:"name" json:"name" binding:"required,max=40"` // 待办分组名称
}

// UserTodoGroupRename 按 ID 重命名个人待办分组的请求。
type UserTodoGroupRename struct {
	ID   uint   `form:"id" json:"id" binding:"required,gt=0"`       // 待办分组 ID
	Name string `form:"name" json:"name" binding:"required,max=40"` // 待办分组名称
}

// UserTodoGroupID 指定要操作的个人待办分组。
type UserTodoGroupID struct {
	ID uint `form:"id" json:"id" binding:"required,gt=0"` // 待办分组 ID
}

// UserTodoMoveGroup 变更个人待办归属分组的请求。
type UserTodoMoveGroup struct {
	ID      uint `form:"id" json:"id" binding:"required,gt=0"` // 待办 ID
	GroupID uint `form:"group_id" json:"group_id"`             // 待办分组 ID，0=未分组
}

// NewUserTodoUpdateForm 创建编辑个人手动待办的表单。
func NewUserTodoUpdateForm() *UserTodoUpdate {
	return &UserTodoUpdate{}
}

// UserTodoStatus 更新指定个人待办状态的请求。
type UserTodoStatus struct {
	ID     uint  `form:"id" json:"id" binding:"required,gt=0"`                  // 待办 ID
	Status uint8 `form:"status" json:"status" binding:"required,oneof=1 2 3 5"` // 待办状态，1=待处理，2=处理中，3=已完成，5=已取消
}

// NewUserTodoStatusForm 创建变更个人待办状态的表单。
func NewUserTodoStatusForm() *UserTodoStatus {
	return &UserTodoStatus{}
}

// UserTodoDelete 删除指定个人待办的请求。
type UserTodoDelete struct {
	ID uint `form:"id" json:"id" binding:"required,gt=0"` // 待办 ID
}

// NewUserTodoDeleteForm 创建删除个人待办的表单。
func NewUserTodoDeleteForm() *UserTodoDelete {
	return &UserTodoDelete{}
}

// UserTodoReminderPreference 更新当前用户的待办提醒偏好。
type UserTodoReminderPreference struct {
	InAppEnabled *bool `form:"in_app_enabled" json:"in_app_enabled" binding:"required"`              // 是否启用站内提醒，必须显式提交 true 或 false
	SMSEnabled   *bool `form:"sms_enabled" json:"sms_enabled" binding:"required"`                    // 是否启用短信提醒，启用前需已绑定手机号
	LeadMinutes  *int  `form:"lead_minutes" json:"lead_minutes" binding:"omitempty,min=0,max=43200"` // 在截止时间前多少分钟发出提醒
}

// NewUserTodoReminderPreferenceForm 创建更新个人待办提醒偏好的表单。
func NewUserTodoReminderPreferenceForm() *UserTodoReminderPreference {
	return &UserTodoReminderPreference{}
}
