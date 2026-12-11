package sensitive

import (
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// maskTokenPrefixLen 令牌脱敏时保留的前缀长度。
	maskTokenPrefixLen = 6
	// maskTokenSuffixLen 令牌脱敏时保留的后缀长度。
	maskTokenSuffixLen = 6
	// maskPhonePrefixLen 手机号脱敏时保留的前缀长度。
	maskPhonePrefixLen = 3
	// maskPhoneSuffixLen 手机号脱敏时保留的后缀长度。
	maskPhoneSuffixLen = 4
	// maskEmailPrefixLen 邮箱名脱敏时保留的前缀长度。
	maskEmailPrefixLen = 2
	// maskIdCardPrefixLen 身份证号脱敏时保留的前缀长度。
	maskIdCardPrefixLen = 6
	// maskIdCardSuffixLen 身份证号脱敏时保留的后缀长度。
	maskIdCardSuffixLen = 4
	// maskBankCardPrefixLen 银行卡号脱敏时保留的前缀长度。
	maskBankCardPrefixLen = 4
	// maskBankCardSuffixLen 银行卡号脱敏时保留的后缀长度。
	maskBankCardSuffixLen = 4
	// maskDefaultPrefixLen 普通敏感值脱敏时保留的前缀长度。
	maskDefaultPrefixLen = 1
	// maskDefaultSuffixLen 普通敏感值脱敏时保留的后缀长度。
	maskDefaultSuffixLen = 1
	// 超过该长度的 maskDefault 输出将折叠中间的 `*` 为固定 `***`，避免一长串星号污染审计日志可读性。
	maskDefaultFoldThreshold = 32
)

// SensitiveFieldsConfig 敏感字段配置结构（未来可通过配置文件加载）
type SensitiveFieldsConfig struct {
	Common         []string `json:"common"`          // 各位置共用的敏感字段
	RequestHeader  []string `json:"request_header"`  // 请求头中需要脱敏的名称
	RequestBody    []string `json:"request_body"`    // 请求体中需要脱敏的字段名
	ResponseHeader []string `json:"response_header"` // 响应头中需要脱敏的名称
	ResponseBody   []string `json:"response_body"`   // 响应体中需要脱敏的字段名
}

// sensitiveFieldsManager 管理请求、响应各位置的敏感字段集合并保护并发读写。
type sensitiveFieldsManager struct {
	commonFields         map[string]bool // 通用敏感字段查找表
	requestHeaderFields  map[string]bool // 请求头敏感名称查找表
	requestBodyFields    map[string]bool // 请求体敏感字段查找表
	responseHeaderFields map[string]bool // 响应头敏感名称查找表
	responseBodyFields   map[string]bool // 响应体敏感字段查找表
	mu                   sync.RWMutex    // 保护脱敏规则的读取和更新
}

var (
	// defaultFieldsManagerOnce 在首次读取规则时安装内置脱敏配置。
	defaultFieldsManagerOnce sync.Once
	// defaultFieldsManagerVal 保存当前脱敏规则快照，配置重载时整体替换。
	defaultFieldsManagerVal atomic.Pointer[sensitiveFieldsManager]

	// phoneRegex 在待脱敏文本中匹配中国大陆手机号。
	phoneRegex = regexp.MustCompile(`1[3-9]\d{9}`)
	// emailRegex 在待脱敏文本中匹配电子邮箱地址。
	emailRegex = regexp.MustCompile(`[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}`)
	// idCardRegex 在待脱敏文本中匹配身份证号的候选片段。
	idCardRegex = regexp.MustCompile(`\d{15}|\d{17}[\dXx]`)
	// bankCardRegex 在待脱敏文本中匹配可能是银行卡号的 16 至 19 位数字。
	bankCardRegex = regexp.MustCompile(`\d{16,19}`)
)

