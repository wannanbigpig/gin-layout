package taskcron

import (
	"context"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"go.uber.org/zap"
)

// RegisterQueueFallbackHandlers 为历史入队的低风险 cron 任务注册兼容消费处理器，返回注册数量。
func RegisterQueueFallbackHandlers(registry queue.Registry, cfg *config.Conf) int {
	if registry == nil {
		return 0
	}

	registered := 0
	for _, definition := range BuiltinTaskDefinitions(cfg) {
		if definition.Kind != model.TaskKindCron || definition.IsHighRisk == model.TaskHighRisk {
			continue
		}
		taskCode := definition.Code
		handler := definition.Handler
		if taskCode == "" || handler == "" {
			continue
		}

		queue.RegisterJSON(registry, taskCode, func(ctx context.Context, payload map[string]any) error {
			if !isTaskEnabled(ctx, taskCode) {
				log.Logger.Info("跳过已禁用的 cron fallback 任务", zap.String("code", taskCode))
				return nil
			}
			return ExecuteHandler(ctx, handler, payload)
		})
		registered++
	}
	return registered
}

// isTaskEnabled 查询兼容队列任务的启用状态，读取不到定义时仍允许旧任务执行。
func isTaskEnabled(ctx context.Context, taskCode string) bool {
	db := data.MysqlDB()
	if db == nil {
		return true
	}
	var def model.TaskDefinition
	err := db.WithContext(ctx).Where("code = ?", taskCode).Select("status").First(&def).Error
	if err != nil {
		return true
	}
	return def.Status == model.TaskStatusEnabled
}
