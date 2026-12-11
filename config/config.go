package config

import (
	"sort"
	"sync"
	"sync/atomic"

	"github.com/spf13/viper"

	"github.com/wannanbigpig/gin-layout/config/autoload"
)

// Conf 配置项主结构体
type Conf struct {
	autoload.AppConfig `mapstructure:"app"` // 从 app 配置段加载的应用运行参数。
	// MySQL 连接与连接池配置。
	Mysql autoload.MysqlConfig `mapstructure:"mysql"`
	// MongoDB 的连接配置，默认停用。
	MongoDB autoload.MongoDBConfig `mapstructure:"mongodb"`
	// 应用共享 Redis 的连接配置。
	Redis autoload.RedisConfig `mapstructure:"redis"`
	// 业务缓存的存储驱动。
	Cache autoload.CacheConfig `mapstructure:"cache"`
	// 日志输出与轮转配置。
	Logger autoload.LoggerConfig `mapstructure:"logger"`
	// 令牌签发和校验的配置。
	Jwt autoload.JwtConfig `mapstructure:"jwt"`
	// 用于保护服务端凭据的配置。
	Security autoload.SecurityConfig `mapstructure:"security"`
	// 任务队列、消费并发及队列专用连接配置。
	Queue autoload.QueueConfig `mapstructure:"queue"`
	// 已经创建的 Asynq 客户端使用启动时的连接，独立于共享 Redis 的热切换。
	activeQueueBroker *QueueBroker
}

// UploadBodyLimitMB 返回本地 multipart 请求（含全部文件和表单）的大小上限。
func UploadBodyLimitMB() int64 {
	if cfg := GetConfig(); cfg != nil && cfg.MaxUploadBodyMB > 0 {
		return min(cfg.MaxUploadBodyMB, 1<<30)
	}
	return 256
}

var (
	// Config 保存当前配置指针，首次发布快照前 GetConfig 从这里读取默认值。
	Config = &Conf{
		AppConfig: cloneAppConfig(autoload.App),
		Mysql:     autoload.Mysql,
		Redis:     autoload.Redis,
		Cache:     autoload.Cache,
		Logger:    autoload.Logger,
		Jwt:       autoload.Jwt,
		Security:  autoload.Security,
		Queue:     cloneQueueConfig(autoload.Queue),
	}
	// once 保证进程中的配置初始化流程只执行一次。
	once sync.Once
	// initErrMu 保护配置初始化结果 initErr 的并发读写。
	initErrMu sync.RWMutex
	// initErr 保存首次初始化的结果，让后续 InitConfig 调用也能取得同一个错误。
	initErr error
	// V 是读取配置文件、监听变更及重新加载配置的 Viper 实例。
	V *viper.Viper
	// configValue 原子发布当前生效的配置快照，供 GetConfig 并发读取。
	configValue atomic.Value

	// reloadHandlersMu 保护热更新处理器列表的注册、排序和复制。
	reloadHandlersMu sync.RWMutex
	// reloadMu 将配置文件的重新读取、资源准备和快照发布串行化。
	reloadMu sync.Mutex
	// reloadHandlers 保存按优先级和名称排序的热更新处理器，重载时复制列表再执行。
	reloadHandlers []ConfigReloadHandler
)

// setInitErr 保存最近一次配置初始化错误，供其他调用方读取。
func setInitErr(err error) {
	initErrMu.Lock()
	defer initErrMu.Unlock()
	initErr = err
}

// getInitErr 返回最近一次配置初始化时保存的错误。
func getInitErr() error {
	initErrMu.RLock()
	defer initErrMu.RUnlock()
	return initErr
}

// ConfigReloadHandler 在配置热更新时被调用。
type ConfigReloadHandler struct {
	// 标识重载处理器，也用于同优先级处理器的稳定排序。
	Name string
	// 处理器执行顺序，数字越小越先准备。
	Priority int
	// Prepare 只能构建候选资源；全部处理器成功后才调用 Commit。
	Prepare func(oldConfig, newConfig *Conf, diff ConfigDiff) (ConfigReloadChange, error)
	// Handle 保留给无资源切换的校验回调；资源处理器应使用 Prepare。
	Handle func(oldConfig, newConfig *Conf, diff ConfigDiff) error
}

// ConfigReloadChange 将可能失败的准备过程与不会失败的实例切换分离。
type ConfigReloadChange struct {
	// 发布准备完成的候选资源。
	Commit func()
	// 准备阶段失败时释放尚未发布的候选资源。
	Abort func()
	// 所有变更提交后执行收尾，例如排空旧连接。
	Finalize func()
}

// ConfigDiff 描述配置变更摘要。
type ConfigDiff struct {
	// 日志配置是否变化。
	LoggerChanged bool
	// 同一 MySQL 数据库可热更新的连接配置是否变化。
	MysqlChanged bool
	// MySQL 启用状态或连接目标变化，须重启以避免在途请求跨库。
	MysqlSourceChanged bool
	// 应用共享 Redis 的配置是否变化。
	RedisChanged bool
	// JWT 配置是否变化。
	JWTChanged bool
	// JWT 签名密钥是否变化。
	JWTSecretChanged bool
	// 用于派生服务端凭据密钥的主密钥是否变化。
	CredentialEncryptionKeyChanged bool
	// 服务对外基础地址是否变化。
	BaseURLChanged bool
	// 跨域策略是否变化。
	CORSChanged bool
	// 可信代理列表是否变化。
	TrustedProxiesChanged bool
	// 基础目录、环境、调试、配置监听、语言或降级启动开关是否变化。
	LightAppChanged bool
	// 变更后仍需重启进程才能完全生效的字段。
	RestartRequiredFields []string
	// 本次检测到发生变化的配置字段。
	ChangedFields []string
}

// GetConfig 返回当前生效的配置快照。
func GetConfig() *Conf {
	if cfg, ok := configValue.Load().(*Conf); ok && cfg != nil {
		return cfg
	}
	return Config
}

// RegisterConfigReloadHandler 注册配置热更新回调。
func RegisterConfigReloadHandler(handler ConfigReloadHandler) {
	if handler.Name == "" {
		return
	}

	reloadHandlersMu.Lock()
	defer reloadHandlersMu.Unlock()

	for i := range reloadHandlers {
		if reloadHandlers[i].Name == handler.Name {
			reloadHandlers[i] = handler
			sortConfigReloadHandlersLocked()
			return
		}
	}

	reloadHandlers = append(reloadHandlers, handler)
	sortConfigReloadHandlersLocked()
}

// sortConfigReloadHandlersLocked 在持锁时按优先级排列重载处理器，同优先级按名称排序。
func sortConfigReloadHandlersLocked() {
	sort.SliceStable(reloadHandlers, func(i, j int) bool {
		if reloadHandlers[i].Priority == reloadHandlers[j].Priority {
			return reloadHandlers[i].Name < reloadHandlers[j].Name
		}
		return reloadHandlers[i].Priority < reloadHandlers[j].Priority
	})
}
