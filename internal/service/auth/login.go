package auth

import (
	"context"
	stderrors "errors"
	"sync"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
	"github.com/wannanbigpig/gin-layout/internal/service"
	utils2 "github.com/wannanbigpig/gin-layout/pkg/utils"
)

// loginLogAsyncBufferSize 控制登录日志异步写入队列容量；队列打满时调用方会被强制走同步落库，
// 避免登录链路被异步队列阻塞。
const loginLogAsyncBufferSize = 256

var (
	// loginLogQueueMu 保护登录日志队列和停用标志，使投递和关闭队列互斥。
	loginLogQueueMu sync.RWMutex
	// loginLogQueueOnce 保证首次需要异步写入登录日志时只启动一个消费者。
	loginLogQueueOnce sync.Once
	// loginLogQueue 缓冲待落库的登录日志，队列已满时由调用方同步写入。
	loginLogQueue chan *model.AdminLoginLogs
	// loginLogWorkerDone 在消费者退出时关闭，所有停服调用等待同一个完成信号。
	loginLogWorkerDone chan struct{}
	// loginLogWorkerState 记录登录日志异步写入是否已停用，停用后禁止新建队列或继续入队。
	loginLogWorkerState struct {
		stopped bool // 是否已停止接收异步登录日志
	}
)

// initLoginLogWorker 懒启动单 worker，从队列拉取并落库登录日志。
// 单 worker 已足够：登录链路 QPS 远低于落库吞吐，且单写入串行化便于失败时降级。
func initLoginLogWorker() {
	loginLogQueueOnce.Do(func() {
		loginLogQueueMu.Lock()
		defer loginLogQueueMu.Unlock()
		if loginLogWorkerState.stopped {
			return
		}
		loginLogQueue = make(chan *model.AdminLoginLogs, loginLogAsyncBufferSize)
		loginLogWorkerDone = make(chan struct{})
		go runLoginLogWorker(loginLogQueue, loginLogWorkerDone)
	})
}

// StopLoginLogWorker 停止接收异步记录并等待所有已接收条目完成写入尝试。
// warnAfter 仅用于首次停服的慢排空告警，未启动的消费者无需等待。
func StopLoginLogWorker(warnAfter time.Duration) {
	loginLogQueueMu.Lock()
	queue, done := loginLogQueue, loginLogWorkerDone
	firstStop := !loginLogWorkerState.stopped
	if firstStop {
		loginLogWorkerState.stopped = true
		if queue != nil {
			close(queue)
		}
	}
	loginLogQueueMu.Unlock()

	if done == nil {
		return
	}
	if firstStop && warnAfter > 0 {
		timer := time.NewTimer(warnAfter)
		defer timer.Stop()
		select {
		case <-done:
			return
		case <-timer.C:
			if log.Logger != nil {
				log.Logger.Warn("login log async worker is still draining", zap.Duration("warn_after", warnAfter), zap.Int("buffered", len(queue)))
			}
		}
	}
	// 告警后继续等待，避免服务在消费者仍使用数据库时关闭连接或退出。
	<-done
}

// runLoginLogWorker 消费已接收的登录日志，队列排空并退出后通知停服等待者。
func runLoginLogWorker(queue <-chan *model.AdminLoginLogs, done chan<- struct{}) {
	defer close(done)
	defer func() {
		if r := recover(); r != nil && log.Logger != nil {
			log.Logger.Error("login log async worker panic",
				zap.Any("recover", r))
		}
	}()
	for entry := range queue {
		writeLoginLogAsync(entry)
	}
}

// writeLoginLogAsync 将异步消费到的登录日志写入数据库，并记录写入异常。
func writeLoginLogAsync(entry *model.AdminLoginLogs) {
	defer func() {
		if r := recover(); r != nil && log.Logger != nil {
			log.Logger.Error("login log async write panic",
				zap.Any("recover", r),
				zap.Uint("user_id", entry.UID),
				zap.String("username", entry.Username))
		}
	}()
	if err := entry.Create(); err != nil {
		if log.Logger != nil {
			log.Logger.Error("login log async write failed",
				zap.Error(err),
				zap.Uint("user_id", entry.UID),
				zap.String("username", entry.Username))
		}
	}
}

// enqueueLoginLogAsync 尝试将登录日志投递到异步队列。
// 队列未初始化或已满时返回 false，调用方需走同步落库兜底。
func enqueueLoginLogAsync(entry *model.AdminLoginLogs) bool {
	if entry == nil {
		return true
	}
	initLoginLogWorker()
	loginLogQueueMu.RLock()
	if loginLogWorkerState.stopped || loginLogQueue == nil {
		loginLogQueueMu.RUnlock()
		return false
	}
	select {
	case loginLogQueue <- entry:
		loginLogQueueMu.RUnlock()
		return true
	default:
		loginLogQueueMu.RUnlock()
		return false
	}
}

