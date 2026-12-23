package auth

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/mssola/useragent"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	tokenutil "github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
	"github.com/wannanbigpig/gin-layout/internal/service/sys_config"
)

// defaultRefreshCookiePath 将默认刷新令牌 Cookie 限定在管理端认证路由下。
const defaultRefreshCookiePath = "/admin/v1/auth"

// BuildLoginLogInfo 从请求上下文构建登录日志信息。
func (s *LoginService) BuildLoginLogInfo(c *gin.Context) LoginLogInfo {
	userAgentStr := c.Request.UserAgent()
	os := unknownUserAgentPart
	browser := unknownUserAgentPart
	if userAgentStr != "" {
		ua := useragent.New(userAgentStr)
		os = normalizeUserAgentPart(ua.OS())
		browserValue, _ := ua.Browser()
		browser = normalizeUserAgentPart(browserValue)
	}

	return LoginLogInfo{
		IP:        c.ClientIP(),
		UserAgent: userAgentStr,
		OS:        os,
		Browser:   browser,
	}
}

// unknownUserAgentPart 是缺少客户端系统或浏览器信息时的占位值。
const unknownUserAgentPart = "Unknown"

// normalizeUserAgentPart 去除 User-Agent 字段的首尾空白，缺失时使用未知设备标记。
func normalizeUserAgentPart(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return unknownUserAgentPart
	}
	return value
}

// issueRefreshToken 签发刷新令牌，并将对应访问令牌与刷新令牌关联到登录记录。
func (s *LoginService) issueRefreshToken(user *model.AdminUser, accessClaims tokenutil.AdminCustomClaims, window model.SessionWindow, accessToken string, logInfo LoginLogInfo, logType uint8) (*model.AdminLoginLogs, string, error) {
	refreshToken, refreshClaims, err := s.generateRefreshToken(user, window)
	if err != nil {
		return nil, "", err
	}
	loginLog := s.buildLoginLog(user.ID, user.Username, accessClaims.ID, accessToken, refreshToken, accessClaims.ExpiresAt.Time, logInfo, model.LoginStatusSuccess, "", logType)
	loginLog.SessionWindow = window
	loginLog.RefreshExpires = &utils.FormatDate{Time: refreshClaims.ExpiresAt.Time}
	if s.loginLogDB != nil {
		loginLog.SetDB(s.loginLogDB)
	}
	return loginLog, refreshToken, nil
}

// generateRefreshToken 为管理员生成带唯一标识和到期时间的刷新 JWT 及其声明。
func (s *LoginService) generateRefreshToken(user *model.AdminUser, window model.SessionWindow) (string, RefreshClaims, error) {
	now := time.Now().UTC()
	expiresAt := time.Unix(min(now.Unix()+window.RefreshSeconds, window.SessionExpiresAt), 0).UTC()
	claims := RefreshClaims{
		UserID:   user.ID,
		TokenID:  uuid.New().String(),
		Username: user.Username,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			Issuer:    global.Issuer,
			IssuedAt:  jwt.NewNumericDate(now),
			Subject:   global.PcAdminRefreshSubject,
			NotBefore: jwt.NewNumericDate(now),
			ID:        uuid.New().String(),
		},
	}
	refreshToken, err := tokenutil.Generate(claims)
	return refreshToken, claims, err
}

// parseRefreshToken 验证刷新 JWT 并解析刷新会话所需的声明。
func (s *LoginService) parseRefreshToken(refreshToken string) (*RefreshClaims, error) {
	claims := new(RefreshClaims)
	secret := []byte(s.currentConfig().Jwt.SecretKey)
	if err := tokenutil.ParseWithSecret(refreshToken, claims, secret,
		jwt.WithSubject(global.PcAdminRefreshSubject), jwt.WithIssuer(global.Issuer)); err != nil {
		return nil, err
	}
	return claims, nil
}

