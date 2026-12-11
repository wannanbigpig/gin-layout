package auth

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/wannanbigpig/gin-layout/data"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/sms"
)

const (
	// ProfileOTPPhone 将个人短信挑战绑定到修改登录手机号的操作。
	ProfileOTPPhone uint8 = 1
	// ProfileOTPPassword 将个人短信挑战绑定到修改密码的操作。
	ProfileOTPPassword uint8 = 2
	// profileOTPPrefix 将资料变更挑战与登录验证码分开存储。
	profileOTPPrefix = "auth:sms:profile:challenge:"
)

// ProfileOTPService 管理账号换绑、改密用的短信验证码，与登录验证码隔离。
type ProfileOTPService struct {
	redis         *redis.Client                            // 提供保存账户变更验证码与配额的 Redis 连接
	senderFactory func(sms.Config) (smsLoginSender, error) // 按短信配置创建发送器
	codeGenerator func() (string, error)                   // 生成一次性验证码
}

// NewProfileOTPService 创建个人资料安全操作的短信验证码服务。
func NewProfileOTPService() *ProfileOTPService { return &ProfileOTPService{} }

// ProfileSMSSettings 加载并校验账号变更使用的短信策略，读取或校验失败时返回错误。
func ProfileSMSSettings() (sms.Config, error) {
	settings, err := service.NewSMSConfigService().GetStrict(false)
	if err != nil {
		return sms.Config{}, err
	}
	if settings.Enabled {
		if err := settings.Validate(); err != nil {
			return sms.Config{}, err
		}
	}
	return settings, nil
}

// client 获取用于个人验证码的 Redis 客户端，优先使用注入的连接。
func (s *ProfileOTPService) client() *redis.Client {
	if s.redis != nil {
		return s.redis
	}
	return data.RedisInitializedClient()
}

// Send 给已登录用户发送与用途和手机号绑定的个人安全验证码。
func (s *ProfileOTPService) Send(ctx context.Context, uid uint, purpose uint8, countryCode, phone, clientIP string, settings sms.Config) (*SMSCodeResult, error) {
	if uid == 0 || (purpose != ProfileOTPPhone && purpose != ProfileOTPPassword) || !settings.Enabled {
		return nil, e.NewBusinessError(e.InvalidParameter)
	}
	client := s.client()
	if client == nil {
		return nil, e.NewDependencyNotReadyError()
	}
	secret, err := smsLoginSecret()
	if err != nil {
		return nil, err
	}
	fullPhone := serviceNormalizeSMSPhone(countryCode, phone)
	phoneKey := smsLoginHMAC(secret, strings.TrimPrefix(fullPhone, "+"))
	limiter := &SMSLoginService{redis: client}
	if err := limiter.consumeRateLimit(ctx, "ip:"+smsLoginHMAC(secret, clientIP), settings.OTP.IPLimitPer10Minutes, 10*time.Minute); err != nil {
		return nil, err
	}
	if err := limiter.reservePhoneSend(ctx, phoneKey, settings.OTP.PhoneDailyLimit, settings.OTP.GlobalDailyLimit, settings.OTP.ResendIntervalSeconds); err != nil {
		return nil, err
	}
	codeGenerator := s.codeGenerator
	if codeGenerator == nil {
		codeGenerator = secureSMSCode
	}
	code, err := codeGenerator()
	if err != nil {
		return nil, err
	}
	challengeID := uuid.NewString()
	key := profileOTPPrefix + challengeID
	values := map[string]any{
		"user_id": uid, "purpose": purpose, "phone_key": phoneKey,
		"code_hash": smsLoginHMAC(secret, challengeID+":"+code), "attempts": 0,
	}
	pipe := client.TxPipeline()
	pipe.HSet(ctx, key, values)
	pipe.Expire(ctx, key, time.Duration(settings.OTP.TTLSeconds)*time.Second)
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, e.NewDependencyNotReadyError()
	}
	senderFactory := s.senderFactory
	if senderFactory == nil {
		senderFactory = func(settings sms.Config) (smsLoginSender, error) { return sms.NewDispatcher(settings, nil) }
	}
	sender, err := senderFactory(settings)
	result := sms.SendResult{State: sms.SendStateFailed}
	if err == nil {
		result, err = sender.Send(ctx, sms.SceneLoginOTP, fullPhone, map[string]string{"code": code})
	}
	if err != nil && result.State != sms.SendStateUnknown {
		_ = client.Del(ctx, key).Err()
		return nil, e.NewBusinessError(e.SMSProviderFailed)
	}
	return &SMSCodeResult{ChallengeID: challengeID, RetryAfter: settings.OTP.ResendIntervalSeconds, ExpiresIn: settings.OTP.TTLSeconds}, nil
}

// Consume 核验并消费与用户、用途和手机号匹配的个人安全验证码。
func (s *ProfileOTPService) Consume(ctx context.Context, uid uint, purpose uint8, countryCode, phone, challengeID, code string, settings sms.Config) error {
	if uid == 0 || (purpose != ProfileOTPPhone && purpose != ProfileOTPPassword) || !settings.Enabled ||
		strings.TrimSpace(challengeID) == "" || strings.TrimSpace(code) == "" {
		return e.NewBusinessError(e.InvalidParameter, "请先获取并填写短信验证码")
	}
	if _, err := uuid.Parse(challengeID); err != nil {
		return e.NewBusinessError(e.InvalidParameter, "短信验证码无效或已过期")
	}
	client := s.client()
	if client == nil {
		return e.NewDependencyNotReadyError()
	}
	secret, err := smsLoginSecret()
	if err != nil {
		return err
	}
	// 校验绑定身份并消费挑战在 Redis 内一次完成，1=核验通过，0=不匹配、过期或达到尝试上限。
	const script = `
local key=KEYS[1]
if redis.call('EXISTS',key)==0 then return 0 end
if redis.call('HGET',key,'user_id')~=ARGV[1] or redis.call('HGET',key,'purpose')~=ARGV[2] or redis.call('HGET',key,'phone_key')~=ARGV[3] then return 0 end
local attempts=tonumber(redis.call('HGET',key,'attempts') or '0')
if attempts>=tonumber(ARGV[5]) then redis.call('DEL',key); return 0 end
if redis.call('HGET',key,'code_hash')~=ARGV[4] then
  attempts=redis.call('HINCRBY',key,'attempts',1)
  if attempts>=tonumber(ARGV[5]) then redis.call('DEL',key) end
  return 0
end
redis.call('DEL',key)
return 1`
	phoneKey := smsLoginHMAC(secret, strings.TrimPrefix(serviceNormalizeSMSPhone(countryCode, phone), "+"))
	allowed, err := client.Eval(ctx, script, []string{profileOTPPrefix + challengeID},
		fmt.Sprint(uid), purpose, phoneKey, smsLoginHMAC(secret, challengeID+":"+code), settings.OTP.MaxAttempts).Int()
	if err != nil {
		return e.NewDependencyNotReadyError()
	}
	if allowed != 1 {
		return e.NewBusinessError(e.InvalidParameter, "短信验证码无效或已过期")
	}
	return nil
}
