package sys_config

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/redis/go-redis/v9"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/redisutil"
	"go.uber.org/zap"
)

const (
	// sysConfigCacheSyncChannel 是系统配置刷新通知的 Redis 频道。
	sysConfigCacheSyncChannel = "sys_config:cache:refresh"
	// sysConfigCacheSyncTimeout 限制发布系统配置缓存刷新通知的耗时。
	sysConfigCacheSyncTimeout = 3 * time.Second
	// sysConfigSubscriptionRefresh 是检查配置订阅连接是否需要更新的间隔。
	sysConfigSubscriptionRefresh = time.Second
)

// sysConfigCacheSyncPayload 标记系统配置缓存刷新通知的发布实例及时间。
type sysConfigCacheSyncPayload struct {
	Source    string `json:"source"`    // 发布变更的实例标识，同一实例可据此跳过回送事件
	Timestamp int64  `json:"timestamp"` // 发布变更的 Unix 秒时间戳
}

var (
	// sysConfigCacheSyncSourceID 标识本进程发出的配置刷新通知，订阅端用它跳过自己发布的消息。
	sysConfigCacheSyncSourceID = uuid.New().String()
	// sysConfigReconcileInterval 指定配置订阅者定期重新从数据库加载的间隔，以补偿错过的刷新通知。
	sysConfigReconcileInterval = 30 * time.Second
	// reloadSysConfigCache 从数据库刷新本机配置缓存，供订阅通知及定时校准调用。
	reloadSysConfigCache func() error
	// sysConfigSubscriberState 保存配置缓存订阅协程的启动状态、取消函数和退出信号。
	sysConfigSubscriberState = struct {
		mu      sync.Mutex         // 保护配置同步协程的启停状态
		started bool               // 配置同步协程是否已启动
		cancel  context.CancelFunc // 通知配置同步协程退出
		done    chan struct{}      // 配置同步协程退出时关闭的信号
	}{}
)

// init 注册订阅器使用的本地配置刷新函数，刷新时避免再次广播。
func init() {
	reloadSysConfigCache = func() error { return NewSysConfigService().refreshCache(false) }
}

// notifySysConfigCacheRefreshed 在本地配置刷新后通过 Redis 通知其他实例更新缓存。
func notifySysConfigCacheRefreshed() {
	ensureSysConfigCacheSyncSubscriber()

	cfg := config.GetConfig()
	if cfg == nil || !cfg.Redis.Enable {
		return
	}
	client := data.RedisClient()
	if client == nil {
		return
	}

	payload, err := json.Marshal(sysConfigCacheSyncPayload{
		Source:    sysConfigCacheSyncSourceID,
		Timestamp: time.Now().Unix(),
	})
	if err != nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), sysConfigCacheSyncTimeout)
	defer cancel()
	if err := client.Publish(ctx, redisutil.Channel(sysConfigCacheSyncChannel), payload).Err(); err != nil && log.Logger != nil {
		log.Logger.Warn("发布系统参数缓存刷新通知失败", zap.Error(err))
	}
}

// ensureSysConfigCacheSyncSubscriber 确保当前进程只启动一个系统配置缓存同步协程。
func ensureSysConfigCacheSyncSubscriber() {
	sysConfigSubscriberState.mu.Lock()
	if sysConfigSubscriberState.started {
		sysConfigSubscriberState.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	sysConfigSubscriberState.started = true
	sysConfigSubscriberState.cancel = cancel
	sysConfigSubscriberState.done = make(chan struct{})
	sysConfigSubscriberState.mu.Unlock()

	go runSysConfigCacheSyncSubscriber(ctx)
}

// StopSysConfigCacheSyncSubscriber 取消系统配置缓存订阅，并在给定超时内等待协程结束。
func StopSysConfigCacheSyncSubscriber(timeout time.Duration) {
	sysConfigSubscriberState.mu.Lock()
	cancel := sysConfigSubscriberState.cancel
	done := sysConfigSubscriberState.done
	sysConfigSubscriberState.mu.Unlock()

	if cancel == nil || done == nil {
		return
	}
	cancel()
	if timeout <= 0 {
		<-done
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		if log.Logger != nil {
			log.Logger.Warn("系统参数缓存刷新订阅退出超时", zap.Duration("timeout", timeout))
		}
	}
}

// runSysConfigCacheSyncSubscriber 使用应用的 Redis 连接及默认间隔运行配置缓存同步。
func runSysConfigCacheSyncSubscriber(ctx context.Context) {
	runSysConfigCacheSyncSubscriberWithSource(ctx, data.RedisClient, sysConfigSubscriptionRefresh, sysConfigReconcileInterval)
}

// runSysConfigCacheSyncSubscriberWithSource 管理配置同步协程的生命周期，并用指定连接来源和间隔执行同步。
func runSysConfigCacheSyncSubscriberWithSource(ctx context.Context, clientProvider func() *redis.Client, subscriptionRefreshInterval, reconcileInterval time.Duration) {
	defer func() {
		sysConfigSubscriberState.mu.Lock()
		done := sysConfigSubscriberState.done
		sysConfigSubscriberState.started = false
		sysConfigSubscriberState.cancel = nil
		sysConfigSubscriberState.done = nil
		sysConfigSubscriberState.mu.Unlock()
		if done != nil {
			close(done)
		}
	}()

	reconcileSysConfigCache(ctx, clientProvider, subscriptionRefreshInterval, reconcileInterval)
}

// reconcileSysConfigCache 监听其他实例的刷新通知，并通过初次及周期性回源弥补漏收的通知。
func reconcileSysConfigCache(ctx context.Context, clientProvider func() *redis.Client, subscriptionRefreshInterval, reconcileInterval time.Duration) {
	// Pub/Sub 是至多一次投递；首次订阅和定时回源弥补断线或刷新失败期间丢失的通知。
	refresh := func() {
		if err := reloadSysConfigCache(); err != nil && log.Logger != nil {
			log.Logger.Warn("系统参数缓存回源刷新失败，将定时重试", zap.Error(err))
		}
	}
	refresh()
	ticker := time.NewTicker(reconcileInterval)
	defer ticker.Stop()
	subscriptionTicker := time.NewTicker(subscriptionRefreshInterval)
	defer subscriptionTicker.Stop()
	var subscription redisutil.DynamicSubscription
	defer subscription.Close()
	messages := subscription.Refresh(ctx, clientProvider(), redisutil.Channel(sysConfigCacheSyncChannel))
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refresh()
		case <-subscriptionTicker.C:
			messages = subscription.Refresh(ctx, clientProvider(), redisutil.Channel(sysConfigCacheSyncChannel))
		case message, open := <-messages:
			if !open {
				subscription.Reset()
				messages = nil
				continue
			}
			payload, ok := decodeSysConfigCacheSyncPayload(message.Payload)
			if ok && payload.Source != sysConfigCacheSyncSourceID {
				refresh()
			}
		}
	}
}

// decodeSysConfigCacheSyncPayload 从 Redis 消息载荷解析系统配置刷新通知。
func decodeSysConfigCacheSyncPayload(raw string) (sysConfigCacheSyncPayload, bool) {
	payload := sysConfigCacheSyncPayload{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return payload, true
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return payload, false
	}
	return payload, true
}
