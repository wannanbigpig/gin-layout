package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
	"go.uber.org/zap"
)

// redisOpTimeout 限制令牌黑名单等 Redis 操作的等待时间。
const redisOpTimeout = 3 * time.Second

// blacklistRedisCooldown 从连接失败返回时起算，期间黑名单读取交由会话表兜底。
const blacklistRedisCooldown = 3 * time.Second

// blacklistRedisState 记录一个连接池当前这一轮黑名单读取的状态。
type blacklistRedisState struct {
	client  *redis.Client // 当前连接池，nil 表示尚未初始化。
	retryAt time.Time     // 允许下一次试探的时间，零值表示可以正常读取。
	probing bool          // 冷却到期后是否已有请求在执行 EXISTS。
}

// blacklistRedisReader 让各请求共享故障冷却，替换后的连接池可立即使用。
type blacklistRedisReader struct {
	mu    sync.Mutex           // 保护连接池切换和恢复试探，不在网络操作期间持锁。
	state *blacklistRedisState // 每次切换连接或结束探测时替换，隔离尚未完成的旧请求。
}

// tokenBlacklistReader 跨同一进程内按请求创建的 LoginService 复用。
var tokenBlacklistReader blacklistRedisReader

// errRedisUnavailable 表示令牌黑名单操作无法取得 Redis 连接。
var errRedisUnavailable = errors.New("redis client is not available")

// errBlacklistCoolingDown 表示当前请求直接回源，调用方无需重复记录连接故障。
var errBlacklistCoolingDown = fmt.Errorf("%w: blacklist lookup cooling down", errRedisUnavailable)

// Logout 退出登录。
func (s *LoginService) Logout(accessToken string) error {
	s.ensureRuntimeDeps()
	if strings.TrimSpace(accessToken) == "" {
		return nil
	}
	claims, err := s.parseToken(accessToken)
	if err != nil {
		return err
	}

	exp, err := claims.GetExpirationTime()
	if err != nil {
		return err
	}

	if err := s.markTokensRevokedFn(context.Background(), []string{claims.ID}, model.RevokedCodeUserLogout, "用户主动登出（退出登录）"); err != nil {
		return err
	}

	if exp != nil {
		remainingTime := time.Until(exp.Time)
		if err := s.writeTokenToBlacklistFn(claims.ID, remainingTime); err != nil {
			log.Logger.Warn("Redis blacklist write failed after database revocation, treat logout as success",
				zap.String("jwt_id", claims.ID),
				zap.Bool("redis_unavailable", errors.Is(err, errRedisUnavailable)),
				zap.Error(err))
			s.kickSession(claims.UserID, claims.ID, SessionControlCodeKicked, "用户主动登出")
			return nil
		}
	}

	s.kickSession(claims.UserID, claims.ID, SessionControlCodeKicked, "用户主动登出")

	return nil
}

// RevokeRefreshToken 根据刷新令牌定位并撤销对应登录会话。
func (s *LoginService) RevokeRefreshToken(refreshToken string, revokedCode uint8, revokedReason string) error {
	refreshToken = strings.TrimSpace(refreshToken)
	if refreshToken == "" {
		return nil
	}
	hash := s.calculateTokenHash(refreshToken)
	loginLog := model.NewAdminLoginLogs()
	db := s.loginLogDB
	if db == nil {
		var err error
		db, err = loginLog.GetDB()
		if err != nil {
			return err
		}
	}
	loginLog.SetDB(db)
	_, err := loginLog.RevokeActiveByRefreshTokenHash(hash, revokedCode, revokedReason, utils.FormatDate{Time: time.Now().UTC()})
	return err
}

// parseToken 解析 Token。
func (s *LoginService) parseToken(accessToken string) (*token.AdminCustomClaims, error) {
	claims := new(token.AdminCustomClaims)
	secret := []byte(s.currentConfig().Jwt.SecretKey)
	if err := token.ParseWithSecret(accessToken, claims, secret,
		jwt.WithSubject(global.PcAdminSubject), jwt.WithIssuer(global.Issuer)); err != nil {
		return nil, err
	}
	return claims, nil
}

// IsInBlacklist 判断 Token 是否在黑名单中。
func (s *LoginService) IsInBlacklist(jwtId string) (bool, error) {
	return tokenBlacklistReader.lookup(data.RedisInitializedClient, func(client *redis.Client) (bool, error) {
		if client == nil {
			client = data.RedisClient()
			if client == nil {
				if err := data.GetRedisInitError(); err != nil {
					return false, fmt.Errorf("%w: %v", errRedisUnavailable, err)
				}
				return false, errRedisUnavailable
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), redisOpTimeout)
		defer cancel()
		result, err := client.Exists(ctx, s.getBlacklistKey(jwtId)).Result()
		return result > 0, err
	})
}

