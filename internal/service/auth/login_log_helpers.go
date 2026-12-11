package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/pkg/utils/crypto"
)

// buildLoginLog 构建登录日志记录。
func (s *LoginService) buildLoginLog(uid uint, username, jwtId, accessToken, refreshToken string, expiresAt time.Time, logInfo LoginLogInfo, loginStatus uint8, failReason string, logType uint8) *model.AdminLoginLogs {
	loginLog := model.NewAdminLoginLogs()
	loginLog.UID = uid
	loginLog.Username = username
	loginLog.JwtID = jwtId
	if loginStatus == model.LoginStatusSuccess {
		loginLog.SessionID = jwtId
	}
	encryptKey := s.currentConfig().Jwt.SecretKey
	if accessToken != "" {
		loginLog.AccessToken = s.encryptToken(encryptKey, accessToken, "access_token", uid)
		loginLog.TokenHash = s.calculateTokenHash(accessToken)
	}
	if refreshToken != "" {
		loginLog.RefreshToken = s.encryptToken(encryptKey, refreshToken, "refresh_token", uid)
		loginLog.RefreshTokenHash = s.calculateTokenHash(refreshToken)
	}
	loginLog.IP = logInfo.IP
	loginLog.UserAgent = logInfo.UserAgent
	loginLog.OS = logInfo.OS
	loginLog.Browser = logInfo.Browser
	loginLog.ExecutionTime = logInfo.ExecutionTime
	loginLog.LoginStatus = loginStatus
	loginLog.LoginFailReason = failReason
	loginLog.Type = logType
	if !expiresAt.IsZero() {
		loginLog.TokenExpires = &(utils.FormatDate{Time: expiresAt})
	}
	return loginLog
}

// encryptToken 加密 token。
func (s *LoginService) encryptToken(key, token, tokenType string, uid uint) string {
	encrypted, err := crypto.Encrypt(key, token)
	if err != nil {
		log.Logger.Error("加密 token 失败", zap.Error(err), zap.String("token_type", tokenType), zap.Uint("user_id", uid))
		return ""
	}
	return encrypted
}

// ExtractErrorMessage 提取简洁的错误消息。
func (s *LoginService) ExtractErrorMessage(err error) string {
	var businessErr *e.BusinessError
	if errors.As(err, &businessErr) {
		return businessErr.GetMessage()
	}
	return err.Error()
}

// RecordLoginFailLog 记录登录失败日志。
func (s *LoginService) RecordLoginFailLog(username, failReason string, logInfo LoginLogInfo, loginTypes ...uint8) {
	if !s.currentConfig().Mysql.Enable && s.loginLogDB == nil {
		return
	}

	loginType := uint8(model.LoginTypeLogin)
	if len(loginTypes) > 0 {
		loginType = loginTypes[0]
	}
	loginLog := s.buildLoginLog(0, username, "", "", "", time.Time{}, logInfo, model.LoginStatusFail, failReason, loginType)
	if s.loginLogDB != nil {
		loginLog.SetDB(s.loginLogDB)
	}
	if enqueueLoginLogAsync(loginLog) {
		return
	}
	writeLoginLogAsync(loginLog)
}

// calculateTokenHash 计算 Token 的 SHA256 哈希值。
func (s *LoginService) calculateTokenHash(accessToken string) string {
	hashBytes := sha256.Sum256([]byte(accessToken))
	return hex.EncodeToString(hashBytes[:])
}

// LogLoginFailureHandleError 记录更新登录失败状态时产生的异常及关联账号。
func (s *LoginService) LogLoginFailureHandleError(username string, err error) {
	if err == nil || log.Logger == nil {
		return
	}
	log.Logger.Warn("处理登录失败状态失败",
		zap.String("username", username),
		zap.Error(err))
}
