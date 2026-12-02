// Package cache 为可回源的业务数据提供进程内缓存和 Redis 共享缓存。
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/data"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/redisutil"
)

// Store 区分缓存未命中和读取失败。写入时 TTL 为零表示不按时间过期。
type Store interface {
	// Get 读取缓存，布尔值表示键是否命中。
	Get(context.Context, string) ([]byte, bool, error)
	// Set 写入字节数据，TTL 为零时不按时间过期。
	Set(context.Context, string, []byte, time.Duration) error
	// Delete 删除指定的键。
	Delete(context.Context, ...string) error
	// DeletePrefix 删除以给定非空前缀开头的键。
	DeletePrefix(context.Context, string) error
}

// Cache 封装缓存存储，并在同一进程内合并相同键的回源请求。
type Cache struct {
	Store                    // 处理读写及删除的内存或 Redis 存储。
	loads singleflight.Group // 按键合并并发回源，等待者共享该次加载结果。
}

var (
	// localCache 进程内共用的有容量上限的内存缓存。
	localCache = NewMemory(4096)
	// sharedCache 使用当前 Redis 客户端的共享业务缓存。
	sharedCache = NewRedis(data.RedisInitializedClient)
	// errTTL 表示调用方给出的缓存有效期小于零。
	errTTL = errors.New("cache TTL cannot be negative")
	// errPrefix 表示前缀为空，拒绝执行可能清空所有键的操作。
	errPrefix = errors.New("cache key prefix cannot be empty")
)

// Default 返回当前配置选用的进程内缓存或共享 Redis 缓存。
func Default() *Cache {
	if cfg := config.GetConfig(); cfg != nil && cfg.Cache.Driver == autoload.CacheDriverRedis {
		return sharedCache
	}
	return localCache
}

// Key 按部署隔离业务缓存键，分别转义各段以保留键的边界。
func Key(parts ...string) string {
	escaped := make([]string, len(parts))
	for i, part := range parts {
		escaped[i] = url.QueryEscape(part)
	}
	return redisutil.Channel("cache:" + strings.Join(escaped, ":"))
}

// GetOrLoad 读取缓存，未命中时合并回源并缓存可序列化的成功结果，同一个键须使用同一结果类型。
func GetOrLoad[T any](ctx context.Context, store *Cache, key string, ttl time.Duration, load func(context.Context) (T, error)) (T, error) {
	var zero T
	if ttl < 0 {
		return zero, errTTL
	}
	var hit T
	raw, found, readErr := store.Get(ctx, key)
	if readErr == nil && found {
		if readErr = json.Unmarshal(raw, &hit); readErr == nil {
			return hit, nil
		}
	}
	if readErr != nil && ctx.Err() == nil {
		log.Warn("读取业务缓存失败", zap.Error(readErr))
	}
	type loaded struct {
		value T      // 加载成功时返回给发起回源调用的一份结果。
		json  []byte // 用于缓存并为并发等待者还原独立副本的 JSON。
	}
	for ctx.Err() == nil {
		result, err, shared := store.loads.Do(key, func() (any, error) {
			// 首次未命中到加入合并请求之间，其他请求可能已经完成回填。
			if readErr == nil {
				fresh, ok, err := store.Get(ctx, key)
				var cached T
				if err == nil && ok && json.Unmarshal(fresh, &cached) == nil {
					return loaded{value: cached, json: fresh}, nil
				}
			}
			value, err := load(ctx)
			if err != nil {
				if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
					return nil, errCallerCanceled
				}
				return nil, err
			}
			raw, err := json.Marshal(value)
			if err == nil {
				err = store.Set(ctx, key, raw, ttl)
			}
			if err != nil && ctx.Err() == nil {
				log.Warn("写入业务缓存失败", zap.Error(err))
			}
			return loaded{value: value, json: raw}, nil
		})
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		if err == errCallerCanceled {
			continue // 发起回源的请求已取消，仍有效的等待者可重新发起查询。
		}
		if err != nil {
			return zero, err
		}
		item, ok := result.(loaded)
		if !ok {
			return zero, errors.New("incompatible result types for shared cache key")
		}
		// 等待者可能修改返回的切片或映射，用序列化结果还原各自的副本。
		if shared && item.json != nil {
			var copy T
			if err := json.Unmarshal(item.json, &copy); err == nil {
				return copy, nil
			}
		}
		return item.value, nil
	}
	return zero, ctx.Err()
}

// errCallerCanceled 标记执行回源的请求已取消，仍有效的等待者可以重新加载。
var errCallerCanceled = errors.New("cache loader request canceled")

// NewRedis 通过提供的函数取得当前 Redis 客户端，连接热切换后继续使用新客户端。
func NewRedis(client func() *redis.Client) *Cache {
	return &Cache{Store: redisStore{client: client}}
}
