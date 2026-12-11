package model

import "github.com/wannanbigpig/gin-layout/internal/pkg/utils"

const (
	SMSDeliveryStatusPending   uint8 = 1  // 待发送
	SMSDeliveryStatusSending   uint8 = 2  // 发送中
	SMSDeliveryStatusRetryWait uint8 = 6  // 等待重试
	SMSDeliveryStatusAccepted  uint8 = 3  // 供应商已受理
	SMSDeliveryStatusFailed    uint8 = 4  // 失败
	SMSDeliveryStatusUnknown   uint8 = 10 // 受理结果未知
	SMSDeliveryStatusCanceled  uint8 = 5  // 已取消
)

// SMSDelivery 既是待发 Outbox，也是计费短信的最终状态记录。
// 状态 10 表示供应商可能已接受，不得自动重试。
type SMSDelivery struct {
	BaseModel                           // 记录主键、创建及更新时间
	IdempotencyKey    string            `json:"idempotency_key" gorm:"column:idempotency_key;type:varchar(160);not null;uniqueIndex"`        // 业务发送幂等键
	Scene             uint8             `json:"scene" gorm:"column:scene;type:tinyint unsigned;not null;index:smsd_due"`                     // 短信发送场景，0=未指定，2=待办到期提醒
	UserID            uint              `json:"user_id" gorm:"column:user_id;not null;default:0;index:smsd_user_created"`                    // 接收用户ID
	BusinessType      uint8             `json:"business_type" gorm:"column:business_type;type:tinyint unsigned;not null;default:0"`          // 关联业务类型，0=未指定，1=用户待办
	BusinessID        uint              `json:"business_id" gorm:"column:business_id;not null;default:0"`                                    // 业务ID
	BusinessVersion   string            `json:"business_version" gorm:"column:business_version;type:varchar(80);not null;default:''"`        // 业务周期版本
	Variables         string            `json:"variables" gorm:"column:variables;type:text"`                                                 // 模板变量 JSON
	RecipientMasked   string            `json:"recipient_masked" gorm:"column:recipient_masked;type:varchar(32);not null;default:''"`        // 脱敏接收号码
	Status            uint8             `json:"status" gorm:"column:status;type:tinyint unsigned;not null;default:1;index:smsd_due"`         // 投递状态，1=待发送，2=发送中，6=等待重试，3=供应商已受理，4=失败，10=受理结果未知，5=已取消
	AttemptCount      uint              `json:"attempt_count" gorm:"column:attempt_count;not null;default:0"`                                // 已尝试次数
	MaxAttempts       uint              `json:"max_attempts" gorm:"column:max_attempts;not null;default:3"`                                  // 最大尝试次数
	NextAttemptAt     *utils.FormatDate `json:"next_attempt_at" gorm:"column:next_attempt_at;type:datetime;index:smsd_due"`                  // 下次尝试时间
	LastAttemptAt     *utils.FormatDate `json:"last_attempt_at" gorm:"column:last_attempt_at;type:datetime"`                                 // 最后尝试时间
	AcceptedAt        *utils.FormatDate `json:"accepted_at" gorm:"column:accepted_at;type:datetime"`                                         // 供应商接受时间
	Provider          string            `json:"provider" gorm:"column:provider;type:varchar(40);not null;default:''"`                        // 供应商编码，内置 aliyun=阿里云短信
	ProviderRequestID string            `json:"provider_request_id" gorm:"column:provider_request_id;type:varchar(128);not null;default:''"` // 供应商请求ID
	ProviderMessageID string            `json:"provider_message_id" gorm:"column:provider_message_id;type:varchar(128);not null;default:''"` // 供应商短信ID
	ProviderCode      string            `json:"provider_code" gorm:"column:provider_code;type:varchar(80);not null;default:''"`              // 供应商结果码
	LastError         string            `json:"last_error" gorm:"column:last_error;type:varchar(500);not null;default:''"`                   // 脱敏后的最后错误
}

// NewSMSDelivery 创建短信投递记录模型，并将通用模型方法绑定到该实例。
func NewSMSDelivery() *SMSDelivery {
	return BindModel(&SMSDelivery{})
}

// TableName 指定短信投递记录对应的数据库表名。
func (m *SMSDelivery) TableName() string {
	return "sms_deliveries"
}
