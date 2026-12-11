package model

// NotificationSceneTodoDue 标识个人待办到期提醒的通知偏好。
const NotificationSceneTodoDue uint8 = 2

// NotificationPreference 保存用户对一个业务场景的渠道偏好。
type NotificationPreference struct {
	BaseModel       // 记录主键、创建及更新时间
	UserID    uint  `json:"user_id" gorm:"column:user_id;not null;default:0;uniqueIndex:np_user_scene"`                   // 用户ID
	Scene     uint8 `json:"scene" gorm:"column:scene;type:tinyint unsigned;not null;default:0;uniqueIndex:np_user_scene"` // 通知偏好场景，0=未指定，2=待办到期提醒
	// 默认值由数据库迁移负责。模型层不能声明 default，否则 GORM Create 会把用户显式提交的 0
	// 当作零值替换为默认值，导致“关闭通知”实际仍保存为开启。
	InAppEnabled uint8  `json:"in_app_enabled" gorm:"column:in_app_enabled;not null"` // 站内消息开关，0=关闭，1=开启
	SMSEnabled   uint8  `json:"sms_enabled" gorm:"column:sms_enabled;not null"`       // 短信提醒开关，0=关闭，1=开启
	LeadMinutes  uint16 `json:"lead_minutes" gorm:"column:lead_minutes;not null"`     // 个人待办提前提醒分钟数，0表示到期时提醒
}

// NewNotificationPreference 创建用户通知偏好模型，并将通用模型方法绑定到该实例。
func NewNotificationPreference() *NotificationPreference {
	return BindModel(&NotificationPreference{})
}

// TableName 指定用户通知偏好对应的数据库表名。
func (m *NotificationPreference) TableName() string {
	return "notification_preferences"
}