// lookup 读取黑名单；冷却期间返回不可用错误，期满后仅允许一个请求试探连接。
func (r *blacklistRedisReader) lookup(currentClient func() *redis.Client, exists func(*redis.Client) (bool, error)) (bool, error) {
	r.mu.Lock()
	client := currentClient()
	if r.state == nil || r.state.client != client {
		r.state = &blacklistRedisState{client: client}
	}
	state := r.state
	retrying := !state.retryAt.IsZero()
	if retrying {
		if state.probing || time.Now().Before(state.retryAt) {
			r.mu.Unlock()
			return false, errBlacklistCoolingDown
		}
		state.probing = true
	}
	r.mu.Unlock()

	found, err := exists(client)
	if !retrying && err == nil {
		return found, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == state {
		// 旧请求的结果不能覆盖新连接或新一轮探测。单个 key 的命令错误也不能阻断其他令牌。
		var serverError redis.Error
		if err != nil && !errors.As(err, &serverError) && !errors.Is(err, context.Canceled) {
			r.state = &blacklistRedisState{client: client, retryAt: time.Now().Add(blacklistRedisCooldown)}
		} else if retrying {
			r.state = &blacklistRedisState{client: client}
		}
	}
	return found, err
}

// writeTokenToBlacklist 按令牌剩余有效期将 JWT 标识加入黑名单。
func (s *LoginService) writeTokenToBlacklist(jwtID string, remainingTime time.Duration) error {
	if jwtID == "" || remainingTime <= 0 {
		return nil
	}

	redisClient := data.RedisClient()
	if redisClient == nil {
		if err := data.GetRedisInitError(); err != nil {
			return fmt.Errorf("%w: %v", errRedisUnavailable, err)
		}
		return errRedisUnavailable
	}

	ctx, cancel := context.WithTimeout(context.Background(), redisOpTimeout)
	defer cancel()
	return redisClient.Set(ctx, s.getBlacklistKey(jwtID), "1", remainingTime).Err()
}

// getBlacklistKey 获取 Redis 黑名单 key。
func (s *LoginService) getBlacklistKey(jwtId string) string {
	return blacklistPrefix + jwtId
}

// addTokensToBlacklist 批量将 token 加入 Redis 黑名单。
func (s *LoginService) addTokensToBlacklist(loginLogs []model.AdminLoginLogs) error {
	if len(loginLogs) == 0 {
		return nil
	}

	now := time.Now().UTC()
	// 按访问令牌生成黑名单键，TTL 取对应会话的剩余有效期。
	type blacklistItem struct {
		key string        // 被撤销令牌在 Redis 黑名单中的键
		ttl time.Duration // 该黑名单记录的剩余保留时长
	}
	items := make([]blacklistItem, 0, len(loginLogs))
	for _, item := range loginLogs {
		if item.JwtID == "" {
			continue
		}
		remainingTime := s.calculateRemainingTime(item.TokenExpires, now)
		if remainingTime <= 0 {
			continue
		}
		items = append(items, blacklistItem{
			key: s.getBlacklistKey(item.JwtID),
			ttl: remainingTime,
		})
	}

	if len(items) == 0 {
		return nil
	}

	redisClient := data.RedisClient()
	if redisClient == nil {
		if err := data.GetRedisInitError(); err != nil {
			return fmt.Errorf("%w: %v", errRedisUnavailable, err)
		}
		return errRedisUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), redisOpTimeout)
	defer cancel()
	pipe := redisClient.Pipeline()
	for _, item := range items {
		pipe.Set(ctx, item.key, "1", item.ttl)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		log.Logger.Error("批量将 token 加入 Redis 黑名单失败", zap.Error(err), zap.Int("count", len(items)))
		return err
	}
	return nil
}

// calculateRemainingTime 计算 token 剩余过期时间。
func (s *LoginService) calculateRemainingTime(tokenExpires *utils.FormatDate, now time.Time) time.Duration {
	if tokenExpires != nil {
		remainingTime := tokenExpires.Time.Sub(now)
		if remainingTime > 0 {
			return remainingTime
		}
		return 0
	}
	return defaultTokenTTL
}

// PreparedUserTokenRevocation 保存已在事务中撤销的会话，供提交后同步 Redis 和在线连接。
type PreparedUserTokenRevocation struct {
	userID        uint                   // 本次撤销会话的管理员 ID
	revokedCode   uint8                  // 撤销原因，1=主动退出，2=强制下线，3=令牌刷新，4=禁用账号或设备，5=其他，6=本人变更登录凭据，7=管理员改密码
	revokedReason string                 // 记录在登录日志中的撤销说明
	loginLogs     []model.AdminLoginLogs // 事务内已标记为撤销的会话，提交后用于写黑名单
}