// immutableCredentialFields 列出所有审计范围始终脱敏的凭据字段，业务配置无法移除这些规则。
var immutableCredentialFields = map[string]bool{
	"password": true, "pwd": true, "passwd": true, "pass": true,
	"secret": true, "token": true, "access_token": true, "refresh_token": true,
	"api_key": true, "apikey": true,
	"authorization": true, "auth": true, "cookie": true, "set-cookie": true,
	"currentpassword": true, "newpassword": true, "accesstoken": true, "refreshtoken": true,
	"clientsecret": true, "secretkey": true, "x-api-key": true,
	"pin": true, "cvv": true, "cvc": true, "cvv2": true, "security_code": true,
	"sms_code": true, "otp": true, "captcha": true, "code_hash": true,
	"access_key_secret": true, "secret_access_key": true,
}

// immutableRequestBodyFields 是认证凭据和付费渠道密钥的安全基线。
// audit.sensitive_fields 可以追加业务字段，但不能让这些字段恢复为明文日志。
var immutableRequestBodyFields = map[string]bool{
	"access_key_secret": true,
	"secret_access_key": true,
	"sms_code":          true,
	"otp":               true,
	"captcha":           true,
	"code_hash":         true,
	"phone":             true,
	"mobile":            true,
	"phone_number":      true,
	"mobile_number":     true,
}

// immutableRequestBodyFieldsMu 保护强制脱敏的请求体字段和通用凭据字段集合，供供应商注册和审计读取共用。
var immutableRequestBodyFieldsMu sync.RWMutex

// RegisterImmutableRequestBodyFields 将供应商专属凭据字段加入所有审计范围共用的强制脱敏规则。
func RegisterImmutableRequestBodyFields(fields ...string) {
	immutableRequestBodyFieldsMu.Lock()
	defer immutableRequestBodyFieldsMu.Unlock()
	for _, field := range fields {
		field = strings.ToLower(strings.TrimSpace(field))
		if field != "" {
			immutableRequestBodyFields[field] = true
			immutableCredentialFields[field] = true
		}
	}
}

// currentFieldsManager 读取当前脱敏字段管理器，尚未配置时使用默认规则初始化。
func currentFieldsManager() *sensitiveFieldsManager {
	defaultFieldsManagerOnce.Do(func() {
		defaultFieldsManagerVal.Store(newSensitiveFieldsManager(defaultSensitiveFieldsConfig()))
	})

	manager := defaultFieldsManagerVal.Load()
	if manager != nil {
		return manager
	}

	// 防御性兜底，确保任何情况下都返回可用 manager。
	manager = newSensitiveFieldsManager(defaultSensitiveFieldsConfig())
	defaultFieldsManagerVal.Store(manager)
	return manager
}

// newSensitiveFieldsManager 根据给定配置构建各类请求与响应的脱敏字段集合。
func newSensitiveFieldsManager(config SensitiveFieldsConfig) *sensitiveFieldsManager {
	manager := &sensitiveFieldsManager{
		commonFields:         make(map[string]bool),
		requestHeaderFields:  make(map[string]bool),
		requestBodyFields:    make(map[string]bool),
		responseHeaderFields: make(map[string]bool),
		responseBodyFields:   make(map[string]bool),
	}
	manager.applyConfig(config)
	return manager
}

// applyConfig 根据配置更新管理器中的公共字段及各位置专用字段集合。
func (m *sensitiveFieldsManager) applyConfig(config SensitiveFieldsConfig) {
	normalized := NormalizeSensitiveFieldsConfig(config)
	m.commonFields = sliceToMap(normalized.Common)
	m.requestHeaderFields = mergeFieldMaps(m.commonFields, normalized.RequestHeader)
	m.requestBodyFields = mergeFieldMaps(m.commonFields, normalized.RequestBody)
	m.responseHeaderFields = mergeFieldMaps(m.commonFields, normalized.ResponseHeader)
	m.responseBodyFields = mergeFieldMaps(m.commonFields, normalized.ResponseBody)
}

