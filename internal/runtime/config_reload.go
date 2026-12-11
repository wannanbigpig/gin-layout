package runtime

import (
	"fmt"
	"sync"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"go.uber.org/zap"
)

// registerOnce 确保日志、数据源和权限执行器的配置重载处理器只注册一次。
var registerOnce sync.Once

// RegisterConfigReloadHandlers 注册一次可预备、整体提交的运行时更新。
func RegisterConfigReloadHandlers() {
	registerOnce.Do(func() {
		config.RegisterConfigReloadHandler(config.ConfigReloadHandler{
			Name: "runtime", Priority: 10, Prepare: prepareRuntimeReload,
		})
	})
}

// prepareRuntimeReload 为日志、连接和权限执行器准备新实例，并返回提交、放弃及收尾操作。
func prepareRuntimeReload(oldConfig, newConfig *config.Conf, diff config.ConfigDiff) (config.ConfigReloadChange, error) {
	var loggerChange config.ConfigReloadChange
	var err error
	if diff.LoggerChanged {
		loggerChange, err = log.PrepareLoggerReload(newConfig)
		if err != nil {
			return config.ConfigReloadChange{}, fmt.Errorf("logger prepare failed: %w", err)
		}
	}
	preparedData, err := data.PrepareReload(newConfig, diff)
	if err != nil {
		if loggerChange.Abort != nil {
			loggerChange.Abort()
		}
		return config.ConfigReloadChange{}, err
	}
	abort := func() {
		preparedData.Abort()
		if loggerChange.Abort != nil {
			loggerChange.Abort()
		}
	}
	var commitEnforcer func()
	if diff.MysqlChanged {
		// 用候选连接先加载权限策略，避免发布一个能连库却无法鉴权的运行配置。
		commitEnforcer, err = casbinx.PrepareEnforcerReload(preparedData.MysqlDB())
		if err != nil {
			abort()
			return config.ConfigReloadChange{}, fmt.Errorf("casbin prepare failed: %w", err)
		}
	}
	return config.ConfigReloadChange{
		Commit: func() {
			preparedData.Commit()
			if commitEnforcer != nil {
				commitEnforcer()
			}
			if loggerChange.Commit != nil {
				loggerChange.Commit()
			}
		},
		Abort: abort,
		Finalize: func() {
			preparedData.Finalize()
			if loggerChange.Finalize != nil {
				loggerChange.Finalize()
			}
			logWarnings(diff)
		},
	}, nil
}

// logWarnings 记录已变更的配置字段，并提示哪些字段需要重启才能生效。
func logWarnings(diff config.ConfigDiff) {
	if len(diff.ChangedFields) > 0 {
		log.Logger.Info("Applied config changes", zap.Strings("fields", diff.ChangedFields))
	}
	if len(diff.RestartRequiredFields) > 0 {
		log.Logger.Warn("Detected config changes that require process restart", zap.Strings("fields", diff.RestartRequiredFields))
	}
}
