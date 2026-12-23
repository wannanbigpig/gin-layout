package bootstrapx

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/data"
	taskcron "github.com/wannanbigpig/gin-layout/internal/cron"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/service/sys_config"
	"github.com/wannanbigpig/gin-layout/internal/validator"
)

// errorLoadingLocation 加载配置时区失败时使用的错误格式。
const errorLoadingLocation = "Error loading location: %v"

// Requirements 描述命令运行前需要初始化的依赖。
type Requirements struct {
	// 启动前是否初始化数据源及依赖它们的运行时服务。
	Data bool
	// service、worker、cron 在选用共享业务缓存时必须先确认 Redis 就绪。
	Cache bool
	// 是否注册业务表单校验器。
	Validator bool
	// 是否初始化队列依赖。
	Queue bool
	// 命令是否允许降级启动，同时受应用配置约束。
	AllowDegradedStartup bool
}

var (
	// initializeDataFunc 为需要数据源的命令初始化连接、运行时系统配置和内置任务定义。
	initializeDataFunc = InitializeData
	// initializeValidatorFunc 为需要表单校验的命令注册校验器及中文翻译。
	initializeValidatorFunc = InitializeValidator
	// initializeQueueFunc 为需要队列的命令初始化任务发布器和队列检查器。
	initializeQueueFunc = InitializeQueue
)

// InitializeConfig 初始化配置。
func InitializeConfig(configPath string) error {
	if err := config.InitConfig(configPath); err != nil {
		return err
	}
	return initializeApplicationTasks()
}

// InitializeTimezone 根据配置设置进程时区。
func InitializeTimezone() {
	cfg := config.GetConfig()
	if cfg.Timezone == nil {
		return
	}

	location, err := time.LoadLocation(*cfg.Timezone)
	if err != nil {
		if log.Logger != nil {
			log.Logger.Error(fmt.Sprintf(errorLoadingLocation, err), zap.Error(err))
		}
		fmt.Printf(errorLoadingLocation+"\n", err)
		return
	}
	time.Local = location
}

// InitializeLogger 初始化全局日志组件。
func InitializeLogger() error {
	return log.InitLogger()
}

// InitializeData 初始化数据源依赖。
func InitializeData() error {
	if err := data.InitData(); err != nil {
		return err
	}
	if err := taskcron.RegisterBuiltinHandlers(); err != nil {
		return err
	}
	if err := sys_config.NewSysConfigService().WarmupRuntimeConfigIfAvailable(); err != nil {
		return err
	}
	return taskcron.SyncBuiltinDefinitionsIfAvailable(config.GetConfig())
}

// InitializeValidator 初始化参数校验器。
func InitializeValidator() error {
	return validator.InitValidatorTrans("zh")
}

// WrapCommand 为命令注入统一的初始化逻辑，并保留原有 PreRunE/RunE。
func WrapCommand(cmd *cobra.Command, req Requirements) *cobra.Command {
	if cmd == nil {
		return cmd
	}

	originalPreRunE := cmd.PreRunE
	cmd.PreRunE = func(c *cobra.Command, args []string) error {
		if req.Cache && config.GetConfig().Cache.Driver == autoload.CacheDriverRedis {
			if status := data.RedisRuntimeStatus(); !status.Ready {
				return fmt.Errorf("cache.driver=redis requires a ready Redis connection: %w", status.Error)
			}
		}
		if req.Data {
			if err := initializeDataFunc(); err != nil {
				if shouldAllowDegradedStartup(req) {
					logDependencyInitWarning(c, "data", err)
				} else {
					return err
				}
			}
		}
		if req.Validator {
			if err := initializeValidatorFunc(); err != nil {
				return err
			}
		}
		if req.Queue {
			if err := initializeQueueFunc(); err != nil {
				if shouldAllowDegradedStartup(req) {
					logDependencyInitWarning(c, "queue", err)
				} else {
					return err
				}
			}
		}
		if originalPreRunE != nil {
			return originalPreRunE(c, args)
		}
		return nil
	}

	return cmd
}

// InitializePublisher 只在启用队列时初始化发布客户端，供 API 和独立调度进程共用。
func InitializePublisher() error {
	cfg := config.GetConfig()
	if !cfg.Queue.Enable {
		return nil
	}
	return queue.InitPublisher(cfg)
}

// InitializeQueue 为 API 创建发布器和管理客户端。
func InitializeQueue() error {
	cfg := config.GetConfig()
	if !cfg.Queue.Enable {
		return nil
	}
	if err := InitializePublisher(); err != nil {
		return err
	}
	return queue.InitInspector(cfg)
}

// shouldAllowDegradedStartup 判断命令和配置是否都允许在依赖初始化失败时继续启动。
func shouldAllowDegradedStartup(req Requirements) bool {
	if !req.AllowDegradedStartup {
		return false
	}
	cfg := config.GetConfig()
	return cfg != nil && cfg.AllowDegradedStartup
}

// logDependencyInitWarning 记录降级启动时未能初始化的依赖、命令和原始错误。
func logDependencyInitWarning(cmd *cobra.Command, dependency string, err error) {
	if err == nil {
		return
	}
	commandPath := ""
	if cmd != nil {
		commandPath = cmd.CommandPath()
	}
	if log.Logger != nil {
		log.Logger.Warn("Dependency initialization failed, continue with degraded startup",
			zap.String("command", commandPath),
			zap.String("dependency", dependency),
			zap.Error(err))
		return
	}
	fmt.Printf("warning: dependency initialization failed, continue with degraded startup; command=%s dependency=%s err=%v\n", commandPath, dependency, err)
}
