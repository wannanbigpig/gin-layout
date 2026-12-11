package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/security/credential"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/sms"
)

const (
	// smsChallengePrefix 是存储登录短信挑战的 Redis 键前缀。
	smsChallengePrefix = "auth:sms:challenge:"
	// smsSendCodeMinimumDuration 统一发送验证码接口的最短应答时长，降低按响应速度识别账号的可能。
	smsSendCodeMinimumDuration = 500 * time.Millisecond
)

// SMSCodeResult 返回短信挑战 ID 及重发冷却、验证码有效期。
type SMSCodeResult struct {
	ChallengeID string `json:"challenge_id"` // 本次验证码挑战的标识，校验时与验证码一起提交
	RetryAfter  int    `json:"retry_after"`  // 距离允许再次发送的秒数
	ExpiresIn   int    `json:"expires_in"`   // 本次验证码的有效秒数
}

// smsLoginSender 抽象登录短信的发送通道，返回供应商受理结果。
type smsLoginSender interface {
	// Send 根据登录场景和模板参数向目标号码发送短信，并返回供应商发送结果。
	Send(context.Context, uint8, string, map[string]string) (sms.SendResult, error)
}

// SMSLoginService 协调验证码签发、频率限制、挑战核销和管理员登录。
type SMSLoginService struct {
	redis             *redis.Client                            // 提供保存登录验证码与配额的 Redis 连接
	configLoader      func() (sms.Config, error)               // 读取当前登录短信配置
	userFinder        func(string) (*model.AdminUser, error)   // 按手机号查找登录账号
	senderFactory     func(sms.Config) (smsLoginSender, error) // 根据配置构建短信发送器
	codeGenerator     func() (string, error)                   // 生成一次性登录验证码
	skipResponseDelay bool                                     // 用于测试时跳过补齐发送响应耗时的等待
	loginService      *LoginService                            // 完成认证并签发会话的登录服务
}

// NewSMSLoginService 创建短信登录服务。
func NewSMSLoginService() *SMSLoginService {
	return &SMSLoginService{}
}

// Options 返回当前配置及 Redis 就绪状态是否允许使用短信登录。
func (s *SMSLoginService) Options() map[string]bool {
	return map[string]bool{"sms_login_enabled": service.NewSMSConfigService().LoginEnabled() && data.RedisInitializedReady()}
}