// defaultSensitiveFieldsConfig 构造规范化后的内置脱敏字段配置。
func defaultSensitiveFieldsConfig() SensitiveFieldsConfig {
	return NormalizeSensitiveFieldsConfig(SensitiveFieldsConfig{
		Common: []string{
			"password", "pwd", "passwd", "pass", "secret",
			"token", "access_token", "refresh_token",
			"api_key", "apikey", "apiKey",
			"pin", "cvv", "cvc", "cvv2", "security_code",
			"sms_code", "otp", "captcha", "code_hash",
		},
		RequestHeader: []string{
			"authorization", "auth",
			"cookie",
			"x-api-key", "x-access-token", "x-auth-token", "x-token",
		},
		RequestBody: []string{
			"phone", "mobile", "tel", "telephone",
			"phone_number", "mobile_number",
			"email", "mail",
			"id_card", "idcard", "identity", "id_number",
			"bank_card", "bankcard", "card_number", "card_no",
			"ssn", "social_security",
			// 仅保留显式表达“真实姓名”的字段；通用 name 字段误报率高，已移出默认列表，
			// 业务确有脱敏需要时可通过 LoadSensitiveFieldsConfig 补充。
			"real_name", "realname",
		},
		ResponseHeader: []string{
			"set-cookie",
			"authorization", "auth",
			"x-api-key", "refresh-exp",
			"cookie",
		},
		ResponseBody: []string{
			"phone", "mobile", "tel", "telephone",
			"phone_number", "mobile_number",
			"email", "mail",
			"id_card", "idcard", "identity", "id_number",
			"bank_card", "bankcard", "card_number", "card_no",
			"ssn", "social_security",
		},
	})
}

// DefaultSensitiveFieldsConfig 返回默认敏感字段配置副本。
func DefaultSensitiveFieldsConfig() SensitiveFieldsConfig {
	return defaultSensitiveFieldsConfig()
}

// LoadSensitiveFieldsConfig 加载敏感字段配置（未来可从配置文件调用）
func LoadSensitiveFieldsConfig(config SensitiveFieldsConfig) {
	// Initialize once before publishing, then replace the entire immutable snapshot.
	// Concurrent readers must never observe map fields being replaced in place.
	_ = currentFieldsManager()
	defaultFieldsManagerVal.Store(newSensitiveFieldsManager(config))
}

// GetSensitiveFieldsConfig 返回当前生效的敏感字段配置快照。
func GetSensitiveFieldsConfig() SensitiveFieldsConfig {
	manager := currentFieldsManager()
	manager.mu.RLock()
	defer manager.mu.RUnlock()

	return SensitiveFieldsConfig{
		Common:         mapKeys(manager.commonFields),
		RequestHeader:  subtractCommonFieldKeys(manager.requestHeaderFields, manager.commonFields),
		RequestBody:    subtractCommonFieldKeys(manager.requestBodyFields, manager.commonFields),
		ResponseHeader: subtractCommonFieldKeys(manager.responseHeaderFields, manager.commonFields),
		ResponseBody:   subtractCommonFieldKeys(manager.responseBodyFields, manager.commonFields),
	}
}

// NormalizeSensitiveFieldsConfig 统一清洗敏感字段配置，并移除已在 common 中声明的分组重复字段。
func NormalizeSensitiveFieldsConfig(config SensitiveFieldsConfig) SensitiveFieldsConfig {
	common := normalizeFieldList(config.Common, nil)
	commonSet := sliceToMap(common)
	return SensitiveFieldsConfig{
		Common:         common,
		RequestHeader:  normalizeFieldList(config.RequestHeader, commonSet),
		RequestBody:    normalizeFieldList(config.RequestBody, commonSet),
		ResponseHeader: normalizeFieldList(config.ResponseHeader, commonSet),
		ResponseBody:   normalizeFieldList(config.ResponseBody, commonSet),
	}
}

// sliceToMap 将字段名列表转换为可快速查找的字段集合。
func sliceToMap(slice []string) map[string]bool {
	if len(slice) == 0 {
		return make(map[string]bool)
	}
	result := make(map[string]bool, len(slice))
	for _, s := range slice {
		if s != "" {
			result[strings.ToLower(s)] = true
		}
	}
	return result
}

