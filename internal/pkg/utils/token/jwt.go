package token

import (
	"errors"
	"slices"
	"strings"
	"time"

	"uuid"

	"github.com/golang-jwt/jwt/v5"

	c "github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// AdminUserInfo 是写入 JWT 的管理员基础信息。
type AdminUserInfo struct {
	// 此令牌所属的管理员 ID。
	UserID          uint   `json:"user_id"`
	Username        string `json:"username"`          // 登录账号
	FullPhoneNumber string `json:"full_phone_number"` // 带国家或地区代码的完整手机号
	Email           string `json:"email"`             // 管理员邮箱
	Nickname        string `json:"nickname"`          // 管理员展示昵称
	PhoneNumber     string `json:"phone_number"`      // 不含国家或地区代码的本地号码
	CountryCode     string `json:"country_code"`      // 手机号的国家或地区代码
	IsSuperAdmin    uint8  `json:"is_super_admin"`    // 令牌中记录的管理员身份，0=普通管理员，1=超级管理员
}

// Generate 生成JWT Token
func Generate(claims jwt.Claims) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	cfg := c.GetConfig()

	// 生成签名字符串
	tokenStr, err := token.SignedString([]byte(cfg.Jwt.SecretKey))
	if err != nil {
		return "", err
	}
	return tokenStr, nil
}

// Refresh 刷新JWT Token
func Refresh(claims jwt.Claims) (string, error) {
	return Generate(claims)
}

// Parse 使用应用配置的密钥及签发算法解析 Token。
func Parse(accessToken string, claims jwt.Claims, options ...jwt.ParserOption) error {
	return ParseWithSecret(accessToken, claims, []byte(c.GetConfig().Jwt.SecretKey), options...)
}

// ParseWithSecret 使用指定密钥解析 Token，并只接受应用签发的 HS256 算法。
func ParseWithSecret(accessToken string, claims jwt.Claims, secret []byte, options ...jwt.ParserOption) error {
	options = slices.Concat(options, []jwt.ParserOption{jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()})})
	token, err := jwt.ParseWithClaims(accessToken, claims, func(_ *jwt.Token) (any, error) {
		return secret, nil
	}, options...)
	if err != nil {
		return err
	}

	if !token.Valid {
		return e.NewBusinessError(e.NotLogin)
	}

	return nil
}

// GetAccessToken 获取jwt的Token
func GetAccessToken(authorization string) (accessToken string, err error) {
	if authorization == "" {
		return "", errors.New("authorization header is missing")
	}

	// 检查 Authorization 头的格式
	if !strings.HasPrefix(authorization, "Bearer ") {
		return "", errors.New("invalid Authorization header format")
	}

	// 提取 Token 的值
	accessToken = strings.TrimPrefix(authorization, "Bearer ")
	return
}

// AdminCustomClaims 自定义格式内容
type AdminCustomClaims struct {
	AdminUserInfo        // 由应用签发的管理员身份与会话信息。
	jwt.RegisteredClaims // 内嵌标准的声明
}

// NewAdminCustomClaims 初始化AdminCustomClaims
func NewAdminCustomClaims(user *model.AdminUser) AdminCustomClaims {
	cfg := c.GetConfig()
	now := time.Now().UTC()
	expiresAt := now.Add(time.Duration(cfg.Jwt.TTL) * time.Second)
	// phoneRule := &utils.DesensitizeRule{KeepPrefixLen: 3, KeepSuffixLen: 4, MaskChar: '*'}
	// emailRule := &utils.DesensitizeRule{KeepPrefixLen: 2, KeepSuffixLen: 0, MaskChar: '*', Separator: '@', FixedMaskLength: 3}
	return AdminCustomClaims{
		AdminUserInfo: AdminUserInfo{
			UserID:          user.ID,
			Username:        user.Username,
			FullPhoneNumber: user.FullPhoneNumber, // phoneRule.Apply(user.Mobile),
			PhoneNumber:     user.PhoneNumber,     // phoneRule.Apply(user.Mobile),
			CountryCode:     user.CountryCode,     // phoneRule.Apply(user.Mobile),
			Email:           user.Email,           // emailRule.Apply(user.Email),
			Nickname:        user.Nickname,
			IsSuperAdmin:    user.IsSuperAdmin,
		},
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expiresAt), // 定义过期时间
			Issuer:    global.Issuer,                 // 签发人
			IssuedAt:  jwt.NewNumericDate(now),       // 签发时间
			Subject:   global.PcAdminSubject,         // 签发主题
			NotBefore: jwt.NewNumericDate(now),       // 生效时间
			ID:        uuid.New().String(),           // 唯一标识
		},
	}
}
