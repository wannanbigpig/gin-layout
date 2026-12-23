package auth

import (
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// tokenTypeBearer 是向客户端声明的访问令牌认证方案。
	tokenTypeBearer = "Bearer"
	// blacklistPrefix 是按令牌标识存储撤销状态的 Redis 键前缀。
	blacklistPrefix = "blacklist:"
	defaultTokenTTL = 24 * time.Hour // 默认 token 过期时间（当 token_expires 为 NULL 时使用）
)

// TokenResponse Token响应体。
type TokenResponse struct {
	Session           SessionTiming `json:"session"`                       // 设备会话的时限与服务端时钟
	RefreshExpiresAt  int64         `json:"-"`                             // 刷新令牌实际截止 Unix 秒，控制 Cookie 有效期
	PreviousSessionID string        `json:"previous_session_id,omitempty"` // 刷新前访问令牌的 jti，用于定位被替换的会话
	AccessToken       string        `json:"access_token"`                  // 客户端访问管理接口时携带的访问令牌
	RefreshToken      string        `json:"-"`                             // 由控制器写入刷新 Cookie，JSON 响应中省略
	TokenType         string        `json:"token_type"`                    // Bearer 表示在 Authorization 请求头中携带访问令牌
	ExpiresAt         int64         `json:"expires_at"`                    // 访问令牌过期时刻，Unix 秒
}

// RefreshClaims 保存刷新令牌里的账号身份及关联的令牌标识。
type RefreshClaims struct {
	UserID               uint   `json:"user_id"`  // 刷新令牌所属管理员 ID
	TokenID              string `json:"token_id"` // 每次签发刷新令牌时新生成的唯一标识
	Username             string `json:"username"` // 签发刷新令牌时的管理员账号
	jwt.RegisteredClaims        // 刷新令牌的签发、过期时间等标准声明
}

// LoginLogInfo 登录日志信息。
type LoginLogInfo struct {
	IP            string `json:"ip"`             // 登录请求的来源 IP
	UserAgent     string `json:"user_agent"`     // 登录请求中的 User-Agent
	OS            string `json:"os"`             // 用于登录的客户端操作系统
	Browser       string `json:"browser"`        // 用于登录的客户端浏览器
	ExecutionTime int    `json:"execution_time"` // 本次登录处理耗时，单位毫秒
}