// SendCode 按发送配额处理登录验证码请求并返回挑战信息。
func (s *SMSLoginService) SendCode(ctx context.Context, countryCode, phone, clientIP string) (*SMSCodeResult, error) {
	startedAt := time.Now()
	defer s.equalizeSendCodeResponseTime(ctx, startedAt)

	configLoader := s.configLoader
	if configLoader == nil {
		configLoader = func() (sms.Config, error) { return service.NewSMSConfigService().Get(false) }
	}
	settings, err := configLoader()
	if err != nil || !settings.Enabled || settings.Validate() != nil {
		return nil, e.NewBusinessError(e.SMSLoginDisabled)
	}
	if s.redis == nil {
		s.redis = data.RedisInitializedClient()
	}
	if s.redis == nil {
		return nil, e.NewDependencyNotReadyError()
	}
	secret, err := smsLoginSecret()
	if err != nil {
		return nil, e.NewBusinessError(e.SMSLoginDisabled)
	}
	fullPhone := strings.TrimPrefix(serviceNormalizeSMSPhone(countryCode, phone), "+")
	phoneKey := smsLoginHMAC(secret, fullPhone)
	if err := s.consumeRateLimit(ctx, "ip:"+smsLoginHMAC(secret, clientIP), settings.OTP.IPLimitPer10Minutes, 10*time.Minute); err != nil {
		return nil, err
	}

	challengeID := uuid.NewString()
	codeGenerator := s.codeGenerator
	if codeGenerator == nil {
		codeGenerator = secureSMSCode
	}
	code, err := codeGenerator()
	if err != nil {
		return nil, err
	}
	userID := uint(0)
	userFinder := s.userFinder
	if userFinder == nil {
		userFinder = findSMSLoginUser
	}
	user, lookupErr := userFinder(fullPhone)
	if lookupErr == nil && user != nil {
		userID = user.ID
	} else if !errors.Is(lookupErr, gorm.ErrRecordNotFound) && log.Logger != nil {
		log.Logger.Warn("查询短信登录用户失败", zap.Error(lookupErr))
	}
	if userID != 0 {
		loginService := s.loginService
		if loginService == nil {
			loginService = NewLoginService()
		}
		if err := loginService.CheckLoginAllowed(user.Username); err != nil {
			var businessErr *e.BusinessError
			if !errors.As(err, &businessErr) || businessErr.GetCode() != e.LoginAccountLocked {
				return nil, err
			}
			// 锁定账号与不存在账号返回相同挑战，不发送短信或占用真实短信预算。
			userID = 0
		}
	}

	if userID != 0 {
		if err := s.reservePhoneSend(ctx, phoneKey, settings.OTP.PhoneDailyLimit, settings.OTP.GlobalDailyLimit, settings.OTP.ResendIntervalSeconds); err != nil {
			return nil, err
		}
	} else if err := s.reserveUnknownPhoneAttempt(ctx, phoneKey, settings.OTP.PhoneDailyLimit, settings.OTP.GlobalDailyLimit, settings.OTP.ResendIntervalSeconds); err != nil {
		return nil, err
	}

	challengeKey := smsChallengePrefix + challengeID
	values := map[string]any{
		"code_hash": smsLoginHMAC(secret, challengeID+":"+code),
		"phone_key": phoneKey,
		"user_id":   userID,
		"attempts":  0,
	}
	pipe := s.redis.TxPipeline()
	pipe.HSet(ctx, challengeKey, values)
	pipe.Expire(ctx, challengeKey, time.Duration(settings.OTP.TTLSeconds)*time.Second)
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, e.NewDependencyNotReadyError()
	}

	// 未匹配到唯一有效用户时保持统一成功响应，避免暴露手机号是否存在。
	if userID != 0 {
		senderFactory := s.senderFactory
		if senderFactory == nil {
			senderFactory = func(settings sms.Config) (smsLoginSender, error) { return sms.NewDispatcher(settings, nil) }
		}
		sender, dispatchErr := senderFactory(settings)
		result := sms.SendResult{State: sms.SendStateFailed}
		if dispatchErr == nil {
			result, dispatchErr = sender.Send(ctx, sms.SceneLoginOTP, "+"+fullPhone, map[string]string{"code": code})
		}
		if dispatchErr != nil && log.Logger != nil {
			log.Logger.Warn("短信验证码发送失败", zap.Error(dispatchErr), zap.Uint8("scene", sms.SceneLoginOTP))
		}
		if dispatchErr != nil && result.State != sms.SendStateUnknown {
			_ = s.redis.Del(ctx, challengeKey).Err()
		}
	}
	return &SMSCodeResult{ChallengeID: challengeID, RetryAfter: settings.OTP.ResendIntervalSeconds, ExpiresIn: settings.OTP.TTLSeconds}, nil
}

