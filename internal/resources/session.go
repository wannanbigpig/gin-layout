package resources

import (
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// SessionResources 在线会话响应结构。
type SessionResources struct {
	ID            uint              `json:"id"`             // 会话 ID
	UID           uint              `json:"uid"`            // 此次登录所属的管理员 ID
	Username      string            `json:"username"`       // 管理员登录账号
	JwtID         string            `json:"jwt_id"`         // 此会话的 JWT 标识
	IP            string            `json:"ip"`             // 客户端 IP 地址
	OS            string            `json:"os"`             // 客户端操作系统
	Browser       string            `json:"browser"`        // 客户端浏览器
	IsRevoked     uint8             `json:"is_revoked"`     // 会话撤销标记，0=未撤销，1=已撤销
	RevokedReason string            `json:"revoked_reason"` // 撤销会话的原因
	RevokedAt     *utils.FormatDate `json:"revoked_at"`     // 会话被撤销的时间
	TokenExpires  *utils.FormatDate `json:"token_expires"`  // 令牌到期时间
	CreatedAt     utils.FormatDate  `json:"created_at"`     // 记录创建时间
}

// SessionTransformer 在线会话转换器。
type SessionTransformer struct {
	BaseResources[*model.AdminLoginLogs, *SessionResources] // 提供单条记录转换和分页集合转换
}

// NewSessionTransformer 创建在线会话记录的资源转换器。
func NewSessionTransformer() SessionTransformer {
	return SessionTransformer{
		BaseResources: BaseResources[*model.AdminLoginLogs, *SessionResources]{
			NewResource: func() *SessionResources {
				return &SessionResources{}
			},
		},
	}
}