// normalizeFieldList 规范化字段名、去重，并移除指定排除集合中的字段。
func normalizeFieldList(input []string, exclude map[string]bool) []string {
	if len(input) == 0 {
		return []string{}
	}
	result := make([]string, 0, len(input))
	seen := make(map[string]struct{}, len(input))
	for _, item := range input {
		trimmed := strings.ToLower(strings.TrimSpace(item))
		if trimmed == "" {
			continue
		}
		if exclude != nil && exclude[trimmed] {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		result = append(result, trimmed)
	}
	return result
}

// mergeFieldMaps 合并通用字段与特定位置的字段，构成实际生效的脱敏集合。
func mergeFieldMaps(common map[string]bool, specific []string) map[string]bool {
	result := make(map[string]bool, len(common)+len(specific))
	for key := range common {
		result[key] = true
	}
	for _, key := range specific {
		result[strings.ToLower(key)] = true
	}
	return result
}

// subtractCommonFieldKeys 从某一位置的字段集合中提取未被通用规则覆盖的字段名。
func subtractCommonFieldKeys(source map[string]bool, common map[string]bool) []string {
	if len(source) == 0 {
		return []string{}
	}
	result := make([]string, 0, len(source))
	for key := range source {
		if common[key] {
			continue
		}
		result = append(result, key)
	}
	sort.Strings(result)
	return result
}

// getCommonFields 返回公共脱敏字段集合的副本。
func getCommonFields() map[string]bool {
	manager := currentFieldsManager()
	return manager.cloneFieldSet(manager.commonFields)
}

// getRequestHeaderFields 返回请求头适用的脱敏字段集合。
func getRequestHeaderFields() map[string]bool {
	manager := currentFieldsManager()
	return manager.cloneFieldSet(manager.requestHeaderFields)
}

// getRequestBodyFields 返回请求体适用的脱敏字段，并补充强制保护的凭证字段。
func getRequestBodyFields() map[string]bool {
	manager := currentFieldsManager()
	fields := manager.cloneFieldSet(manager.requestBodyFields)
	immutableRequestBodyFieldsMu.RLock()
	defer immutableRequestBodyFieldsMu.RUnlock()
	for key := range immutableRequestBodyFields {
		fields[key] = true
	}
	return fields
}

// getResponseHeaderFields 返回响应头适用的脱敏字段集合。
func getResponseHeaderFields() map[string]bool {
	manager := currentFieldsManager()
	return manager.cloneFieldSet(manager.responseHeaderFields)
}

// getResponseBodyFields 返回响应体适用的脱敏字段集合。
func getResponseBodyFields() map[string]bool {
	manager := currentFieldsManager()
	return manager.cloneFieldSet(manager.responseBodyFields)
}

// isImmutableCredentialField 按完整字段名或分隔后的词段匹配凭据，避免误遮盖仅包含相同子串的业务字段。
func isImmutableCredentialField(field string) bool {
	immutableRequestBodyFieldsMu.RLock()
	defer immutableRequestBodyFieldsMu.RUnlock()
	if immutableCredentialFields[field] {
		return true
	}
	for _, part := range strings.FieldsFunc(field, func(r rune) bool { return r == '_' || r == '-' || r == '.' }) {
		if immutableCredentialFields[part] {
			return true
		}
	}
	return false
}

// cloneFieldSet 复制脱敏字段集合，避免调用方修改内部规则。
func (m *sensitiveFieldsManager) cloneFieldSet(source map[string]bool) map[string]bool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make(map[string]bool, len(source))
	for k, v := range source {
		result[k] = v
	}
	return result
}

// mapKeys 返回字段集合中按名称排序的键。
func mapKeys(source map[string]bool) []string {
	if len(source) == 0 {
		return []string{}
	}
	result := make([]string, 0, len(source))
	for key := range source {
		result = append(result, key)
	}
	sort.Strings(result)
	return result
}
