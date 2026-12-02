// 路由元数据快照兼容已部署的 Redis Hash 和空值键。其他业务缓存使用 Cache 的 KV 方法。
package cache

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	// RouteMetadataHash 沿用历史键；独立部署通过 Redis 逻辑库隔离这份快照。
	RouteMetadataHash = "api_info_map"
	// RouteNotFound 表示已确认路由不存在，用于短期缓存未命中结果。
	RouteNotFound = "__NULL__"
	// routeMetadataTTL 限定路由快照及未命中标记的有效期。
	routeMetadataTTL = 30 * time.Second
	// routeMetadataBatch 构建临时快照时每批最多写入的路由数。
	routeMetadataBatch = 500
)

// RouteMetadata 持有一个进程的本地代际，或访问跨实例共享的 Redis 快照。
type RouteMetadata struct {
	local  func() *Cache // 取得本进程的缓存，使用 Redis 快照时为 nil。
	epoch  atomic.Uint64 // 进程内快照版本，刷新时递增以隔离旧回填。
	client *redis.Client // 读写共享路由快照的 Redis 客户端。
}

// NewMemoryRouteMetadata 使用进程内缓存保存按版本隔离的路由条目。
func NewMemoryRouteMetadata(local func() *Cache) *RouteMetadata {
	return &RouteMetadata{local: local}
}

// NewRedisRouteMetadata 使用给定 Redis 客户端读取和发布共享路由快照。
func NewRedisRouteMetadata(client *redis.Client) *RouteMetadata {
	return &RouteMetadata{client: client}
}

// routeGenerationKey 保存 Redis 正式快照的代际标识，回填和发布时据此检查并发更新。
const routeGenerationKey = RouteMetadataHash + ":generation"

// 旧版本的 Hash 没有 TTL。首次接触时补上，正常读写不会延长整份快照寿命。
var readRoute = redis.NewScript(`
local value = redis.call('HGET', KEYS[1], ARGV[1])
if redis.call('PTTL', KEYS[1]) == -1 then redis.call('PEXPIRE', KEYS[1], ARGV[2]) end
if not value then value = redis.call('GET', KEYS[2]) end
return {redis.call('GET', KEYS[3]) or '', value or ''}
`)

// Lookup 同时取得字段与当前代际，回源完成时据此避免覆盖已刷新的快照。
func (r *RouteMetadata) Lookup(ctx context.Context, field string) (value []byte, generation string, err error) {
	if r.local != nil {
		generation = strconv.FormatUint(r.epoch.Load(), 10)
		value, _, err = r.local().Get(ctx, Key("api_info", generation, field))
		return value, generation, err
	}
	if r.client == nil {
		return nil, "", errors.New("redis route cache unavailable")
	}
	values, err := readRoute.Run(ctx, r.client, routeKeys(field), field, routeMetadataTTL.Milliseconds()).StringSlice()
	if err != nil {
		return nil, "", err
	}
	return []byte(values[1]), values[0], nil
}

// routeKeys 按脚本参数顺序返回正式快照、该路由空值标记及版本键。
func routeKeys(field string) []string {
	return []string{RouteMetadataHash, RouteMetadataHash + ":null:" + field, routeGenerationKey}
}

// fillRoute 仅在版本仍匹配时回填路由，已确认不存在的路由使用单独的短期标记。
var fillRoute = redis.NewScript(`
if (redis.call('GET', KEYS[3]) or '') ~= ARGV[1] then return 0 end
if ARGV[3] == ARGV[4] then
	redis.call('HDEL', KEYS[1], ARGV[2])
	redis.call('SET', KEYS[2], ARGV[4], 'PX', ARGV[5])
else
	redis.call('HSET', KEYS[1], ARGV[2], ARGV[3])
	if redis.call('PTTL', KEYS[1]) == -1 then redis.call('PEXPIRE', KEYS[1], ARGV[5]) end
	redis.call('DEL', KEYS[2])
end
return 1
`)

