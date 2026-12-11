package sms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/sensitive"
)

const (
	// ProviderAliyun 是阿里云短信驱动的注册名称。
	ProviderAliyun = "aliyun"
	// SceneLoginOTP 将登录及凭据校验验证码路由到配置的登录短信模板。
	SceneLoginOTP uint8 = 1
	// SceneTodoDue 将待办到期提醒路由到对应的短信模板。
	SceneTodoDue uint8 = 2
	// MaskPlaceholder 是返回给配置编辑器的敏感值占位符，回传它表示沿用原凭据。
	MaskPlaceholder = "********"
)

// allowedScenes 限定可配置短信路由的场景，1=登录验证码，2=待办到期提醒。
var allowedScenes = map[uint8]struct{}{
	SceneLoginOTP: {},
	SceneTodoDue:  {},
}

// Config 包含短信开关、供应商配置、消息模板、场景路由和验证码限制。
type Config struct {
	Enabled   bool                           `json:"enabled"`   // 短信功能总开关，供应商还需单独启用并配置场景路由
	Providers map[string]json.RawMessage     `json:"providers"` // 按注册的供应商名保存其专属 JSON 配置
	Templates map[string]map[string]Template `json:"templates"` // 第一级键为供应商名，第二级键为业务配置中的模板名
	Routes    map[uint8]Route                `json:"routes"`    // 以场景为键，1=登录或账号凭据验证码，2=待办到期提醒
	OTP       OTPConfig                      `json:"otp"`       // 验证码有效期、重发与限额配置
}

// OTPConfig 定义验证码有效期、重发间隔、尝试次数和发送配额。
type OTPConfig struct {
	TTLSeconds            int `json:"ttl_seconds"`             // 单个验证码的有效秒数
	ResendIntervalSeconds int `json:"resend_interval_seconds"` // 同一号码再次申请验证码的最短间隔秒数
	MaxAttempts           int `json:"max_attempts"`            // 单次挑战允许尝试验证码的次数上限
	IPLimitPer10Minutes   int `json:"ip_limit_per_10_minutes"` // 同一 IP 在首次请求起 10 分钟内的验证码申请次数上限
	PhoneDailyLimit       int `json:"phone_daily_limit"`       // 每个号码自首次预留起 24 小时内的验证码发送配额
	GlobalDailyLimit      int `json:"global_daily_limit"`      // 验证码、测试和待办短信共享的发送配额，自首次预留起计 24 小时
}

// Template 保存供应商短信签名、模板编码和调用方可传入的变量名。
type Template struct {
	SignName     string   `json:"sign_name"`     // 已在短信供应商审核通过的签名
	TemplateCode string   `json:"template_code"` // 供应商分配的模板编码
	Variables    []string `json:"variables"`     // 场景模板变量，场景 1 要求 code，场景 2 要求 title 和 due_at
}

// Route 将业务短信场景映射到已配置的供应商及模板。
type Route struct {
	Provider string `json:"provider"` // 注册的供应商名，例如 aliyun=阿里云短信
	Template string `json:"template"` // 所选供应商的 Templates 映射中的模板名
}

// AliyunConfig 定义阿里云短信的启用状态、签名凭据及 API 地址。
type AliyunConfig struct {
	Enabled         bool   `json:"enabled"`           // 阿里云驱动默认关闭；场景路由选用 aliyun 时须单独启用
	AccessKeyID     string `json:"access_key_id"`     // 用于请求签名的阿里云访问密钥 ID
	AccessKeySecret string `json:"access_key_secret"` // 用于签名的密钥，配置回显为 ********
	Endpoint        string `json:"endpoint"`          // 阿里云短信 API 地址
}

// DefaultConfig 创建短信服务的默认设置，包括验证码有效期和发送限制。
func DefaultConfig() Config {
	aliyun, _ := json.Marshal(AliyunConfig{Endpoint: "https://dysmsapi.aliyuncs.com"})
	return Config{
		Enabled:   false,
		Providers: map[string]json.RawMessage{ProviderAliyun: aliyun},
		Templates: map[string]map[string]Template{
			ProviderAliyun: {
				"login_otp": {Variables: []string{"code"}},
				"todo_due":  {Variables: []string{"title", "due_at"}},
			},
		},
		Routes: map[uint8]Route{
			SceneLoginOTP: {Provider: ProviderAliyun, Template: "login_otp"},
		},
		OTP: OTPConfig{
			TTLSeconds:            300,
			ResendIntervalSeconds: 60,
			MaxAttempts:           5,
			IPLimitPer10Minutes:   10,
			PhoneDailyLimit:       20,
			GlobalDailyLimit:      1000,
		},
	}
}

