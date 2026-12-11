package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/viper"

	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/pkg/utils"
)

// configInputError 标识出错的配置字段或重载组件，供热更新日志安全定位。
type configInputError struct {
	target string // 可公开记录的配置字段或重载组件名
	err    error  // 原始错误，只供内部调用方读取
}

// Error 返回原始错误文案。
func (e *configInputError) Error() string {
	return e.err.Error()
}

// Unwrap 保留调用方按原始错误判断的能力。
func (e *configInputError) Unwrap() error {
	return e.err
}

// invalidConfigInput 将配置错误与可公开记录的字段名关联。
func invalidConfigInput(field, message string) error {
	return &configInputError{target: field, err: errors.New(message)}
}

// InitConfig 初始化配置系统并加载首个生效快照。
func InitConfig(configPath string) error {
	once.Do(func() {
		loaded, err := load(configPath)
		if err != nil {
			setInitErr(err)
			return
		}
		if err := validateConfig(loaded); err != nil {
			setInitErr(err)
			return
		}
		setActiveConfig(loaded)
		registerConfigWatcherIfNeeded(loaded)
	})
	return getInitErr()
}

// validateConfig 在首次发布和热更新时检查同一组配置约束。
func validateConfig(cfg *Conf) error {
	if err := validateJWTSecretKey(cfg); err != nil {
		return err
	}
	if err := ValidateCORSConfig(cfg); err != nil {
		return err
	}
	if cfg.Mysql.TablePrefix != "" {
		return invalidConfigInput("mysql.table_prefix", "mysql.table_prefix must be empty: use a separate database for each deployment")
	}
	if cfg.Mysql.Charset != "" && !strings.EqualFold(cfg.Mysql.Charset, "utf8mb4") {
		return invalidConfigInput("mysql.charset", "mysql.charset must be utf8mb4")
	}
	switch cfg.Cache.Driver {
	case autoload.CacheDriverMemory:
	case autoload.CacheDriverRedis:
		if !cfg.Redis.Enable {
			return invalidConfigInput("redis.enable", "cache.driver=redis requires redis.enable=true")
		}
	default:
		return invalidConfigInput("cache.driver", fmt.Sprintf("unsupported cache.driver %q: expected memory or redis", cfg.Cache.Driver))
	}
	return validateProductionCredentials(cfg)
}

// ValidateCORSConfig 拒绝允许任意来源携带凭证的配置，也供独立构建 HTTP 路由时校验。
func ValidateCORSConfig(cfg *Conf) error {
	if cfg != nil && cfg.CorsCredentials {
		for _, origin := range cfg.CorsOrigins {
			if origin == "*" {
				return invalidConfigInput("app.cors_origins", "app.cors_origins cannot contain '*' when app.cors_credentials is true")
			}
		}
	}
	return nil
}

// checkJwtSecretKey 校验当前生效配置中的 JWT 签名密钥。
func checkJwtSecretKey() error {
	return validateJWTSecretKey(GetConfig())
}

// checkProductionCredentials 检查当前生产配置中启用的 MySQL 和 Redis 凭据。
func checkProductionCredentials() error {
	return validateProductionCredentials(GetConfig())
}

// validateProductionCredentials 检查生产环境启用的数据库和缓存密码，拒绝缺失的凭据及内置的弱 MySQL 密码。
func validateProductionCredentials(cfg *Conf) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}

	isProd := strings.EqualFold(cfg.AppEnv, "prod") || strings.EqualFold(cfg.AppEnv, "production")
	if !isProd {
		return nil
	}

	if cfg.Mysql.Enable {
		weakMysqlPasswords := map[string]struct{}{
			"root1234": {},
			"123456":   {},
			"root":     {},
			"password": {},
			"admin":    {},
		}
		pw := strings.TrimSpace(cfg.Mysql.Password)
		if pw == "" {
			return invalidConfigInput("mysql.password", "mysql.password cannot be empty in production")
		}
		if _, ok := weakMysqlPasswords[strings.ToLower(pw)]; ok {
			return invalidConfigInput("mysql.password", "mysql.password uses a weak default/placeholder value in production")
		}
	}

	if cfg.Redis.Enable {
		if strings.TrimSpace(cfg.Redis.Password) == "" {
			return invalidConfigInput("redis.password", "redis.password cannot be empty in production")
		}
	}

	return nil
}

// validateJWTSecretKey 检查 JWT 密钥是否为空，并在生产环境检查占位值和最短长度。
func validateJWTSecretKey(cfg *Conf) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}
	secret := strings.TrimSpace(cfg.Jwt.SecretKey)
	if secret == "" {
		return invalidConfigInput("jwt.secret_key", "jwt.secret_key is empty, please set a non-empty secret key")
	}

	isProd := strings.EqualFold(cfg.AppEnv, "prod") || strings.EqualFold(cfg.AppEnv, "production")
	if !isProd {
		return nil
	}

	weakSecrets := map[string]struct{}{
		"<your_secret_key>":    {},
		"your-secret-key-here": {},
		"default-secret-key":   {},
		"change-me":            {},
		"changeme":             {},
		"secret":               {},
		"123456":               {},
	}
	if _, ok := weakSecrets[strings.ToLower(secret)]; ok {
		return invalidConfigInput("jwt.secret_key", "jwt.secret_key uses a weak placeholder value in production")
	}
	if len(secret) < 32 {
		return invalidConfigInput("jwt.secret_key", "jwt.secret_key is too short in production, require at least 32 characters")
	}

	return nil
}

