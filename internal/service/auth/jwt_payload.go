package auth

import (
	"github.com/golang-jwt/jwt/v5"

	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
)

// adminAccessTokenClaims 是实际写入 JWT payload 的最小管理员上下文。
type adminAccessTokenClaims struct {
	UserID               uint   `json:"user_id"`        // 登录管理员 ID
	Username             string `json:"username"`       // 令牌签发时的管理员账号
	IsSuperAdmin         uint8  `json:"is_super_admin"` // 管理员身份，0=普通管理员，1=超级管理员
	jwt.RegisteredClaims        // JWT 的签发时间、过期时间等标准声明
}

// generateAccessToken 按管理端访问令牌的声明格式签发 JWT。
func (s *LoginService) generateAccessToken(claims token.AdminCustomClaims) (string, error) {
	return token.Generate(adminAccessTokenClaims{
		UserID:           claims.UserID,
		Username:         claims.Username,
		IsSuperAdmin:     claims.IsSuperAdmin,
		RegisteredClaims: claims.RegisteredClaims,
	})
}