// ApplyDefaults 为短信配置补齐未设置的默认参数和集合。
func (c *Config) ApplyDefaults() {
	defaults := DefaultConfig()
	if c.Providers == nil {
		c.Providers = defaults.Providers
	}
	if c.Templates == nil {
		c.Templates = defaults.Templates
	}
	if c.Routes == nil {
		c.Routes = defaults.Routes
	}
	if c.OTP.TTLSeconds <= 0 {
		c.OTP.TTLSeconds = defaults.OTP.TTLSeconds
	}
	if c.OTP.ResendIntervalSeconds <= 0 {
		c.OTP.ResendIntervalSeconds = defaults.OTP.ResendIntervalSeconds
	}
	if c.OTP.MaxAttempts <= 0 {
		c.OTP.MaxAttempts = defaults.OTP.MaxAttempts
	}
	if c.OTP.IPLimitPer10Minutes <= 0 {
		c.OTP.IPLimitPer10Minutes = defaults.OTP.IPLimitPer10Minutes
	}
	if c.OTP.PhoneDailyLimit <= 0 {
		c.OTP.PhoneDailyLimit = defaults.OTP.PhoneDailyLimit
	}
	if c.OTP.GlobalDailyLimit <= 0 {
		c.OTP.GlobalDailyLimit = defaults.OTP.GlobalDailyLimit
	}
}

// Validate 检查短信发送配置、场景路由和模板参数是否合法。
func (c Config) Validate() error {
	return c.ValidateWithRegistry(DefaultRegistry())
}

// ValidateWithRegistry 校验场景和模板的通用规则，并通过注册工厂校验供应商专属配置。
func (c Config) ValidateWithRegistry(registry *Registry) error {
	if !c.Enabled {
		return nil
	}
	if c.OTP.TTLSeconds < 60 || c.OTP.TTLSeconds > 900 {
		return errors.New("短信验证码有效期必须在 60 到 900 秒之间")
	}
	if c.OTP.ResendIntervalSeconds < 30 || c.OTP.ResendIntervalSeconds > c.OTP.TTLSeconds {
		return errors.New("短信重发间隔必须在 30 秒到验证码有效期之间")
	}
	if c.OTP.MaxAttempts < 1 || c.OTP.MaxAttempts > 10 {
		return errors.New("短信验证码最大尝试次数必须在 1 到 10 次之间")
	}
	if c.OTP.IPLimitPer10Minutes < 1 || c.OTP.PhoneDailyLimit < 1 || c.OTP.GlobalDailyLimit < 1 {
		return errors.New("短信发送限额必须大于 0")
	}
	if registry == nil {
		return errors.New("短信供应商注册表未初始化")
	}
	validatedProviders := make(map[string]struct{})
	for scene, route := range c.Routes {
		if _, ok := allowedScenes[scene]; !ok {
			return fmt.Errorf("不支持的短信场景: %d", scene)
		}
		providerName := strings.TrimSpace(route.Provider)
		templateName := strings.TrimSpace(route.Template)
		if providerName == "" || templateName == "" {
			return fmt.Errorf("短信场景 %d 的供应商和模板不能为空", scene)
		}
		if _, ok := c.Providers[providerName]; !ok {
			return fmt.Errorf("短信场景 %d 引用了未配置的供应商 %s", scene, providerName)
		}
		if _, validated := validatedProviders[providerName]; !validated {
			if _, err := registry.Build(providerName, c.Providers[providerName]); err != nil {
				return fmt.Errorf("短信场景 %d 引用的供应商 %s 配置无效: %w", scene, providerName, err)
			}
			validatedProviders[providerName] = struct{}{}
		}
		providerTemplates, ok := c.Templates[providerName]
		if !ok {
			return fmt.Errorf("短信供应商 %s 未配置模板", providerName)
		}
		template, ok := providerTemplates[templateName]
		if !ok {
			return fmt.Errorf("短信场景 %d 引用了不存在的模板 %s", scene, templateName)
		}
		if strings.TrimSpace(template.SignName) == "" || strings.TrimSpace(template.TemplateCode) == "" {
			return fmt.Errorf("短信模板 %s/%s 的签名和模板编码不能为空", providerName, templateName)
		}
		if scene == SceneLoginOTP && !sameStringSet(template.Variables, []string{"code"}) {
			return errors.New("登录验证码模板变量必须且只能包含 code")
		}
		if scene == SceneTodoDue && !sameStringSet(template.Variables, []string{"title", "due_at"}) {
			return errors.New("待办到期模板变量必须且只能包含 title、due_at")
		}
	}
	if _, ok := c.Routes[SceneLoginOTP]; !ok {
		return errors.New("启用短信后必须配置登录验证码场景")
	}
	return nil
}