// load 从配置文件加载应用设置并补齐默认值。
func load(configPath string) (*Conf, error) {
	filePath, err := resolveConfigPath(configPath)
	if err != nil {
		return nil, err
	}

	V = viper.New()
	V.SetConfigFile(filePath)
	if err := V.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); ok {
			return nil, fmt.Errorf("未找到配置: %w", err)
		}
		return nil, fmt.Errorf("读取配置出错: %w", err)
	}

	loaded := cloneDefaultConfig()
	if err := V.Unmarshal(loaded); err != nil {
		return nil, fmt.Errorf("映射配置出错: %w", err)
	}

	resolveEnvVars(loaded)
	ensureBasePathDefault(loaded, V.IsSet("app.base_path"))

	ensureCorsDefaults(loaded)
	return loaded, nil
}

// resolveConfigPath 优先使用显式路径，否则按环境定位默认配置并按需从示例创建。
func resolveConfigPath(configPath string) (string, error) {
	if configPath != "" {
		return configPath, nil
	}

	exampleConfig, targetConfig, err := resolveDefaultConfigFiles()
	if err != nil {
		return "", err
	}
	if err := copyConf(exampleConfig, targetConfig); err != nil {
		return "", err
	}
	return targetConfig, nil
}

// resolveDefaultConfigFiles 根据运行环境确定示例配置和实际配置的路径。
func resolveDefaultConfigFiles() (string, string, error) {
	if os.Getenv("GO_ENV") == "development" {
		return resolveDevelopmentConfigFiles()
	}

	runDirectory, err := utils.GetCurrentPath()
	if err != nil {
		return "", "", fmt.Errorf("获取执行文件目录失败: %w", err)
	}
	return filepath.Join(runDirectory, "config.yaml.example"), filepath.Join(runDirectory, "config.yaml"), nil
}

// resolveDevelopmentConfigFiles 从开发工作目录定位示例配置和目标 config.yaml。
func resolveDevelopmentConfigFiles() (string, string, error) {
	workDir, err := os.Getwd()
	if err != nil {
		return "", "", fmt.Errorf("获取工作目录失败: %w", err)
	}

	exampleConfig := filepath.Join(workDir, "config", "config.yaml.example")
	if !fileExists(exampleConfig) {
		exampleConfig = filepath.Join(workDir, "config.yaml.example")
	}
	return exampleConfig, filepath.Join(workDir, "config.yaml"), nil
}

// fileExists 判断给定路径是否存在且指向文件。
func fileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !info.IsDir()
}

// ensureBasePathDefault 在缺少显式基础目录时为应用设置默认路径。
func ensureBasePathDefault(cfg *Conf, basePathConfigured bool) {
	if cfg == nil {
		return
	}
	if basePathConfigured && strings.TrimSpace(cfg.BasePath) != "" {
		return
	}

	if os.Getenv("GO_ENV") == "development" {
		workDir, err := os.Getwd()
		if err == nil && strings.TrimSpace(workDir) != "" {
			cfg.BasePath = workDir
			return
		}
	}

	runDir, err := utils.GetCurrentPath()
	if err == nil && strings.TrimSpace(runDir) != "" {
		cfg.BasePath = runDir
		return
	}

	workDir, err := os.Getwd()
	if err == nil && strings.TrimSpace(workDir) != "" {
		cfg.BasePath = workDir
		return
	}
	cfg.BasePath = strings.TrimSpace(cfg.BasePath)
	if cfg.BasePath == "" {
		cfg.BasePath = "."
	}
}

// registerConfigWatcherIfNeeded 按配置决定是否监听文件变更并触发热重载。
func registerConfigWatcherIfNeeded(cfg *Conf) {
	if !cfg.WatchConfig {
		return
	}

	V.OnConfigChange(func(in fsnotify.Event) {
		setInitErr(reloadConfigFromWatcher())
	})
	V.WatchConfig()
}

// ensureCorsDefaults 补齐跨域请求相关配置和可信代理的默认值。
func ensureCorsDefaults(cfg *Conf) {
	if cfg.CorsOrigins == nil {
		cfg.CorsOrigins = []string{}
	}
	if cfg.CorsMethods == nil {
		cfg.CorsMethods = []string{}
	}
	if cfg.CorsHeaders == nil {
		cfg.CorsHeaders = []string{}
	}
	if cfg.CorsExposeHeaders == nil {
		cfg.CorsExposeHeaders = []string{}
	}
	if cfg.TrustedProxies == nil {
		cfg.TrustedProxies = []string{"127.0.0.1"}
	}
	if cfg.CorsMaxAge == 0 {
		cfg.CorsMaxAge = 43200
	}
}

