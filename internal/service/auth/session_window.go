package auth

import (
	"context"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
	"github.com/wannanbigpig/gin-layout/internal/service/sys_config"
)

// SessionTiming 供客户端按服务端时钟显示当前设备会话的倒计时。
type SessionTiming struct {
	SessionID           string `json:"session_id"`  // 同一登录跨刷新保持不变的标识
	ServerTime          int64  `json:"server_time"` // 当前服务器 Unix 秒
	model.SessionWindow        // 当前登录的绝对和闲置截止时间
}

// sessionTiming 只返回当前登录的时限，不包含令牌。
func sessionTiming(row *model.AdminLoginLogs) SessionTiming {
	return SessionTiming{SessionID: row.DeviceSessionID(), ServerTime: time.Now().Unix(), SessionWindow: row.SessionWindow}
}

// newSessionWindow 创建登录时限快照，后续配置变更只影响下次登录。
func newSessionWindow(limits sys_config.SessionLimits, now int64) model.SessionWindow {
	return model.SessionWindow{
		AccessSeconds:    limits.AccessMinutes * 60,
		RefreshSeconds:   limits.RefreshMinutes * 60,
		WarningSeconds:   limits.WarningMinutes * 60,
		IdleExpiresAt:    now + limits.AccessMinutes*60,
		SessionExpiresAt: now + limits.MaxMinutes*60,
	}
}

// startSession 为密码和短信登录读取同一份策略。
func (s *LoginService) startSession(user *model.AdminUser) (token.AdminCustomClaims, model.SessionWindow, error) {
	limits, err := sys_config.LoginSessionLimits()
	if err != nil {
		return token.AdminCustomClaims{}, model.SessionWindow{}, err
	}
	claims := s.newAdminCustomClaims(user)
	window := newSessionWindow(limits, claims.IssuedAt.Unix())
	claims.ExpiresAt = accessExpiry(claims, window)
	return claims, window, nil
}

// accessExpiry 将访问令牌限制在首次登录确定的最长时间内。
func accessExpiry(claims token.AdminCustomClaims, window model.SessionWindow) *jwt.NumericDate {
	return jwt.NewNumericDate(time.Unix(min(claims.IssuedAt.Unix()+window.AccessSeconds, window.SessionExpiresAt), 0))
}

// RecordActivity 用服务端时间记录当前设备的人工操作，不接受客户端指定用户、时间或有效期。
func (s *LoginService) RecordActivity(ctx context.Context, principal *AuthPrincipal) (*SessionTiming, error) {
	if principal == nil || principal.JWTID == "" {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	row := model.NewAdminLoginLogs()
	if s.loginLogDB != nil {
		row.SetDB(s.loginLogDB)
	}
	db, err := row.GetDB(row)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	// 更新和轮换竞争时只允许仍有效的当前行续闲置时间，迟到请求不能缩短时限或恢复过期会话。
	active := db.WithContext(ctx).Where("uid = ? AND jwt_id = ? AND login_status = ? AND is_revoked = ? AND deleted_at = 0 AND idle_expires_at > ? AND session_expires_at > ?", principal.UserID, principal.JWTID, model.LoginStatusSuccess, model.IsRevokedNo, now, now)
	if err := active.Session(&gorm.Session{}).Where("idle_expires_at < ? + access_seconds", now).UpdateColumn("idle_expires_at", gorm.Expr("? + access_seconds", now)).Error; err != nil {
		return nil, err
	}
	result := active.Select("jwt_id", "session_id", "idle_expires_at", "session_expires_at", "access_seconds", "refresh_seconds", "warning_seconds").Limit(1).Find(row)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	timing := sessionTiming(row)
	return &timing, nil
}

// ConnectionDeadline 返回实时连接下一次必须复核的时间，人工操作可能将闲置截止时间向后推移。
// 无法确认会话有效时返回零时间，连接应关闭并重新申请票据。
func ConnectionDeadline(claims *token.AdminCustomClaims) time.Time {
	if claims == nil || claims.ExpiresAt == nil {
		return time.Time{}
	}
	window, err := model.NewAdminLoginLogs().ActiveSessionWindow(claims.ID)
	if err != nil || window == nil {
		return time.Time{}
	}
	deadline := claims.ExpiresAt.Unix()
	for _, v := range []int64{window.IdleExpiresAt, window.SessionExpiresAt} {
		if v > 0 {
			deadline = min(deadline, v)
		}
	}
	return time.Unix(deadline, 0)
}
