package limiter

import (
	"context"
	"strings"
	"sync"

	"github.com/redis/go-redis/v9"
)

// Manager 管理运行时的 Limiter Driver，支持配置热更时原子切换。
type Manager struct {
	mu           sync.RWMutex         // 保护限流驱动及 Redis 客户端来源的切换
	driverType   string               // memory=进程内限流，redis=跨实例共享限流
	activeDriver Driver               // 当前处理限流判断的驱动
	memoryDriver *MemoryDriver        // 切换回内存模式时复用的驱动
	redisClient  func() redis.Cmdable // 重建 Redis 限流驱动时取得客户端
}

var (
	// defaultManager 全进程共享的限流管理器，初始使用内存驱动。
	defaultManager *Manager
	// defaultManagerOnce 保证并发首次调用 DefaultManager 时只创建一个管理器。
	defaultManagerOnce sync.Once
)

// DefaultManager 获取全局限流管理器单例。
func DefaultManager() *Manager {
	defaultManagerOnce.Do(func() {
		mem := NewMemoryDriver()
		defaultManager = &Manager{
			driverType:   DriverMemory,
			activeDriver: mem,
			memoryDriver: mem,
		}
	})
	return defaultManager
}

// SetRedisClientProvider 注入 Redis 客户端获取函数。
func (m *Manager) SetRedisClientProvider(provider func() redis.Cmdable) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.redisClient = provider
	if m.driverType == DriverRedis {
		var client redis.Cmdable
		if provider != nil {
			client = provider()
		}
		m.activeDriver = NewRedisDriver(client)
	}
}

// SwitchDriver 动态切换限流驱动（如从 memory 切换到 redis）。
func (m *Manager) SwitchDriver(driverType string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	driverType = strings.ToLower(strings.TrimSpace(driverType))
	if driverType == m.driverType && m.activeDriver != nil {
		return
	}

	if driverType == DriverRedis {
		var client redis.Cmdable
		if m.redisClient != nil {
			client = m.redisClient()
		}
		m.activeDriver = NewRedisDriver(client)
		m.driverType = DriverRedis
		return
	}

	// 默认回退为 memory
	if m.memoryDriver == nil {
		m.memoryDriver = NewMemoryDriver()
	}
	m.activeDriver = m.memoryDriver
	m.driverType = DriverMemory
}

// Allow 代理调用当前生效的 Driver。
func (m *Manager) Allow(ctx context.Context, key string, rps float64, burst int) (bool, error) {
	m.mu.RLock()
	driver := m.activeDriver
	m.mu.RUnlock()

	if driver == nil {
		return true, nil
	}
	return driver.Allow(ctx, key, rps, burst)
}

// CurrentDriverType 返回当前驱动标识。
func (m *Manager) CurrentDriverType() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.driverType
}