// LoginService 登录授权服务。
type LoginService struct {
	service.Base // 当前请求上下文及操作管理员身份
	// configProvider 提供运行时配置读取入口。
	configProvider func() *config.Conf
	// blacklistLookupFn 查询 token 是否在 Redis 黑名单中。
	blacklistLookupFn func(jwtID string) (bool, error)
	// tokenRevokedLookupFn 查询 token 是否在登录日志中已标记撤销。
	tokenRevokedLookupFn func(jwtID string) (bool, error)
	// mysqlReadyFn 判断 MySQL 依赖是否可用。
	mysqlReadyFn func() bool
	// markTokensRevokedFn 批量标记 token 为撤销状态。
	markTokensRevokedFn func(ctx context.Context, jwtIDs []string, revokedCode uint8, revokedReason string) error
	// writeTokenToBlacklistFn 将 token 写入 Redis 黑名单。
	writeTokenToBlacklistFn func(jwtID string, remainingTime time.Duration) error
	// loginLogDB 允许测试或事务场景指定登录日志查询连接。
	loginLogDB *gorm.DB
}

// LoginServiceDeps 描述 LoginService 可注入依赖。
type LoginServiceDeps struct {
	// ConfigProvider 自定义配置读取函数。
	ConfigProvider func() *config.Conf
	// BlacklistLookup 自定义 Redis 黑名单查询实现。
	BlacklistLookup func(jwtID string) (bool, error)
	// TokenRevokedLookup 自定义登录日志撤销状态查询实现。
	TokenRevokedLookup func(jwtID string) (bool, error)
	// MySQLReady 自定义 MySQL 可用性判断逻辑。
	MySQLReady func() bool
	// MarkTokensRevoked 自定义 token 撤销标记逻辑。
	MarkTokensRevoked func(ctx context.Context, jwtIDs []string, revokedCode uint8, revokedReason string) error
	// WriteTokenToBlacklist 自定义写 Redis 黑名单逻辑。
	WriteTokenToBlacklist func(jwtID string, remainingTime time.Duration) error
	// LoginLogDB 自定义登录日志查询连接。
	LoginLogDB *gorm.DB
}

// NewLoginService 创建登录服务实例。
func NewLoginService() *LoginService {
	return NewLoginServiceWithDeps(LoginServiceDeps{})
}

// NewLoginServiceWithDeps 创建带依赖注入的登录服务实例。
func NewLoginServiceWithDeps(deps LoginServiceDeps) *LoginService {
	s := &LoginService{
		configProvider:          deps.ConfigProvider,
		blacklistLookupFn:       deps.BlacklistLookup,
		tokenRevokedLookupFn:    deps.TokenRevokedLookup,
		mysqlReadyFn:            deps.MySQLReady,
		markTokensRevokedFn:     deps.MarkTokensRevoked,
		writeTokenToBlacklistFn: deps.WriteTokenToBlacklist,
		loginLogDB:              deps.LoginLogDB,
	}
	s.ensureRuntimeDeps()
	return s
}

// ensureRuntimeDeps 为登录服务补齐配置与令牌状态查询等运行依赖。
func (s *LoginService) ensureRuntimeDeps() {
	if s.configProvider == nil {
		s.configProvider = config.GetConfig
	}
	if s.blacklistLookupFn == nil {
		s.blacklistLookupFn = s.IsInBlacklist
	}
	if s.tokenRevokedLookupFn == nil {
		s.tokenRevokedLookupFn = s.isTokenRevokedInLog
	}
	if s.mysqlReadyFn == nil {
		s.mysqlReadyFn = data.MysqlReady
	}
	if s.markTokensRevokedFn == nil {
		s.markTokensRevokedFn = func(ctx context.Context, jwtIDs []string, revokedCode uint8, revokedReason string) error {
			return s.markTokensRevoked(ctx, jwtIDs, revokedCode, revokedReason)
		}
	}
	if s.writeTokenToBlacklistFn == nil {
		s.writeTokenToBlacklistFn = func(jwtID string, remainingTime time.Duration) error {
			return s.writeTokenToBlacklist(jwtID, remainingTime)
		}
	}
}

// currentConfig 读取登录认证当前使用的配置。
func (s *LoginService) currentConfig() *config.Conf {
	s.ensureRuntimeDeps()
	return config.GetConfigFrom(s.configProvider)
}

