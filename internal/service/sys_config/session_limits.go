package sys_config

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// SessionLimitsKey 是登录安全页维护的会话策略，四个时长按分钟一起生效。
const SessionLimitsKey = "auth.session_limits"

// SessionLimits 定义一次登录的时限，刷新沿用首次登录的策略。
type SessionLimits struct {
	AccessMinutes  int64 `json:"access_minutes"`  // 访问令牌和闲置的有效分钟数
	RefreshMinutes int64 `json:"refresh_minutes"` // 每次签发刷新令牌的有效分钟数
	MaxMinutes     int64 `json:"max_minutes"`     // 从首次登录计算的最长分钟数
	WarningMinutes int64 `json:"warning_minutes"` // 提前提醒分钟数，0=不提醒
}

// parseSessionLimits 拒绝缺项、非整数和无法在会话期限内触发的提醒。
func parseSessionLimits(value string) (SessionLimits, error) {
	limits := SessionLimits{WarningMinutes: -1}
	d := json.NewDecoder(strings.NewReader(value))
	d.DisallowUnknownFields()
	// 数据库时长列以无符号 32 位秒数保存。
	const maxMinutes = (1<<32 - 1) / 60
	if !json.Valid([]byte(value)) || d.Decode(&limits) != nil || limits.AccessMinutes < 1 || limits.RefreshMinutes < limits.AccessMinutes ||
		limits.RefreshMinutes > maxMinutes || limits.MaxMinutes < 1 || limits.MaxMinutes > maxMinutes ||
		limits.WarningMinutes < 0 || limits.WarningMinutes >= min(limits.AccessMinutes, limits.MaxMinutes) {
		return SessionLimits{}, e.NewBusinessError(e.InvalidParameter)
	}
	return limits, nil
}

// DefaultSessionLimits 返回与内置配置种子一致的登录时限。
func DefaultSessionLimits() SessionLimits {
	return SessionLimits{AccessMinutes: 120, RefreshMinutes: 1440, MaxMinutes: 4320, WarningMinutes: 3}
}

// LoginSessionLimits 读取登录策略，未安装内置参数时沿用默认策略。
func LoginSessionLimits() (SessionLimits, error) {
	item, err := NewSysConfigService().Value(SessionLimitsKey)
	if err != nil {
		var business *e.BusinessError
		if errors.Is(err, model.ErrDBUninitialized) || (errors.As(err, &business) && business.GetCode() == e.NotFound) {
			return DefaultSessionLimits(), nil
		}
		return SessionLimits{}, err
	}
	return parseSessionLimits(item.ConfigValue)
}