// equalizeSendCodeResponseTime 补足发送验证码请求的最短响应时间，减少通过响应耗时区分账号的机会。
func (s *SMSLoginService) equalizeSendCodeResponseTime(ctx context.Context, startedAt time.Time) {
	if s.skipResponseDelay {
		return
	}
	wait := smsSendCodeMinimumDuration - time.Since(startedAt)
	if wait <= 0 {
		return
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// reserveUnknownPhoneAttempt 使用独立的隐私节流计数保持不存在手机号与真实账号相同的
// 冷却/单手机号日限额语义，但绝不占用真实短信的 per-phone/global 发送预算。
func (s *SMSLoginService) reserveUnknownPhoneAttempt(ctx context.Context, phoneKey string, phoneDailyLimit, globalDailyLimit, cooldownSeconds int) error {
	// 未知号码沿用同样的冷却及配额响应，脚本只递增探测计数。
	const script = `
local cooldown=KEYS[1]
local probe_daily=KEYS[2]
if redis.call('EXISTS',cooldown)==1 then return 0 end
local used=tonumber(redis.call('GET',probe_daily) or '0')
local global_used=tonumber(redis.call('GET',KEYS[3]) or '0')
if used>=tonumber(ARGV[1]) or global_used>=tonumber(ARGV[2]) then return -1 end
used=redis.call('INCR',probe_daily)
if used==1 then redis.call('EXPIRE',probe_daily,86400) end
redis.call('SET',cooldown,'1','EX',ARGV[3])
return 1`
	result, err := s.redis.Eval(ctx, script, []string{
		"auth:sms:cooldown:" + phoneKey,
		"auth:sms:probe:phone-day:" + phoneKey,
		"sms:budget:global-day",
	}, phoneDailyLimit, globalDailyLimit, cooldownSeconds).Int()
	if err != nil {
		return e.NewDependencyNotReadyError()
	}
	if result != 1 {
		return e.NewBusinessError(e.TooManyRequests, "验证码发送过于频繁，请稍后重试")
	}
	return nil
}

// Login 验证短信挑战及账号状态后签发登录凭据。
func (s *SMSLoginService) Login(ctx context.Context, countryCode, phone, challengeID, code string, logInfo LoginLogInfo) (result *TokenResponse, loginErr error) {
	startedAt := time.Now()
	loginService := s.loginService
	if loginService == nil {
		loginService = NewLoginService()
	}
	username := serviceNormalizeSMSPhone(countryCode, phone)
	defer func() {
		if loginErr != nil {
			logInfo.ExecutionTime = int(time.Since(startedAt).Milliseconds())
			loginService.RecordLoginFailLog(username, loginService.ExtractErrorMessage(loginErr), logInfo, model.LoginTypeSMS)
		}
	}()
	configLoader := s.configLoader
	if configLoader == nil {
		configLoader = func() (sms.Config, error) { return service.NewSMSConfigService().Get(false) }
	}
	settings, err := configLoader()
	if err != nil || !settings.Enabled || settings.Validate() != nil {
		return nil, e.NewBusinessError(e.SMSLoginDisabled)
	}
	if s.redis == nil {
		s.redis = data.RedisInitializedClient()
	}
	if s.redis == nil {
		return nil, e.NewDependencyNotReadyError()
	}
	secret, err := smsLoginSecret()
	if err != nil {
		return nil, e.NewBusinessError(e.SMSLoginDisabled)
	}
	fullPhone := strings.TrimPrefix(serviceNormalizeSMSPhone(countryCode, phone), "+")
	phoneKey := smsLoginHMAC(secret, fullPhone)
	userID, err := consumeSMSChallenge(ctx, s.redis, challengeID, phoneKey, smsLoginHMAC(secret, challengeID+":"+code), settings.OTP.MaxAttempts)
	if err != nil || userID == 0 {
		return nil, e.NewBusinessError(e.SMSCredentialInvalid)
	}
	user, err := loadSMSLoginUser(userID, fullPhone)
	if err != nil {
		return nil, e.NewBusinessError(e.SMSCredentialInvalid)
	}
	username = user.Username
	return loginService.LoginWithVerifiedUser(user, logInfo, model.LoginTypeSMS)
}

// reservePhoneSend 在 Redis 中原子检查发送冷却期、单号码日配额和全局日配额。
func (s *SMSLoginService) reservePhoneSend(ctx context.Context, phoneKey string, phoneDailyLimit, globalDailyLimit, cooldownSeconds int) error {
	// 同时预留号码与全局额度，1=成功，0=冷却中，-1=日额度已满。
	const script = `
local cooldown=KEYS[1]
local daily=KEYS[2]
local global=KEYS[3]
if redis.call('EXISTS',cooldown)==1 then return 0 end
local used=tonumber(redis.call('GET',daily) or '0')
local global_used=tonumber(redis.call('GET',global) or '0')
if used>=tonumber(ARGV[1]) or global_used>=tonumber(ARGV[2]) then return -1 end
used=redis.call('INCR',daily)
if used==1 then redis.call('EXPIRE',daily,86400) end
global_used=redis.call('INCR',global)
if global_used==1 then redis.call('EXPIRE',global,86400) end
redis.call('SET',cooldown,'1','EX',ARGV[3])
return 1`
	result, err := s.redis.Eval(ctx, script, []string{"auth:sms:cooldown:" + phoneKey, "auth:sms:limit:phone-day:" + phoneKey, "sms:budget:global-day"}, phoneDailyLimit, globalDailyLimit, cooldownSeconds).Int()
	if err != nil {
		return e.NewDependencyNotReadyError()
	}
	if result != 1 {
		return e.NewBusinessError(e.TooManyRequests, "验证码发送过于频繁，请稍后重试")
	}
	return nil
}

// consumeRateLimit 在限流窗口内原子累加短信请求次数，超出配额时返回错误。
func (s *SMSLoginService) consumeRateLimit(ctx context.Context, suffix string, limit int, ttl time.Duration) error {
	if limit <= 0 {
		return nil
	}
	// 首次计数时设置窗口有效期，超限调用继续计数并返回 0。
	const script = `local n=redis.call('INCR',KEYS[1]); if n==1 then redis.call('EXPIRE',KEYS[1],ARGV[2]); end; if n>tonumber(ARGV[1]) then return 0 else return 1 end`
	allowed, err := s.redis.Eval(ctx, script, []string{"auth:sms:limit:" + suffix}, limit, int(ttl.Seconds())).Int()
	if err != nil {
		return e.NewDependencyNotReadyError()
	}
	if allowed != 1 {
		return e.NewBusinessError(e.TooManyRequests, "验证码发送次数已达上限，请稍后重试")
	}
	return nil
}

// consumeSMSChallenge 按手机号和验证码摘要核验并消费挑战，同时限制错误尝试次数。
func consumeSMSChallenge(ctx context.Context, client *redis.Client, challengeID, phoneKey, expectedHash string, maxAttempts int) (uint, error) {
	// 返回状态和用户 ID。1=成功，0=验证码错误，-1=挑战失效，-2=号码不匹配，-3=已达尝试上限。
	const script = `
local key=KEYS[1]
if redis.call('EXISTS',key)==0 then return {-1,0} end
if redis.call('HGET',key,'phone_key')~=ARGV[1] then return {-2,0} end
local attempts=tonumber(redis.call('HGET',key,'attempts') or '0')
if attempts>=tonumber(ARGV[3]) then redis.call('DEL',key); return {-3,0} end
if redis.call('HGET',key,'code_hash')~=ARGV[2] then
  attempts=redis.call('HINCRBY',key,'attempts',1)
  if attempts>=tonumber(ARGV[3]) then redis.call('DEL',key) end
  return {0,0}
end
local uid=tonumber(redis.call('HGET',key,'user_id') or '0')
redis.call('DEL',key)
return {1,uid}`
	values, err := client.Eval(ctx, script, []string{smsChallengePrefix + challengeID}, phoneKey, expectedHash, maxAttempts).Int64Slice()
	if err != nil || len(values) != 2 || values[0] != 1 {
		return 0, err
	}
	return uint(values[1]), nil
}

// secureSMSCode 使用安全随机源生成六位数字短信验证码。
func secureSMSCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// smsLoginHMAC 用 HMAC-SHA256 计算短信登录数据的十六进制摘要。
func smsLoginHMAC(secret, value string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

// smsLoginSecret 派生短信验证码用途专属的密钥。
func smsLoginSecret() (string, error) {
	return credential.DeriveKey(credential.PurposeSMSOTP)
}

// findSMSLoginUser 按完整手机号查找唯一可使用短信登录的启用账号。
func findSMSLoginUser(fullPhone string) (*model.AdminUser, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	var users []model.AdminUser
	if err := db.Where("full_phone_number = ? AND status = ? AND deleted_at = 0", fullPhone, model.AdminUserStatusEnabled).Limit(2).Find(&users).Error; err != nil {
		return nil, err
	}
	if len(users) != 1 {
		return nil, gorm.ErrRecordNotFound
	}
	return &users[0], nil
}

// loadSMSLoginUser 按用户 ID 和完整手机号重新核对短信登录账号的启用状态。
func loadSMSLoginUser(userID uint, fullPhone string) (*model.AdminUser, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	user := model.NewAdminUsers()
	if err := db.Where("id = ? AND full_phone_number = ? AND status = ? AND deleted_at = 0", userID, fullPhone, model.AdminUserStatusEnabled).Take(user).Error; err != nil {
		return nil, err
	}
	return user, nil
}

// serviceNormalizeSMSPhone 将国际区号和本地号码组合为带一个前导加号的完整手机号。
func serviceNormalizeSMSPhone(countryCode, phone string) string {
	return "+" + strings.TrimPrefix(strings.TrimSpace(countryCode), "+") + strings.TrimSpace(phone)
}
