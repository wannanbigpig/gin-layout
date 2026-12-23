package jobs

import (
	"context"

	"go.uber.org/zap"

	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	auditsvc "github.com/wannanbigpig/gin-layout/internal/service/audit"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
)

// RegisterAll 注册当前版本的全部异步任务。
func RegisterAll(registry queue.Registry) {
	RegisterAllWithDeps(registry, AuditLogHandlerDeps{})
}

// NewRegistry 创建并注册当前版本的全部任务处理器。
func NewRegistry() queue.Registry {
	registry := queue.NewRegistry()
	RegisterAll(registry)
	return registry
}

// RegisterAllWithDeps 注册全部异步任务并支持依赖注入。
func RegisterAllWithDeps(registry queue.Registry, deps AuditLogHandlerDeps) {
	if registry == nil {
		return
	}
	registerAuditLogJob(registry, deps)
	queue.RegisterJSON(registry, TypeExportRequestLog, handleExportRequestLog)
	queue.RegisterJSON(registry, TypeExportFileList, handleExportFileList)
	for _, d := range taskkit.Definitions() {
		if spec, ok := taskkit.Async(d.Code); ok {
			registry.Register(d.Code, spec.Handle)
		}
	}
}

// registerAuditLogJob 将审计日志持久化处理器注册到队列，支持注入具体写入函数。
func registerAuditLogJob(registry queue.Registry, deps AuditLogHandlerDeps) {
	persistFn := deps.Persist
	// 生产入库继承队列任务上下文，超时或取消时由数据库驱动停止等待。
	if persistFn == nil {
		persistFn = auditsvc.PersistAuditLogContext
	}
	queue.RegisterJSON(registry, AuditLogTaskType, func(ctx context.Context, payload AuditLogPayload) error {
		if err := persistFn(ctx, payload.Snapshot); err != nil {
			log.Error("Persist audit log failed",
				zap.String("request_id", payload.Snapshot.RequestID),
				zap.Error(err))
			return err
		}
		return nil
	})
}
