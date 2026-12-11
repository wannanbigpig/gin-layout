package taskcenter

import (
	"context"
	"errors"
	"time"

	"uuid"

	"github.com/redis/go-redis/v9"
)

var (
	// ErrTaskLockHeld 表示该任务编码对应的分布式锁已被占用。
	ErrTaskLockHeld = errors.New("task lock already held by another instance")
	// ErrTaskLockRedisDown 表示 Redis 加锁失败，高风险任务无法取得执行锁。
	ErrTaskLockRedisDown = errors.New("redis unavailable, cannot acquire task lock for high-risk task")
)

const (
	// taskLockPrefix 是任务中心分布式互斥锁的 Redis 键前缀。
	taskLockPrefix = "go-layout:task-lock:"
	// taskLockTTL 限定单次任务操作持有 Redis 锁的有效期。
	taskLockTTL = 30 * time.Minute
)

// TaskLock 分布式锁，用于保护高风险任务的跨实例互斥执行。
type TaskLock struct {
	client *redis.Client // 创建和释放任务锁使用的 Redis 客户端
	key    string        // 本次操作所持有的 Redis 锁键
	token  string        // 此次加锁的持有者标识，解锁时须与 Redis 中保存的值一致
}

// NewTaskLock 创建任务分布式锁。
func NewTaskLock(client *redis.Client, taskCode string) *TaskLock {
	return &TaskLock{
		client: client,
		key:    taskLockPrefix + taskCode,
		token:  uuid.New().String(),
	}
}

// Acquire 获取锁。Redis 不可用时返回 ErrTaskLockRedisDown。
func (l *TaskLock) Acquire(ctx context.Context) error {
	ok, err := l.client.SetNX(ctx, l.key, l.token, taskLockTTL).Result()
	if err != nil {
		return ErrTaskLockRedisDown
	}
	if !ok {
		return ErrTaskLockHeld
	}
	return nil
}

// Release 释放锁，仅当持有者匹配时，并将 Redis 异常返回给调用方记录。
func (l *TaskLock) Release(ctx context.Context) error {
	script := redis.NewScript(`
		if redis.call("get", KEYS[1]) == ARGV[1] then
			return redis.call("del", KEYS[1])
		end
		return 0
	`)
	return script.Run(ctx, l.client, []string{l.key}, l.token).Err()
}
