package form

// SysMessageList 表示系统消息列表查询参数。
type SysMessageList struct {
	Paginate        // 查询页码和每页条数
	Category string `form:"category" json:"category" binding:"omitempty"`         // 消息分类，内置 export=导出，system=系统，todo=待办
	IsRead   *uint8 `form:"is_read" json:"is_read" binding:"omitempty,oneof=0 1"` // 阅读状态，0=未读，1=已读
}

// NewSysMessageListQuery 创建当前用户的站内消息列表查询参数。
func NewSysMessageListQuery() *SysMessageList {
	return &SysMessageList{}
}

// SysMessageRead 表示单条已读请求。
type SysMessageRead struct {
	ID uint `form:"id" json:"id" binding:"required,gt=0"` // 消息 ID
}

// NewSysMessageReadForm 创建将单条站内消息标为已读的表单。
func NewSysMessageReadForm() *SysMessageRead {
	return &SysMessageRead{}
}

// SysMessageDelete 表示删除当前用户的一条消息。
type SysMessageDelete struct {
	ID uint `form:"id" json:"id" binding:"required,gt=0"` // 消息 ID
}

// NewSysMessageDeleteForm 创建删除当前用户单条站内消息的表单。
func NewSysMessageDeleteForm() *SysMessageDelete {
	return &SysMessageDelete{}
}

// SysMessageReadAll 表示全部已读请求。
type SysMessageReadAll struct {
	Category string `form:"category" json:"category" binding:"omitempty"` // 消息分类，内置 export=导出，system=系统，todo=待办
}

// NewSysMessageReadAllForm 创建批量标记当前用户消息为已读的表单。
func NewSysMessageReadAllForm() *SysMessageReadAll {
	return &SysMessageReadAll{}
}

// SysMessageManageList 表示管理员通知管理列表查询参数。
type SysMessageManageList struct {
	Paginate             // 查询页码和每页条数
	Category      string `form:"category" json:"category" binding:"omitempty"`                       // 消息分类，内置 export=导出，system=系统，todo=待办
	RecipientType uint8  `form:"recipient_type" json:"recipient_type" binding:"omitempty,oneof=1 2"` // 接收范围，1=全部用户，2=指定用户
	Keyword       string `form:"keyword" json:"keyword" binding:"omitempty"`                         // 消息列表的搜索词
}

// NewSysMessageManageListQuery 创建管理端通知列表的筛选参数。
func NewSysMessageManageListQuery() *SysMessageManageList {
	return &SysMessageManageList{}
}

// SysMessageSend 表示管理员手动发送通知请求。
type SysMessageSend struct {
	Title        string `form:"title" json:"title" binding:"required" label:"消息标题"`                                                // 消息标题
	Content      string `form:"message" json:"message" binding:"required" label:"消息内容"`                                            // 正文内容
	Category     string `form:"category" json:"category" label:"消息分类" binding:"omitempty,max=50"`                                  // 手动通知分类，可自定义。省略时取 system，todo 专用于待办提醒
	ActionURL    string `form:"action_url" json:"action_url" label:"操作链接" binding:"omitempty,max=500"`                             // 点击后跳转的地址
	ActionLabel  string `form:"action_label" json:"action_label" label:"操作按钮文案" binding:"omitempty,max=100"`                       // 跳转操作的显示文字
	AudienceType uint8  `form:"audience_type" json:"audience_type" label:"接收人类型" binding:"required,oneof=1 2"`                     // 发送对象，1=全部用户，2=按 user_ids 指定用户
	UserIDs      []uint `form:"user_ids" json:"user_ids" label:"接收人ID列表" binding:"required_if=AudienceType 2,omitempty,dive,gt=0"` // audience_type=2 时指定的接收人用户 ID
}

// NewSysMessageSendForm 创建管理员向指定受众发送通知的表单。
func NewSysMessageSendForm() *SysMessageSend {
	return &SysMessageSend{}
}
