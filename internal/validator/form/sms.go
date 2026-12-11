package form

import (
	"encoding/json"

	"github.com/wannanbigpig/gin-layout/internal/sms"
)

// SMSConfigPayload 短信供应商、模板、场景路由和验证码策略的配置请求。
type SMSConfigPayload struct {
	Enabled   bool                               `form:"enabled" json:"enabled"`                                      // 短信功能总开关，true=启用，false=关闭
	Providers map[string]json.RawMessage         `form:"providers" json:"providers" label:"短信供应商" binding:"required"` // 按供应商注册名保存对应的配置
	Templates map[string]map[string]sms.Template `form:"templates" json:"templates" label:"短信模板" binding:"required"`  // 先按供应商注册名，再按模板别名索引短信模板
	Routes    map[uint8]sms.Route                `form:"routes" json:"routes" label:"场景路由" binding:"required"`        // 按业务场景选择供应商和模板，1=登录或凭据验证码，2=待办到期提醒
	OTP       sms.OTPConfig                      `form:"otp" json:"otp" label:"验证码配置" binding:"required"`             // 验证码的有效期、尝试次数与发送频率限制
}

// NewSMSConfigPayload 创建短信通道、模板、路由和验证码策略的配置表单。
func NewSMSConfigPayload() *SMSConfigPayload { return &SMSConfigPayload{} }

// ToConfig 将表单中的通道、模板、路由和验证码策略转换为短信服务配置。
func (p *SMSConfigPayload) ToConfig() sms.Config {
	return sms.Config{Enabled: p.Enabled, Providers: p.Providers, Templates: p.Templates, Routes: p.Routes, OTP: p.OTP}
}

// SMSTestPayload 使用配置草稿向指定手机号发送测试短信的请求。
type SMSTestPayload struct {
	CountryCode string            `form:"country_code" json:"country_code" label:"国家代码" binding:"required,oneof=86 +86"` // 中国大陆手机区号，接受 86 或 +86
	PhoneNumber string            `form:"phone_number" json:"phone_number" label:"手机号" binding:"required,phone_number"`  // 手机号，不含国家区号
	Config      *SMSConfigPayload `form:"config" json:"config" label:"当前短信配置" binding:"required"`                        // 本次测试使用的配置草稿，含掩码的密钥由服务端用已保存值补齐
}

// NewSMSTestPayload 创建发送测试短信的表单。
func NewSMSTestPayload() *SMSTestPayload { return &SMSTestPayload{} }

// SMSCodePayload 通过图形验证码校验后申请登录短信验证码的请求。
type SMSCodePayload struct {
	CountryCode string `form:"country_code" json:"country_code" label:"国家代码" binding:"required,oneof=86 +86"` // 中国大陆手机区号，接受 86 或 +86
	PhoneNumber string `form:"phone_number" json:"phone_number" label:"手机号" binding:"required,phone_number"`  // 手机号，不含国家区号
	Captcha     string `form:"captcha" json:"captcha" label:"验证码" binding:"required"`                         // 图形验证码的输入内容
	CaptchaID   string `form:"captcha_id" json:"captcha_id" binding:"required"`                               // 图形验证码标识
}

// NewSMSCodePayload 创建申请登录短信验证码的表单。
func NewSMSCodePayload() *SMSCodePayload { return &SMSCodePayload{} }

// SMSLoginPayload 使用手机号、挑战标识和验证码登录的请求。
type SMSLoginPayload struct {
	CountryCode string `form:"country_code" json:"country_code" label:"国家代码" binding:"required,oneof=86 +86"` // 中国大陆手机区号，接受 86 或 +86
	PhoneNumber string `form:"phone_number" json:"phone_number" label:"手机号" binding:"required,phone_number"`  // 手机号，不含国家区号
	ChallengeID string `form:"challenge_id" json:"challenge_id" label:"短信验证标识" binding:"required,uuid"`       // 申请短信验证码时返回的验证标识，和本次输入的短信码配对验证
	SMSCode     string `form:"sms_code" json:"sms_code" label:"短信验证码" binding:"required,len=6,numeric"`       // 短信下发的六位验证码
}

// NewSMSLoginPayload 创建使用短信验证码登录的表单。
func NewSMSLoginPayload() *SMSLoginPayload { return &SMSLoginPayload{} }
