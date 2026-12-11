package model

import "github.com/wannanbigpig/gin-layout/internal/pkg/utils"

const (
	TodoSourceManual = "manual" // 用户手动创建

	TodoPriorityLow    uint8 = 1 // 低
	TodoPriorityNormal uint8 = 2 // 普通
	TodoPriorityHigh   uint8 = 3 // 高
	TodoPriorityUrgent uint8 = 4 // 紧急

	TodoStatusPending    uint8 = 1 // 待处理
	TodoStatusProcessing uint8 = 2 // 进行中
	TodoStatusCompleted  uint8 = 3 // 已完成
	TodoStatusCanceled   uint8 = 5 // 已取消
)

// UserTodo 表示分配给单个后台用户的待办事项。
type UserTodo struct {
	ContainsDeleteBaseModel                   // 记录主键、时间戳和软删除标记
	AssigneeID              uint              `json:"assignee_id" gorm:"column:assignee_id;not null;default:0"`                   // 待办所属用户ID
	CreatorID               uint              `json:"creator_id" gorm:"column:creator_id;not null;default:0"`                     // 创建人或业务触发人ID，系统可为0
	GroupID                 uint              `json:"group_id" gorm:"column:group_id;not null;default:0"`                         // 所属待办分组 ID，0=未分组
	SourceType              string            `json:"source_type" gorm:"column:source_type;type:varchar(40);not null;default:''"` // 待办来源，manual=个人手动创建，product_activation=产品启用待办，其他业务可传入自己的来源编码
	SourceKey               string            `json:"source_key" gorm:"column:source_key;type:varchar(128);not null;default:''"`  // 同一归属人和业务来源内标识待办的幂等键
	Title                   string            `json:"title" gorm:"column:title;type:varchar(255);not null;default:''"`            // 待办标题
	Description             string            `json:"description" gorm:"column:description;type:text"`                            // 待办说明
	Priority                uint8             `json:"priority" gorm:"column:priority;type:tinyint unsigned;not null;default:2"`   // 优先级，1=低，2=普通，3=高，4=紧急
	Status                  uint8             `json:"status" gorm:"column:status;type:tinyint unsigned;not null;default:1"`       // 待办状态，1=待处理，2=进行中，3=已完成，5=已取消
	ActionURL               string            `json:"action_url" gorm:"column:action_url;type:varchar(500);not null;default:''"`  // 业务操作页面
	DueAt                   *utils.FormatDate `json:"due_at" gorm:"column:due_at;type:datetime"`                                  // 截止时间
	CompletedAt             *utils.FormatDate `json:"completed_at" gorm:"column:completed_at;type:datetime"`                      // 完成时间
	CanceledAt              *utils.FormatDate `json:"canceled_at" gorm:"column:canceled_at;type:datetime"`                        // 取消时间
}

// NewUserTodo 创建用户待办事项模型，并将通用模型方法绑定到该实例。
func NewUserTodo() *UserTodo {
	return BindModel(&UserTodo{})
}

// TableName 指定用户待办事项对应的数据库表名。
func (m *UserTodo) TableName() string {
	return "user_todos"
}