// Login 用户登录。
func (s *LoginService) Login(username, password string, logInfo LoginLogInfo) (*TokenResponse, error) {
	startTime := time.Now()
	if err := s.ensureLoginAllowed(username); err != nil {
		logInfo.ExecutionTime = int(time.Since(startTime).Milliseconds())
		if handleErr := s.HandleLoginFailure(username, s.ExtractErrorMessage(err), logInfo, false); handleErr != nil {
			return nil, handleErr
		}
		return nil, err
	}

	adminUser, err := s.validateUser(username, password)
	if err != nil {
		logInfo.ExecutionTime = int(time.Since(startTime).Milliseconds())
		if handleErr := s.HandleLoginFailure(username, s.ExtractErrorMessage(err), logInfo, s.shouldCountLockFailure(err)); handleErr != nil {
			return nil, handleErr
		}
		return nil, err
	}

	claims, window, err := s.startSession(adminUser)
	if err != nil {
		return nil, err
	}
	accessToken, err := s.generateAccessToken(claims)
	if err != nil {
		logInfo.ExecutionTime = int(time.Since(startTime).Milliseconds())
		if handleErr := s.HandleLoginFailure(username, "生成Token失败", logInfo, false); handleErr != nil {
			return nil, handleErr
		}
		return nil, e.NewBusinessError(e.TokenGenerateFailed)
	}

	logInfo.ExecutionTime = int(time.Since(startTime).Milliseconds())
	loginLog, refreshToken, err := s.issueRefreshToken(adminUser, claims, window, accessToken, logInfo, model.LoginTypeLogin)
	if err != nil {
		return nil, e.NewBusinessError(e.TokenGenerateFailed)
	}
	if err := s.persistLoginLog(loginLog, true, adminUser); err != nil {
		return nil, e.NewBusinessError(e.LoginFailed)
	}
	if err := s.clearLoginFailState(username, nil); err != nil && !isTableNotFoundErr(err) {
		log.Logger.Warn("清理登录失败计数失败", zap.String("username", username), zap.Error(err))
	}

	return loginResponse(loginLog, accessToken, refreshToken), nil
}

// loginResponse 使用本次落库的会话截止时间构造两种登录方式的响应。
func loginResponse(row *model.AdminLoginLogs, accessToken, refreshToken string) *TokenResponse {
	return &TokenResponse{
		Session:          sessionTiming(row),
		RefreshExpiresAt: row.RefreshExpires.Unix(),
		AccessToken:      accessToken,
		RefreshToken:     refreshToken,
		TokenType:        tokenTypeBearer,
		ExpiresAt:        row.TokenExpires.Unix(),
	}
}

// LoginWithVerifiedUser 为已通过其他认证因子校验的用户签发登录会话。
// 调用方必须先完成凭证的一次性校验；这里仍会复查账号锁定、状态及最终数据库快照。
func (s *LoginService) LoginWithVerifiedUser(adminUser *model.AdminUser, logInfo LoginLogInfo, loginType uint8) (*TokenResponse, error) {
	startTime := time.Now()
	if adminUser == nil || adminUser.ID == 0 || adminUser.Username == "" {
		return nil, e.NewBusinessError(e.LoginFailed)
	}
	if err := s.ensureLoginAllowed(adminUser.Username); err != nil {
		return nil, err
	}
	if adminUser.Status != model.AdminUserStatusEnabled {
		return nil, e.NewBusinessError(e.UserDisable)
	}
	claims, window, err := s.startSession(adminUser)
	if err != nil {
		return nil, err
	}
	accessToken, err := s.generateAccessToken(claims)
	if err != nil {
		return nil, e.NewBusinessError(e.TokenGenerateFailed)
	}
	logInfo.ExecutionTime = int(time.Since(startTime).Milliseconds())
	loginLog, refreshToken, err := s.issueRefreshToken(adminUser, claims, window, accessToken, logInfo, loginType)
	if err != nil {
		return nil, e.NewBusinessError(e.TokenGenerateFailed)
	}
	if err := s.persistLoginLog(loginLog, true, adminUser); err != nil {
		return nil, e.NewBusinessError(e.LoginFailed)
	}
	if err := s.clearLoginFailState(adminUser.Username, nil); err != nil && !isTableNotFoundErr(err) {
		log.Logger.Warn("清理登录失败计数失败", zap.String("username", adminUser.Username), zap.Error(err))
	}
	return loginResponse(loginLog, accessToken, refreshToken), nil
}

