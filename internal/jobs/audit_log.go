package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	auditsvc "github.com/wannanbigpig/gin-layout/internal/service/audit"
)

const (
	// 标识异步持久化审计快照的任务类型。
	AuditLogTaskType = "audit:request_log.write"
	// 承载审计日志写入任务的逻辑队列。
	AuditQueueName = "audit"

	// request 表示常规请求审计。
	AuditLogKindRequest = "request"
	// panic 表示发生 panic 的请求审计。
	AuditLogKindPanic = "panic"
)

// AuditLogHandlerDeps 描述审计日志任务处理器可注入依赖。
type AuditLogHandlerDeps struct {
	// 将审计快照持久化的函数，未注入时使用默认实现。
	Persist func(ctx context.Context, snapshot *auditsvc.AuditLogSnapshot) error
}

// AuditLogPayload 表示异步审计日志任务 payload。
type AuditLogPayload struct {
	// 审计任务来源，request=请求审计，panic=异常恢复审计。
	Kind string `json:"kind"`
	// 请求结束时采集的审计快照。
	Snapshot *auditsvc.AuditLogSnapshot `json:"snapshot"`
}

// NewAuditLogPayload 创建审计日志 payload。
func NewAuditLogPayload(kind string, snapshot *auditsvc.AuditLogSnapshot) (AuditLogPayload, error) {
	payload := AuditLogPayload{
		Kind:     kind,
		Snapshot: snapshot,
	}
	if err := payload.Validate(); err != nil {
		return AuditLogPayload{}, err
	}
	return payload, nil
}

// Validate 校验 payload 是否满足最小要求。
func (p AuditLogPayload) Validate() error {
	if p.Kind != AuditLogKindRequest && p.Kind != AuditLogKindPanic {
		return fmt.Errorf("invalid audit log kind %q", p.Kind)
	}
	if p.Snapshot == nil || p.Snapshot.RequestID == "" {
		return fmt.Errorf("audit log snapshot is invalid")
	}
	return nil
}

// EnqueueAuditLog 发布异步审计日志任务。
func EnqueueAuditLog(ctx context.Context, kind string, snapshot *auditsvc.AuditLogSnapshot) error {
	payload, err := NewAuditLogPayload(kind, snapshot)
	if err != nil {
		return err
	}
	_, err = queue.PublishJSON(ctx, AuditLogTaskType, AuditQueueName, payload, auditLogOptions()...)
	return err
}

// auditLogOptions 根据队列配置设置审计日志任务的重试次数和执行超时。
func auditLogOptions() []queue.JobOption {
	cfg := config.GetConfig()
	maxRetry := 3
	timeout := 10 * time.Second
	if cfg != nil {
		if cfg.Queue.AuditMaxRetry > 0 {
			maxRetry = cfg.Queue.AuditMaxRetry
		}
		if cfg.Queue.AuditTimeoutSeconds > 0 {
			timeout = time.Duration(cfg.Queue.AuditTimeoutSeconds) * time.Second
		}
	}
	return []queue.JobOption{
		queue.WithMaxRetry(maxRetry),
		queue.WithTimeout(timeout),
	}
}
