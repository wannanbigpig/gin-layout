package limiter

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/redis/go-redis/v9"
)

// redisWindowScript 原子扣减额度，返回剩余次数、额度恢复时间戳和拒绝等待时长，时间以微秒计。
var redisWindowScript = redis.NewScript(`
redis.replicate_commands()
local key = KEYS[1]
local limit = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local clock = redis.call("TIME")
local now = tonumber(clock[1]) * 1000000 + tonumber(clock[2])
local cutoff = string.format("%.0f", now - window)
redis.call("ZREMRANGEBYSCORE", key, "-inf", cutoff)

local count = redis.call("ZCARD", key)
if count >= limit then
    local rank = count - limit
    local oldest = redis.call("ZRANGE", key, rank, rank, "WITHSCORES")
    local resetAt = tonumber(oldest[2]) + window
    return {0, resetAt, resetAt - now}
end

local resetAt = now + window
if count > 0 then
    local oldest = redis.call("ZRANGE", key, 0, 0, "WITHSCORES")
    resetAt = tonumber(oldest[2]) + window
end
-- 同一微秒的记录会一起过期，其当前条数就是下一个可用序号。
local score = string.format("%.0f", now)
local sequence = redis.call("ZCOUNT", key, score, score)
redis.call("ZADD", key, score, score .. ":" .. sequence)
-- Redis 的过期时间以毫秒计，向上对齐最后一条记录的窗口终点。
redis.call("PEXPIRE", key, math.ceil((now % 1000 + window) / 1000))
return {limit - count - 1, resetAt, 0}
`)

// AllowRedisWindow 按 Redis 服务端时间限制 key 在滚动窗口内的放行次数。
// limit 和 window 必须为正，窗口向上取整到微秒。扣减与窗口状态来自同一次 Redis 操作。
func AllowRedisWindow(ctx context.Context, client redis.Scripter, key string, limit int, window time.Duration) (WindowResult, error) {
	if client == nil || limit <= 0 || window <= 0 {
		return WindowResult{}, errors.New("Redis 滑动窗口需要可用客户端、正次数和正窗口时长")
	}
	micros := window.Microseconds()
	if window%time.Microsecond != 0 {
		micros++
	}
	// 单独使用窗口键，避免读取到旧令牌桶留下的 Redis 哈希。
	values, err := redisWindowScript.Run(ctx, client, []string{"rate_limit:window:" + key}, limit, micros).Int64Slice()
	if err != nil {
		return WindowResult{}, err
	}
	if len(values) != 3 {
		return WindowResult{}, errors.New("Redis 滑动窗口响应需要三个值")
	}
	result := WindowResult{Remaining: int(values[0]), ResetAt: time.UnixMicro(values[1])}
	retry := values[2]
	if retry > math.MaxInt64/int64(time.Microsecond) {
		result.RetryAfter = time.Duration(math.MaxInt64)
	} else {
		result.RetryAfter = time.Duration(retry) * time.Microsecond
	}
	return result, nil
}