// SendState 描述发送结果是确定受理、确定失败还是暂时无法判定。
type SendState uint8

const (
	// SendStateNotSent 表示参数或路由校验失败，尚未向供应商发起请求。
	SendStateNotSent SendState = 0
	// SendStateAccepted 表示供应商已受理本次请求。
	SendStateAccepted SendState = 3
	// SendStateFailed 表示供应商确认拒绝，可按业务策略重试。
	SendStateFailed SendState = 4
	// SendStateUnknown 表示连接中断、超时或供应商返回 5xx 等情况下无法确认是否已受理。
	SendStateUnknown SendState = 10
)

// SendInput 保存供应商发送请求所需的号码、签名、模板及变量。
type SendInput struct {
	PhoneNumber  string            // 发送给供应商的收件人号码。
	SignName     string            // 供应商模板使用的短信签名。
	TemplateCode string            // 在供应商平台申请的模板编码。
	Variables    map[string]string // 以模板变量名为键的替换值
}

// SendResult 保存短信供应商的受理状态及用于追踪请求和消息的标识。
type SendResult struct {
	State             SendState // 发送结果，0=未发送，3=供应商已受理，4=确认失败，10=无法确定是否已受理
	ProviderRequestID string    // 供应商返回的请求标识，用于定位发送尝试
	ProviderMessageID string    // 供应商返回的业务消息标识
	ProviderCode      string    // 供应商的原始业务返回码
}

// Provider 定义短信供应商接收发送请求和返回受理结果的约定。
type Provider interface {
	// Send 向短信供应商提交一次发送请求并返回受理结果。
	Send(ctx context.Context, input SendInput) (SendResult, error)
}

// ProviderFactory 从供应商专属的 JSON 配置创建短信发送实例。
type ProviderFactory func(config json.RawMessage) (Provider, error)

// ProviderDefinition 描述内置短信供应商的工厂及凭据字段，供配置保存、脱敏和审计共用。
type ProviderDefinition struct {
	Name            string          // 配置路由引用的供应商名称。
	Factory         ProviderFactory // 校验供应商配置并创建发送实例的工厂。
	SensitiveFields []string        // 供应商配置中须加密、脱敏且允许回填原值的顶层字符串字段名
}

// Registry 按名称管理短信供应商工厂及其固定脱敏字段。
type Registry struct {
	mu          sync.RWMutex                  // 保护供应商定义的注册和读取。
	definitions map[string]ProviderDefinition // 按名称索引已注册的供应商定义。
}

// builtinProviderDefinitions 提供内置短信供应商的构造函数和敏感字段名，供注册和日志脱敏使用。
var builtinProviderDefinitions = []ProviderDefinition{
	{
		Name:            ProviderAliyun,
		Factory:         NewAliyunProvider,
		SensitiveFields: []string{"access_key_secret"},
	},
}

// init 将内置短信供应商的敏感字段注册为请求日志的固定脱敏项。
func init() {
	// 审计先于控制器绑定参数读取请求体，提前注册才能让校验失败的请求同样遮盖凭据。
	for _, definition := range builtinProviderDefinitions {
		sensitive.RegisterImmutableRequestBodyFields(definition.SensitiveFields...)
	}
}

// NewRegistry 创建用于登记短信供应商定义的空注册表。
func NewRegistry() *Registry {
	return &Registry{definitions: make(map[string]ProviderDefinition)}
}

// DefaultRegistry 创建包含代码内置短信供应商的注册表。
func DefaultRegistry() *Registry {
	r := NewRegistry()
	if err := RegisterBuiltinProviders(r); err != nil {
		panic(err)
	}
	return r
}

// RegisterBuiltinProviders 将内置供应商定义统一注册到指定注册表。
func RegisterBuiltinProviders(r *Registry) error {
	if r == nil {
		return errors.New("短信供应商注册表未初始化")
	}
	for _, definition := range builtinProviderDefinitions {
		if err := r.Register(definition); err != nil {
			return err
		}
	}
	return nil
}

