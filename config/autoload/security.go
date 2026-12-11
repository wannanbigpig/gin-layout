package autoload

// SecurityConfig 保存用于派生各用途密钥的部署级主密钥，业务凭据另存于系统配置。
type SecurityConfig struct {
	// 用于按用途派生加密或 HMAC 密钥的主密钥。
	CredentialEncryptionKey string `mapstructure:"credential_encryption_key"`
}

// Security 提供进程级凭据保护配置的初始值，主密钥由部署配置提供。
var Security = SecurityConfig{}