// reloadConfigFromWatcher 重新读取变更后的配置，校验通过后交给运行时重载流程。
func reloadConfigFromWatcher() (reloadErr error) {
	reloadMu.Lock()
	defer reloadMu.Unlock()
	stage := "read"
	defer func() {
		if reloadErr != nil {
			// 配置和连接错误可能带有输入原文，运行日志只记录安全的阶段和定位字段。
			attrs := []any{"stage", stage}
			var inputErr *configInputError
			if errors.As(reloadErr, &inputErr) {
				attrs = append(attrs, "target", inputErr.target)
			}
			slog.Warn("配置热更新未生效，继续使用上一次生效配置", attrs...)
		}
	}()
	if err := V.ReadInConfig(); err != nil {
		return fmt.Errorf("重新读取配置出错: %w", err)
	}

	next := cloneDefaultConfig()
	stage = "decode"
	if err := V.Unmarshal(next); err != nil {
		return fmt.Errorf("重新映射配置出错: %w", err)
	}
	resolveEnvVars(next)
	ensureBasePathDefault(next, V.IsSet("app.base_path"))
	ensureCorsDefaults(next)
	stage = "validate"
	if err := validateConfig(next); err != nil {
		return fmt.Errorf("配置校验失败: %w", err)
	}

	current := GetConfig()
	diff := BuildConfigDiff(current, next)
	applied := BuildAppliedConfig(current, next, diff)
	// 驱动在重启后才切换，当前仍使用 Redis 时不可提前关闭连接。
	if applied.Cache.Driver == autoload.CacheDriverRedis && !applied.Redis.Enable {
		return invalidConfigInput("redis.enable", "active cache.driver=redis requires redis.enable=true until restart")
	}

	reloadHandlersMu.RLock()
	handlers := append([]ConfigReloadHandler(nil), reloadHandlers...)
	reloadHandlersMu.RUnlock()

	stage = "prepare"
	return applyConfigReload(current, applied, diff, handlers)
}

// applyConfigReload 协调配置变更的准备和发布，使重载处理器看到对应的新旧配置。
func applyConfigReload(current, applied *Conf, diff ConfigDiff, handlers []ConfigReloadHandler) error {
	changes := make([]ConfigReloadChange, 0, len(handlers))
	committed := false
	defer func() {
		if !committed {
			// 后准备的资源可能依赖先准备的连接，失败时按相反顺序释放。
			for i := len(changes) - 1; i >= 0; i-- {
				if changes[i].Abort != nil {
					changes[i].Abort()
				}
			}
		}
	}()
	for _, handler := range handlers {
		if handler.Prepare != nil {
			change, err := handler.Prepare(current, applied, diff)
			changes = append(changes, change)
			if err != nil {
				return &configInputError{target: handler.Name, err: fmt.Errorf("配置热更新失败[%s]: %w", handler.Name, err)}
			}
		} else if handler.Handle != nil {
			if err := handler.Handle(current, applied, diff); err != nil {
				return &configInputError{target: handler.Name, err: fmt.Errorf("配置热更新失败[%s]: %w", handler.Name, err)}
			}
		}
	}
	for _, change := range changes {
		if change.Commit != nil {
			change.Commit()
		}
	}
	setActiveConfig(applied)
	committed = true
	// 所有新依赖均已对外可见，此时才允许关闭旧连接或排空旧的日志输出。
	for _, change := range changes {
		if change.Finalize != nil {
			change.Finalize()
		}
	}
	return nil
}

// resolveEnvVars 从环境变量解析数据库、缓存、队列连接参数及应用密钥。
func resolveEnvVars(cfg *Conf) {
	cfg.Mysql.Username = resolveEnvVar(cfg.Mysql.Username)
	cfg.Mysql.Password = resolveEnvVar(cfg.Mysql.Password)
	cfg.Mysql.Host = resolveEnvVar(cfg.Mysql.Host)
	cfg.MongoDB.URI = resolveEnvVar(cfg.MongoDB.URI)
	cfg.Redis.Password = resolveEnvVar(cfg.Redis.Password)
	cfg.Redis.Host = resolveEnvVar(cfg.Redis.Host)
	cfg.Queue.Redis.Password = resolveEnvVar(cfg.Queue.Redis.Password)
	cfg.Queue.Redis.Host = resolveEnvVar(cfg.Queue.Redis.Host)
	cfg.Jwt.SecretKey = resolveEnvVar(cfg.Jwt.SecretKey)
	cfg.Security.CredentialEncryptionKey = resolveEnvVar(cfg.Security.CredentialEncryptionKey)
}

// resolveEnvVar 展开完整的环境变量占位符，变量缺失时返回空串，普通文本保持原值。
func resolveEnvVar(val string) string {
	if !strings.HasPrefix(val, "${") || !strings.HasSuffix(val, "}") {
		return val
	}
	envKey := val[2 : len(val)-1]
	if envVal := os.Getenv(envKey); envVal != "" {
		return envVal
	}
	return ""
}
