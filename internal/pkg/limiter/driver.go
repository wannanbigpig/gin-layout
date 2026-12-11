package limiter

import (
	"context"
)

const (
	// DriverMemory 选择当前进程内的限流计数器。
	DriverMemory = "memory"
	// DriverRedis 选择由 Redis 共享的限流计数器。
	DriverRedis = "redis"
)

// Driver 定义通用速率限制驱动接口。
type Driver interface {
	// Allow 判定指定 key 是否允许消耗 1 个令牌。
	Allow(ctx context.Context, key string, rps float64, burst int) (bool, error)
}
