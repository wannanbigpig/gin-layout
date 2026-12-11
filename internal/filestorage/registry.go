package filestorage

import (
	"context"
	"errors"
	"strings"
	"sync"
)

const (
	// local 表示本地文件系统驱动。
	DriverLocal = "local"
	// aliyun_oss 表示阿里云 OSS 驱动。
	DriverAliyunOSS = "aliyun_oss"
)

// defaultRegistry 保存进程共享的存储驱动注册表，启动时包含内置驱动。
var defaultRegistry = newDefaultRegistry()

// DefaultRegistry 返回进程共享的存储驱动注册表。
func DefaultRegistry() *Registry {
	return defaultRegistry
}

// RegisterDriver 为二次开发提供编译期扩展入口。供应商包可在进程启动前注册
// DriverDefinition；重复名称会返回错误，避免后注册实现静默覆盖已有驱动。
func RegisterDriver(definition DriverDefinition) error {
	return defaultRegistry.Register(definition)
}

// newDefaultRegistry 创建包含本地存储和阿里云 OSS 的内置驱动注册表。
func newDefaultRegistry() *Registry {
	registry := NewRegistry()
	mustRegisterDriver(registry, DriverDefinition{
		Name: DriverLocal,
		Build: func(_ context.Context, config Config) (Driver, error) {
			return NewLocalDriver(config.Local, config.Local.PublicBasePath, config.Local.PrivateBasePath), nil
		},
		Validate: func(config Config) error {
			if strings.TrimSpace(config.Local.PublicBasePath) == "" || strings.TrimSpace(config.Local.PrivateBasePath) == "" {
				return errors.New("本地存储目录未配置")
			}
			return nil
		},
		ResolveBucket: func(_ Config, isPublic bool) string {
			if isPublic {
				return "public"
			}
			return "private"
		},
	})
	// 保留当前配置的客户端和连接池；轮换凭据或端点后，新请求使用新实例。
	var ossMu sync.Mutex
	var ossConfig AliyunOSSConfig
	var ossDriver *AliyunOSSDriver
	mustRegisterDriver(registry, DriverDefinition{
		Name: DriverAliyunOSS,
		Build: func(_ context.Context, config Config) (Driver, error) {
			ossMu.Lock()
			defer ossMu.Unlock()
			if ossDriver == nil || ossConfig != config.AliyunOSS {
				ossDriver = NewAliyunOSSDriver(config.AliyunOSS)
				ossConfig = config.AliyunOSS
			}
			return ossDriver, nil
		},
		Validate: func(config Config) error {
			aliyun := config.AliyunOSS
			switch {
			case strings.TrimSpace(aliyun.Endpoint) == "":
				return errors.New("阿里云 OSS Endpoint 不能为空")
			case strings.TrimSpace(aliyun.Region) == "":
				return errors.New("阿里云 OSS Region 不能为空")
			case strings.TrimSpace(aliyun.Bucket) == "":
				return errors.New("阿里云 OSS Bucket 不能为空")
			case strings.TrimSpace(aliyun.AccessKeyID) == "":
				return errors.New("阿里云 OSS AccessKey ID 不能为空")
			case strings.TrimSpace(aliyun.AccessKeySecret) == "":
				return errors.New("阿里云 OSS AccessKey Secret 不能为空")
			default:
				return nil
			}
		},
		ResolveBucket: func(config Config, _ bool) string {
			return strings.TrimSpace(config.AliyunOSS.Bucket)
		},
		Capabilities: DriverCapabilities{DirectUpload: true, MultipartUpload: true, ImageThumbnail: true},
		SensitiveFields: []SensitiveField{{
			Name:  "access_key_secret",
			Label: "存储密钥",
			Get: func(config Config) string {
				return config.AliyunOSS.AccessKeySecret
			},
			Set: func(config *Config, value string) {
				config.AliyunOSS.AccessKeySecret = value
			},
		}},
	})
	return registry
}

// mustRegisterDriver 注册内置驱动，定义无效时中止注册表初始化。
func mustRegisterDriver(registry *Registry, definition DriverDefinition) {
	if err := registry.Register(definition); err != nil {
		panic(err)
	}
}