// RefreshByToken 验证并轮换刷新令牌，返回新的访问凭据和刷新令牌。
func (s *LoginService) RefreshByToken(refreshToken string, logInfo LoginLogInfo) (*TokenResponse, string, error) {
	startTime := time.Now()
	refreshToken = strings.TrimSpace(refreshToken)
	if refreshToken == "" {
		return nil, "", e.NewBusinessError(e.RefreshTokenInvalid)
	}
	refreshClaims, err := s.parseRefreshToken(refreshToken)
	if err != nil {
		return nil, "", e.NewBusinessError(e.RefreshTokenInvalid)
	}
	now := time.Now().UTC()

	loginLog := model.NewAdminLoginLogs()
	db := s.loginLogDB
	if db == nil {
		db, err = loginLog.GetDB()
		if err != nil {
			return nil, "", err
		}
	}

	oldRefreshHash := s.calculateTokenHash(refreshToken)
	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	var session SessionTiming
	var refreshExpiresAt int64
	var claims tokenutil.AdminCustomClaims
	var accessToken, newRefreshToken, previousSessionID string
	err = db.Transaction(func(tx *gorm.DB) error {
		// 与账号安全变更统一使用 user -> session 的加锁顺序，确保禁用、改密、
		// 超级身份变更和 refresh 轮换之间不会产生提交后的新活跃会话。
		adminUserModel, err := loadAdminUserForAuthentication(tx, refreshClaims.UserID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.RefreshTokenInvalid)
			}
			return err
		}
		if adminUserModel.Status != model.AdminUserStatusEnabled {
			return e.NewBusinessError(e.RefreshTokenInvalid)
		}
		current := model.NewAdminLoginLogs()
		current.SetDB(tx)
		var sessionIDs []uint
		if nested {
			// 调用方已建立的旧快照可能看不到会话候选，保留原当前读。
			err = current.FindActiveByRefreshTokenHashForUpdate(oldRefreshHash, now)
		} else {
			sessionIDs, err = current.LockRefreshSessionRowsByID(oldRefreshHash, now)
		}
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.RefreshTokenInvalid)
			}
			return err
		}
		if current.UID != adminUserModel.ID {
			return e.NewBusinessError(e.RefreshTokenInvalid)
		}

		// 兼容迁移后旧实例仍在写入的令牌，以原签发时间为起点，不能从刷新时间重新计时。
		if current.SessionExpiresAt == 0 && refreshClaims.IssuedAt != nil {
			current.SessionWindow = newSessionWindow(sys_config.DefaultSessionLimits(), refreshClaims.IssuedAt.Unix())
		}
		if current.SessionExpiresAt == 0 || current.Expired(time.Now().Unix()) {
			return e.NewBusinessError(e.RefreshTokenInvalid)
		}
		claims = s.newAdminCustomClaims(adminUserModel)
		claims.ExpiresAt = accessExpiry(claims, current.SessionWindow)
		accessToken, err = s.generateAccessToken(claims)
		if err != nil {
			return e.NewBusinessError(e.TokenGenerateFailed)
		}
		logInfo.ExecutionTime = int(time.Since(startTime).Milliseconds())
		newLog, issuedRefreshToken, issueErr := s.issueRefreshToken(adminUserModel, claims, current.SessionWindow, accessToken, logInfo, model.LoginTypeRefresh)
		if issueErr != nil {
			return e.NewBusinessError(e.TokenGenerateFailed)
		}
		newRefreshToken = issuedRefreshToken
		previousSessionID = current.JwtID
		if sessionID := current.DeviceSessionID(); sessionID != "" {
			newLog.SessionID = sessionID
		}

		revokedAt := utils.FormatDate{Time: now}
		var rows int64
		if nested {
			rows, err = current.RevokeActiveByRefreshTokenHash(oldRefreshHash, model.RevokedCodeTokenRefresh, "refresh token 轮换", revokedAt)
		} else {
			rows, err = current.RevokeRefreshSessionsByID(sessionIDs, oldRefreshHash, "refresh token 轮换", revokedAt)
		}
		if err != nil {
			return err
		}
		if rows == 0 {
			return e.NewBusinessError(e.RefreshTokenInvalid)
		}

		session = sessionTiming(newLog)
		refreshExpiresAt = newLog.RefreshExpires.Unix()
		newLog.SetDB(tx)
		if err := newLog.Create(); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	tokenResponse := &TokenResponse{
		Session:           session,
		RefreshExpiresAt:  refreshExpiresAt,
		PreviousSessionID: previousSessionID,
		AccessToken:       accessToken,
		TokenType:         tokenTypeBearer,
		ExpiresAt:         claims.ExpiresAt.Unix(),
	}
	return tokenResponse, newRefreshToken, nil
}

// RefreshTokenFromCookie 从当前请求读取配置指定的刷新 Cookie。
func (s *LoginService) RefreshTokenFromCookie(c *gin.Context) (string, error) {
	cfg := s.currentConfig().Jwt
	cookie, err := c.Cookie(refreshCookieName(cfg.RefreshCookieName))
	if err != nil {
		return "", err
	}
	return cookie, nil
}

// SetRefreshCookie 优先按签发的令牌截止 Unix 秒设置 Cookie，有效期未传时使用 JWT 配置。
func (s *LoginService) SetRefreshCookie(c *gin.Context, refreshToken string, expiresAt ...int64) {
	cfg := s.currentConfig().Jwt
	maxAge := int(cfg.RefreshTokenTTL)
	if maxAge <= 0 {
		maxAge = 86400
	}
	if len(expiresAt) > 0 {
		maxAge = int(max(1, expiresAt[0]-time.Now().Unix()))
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     refreshCookieName(cfg.RefreshCookieName),
		Value:    refreshToken,
		Path:     refreshCookiePath(cfg.RefreshCookiePath),
		Domain:   cfg.RefreshCookieDomain,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   cfg.RefreshCookieSecure,
		SameSite: refreshCookieSameSite(cfg.RefreshCookieSameSite),
	})
}

// ClearRefreshCookie 通过过期 Cookie 清除当前客户端保存的刷新令牌。
func (s *LoginService) ClearRefreshCookie(c *gin.Context) {
	cfg := s.currentConfig().Jwt
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     refreshCookieName(cfg.RefreshCookieName),
		Value:    "",
		Path:     refreshCookiePath(cfg.RefreshCookiePath),
		Domain:   cfg.RefreshCookieDomain,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   cfg.RefreshCookieSecure,
		SameSite: refreshCookieSameSite(cfg.RefreshCookieSameSite),
	})
}

// refreshCookieName 决定刷新 Cookie 的名称，未配置时使用默认名称。
func refreshCookieName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "refresh_token"
	}
	return name
}

// refreshCookiePath 决定刷新 Cookie 的作用路径，未配置时使用默认路径。
func refreshCookiePath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return defaultRefreshCookiePath
	}
	return path
}

// refreshCookieSameSite 将配置值映射为刷新 Cookie 的 SameSite 策略。
func refreshCookieSameSite(value string) http.SameSite {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "strict":
		return http.SameSiteStrictMode
	case "none":
		return http.SameSiteNoneMode
	case "lax", "":
		return http.SameSiteLaxMode
	default:
		return http.SameSiteLaxMode
	}
}
