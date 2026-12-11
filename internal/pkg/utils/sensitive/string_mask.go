package sensitive

import "strings"

// maskString 识别文本中的银行卡号、身份证号、手机号和邮箱并分别脱敏。
func maskString(s string) string {
	if s == "" {
		return s
	}
	return applyMatchers(s, maskBankCard, maskIdCard, maskPhone, maskEmail)
}

// maskValue 按值类型递归处理敏感字符串、对象和数组。
func maskValue(v interface{}) interface{} {
	switch val := v.(type) {
	case string:
		if val == "" {
			return val
		}
		return maskSensitiveString(val)
	case map[string]interface{}:
		return maskMap(val, getCommonFields())
	case []interface{}:
		return maskArrayWithFields(val, getCommonFields())
	default:
		return v
	}
}

// maskSensitiveString 根据凭证格式或可识别的个人信息类型对字符串脱敏。
func maskSensitiveString(s string) string {
	if s == "" {
		return s
	}

	if isJWT(s) {
		return maskToken(s)
	}

	if prefix, ok := authPrefix(s); ok {
		return maskAuthToken(s, prefix)
	}

	// Preserve familiar privacy masks only when the entire value is that type.
	// A cookie or credential containing a phone/email must be masked as a whole.
	if bankCardRegex.FindString(s) == s || idCardRegex.FindString(s) == s || phoneRegex.FindString(s) == s || emailRegex.FindString(s) == s {
		return applyMatchers(s, maskBankCard, maskIdCard, maskPhone, maskEmail)
	}
	return maskDefault(s)
}

// isJWT 检查字符串是否具有用于脱敏识别的 JWT 外形。
func isJWT(s string) bool {
	if !strings.HasPrefix(s, "eyJ") {
		return false
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
	}
	return true
}

// authPrefix 识别授权头中支持的认证方案前缀。
func authPrefix(s string) (string, bool) {
	switch sLower := strings.ToLower(s); {
	case strings.HasPrefix(sLower, "bearer "):
		return "bearer ", true
	case strings.HasPrefix(sLower, "basic "):
		return "basic ", true
	default:
		return "", false
	}
}

// applyMatchers 在文本中依次匹配银行卡号、身份证号、手机号和邮箱并调用相应替换函数。
func applyMatchers(s string, replacers ...func(string) string) string {
	result := s
	if bankCardRegex.MatchString(result) {
		result = bankCardRegex.ReplaceAllStringFunc(result, replacers[0])
	}
	if idCardRegex.MatchString(result) {
		result = idCardRegex.ReplaceAllStringFunc(result, replacers[1])
	}
	if phoneRegex.MatchString(result) {
		result = phoneRegex.ReplaceAllStringFunc(result, replacers[2])
	}
	if emailRegex.MatchString(result) {
		result = emailRegex.ReplaceAllStringFunc(result, replacers[3])
	}
	return result
}

// maskAuthToken 保留认证方案前缀并遮盖后面的令牌。
func maskAuthToken(s, prefix string) string {
	if strings.HasPrefix(strings.ToLower(s), prefix) {
		tokenPart := s[len(prefix):]
		return prefix + maskToken(tokenPart)
	}
	parts := strings.SplitN(s, " ", 2)
	if len(parts) == 2 {
		return parts[0] + " " + maskToken(parts[1])
	}
	return maskDefault(s)
}

// isSensitiveField 按强制保护的凭证字段和已配置的字段名规则判断是否需要脱敏。
func isSensitiveField(fieldName string, sensitiveFields map[string]bool) bool {
	if isImmutableCredentialField(fieldName) {
		return true
	}
	if sensitiveFields[fieldName] {
		return true
	}
	if len(fieldName) < 3 {
		return false
	}
	for keyword := range sensitiveFields {
		if len(keyword) <= len(fieldName) && strings.Contains(fieldName, keyword) {
			return true
		}
	}
	return false
}

// maskToken 遮盖令牌内容，按长度保留有限的前后字符。
func maskToken(token string) string {
	length := len(token)
	if length <= maskTokenPrefixLen+maskTokenSuffixLen {
		return strings.Repeat("*", length)
	}
	return token[:maskTokenPrefixLen] + "***" + token[length-maskTokenSuffixLen:]
}

// maskPhone 遮盖手机号码中间的数字。
func maskPhone(phone string) string {
	if len(phone) != 11 {
		return maskDefault(phone)
	}
	return phone[:maskPhonePrefixLen] + "****" + phone[11-maskPhoneSuffixLen:]
}

// maskEmail 遮盖邮箱用户名中的字符，保留域名。
func maskEmail(email string) string {
	idx := strings.IndexByte(email, '@')
	if idx == -1 || idx == 0 {
		return maskDefault(email)
	}

	localPart := email[:idx]
	domain := email[idx:]
	if len(localPart) <= maskEmailPrefixLen {
		return strings.Repeat("*", len(localPart)) + domain
	}
	return localPart[:maskEmailPrefixLen] + "***" + domain
}

// maskIdCard 遮盖身份证号中间的字符。
func maskIdCard(idCard string) string {
	switch len(idCard) {
	case 15:
		return idCard[:maskIdCardPrefixLen] + "******" + idCard[15-maskIdCardSuffixLen:]
	case 18:
		return idCard[:maskIdCardPrefixLen] + "********" + idCard[18-maskIdCardSuffixLen:]
	default:
		return maskDefault(idCard)
	}
}

// maskBankCard 遮盖银行卡号中间的数字。
func maskBankCard(cardNo string) string {
	length := len(cardNo)
	if length < maskBankCardPrefixLen+maskBankCardSuffixLen {
		return maskDefault(cardNo)
	}
	maskLen := length - maskBankCardPrefixLen - maskBankCardSuffixLen
	return cardNo[:maskBankCardPrefixLen] + strings.Repeat("*", maskLen) + cardNo[length-maskBankCardSuffixLen:]
}

// maskDefault 按字符长度生成通用掩码，并限制可见的前后缀。
func maskDefault(s string) string {
	runes := []rune(s)
	length := len(runes)
	if length <= maskDefaultPrefixLen+maskDefaultSuffixLen {
		return strings.Repeat("*", length)
	}
	if length > maskDefaultFoldThreshold {
		return string(runes[:maskDefaultPrefixLen]) + "***" + string(runes[length-maskDefaultSuffixLen:])
	}
	maskLen := length - maskDefaultPrefixLen - maskDefaultSuffixLen
	return string(runes[:maskDefaultPrefixLen]) + strings.Repeat("*", maskLen) + string(runes[length-maskDefaultSuffixLen:])
}