// Register 登记短信供应商，并将敏感字段加入请求日志的固定脱敏列表。重复名称会返回错误。
func (r *Registry) Register(definition ProviderDefinition) error {
	if r == nil {
		return errors.New("短信供应商注册表未初始化")
	}
	name := strings.TrimSpace(definition.Name)
	if name == "" || definition.Factory == nil {
		return errors.New("短信供应商名称和 factory 不能为空")
	}
	definition.Name = name
	definition.SensitiveFields = normalizeProviderSensitiveFields(definition.SensitiveFields)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.definitions[name]; exists {
		return fmt.Errorf("短信供应商 %s 已注册", name)
	}
	r.definitions[name] = definition
	sensitive.RegisterImmutableRequestBodyFields(definition.SensitiveFields...)
	return nil
}

// Definition 按名称查询供应商定义，并返回敏感字段列表的副本。
func (r *Registry) Definition(name string) (ProviderDefinition, bool) {
	if r == nil {
		return ProviderDefinition{}, false
	}
	r.mu.RLock()
	definition, ok := r.definitions[strings.TrimSpace(name)]
	r.mu.RUnlock()
	if !ok {
		return ProviderDefinition{}, false
	}
	definition.SensitiveFields = append([]string(nil), definition.SensitiveFields...)
	return definition, true
}

// Build 从注册表查找指定供应商，并用其配置构建发送实例。
func (r *Registry) Build(name string, config json.RawMessage) (Provider, error) {
	if r == nil {
		return nil, errors.New("短信供应商注册表未初始化")
	}
	definition, ok := r.Definition(name)
	if !ok {
		return nil, fmt.Errorf("短信供应商 %s 未注册", name)
	}
	return definition.Factory(config)
}

// normalizeProviderSensitiveFields 整理供应商敏感字段名，去除空项、首尾空白和重复项。
func normalizeProviderSensitiveFields(fields []string) []string {
	result := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		if _, exists := seen[field]; exists {
			continue
		}
		seen[field] = struct{}{}
		result = append(result, field)
	}
	return result
}

// Dispatcher 按业务场景选取已配置的供应商和模板以投递短信。
type Dispatcher struct {
	config    Config              // 已经校验的短信路由及各供应商模板配置。
	providers map[string]Provider // 按供应商名称复用已构建的发送实例。
}

// NewDispatcher 根据短信配置和供应商注册表创建按场景分发的发送器。
func NewDispatcher(config Config, registry *Registry) (*Dispatcher, error) {
	config.ApplyDefaults()
	if registry == nil {
		registry = DefaultRegistry()
	}
	if err := config.ValidateWithRegistry(registry); err != nil {
		return nil, err
	}
	providers := make(map[string]Provider)
	for _, route := range config.Routes {
		if _, ok := providers[route.Provider]; ok {
			continue
		}
		provider, err := registry.Build(route.Provider, config.Providers[route.Provider])
		if err != nil {
			return nil, err
		}
		providers[route.Provider] = provider
	}
	return &Dispatcher{config: config, providers: providers}, nil
}

// Send 根据业务场景选择供应商和模板，校验模板变量后发送短信。
func (d *Dispatcher) Send(ctx context.Context, scene uint8, phone string, variables map[string]string) (SendResult, error) {
	if d == nil || !d.config.Enabled {
		return SendResult{}, errors.New("短信服务未启用")
	}
	if _, ok := allowedScenes[scene]; !ok {
		return SendResult{}, fmt.Errorf("不支持的短信场景: %d", scene)
	}
	route, ok := d.config.Routes[scene]
	if !ok {
		return SendResult{}, fmt.Errorf("短信场景 %d 未配置路由", scene)
	}
	template, ok := d.config.Templates[route.Provider][route.Template]
	if !ok {
		return SendResult{}, fmt.Errorf("短信场景 %d 的模板不存在", scene)
	}
	provider := d.providers[route.Provider]
	if provider == nil {
		return SendResult{}, fmt.Errorf("短信供应商 %s 未初始化", route.Provider)
	}
	if !sameStringSet(template.Variables, mapKeys(variables)) {
		return SendResult{}, fmt.Errorf("短信场景 %d 的模板变量不匹配", scene)
	}
	return provider.Send(ctx, SendInput{
		PhoneNumber: phone, SignName: template.SignName, TemplateCode: template.TemplateCode, Variables: variables,
	})
}

// mapKeys 提取短信模板变量的键名，供变量集合校验。
func mapKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}

// sameStringSet 检查两组短信模板变量名是否一致。
func sameStringSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	set := make(map[string]struct{}, len(left))
	for _, value := range left {
		value = strings.TrimSpace(value)
		if value == "" {
			return false
		}
		set[value] = struct{}{}
	}
	if len(set) != len(left) {
		return false
	}
	for _, value := range right {
		if _, ok := set[strings.TrimSpace(value)]; !ok {
			return false
		}
	}
	return true
}