// Fill 始终写入回源开始时的代际。内存旧条目自然到期，Redis 旧回填直接丢弃。
func (r *RouteMetadata) Fill(ctx context.Context, field, generation string, value []byte) error {
	if r.local != nil {
		return r.local().Set(ctx, Key("api_info", generation, field), value, routeMetadataTTL)
	}
	return fillRoute.Run(ctx, r.client, routeKeys(field), generation, field, value, RouteNotFound, routeMetadataTTL.Milliseconds()).Err()
}

// Refresh 在本进程立即淘汰全部旧路由。Redis 驱动从数据库构建并原子发布全量快照。
func (r *RouteMetadata) Refresh(ctx context.Context, load func() (map[string][]byte, error)) (uint64, uint64, error) {
	if r.local != nil {
		r.epoch.Add(1)
		return 0, 0, nil
	}
	if r.client == nil {
		return 0, 0, errors.New("redis route cache unavailable")
	}
	for {
		generation, err := r.client.Get(ctx, routeGenerationKey).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return 0, 0, err
		}
		entries, err := load()
		if err != nil {
			return 0, 0, err
		}
		batches, committed, err := r.replace(ctx, generation, entries)
		if err != nil {
			return 0, 0, err
		}
		if committed {
			return batches, uint64(len(entries)), nil
		}
		// 另一写端已发布新快照，重新读取数据库再尝试。
	}
}

// stageRoutes 分批填充临时 Hash 并设置过期时间，以便构建中断后自动清理。
var stageRoutes = redis.NewScript(`
redis.call('HSET', KEYS[1], unpack(ARGV))
redis.call('EXPIRE', KEYS[1], 60)
return 1
`)

// routeRefreshKey 为一次全量快照构建生成独立的临时键。
func routeRefreshKey(generation string) string { return RouteMetadataHash + ":refresh:" + generation }

// publishRoutes 同时替换正式 Hash、推进代际并清空所有新快照正条目的历史空值标记。
var publishRoutes = redis.NewScript(`
if (redis.call('GET', KEYS[2]) or '') ~= ARGV[1] then
	redis.call('DEL', KEYS[3])
	return 0
end
if tonumber(ARGV[3]) == 0 then
	redis.call('DEL', KEYS[1])
else
	if redis.call('HLEN', KEYS[3]) ~= tonumber(ARGV[3]) then
		return redis.error_reply('incomplete route metadata snapshot')
	end
	redis.call('RENAME', KEYS[3], KEYS[1])
	redis.call('PEXPIRE', KEYS[1], ARGV[4])
end
redis.call('SET', KEYS[2], ARGV[2])
for i = 5, #ARGV do redis.call('DEL', KEYS[1] .. ':null:' .. ARGV[i]) end
return 1
`)

// replace 分批构建临时快照，并在旧版本仍匹配时原子发布，返回批数和发布结果。
func (r *RouteMetadata) replace(ctx context.Context, previous string, entries map[string][]byte) (uint64, bool, error) {
	generation := uuid.NewString()
	shadow := routeRefreshKey(generation)
	publish := []any{previous, generation, len(entries), routeMetadataTTL.Milliseconds()}
	batch := make([]any, 0, 2*routeMetadataBatch)
	batches := uint64(0)
	for field, value := range entries {
		publish = append(publish, field)
		batch = append(batch, field, value)
		if len(batch) == cap(batch) || len(publish) == len(entries)+4 {
			// 进程在交换前退出时也能清理仅写了一部分的临时 Hash。
			if err := stageRoutes.Run(ctx, r.client, []string{shadow}, batch...).Err(); err != nil {
				return 0, false, err
			}
			batch = batch[:0]
			batches++
		}
	}
	keys := []string{RouteMetadataHash, routeGenerationKey, shadow}
	swapped, err := publishRoutes.Run(ctx, r.client, keys, publish...).Int()
	return batches, swapped == 1, err
}