// PrepareUserTokenRevocation 在调用方事务内撤销数据库会话，避免账号变更提交后仍有可用 token 的窗口。
func (s *LoginService) PrepareUserTokenRevocation(tx *gorm.DB, userID uint, revokedCode uint8, revokedReason string) (*PreparedUserTokenRevocation, error) {
	return s.prepareUserTokenRevocation(tx, userID, revokedCode, revokedReason, false)
}

// PrepareUserTokenRevocationAfterAccountLock 依会话主键顺序撤销令牌，调用方须在建立普通读快照前锁定账号。
func (s *LoginService) PrepareUserTokenRevocationAfterAccountLock(tx *gorm.DB, userID uint, revokedCode uint8, revokedReason string) (*PreparedUserTokenRevocation, error) {
	return s.prepareUserTokenRevocation(tx, userID, revokedCode, revokedReason, true)
}

// prepareUserTokenRevocation 收集当前待撤销的会话，事务提交后使用同一批记录同步黑名单。
func (s *LoginService) prepareUserTokenRevocation(tx *gorm.DB, userID uint, revokedCode uint8, revokedReason string, accountLockedBeforeSnapshot bool) (*PreparedUserTokenRevocation, error) {
	prepared := &PreparedUserTokenRevocation{
		userID:        userID,
		revokedCode:   revokedCode,
		revokedReason: revokedReason,
	}
	if userID == 0 {
		return prepared, nil
	}

	loginLog := model.NewAdminLoginLogs()
	if tx != nil {
		loginLog.SetDB(tx)
	} else if s.loginLogDB != nil {
		loginLog.SetDB(s.loginLogDB)
	} else if _, err := loginLog.GetDB(); err != nil {
		return nil, err
	}

	lockSessions := loginLog.FindActiveTokensByUserIdForUpdate
	if accountLockedBeforeSnapshot {
		lockSessions = loginLog.LockActiveSessionsByID
	}
	loginLogs, err := lockSessions(userID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	prepared.loginLogs = loginLogs
	loginLogIDs := collectLoginLogIDs(loginLogs)
	if len(loginLogIDs) == 0 {
		return prepared, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), revokeLogAsyncTimeout)
	defer cancel()
	if accountLockedBeforeSnapshot {
		if err := loginLog.RevokeLockedAccountSessionsByID(ctx, loginLogIDs, userID, revokedCode, revokedReason, utils.FormatDate{Time: time.Now().UTC()}); err != nil {
			return nil, err
		}
	} else if err := s.markLoginLogRowsRevoked(ctx, loginLogIDs, revokedCode, revokedReason, tx); err != nil {
		return nil, err
	}
	return prepared, nil
}

// CompleteUserTokenRevocation 在数据库事务提交后同步缓存并踢出在线连接。
func (s *LoginService) CompleteUserTokenRevocation(prepared *PreparedUserTokenRevocation) error {
	if prepared == nil || prepared.userID == 0 {
		return nil
	}
	blacklistErr := s.addTokensToBlacklist(prepared.loginLogs)
	s.kickSession(prepared.userID, "", int(prepared.revokedCode), prepared.revokedReason)
	return blacklistErr
}

// RevokeUserTokens 撤销用户所有未过期的 token。
func (s *LoginService) RevokeUserTokens(userId uint, revokedCode uint8, revokedReason string) error {
	if userId == 0 {
		return nil
	}

	loginLog := model.NewAdminLoginLogs()
	db := s.loginLogDB
	if db == nil {
		var err error
		db, err = loginLog.GetDB()
		if err != nil {
			return err
		}
	}
	var prepared *PreparedUserTokenRevocation
	if err := db.Transaction(func(tx *gorm.DB) error {
		var prepareErr error
		prepared, prepareErr = s.PrepareUserTokenRevocation(tx, userId, revokedCode, revokedReason)
		return prepareErr
	}); err != nil {
		return err
	}
	return s.CompleteUserTokenRevocation(prepared)
}

// kickSession 派发单会话强踢指令（SessionID 非空仅踢该会话）。
func (s *LoginService) kickSession(userID uint, sessionID string, code int, reason string) {
	publishSessionControl(context.Background(), SessionControl{
		UserID:    userID,
		SessionID: sessionID,
		Code:      code,
		Reason:    reason,
	})
}

// collectLoginLogIDs 提取登录记录中有效的主键，供批量撤销使用。
func collectLoginLogIDs(loginLogs []model.AdminLoginLogs) []uint {
	ids := make([]uint, 0, len(loginLogs))
	for _, item := range loginLogs {
		if item.ID != 0 {
			ids = append(ids, item.ID)
		}
	}
	return ids
}
