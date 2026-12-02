package cache

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/wannanbigpig/gin-layout/data"
)

// redisStore 使用当前 Redis 连接读写共享缓存。
type redisStore struct {
	client func() *redis.Client // 每次操作时取得当前客户端，以跟随连接热切换。
}

// Get 读取缓存，键不存在时返回未命中，连接故障时返回错误。
func (s redisStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	client := s.client()
	if client == nil {
		return nil, false, data.ErrRedisUnavailable
	}
	value, err := client.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	return value, err == nil, err
}

// Set 写入共享缓存并指定有效期，零值表示不设置过期时间。
func (s redisStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl < 0 {
		return errTTL
	}
	client := s.client()
	if client == nil {
		return data.ErrRedisUnavailable
	}
	return client.Set(ctx, key, value, ttl).Err()
}

// Delete 批量删除指定键，键列表为空时直接返回。
func (s redisStore) Delete(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	client := s.client()
	if client == nil {
		return data.ErrRedisUnavailable
	}
	return client.Del(ctx, keys...).Err()
}

// escapePattern 转义 Redis 匹配模式中的特殊字符，让前缀按字面值匹配。
var escapePattern = strings.NewReplacer("\\", "\\\\", "*", "\\*", "?", "\\?", "[", "\\[")

// DeletePrefix 分批扫描并删除具有指定非空前缀的键。
func (s redisStore) DeletePrefix(ctx context.Context, prefix string) error {
	if prefix == "" {
		return errPrefix
	}
	client := s.client()
	if client == nil {
		return data.ErrRedisUnavailable
	}
	pattern := escapePattern.Replace(prefix) + "*"
	var cursor uint64
	for {
		keys, next, err := client.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			return err
		}
		if len(keys) > 0 {
			if err := client.Del(ctx, keys...).Err(); err != nil {
				return err
			}
		}
		if next == 0 {
			return nil
		}
		cursor = next
	}
}
