package data

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	c "github.com/wannanbigpig/gin-layout/config"
)

var (
	// redisConnection 管理进程共享的 Redis 客户端、建连失败冷却和就绪探测。
	redisConnection = connectionState[redis.Client]{health: newRuntimeHealthCache(defaultRuntimeHealthTTL)}
	// openRedisFunc 为初始化和配置重载创建并探测 Redis 客户端，测试可替换此函数。
	openRedisFunc = openRedis
	// 同一连接池上，超时后仍在等待 socket 的 PING 只保留一个。
	redisPings sync.Map // map[*redis.Client]*redisPingResult
)

// redisProbeTimeout 为 Redis 就绪探测设置超时。
const redisProbeTimeout = 2 * time.Second

// redisRuntimeProbe 在探测超时内向 Redis 发送 PING，返回连接探测错误。
var redisRuntimeProbe = func(client *redis.Client) error {
	return pingRedis(client, redisProbeTimeout)
}

// NewRedisReadinessProbe 使用指定连接池进行有时限的探测，同一客户端短期复用结果。
func NewRedisReadinessProbe(client *redis.Client) func() error {
	cache := newRuntimeHealthCache(defaultRuntimeHealthTTL)
	probe := func() error { return pingRedis(client, redisProbeTimeout) }
	return func() error { return cache.Check(probe).Error }
}

// redisPingResult 供同一客户端的并发探针等待正在执行的 PING 并共享结果。
type redisPingResult struct {
	done chan struct{} // 本次 PING 完成时关闭，唤醒等待者。
	err  error         // PING 返回的错误，收到完成通知后才可读取。
}

// pingRedis 按客户端合并并发 PING，每个调用最多等待自己的超时时长。
func pingRedis(client *redis.Client, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	result := &redisPingResult{done: make(chan struct{})}
	if pending, loaded := redisPings.LoadOrStore(client, result); loaded {
		result = pending.(*redisPingResult)
	} else {
		go func() {
			probe := client
			opts := client.Options()
			// WithTimeout 会同时改写两向超时。只有两侧都能收紧时才用副本，
			// 避免把短写超时错误地用作读超时，或延长已配置的短超时。
			if (opts.ReadTimeout <= 0 || opts.ReadTimeout >= timeout) &&
				(opts.WriteTimeout <= 0 || opts.WriteTimeout >= timeout) {
				probe = client.WithTimeout(timeout)
			}
			result.err = probe.Ping(ctx).Err()
			if ctx.Err() != nil {
				result.err = ctx.Err()
			}
			redisPings.Delete(client)
			close(result.done)
		}()
	}

	select {
	case <-result.done:
		return result.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ensureRedisInitialized 在需要时初始化共享 Redis 客户端，并返回初始化错误。
func ensureRedisInitialized(cfg *c.Conf) error {
	_, err := redisConnection.getOrOpen(cfg, openRedisFunc)
	return err
}

// reloadRedis 按新配置重建或停用 Redis 客户端并更新运行状态。
func reloadRedis(cfg *c.Conf) error {
	redisConnection.mu.Lock()
	defer redisConnection.mu.Unlock()

	next, err := openRedisFunc(cfg)
	if err != nil {
		return err
	}
	old := currentRedis()
	redisConnection.publishLocked(next, cfg == nil || !cfg.Redis.Enable)
	if old != nil {
		_ = old.Close()
	}
	return nil
}

// openRedis 按配置创建 Redis 客户端并检查连接。
func openRedis(cfg *c.Conf) (*redis.Client, error) {
	if cfg == nil || !cfg.Redis.Enable {
		return nil, nil
	}
	opts := &redis.Options{
		Addr:            cfg.Redis.Host + ":" + cfg.Redis.Port,
		Password:        cfg.Redis.Password,
		DB:              cfg.Redis.Database,
		PoolSize:        cfg.Redis.PoolSize,
		MinIdleConns:    cfg.Redis.MinIdleConns,
		ConnMaxLifetime: cfg.Redis.ConnMaxLifetime,
		ConnMaxIdleTime: cfg.Redis.ConnMaxIdle,
		ReadTimeout:     cfg.Redis.ReadTimeout,
		WriteTimeout:    cfg.Redis.WriteTimeout,
		// 事务内的缓存探测需要让命令上下文的截止时间约束 socket 读写。
		ContextTimeoutEnabled: true,
	}

	client := redis.NewClient(opts)

	if err := pingRedis(client, 5*time.Second); err != nil {
		_ = client.Close()
		return nil, err
	}
	return client, nil
}

// RedisClient 返回共享 Redis 客户端，初始化失败时返回 nil。
func RedisClient() *redis.Client {
	client, _ := redisConnection.getOrOpen(c.GetConfig(), openRedisFunc)
	return client
}

// RedisInitializedClient 只读取已发布的客户端，避免请求处理过程中触发建连。
func RedisInitializedClient() *redis.Client {
	return currentRedis()
}

// RedisInitializedReady 检查已发布客户端的就绪状态，短时间内复用探测结果。
func RedisInitializedReady() bool {
	client := RedisInitializedClient()
	if client == nil {
		return false
	}
	return redisConnection.health.Check(func() error { return redisRuntimeProbe(client) }).Ready
}

// GetRedisInitError 返回 Redis 初始化错误，供外部检查
func GetRedisInitError() error {
	return redisConnection.current().initErr
}

// RedisRuntimeStatus 返回带缓存的 Redis 运行时健康探测结果。
func RedisRuntimeStatus() RuntimeHealthStatus {
	client, err := redisConnection.getOrOpen(c.GetConfig(), openRedisFunc)
	if client == nil {
		if err == nil {
			err = ErrRedisUnavailable
		}
		return RuntimeHealthStatus{Error: err, CheckedAt: time.Now()}
	}
	return redisConnection.health.Check(func() error {
		return redisRuntimeProbe(client)
	})
}

// RedisReady 判断 Redis 当前是否可用。
func RedisReady() bool {
	return RedisRuntimeStatus().Ready
}

// ReloadRedis 重新加载 Redis 客户端。
func ReloadRedis(cfg *c.Conf) error {
	return reloadRedis(cfg)
}

// CloseRedis 关闭当前 Redis 客户端。
func CloseRedis() error {
	redisConnection.mu.Lock()
	defer redisConnection.mu.Unlock()

	current := currentRedis()
	redisConnection.publishLocked(nil, false)
	if current == nil {
		return nil
	}
	return current.Close()
}

// currentRedis 读取当前发布的 Redis 客户端。
func currentRedis() *redis.Client {
	return redisConnection.current().conn
}

// ErrRedisUnavailable 表示 Redis 客户端当前不可用。
var ErrRedisUnavailable = errors.New("redis client is unavailable")
