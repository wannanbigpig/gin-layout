package credential

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/wannanbigpig/gin-layout/config"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// Purpose 标识派生密钥的用途，确保使用同一部署主密钥的不同业务各自使用独立密钥。
type Purpose string

const (
	// 隔离短信供应商凭据加密所用的派生密钥。
	PurposeSMSProvider Purpose = "sms-provider-credentials:v1"
	// 隔离短信验证码摘要所用的 HMAC 密钥。
	PurposeSMSOTP Purpose = "sms-otp-hmac:v1"
	// 隔离短信配额标识所用的 HMAC 密钥。
	PurposeSMSQuota Purpose = "sms-quota-hmac:v1"
	// 隔离阿里云 OSS 存储凭据加密所用的派生密钥。
	PurposeStorageAliyunOSS Purpose = "storage-aliyun-oss-credentials:v1"
	// PurposeAIProvider 隔离 AI 供应商 API 密钥的加密用途。
	PurposeAIProvider Purpose = "ai-provider-credentials:v1"
)

// derivationDomain 区分本应用的密钥派生协议及版本。
const derivationDomain = "gin-layout:credential-key:v1:"

// minimumMasterKeyLength 对配置主密钥要求的最小字节数。
const minimumMasterKeyLength = 32

// DeriveKey 使用部署主密钥按指定用途派生密钥。
func DeriveKey(purpose Purpose) (string, error) {
	cfg := config.GetConfig()
	if cfg == nil || strings.TrimSpace(cfg.Security.CredentialEncryptionKey) == "" {
		return "", e.NewDependencyNotReadyError("服务端未配置 security.credential_encryption_key，无法使用受保护凭据，请由运维配置后重启所有实例")
	}
	masterKey := strings.TrimSpace(cfg.Security.CredentialEncryptionKey)
	if len(masterKey) < minimumMasterKeyLength {
		return "", e.NewDependencyNotReadyError("security.credential_encryption_key 长度不足，至少需要 32 个字符；建议使用 openssl rand -base64 32 生成后重启所有实例")
	}
	mac := hmac.New(sha256.New, []byte(masterKey))
	_, _ = mac.Write([]byte(derivationDomain + string(purpose)))
	return hex.EncodeToString(mac.Sum(nil)), nil
}
