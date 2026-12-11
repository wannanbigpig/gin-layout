package tests

import (
	"net"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/internal/pkg/limiter"
)

// TestPrepareTestRedisIsolatesRateLimitCounters 验证相同身份在两个测试实例中拥有独立额度。
func TestPrepareTestRedisIsolatesRateLimitCounters(t *testing.T) {
	first := &config.Conf{
		Redis: autoload.RedisConfig{Enable: true, Host: "original.invalid", Port: "6379", Password: "unused", Database: 2},
		Queue: autoload.QueueConfig{Enable: true, UseDefaultRedis: true},
	}
	second := config.CloneConf(first)
	for _, cfg := range []*config.Conf{first, second} {
		cleanup, err := prepareTestRedis(cfg)
		require.NoError(t, err)
		t.Cleanup(cleanup)
		require.Empty(t, cfg.Redis.Password)
		require.Equal(t, 2, cfg.Redis.Database)
		require.Equal(t, cfg.Redis.Port, cfg.QueueBroker().Port)
	}
	require.NotEqual(t, first.Redis.Port, second.Redis.Port)

	newClient := func(cfg *config.Conf) *redis.Client {
		client := redis.NewClient(&redis.Options{Addr: net.JoinHostPort(cfg.Redis.Host, cfg.Redis.Port), DB: cfg.Redis.Database})
		t.Cleanup(func() { require.NoError(t, client.Close()) })
		return client
	}
	firstClient, secondClient := newClient(first), newClient(second)
	check := func(client *redis.Client) time.Duration {
		t.Helper()
		result, err := limiter.AllowRedisWindow(t.Context(), client, "same-identity", 1, time.Minute)
		require.NoError(t, err)
		return result.RetryAfter
	}
	require.Zero(t, check(firstClient))
	require.Positive(t, check(firstClient))
	require.Zero(t, check(secondClient))
}

// TestPrepareTestRedisRedirectsDedicatedQueue 验证独立队列使用临时 Redis，即使全局 Redis 未启用。
func TestPrepareTestRedisRedirectsDedicatedQueue(t *testing.T) {
	cfg := &config.Conf{
		Queue: autoload.QueueConfig{
			Enable: true,
			Redis:  autoload.QueueRedisConfig{Host: "original.invalid", Port: "6379", Password: "unused", Database: 3},
		},
	}
	cleanup, err := prepareTestRedis(cfg)
	require.NoError(t, err)
	t.Cleanup(cleanup)
	require.False(t, cfg.Redis.Enable)
	broker := cfg.QueueBroker()
	require.NotEqual(t, "original.invalid", broker.Host)
	require.Empty(t, broker.Password)
	require.Equal(t, 3, broker.Database)

	opts := asynq.RedisClientOpt{Addr: net.JoinHostPort(broker.Host, broker.Port), DB: broker.Database}
	client := asynq.NewClient(opts)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	task, err := client.EnqueueContext(t.Context(), asynq.NewTask("test:redis-fixture", nil))
	require.NoError(t, err)
	inspector := asynq.NewInspector(opts)
	t.Cleanup(func() { require.NoError(t, inspector.Close()) })
	queued, err := inspector.GetTaskInfo(task.Queue, task.ID)
	require.NoError(t, err)
	require.Equal(t, task.Type, queued.Type)
}