// validateUser 验证用户信息。
func (s *LoginService) validateUser(username, password string) (*model.AdminUser, error) {
	adminUser := model.NewAdminUsers()
	if err := adminUser.GetUserInfo(username); err != nil {
		switch {
		case e.IsDependencyNotReady(err):
			return nil, e.NewDependencyNotReadyError()
		case stderrors.Is(err, gorm.ErrRecordNotFound):
			return nil, e.NewBusinessError(e.UserPasswordWrong)
		default:
			return nil, err
		}
	}
	if adminUser.Status != model.AdminUserStatusEnabled {
		return nil, e.NewBusinessError(e.UserDisable)
	}
	if !utils2.ComparePasswords(adminUser.Password, password) {
		return nil, e.NewBusinessError(e.UserPasswordWrong)
	}
	return adminUser, nil
}

// recordLoginLog 同步保存认证会话；成功响应前必须可刷新、可撤销。
func (s *LoginService) recordLoginLog(adminUser *model.AdminUser, claims token.AdminCustomClaims, accessToken, refreshToken string, logInfo LoginLogInfo, logType uint8) error {
	loginLog := s.buildLoginLog(adminUser.ID, adminUser.Username, claims.ID, accessToken, refreshToken, claims.ExpiresAt.Time, logInfo, model.LoginStatusSuccess, "", logType)
	if s.loginLogDB != nil {
		loginLog.SetDB(s.loginLogDB)
	}
	return s.persistLoginLog(loginLog, logType == model.LoginTypeLogin, adminUser)
}

// persistLoginLog 在事务内记录登录结果，并按需更新管理员的最近登录信息。
func (s *LoginService) persistLoginLog(loginLog *model.AdminLoginLogs, updateLastLogin bool, expectedUsers ...*model.AdminUser) error {
	if loginLog == nil {
		return nil
	}
	db := s.loginLogDB
	if db == nil {
		var err error
		db, err = loginLog.GetDB()
		if err != nil {
			return err
		}
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if len(expectedUsers) > 0 && expectedUsers[0] != nil {
			if err := validateAuthenticatedUserSnapshot(tx, expectedUsers[0]); err != nil {
				return err
			}
		}
		if updateLastLogin {
			adminUserModel := model.NewAdminUsers()
			adminUserModel.SetDB(tx)
			if err := adminUserModel.UpdateById(loginLog.UID, map[string]any{
				"last_ip":    loginLog.IP,
				"last_login": utils.FormatDate{Time: time.Now()},
			}); err != nil {
				return err
			}
		}
		loginLog.SetDB(tx)
		return loginLog.Create()
	})
	if err != nil && log.Logger != nil {
		log.Logger.Error("保存登录会话失败", zap.Error(err), zap.Uint("user_id", loginLog.UID))
	}
	return err
}

// validateAuthenticatedUserSnapshot 加锁核对认证时的账号快照，防止按已变更的账号状态签发会话。
func validateAuthenticatedUserSnapshot(tx *gorm.DB, expected *model.AdminUser) error {
	if tx == nil || expected == nil || expected.ID == 0 {
		return e.NewBusinessError(e.NotLogin)
	}
	var current struct {
		ID           uint   // 登录管理员 ID
		Username     string // 管理员登录账号
		Password     string // 用于比对登录凭据的密码摘要
		Status       uint8  // 账号状态，0=停用，1=启用
		IsSuperAdmin uint8  // 账号身份，0=普通管理员，1=超级管理员
	}
	if err := tx.Model(&model.AdminUser{}).
		Select("id", "username", "password", "status", "is_super_admin").
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND deleted_at = 0", expected.ID).
		Take(&current).Error; err != nil {
		return err
	}
	if current.Status != model.AdminUserStatusEnabled ||
		current.Username != expected.Username ||
		current.Password != expected.Password ||
		current.IsSuperAdmin != expected.IsSuperAdmin {
		return e.NewBusinessError(e.NotLogin)
	}
	if expected.FullPhoneNumber != "" {
		var fullPhone string
		if err := tx.Model(&model.AdminUser{}).
			Where("id = ? AND deleted_at = 0", expected.ID).
			Pluck("full_phone_number", &fullPhone).Error; err != nil {
			return err
		}
		if fullPhone != expected.FullPhoneNumber {
			return e.NewBusinessError(e.NotLogin)
		}
	}
	return nil
}

// loadAdminUserForAuthentication 在指定事务中读取并锁定认证所需的管理员身份字段。
func loadAdminUserForAuthentication(tx *gorm.DB, userID uint) (*model.AdminUser, error) {
	if tx == nil || userID == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	user := model.NewAdminUsers()
	if err := tx.Model(user).
		Select("id", "username", "status", "is_super_admin").
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND deleted_at = 0", userID).
		Take(user).Error; err != nil {
		return nil, err
	}
	return user, nil
}

// newAdminCustomClaims 创建管理员自定义 Claims。
func (s *LoginService) newAdminCustomClaims(user *model.AdminUser) token.AdminCustomClaims {
	return token.NewAdminCustomClaims(user)
}
