package model

import "github.com/wannanbigpig/gin-layout/internal/pkg/utils"

const (
	MessageCategoryExport = "export" // 导出
	MessageCategorySystem = "system" // 系统
	MessageCategoryTodo   = "todo"   // 待办

	MessageTopicExportFinished uint8 = 1 // 导出结果
	MessageTopicExportProgress uint8 = 2 // 导出进度
	MessageTopicManual         uint8 = 3 // 手动通知
	MessageTopicTodoDueSoon    uint8 = 4 // 待办将到期
	MessageTopicTodoOverdue    uint8 = 5 // 待办逾期
	MessageTopicWorkOrder      uint8 = 6 // 工单经办与申请结果

	MessageRecipientTypeAll  uint8 = 1 // 全部用户
	MessageRecipientTypeUser uint8 = 2 // 指定用户

	MessageUnread uint8 = 0 // 接收人尚未阅读
	MessageRead   uint8 = 1 // 接收人已读

	MessageSendScheduled uint8 = 0 // 在指定时间发送
	MessageSendNow       uint8 = 1 // 立即发送
)

// SysMessage 表示面向单个后台用户的系统消息。
type SysMessage struct {
	ContainsDeleteBaseModel                   // 记录主键、时间戳和软删除标记
	UserID                  uint              `json:"user_id"`          // 接收人用户ID
	SenderID                uint              `json:"sender_id"`        // 发送人管理员ID
	BatchID                 string            `json:"batch_id"`         // 发送批次ID
	Category                string            `json:"category"`         // 消息分类，内置 export=导出，system=系统，todo=待办
	Topic                   uint8             `json:"topic"`            // 消息主题，0=未指定，1=导出结果，2=导出进度，3=手动通知，4=待办将到期，5=待办逾期，6=工单流转
	Title                   string            `json:"title"`            // 消息标题
	Content                 string            `json:"content"`          // 消息内容
	Payload                 string            `json:"payload"`          // 附加数据 JSON
	ActionURL               string            `json:"action_url"`       // 操作跳转链接
	ActionLabel             string            `json:"action_label"`     // 操作按钮文案
	RecipientType           uint8             `json:"recipient_type"`   // 接收范围，0=未指定，1=全部用户，2=指定用户。当前按 UserID 分行投递，未设置此预留字段
	RecipientIDs            string            `json:"recipient_ids"`    // 预留的批量收件人 ID 列表（JSON），当前投递使用每行的 UserID
	SendImmediately         uint8             `json:"send_immediately"` // 预留发送方式，0=定时，1=立即；当前投递不设置此字段，也不据此调度
	SendAt                  *utils.FormatDate `json:"send_at"`          // 预留的计划发送时间，当前投递不设置
	SentAt                  *utils.FormatDate `json:"sent_at"`          // 预留的实际发送时间，当前投递不设置
	IsRead                  uint8             `json:"is_read"`          // 阅读状态，0=未读，1=已读
	ReadAt                  *utils.FormatDate `json:"read_at"`          // 已读时间
}

// NewSysMessage 创建系统消息模型，并将通用模型方法绑定到该实例。
func NewSysMessage() *SysMessage {
	return BindModel(&SysMessage{})
}

// TableName 指定系统消息对应的数据库表名。
func (m *SysMessage) TableName() string {
	return "sys_messages"
}
