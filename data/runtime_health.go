package data

import (
	"sync"
	"time"
)

// defaultRuntimeHealthTTL 定义就绪探测结果的默认复用时长。
const defaultRuntimeHealthTTL = 3 * time.Second

// RuntimeHealthStatus 表示依赖最近一次运行时探测结果。
type RuntimeHealthStatus struct {
	// 最近一次依赖探测是否成功。
	Ready bool
	// 最近一次探测的错误，成功时为 nil。
	Error error
	// 此结果的采样时间，用于判断是否超过缓存有效期。
	CheckedAt time.Time
}

// runtimeHealthCache 缓存最近一次依赖探测结果，避免就绪检查频繁访问依赖。
type runtimeHealthCache struct {
	// 同一依赖的探测结果可复用的最长时间。
	ttl time.Duration
	// 避免并发检查重复执行探测。
	mu sync.Mutex
	// 最近缓存的探测状态。
	status RuntimeHealthStatus
}

// newRuntimeHealthCache 创建依赖健康检查缓存，并设置探测结果的有效期。
func newRuntimeHealthCache(ttl time.Duration) *runtimeHealthCache {
	if ttl <= 0 {
		ttl = defaultRuntimeHealthTTL
	}
	return &runtimeHealthCache{ttl: ttl}
}

// Check 返回有效期内的健康状态，缓存过期时执行探测并记录结果。
func (c *runtimeHealthCache) Check(probe func() error) RuntimeHealthStatus {
	now := time.Now()

	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.status.CheckedAt.IsZero() && now.Sub(c.status.CheckedAt) < c.ttl {
		return c.status
	}

	err := probe()
	c.status = RuntimeHealthStatus{
		Ready:     err == nil,
		Error:     err,
		CheckedAt: now,
	}
	return c.status
}

// SeedReady 将依赖标记为当前可用，使刚建立的连接可以复用该健康状态。
func (c *runtimeHealthCache) SeedReady() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = RuntimeHealthStatus{
		Ready:     true,
		CheckedAt: time.Now(),
	}
}

// Reset 清空健康状态缓存，使下次检查重新探测。
func (c *runtimeHealthCache) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = RuntimeHealthStatus{}
}
