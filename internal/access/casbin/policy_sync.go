package casbinx

import (
	"context"
	"sync"
	"time"
	"uuid"

	"github.com/redis/go-redis/v9"
	"github.com/wannanbigpig/gin-layout/data"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/redisutil"
	"go.uber.org/zap"
)

// policyReconcileInterval 是各实例主动核对权限策略状态的周期。
const policyReconcileInterval = 30 * time.Second

// policySubscriptionRefreshInterval 是检查策略变更订阅连接是否需要更新的间隔。
const policySubscriptionRefreshInterval = time.Second

// policySyncSource 标识当前进程发布的策略变更，让订阅端跳过自己的通知。
var policySyncSource = uuid.New().String()

// policySyncState 保存策略同步协程的取消函数和退出信号，协调启动与停止。
var policySyncState struct {
	sync.Mutex                    // 保护同步协程的启动、停止和退出信号。
	cancel     context.CancelFunc // 通知正在运行的订阅协程停止。
	done       chan struct{}      // 协程退出后关闭，以便停止流程等待资源释放。
}

// StartPolicySync 启动单个 API 进程的策略订阅；定时读数据库弥补通知丢失。
func StartPolicySync() {
	policySyncState.Lock()
	defer policySyncState.Unlock()
	if policySyncState.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	policySyncState.cancel, policySyncState.done = cancel, done
	go func() {
		defer close(done)
		messages := watchPolicyChanges(ctx, data.RedisClient, policySubscriptionRefreshInterval)
		reconcilePolicy(ctx, messages, policyReconcileInterval, func() error {
			enforcer, err := GetEnforcer()
			if err != nil {
				return err
			}
			return enforcer.reloadPolicy()
		})
	}()
}

// watchPolicyChanges 订阅其他实例的策略变更并合并积压通知，定期跟随 Redis 连接变化重建订阅。
func watchPolicyChanges(ctx context.Context, clientProvider func() *redis.Client, refreshInterval time.Duration) <-chan *redis.Message {
	events := make(chan *redis.Message, 1)
	go func() {
		defer close(events)
		ticker := time.NewTicker(refreshInterval)
		defer ticker.Stop()
		var subscription redisutil.DynamicSubscription
		defer subscription.Close()
		messages := subscription.Refresh(ctx, clientProvider(), redisutil.Channel("casbin:policy:changed"))
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				messages = subscription.Refresh(ctx, clientProvider(), redisutil.Channel("casbin:policy:changed"))
			case message, open := <-messages:
				if !open {
					subscription.Reset()
					messages = nil
					continue
				}
				if message == nil || message.Payload == policySyncSource {
					continue
				}
				// 策略通知只表达“需要重新加载”，积压时合并重复事件即可。
				select {
				case events <- message:
				default:
				}
			}
		}
	}()
	return events
}

// reconcilePolicy 启动时立即加载策略，随后由变更通知或定时器触发重载。
func reconcilePolicy(ctx context.Context, messages <-chan *redis.Message, interval time.Duration, reload func() error) {
	reconcile := func() {
		if err := reload(); err != nil && log.Logger != nil {
			log.Logger.Warn("权限策略回源失败，暂时拒绝权限判定并等待重试", zap.Error(err))
		}
	}
	reconcile()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reconcile()
		case message, open := <-messages:
			if !open {
				messages = nil
				continue
			}
			if message != nil && message.Payload != policySyncSource {
				reconcile()
			}
		}
	}
}

// notifyPolicyChanged 通过 Redis 广播本实例的策略变更，提示其他实例重新加载。
func notifyPolicyChanged() {
	client := data.RedisClient()
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.Publish(ctx, redisutil.Channel("casbin:policy:changed"), policySyncSource).Err(); err != nil && log.Logger != nil {
		log.Logger.Warn("权限策略通知失败，其他实例将定时回源", zap.Error(err))
	}
}

// StopPolicySync 取消策略同步并在指定时间内等待后台任务退出。
func StopPolicySync(timeout time.Duration) {
	policySyncState.Lock()
	cancel, done := policySyncState.cancel, policySyncState.done
	policySyncState.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		policySyncState.Lock()
		if policySyncState.done == done {
			policySyncState.cancel, policySyncState.done = nil, nil
		}
		policySyncState.Unlock()
	case <-timer.C:
		if log.Logger != nil {
			log.Logger.Warn("等待权限策略同步停止超时")
		}
	}
}
