package middleware

import (
	"context"
	"math"
	"net/http"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/limiter"
	"github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/response"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
)

const (
	// rateLimitLimitHeader 是当前窗口的请求额度。
	rateLimitLimitHeader = "X-RateLimit-Limit"
	// rateLimitRemainingHeader 是当前窗口的剩余额度。
	rateLimitRemainingHeader = "X-RateLimit-Remaining"
	// rateLimitResetHeader 是下一份额度恢复的时间。
	rateLimitResetHeader = "X-RateLimit-Reset"
	// retryAfterHeader 是限流后还需等待的秒数。
	retryAfterHeader = "Retry-After"
)

// RateLimitConfig 配置令牌桶限流。
type RateLimitConfig struct {
	Enabled bool    // 是否对请求执行速率限制
	RPS     float64 // 每秒补充的令牌数
	Burst   int     // 令牌桶容量，即允许的突发请求数
	Name    string  // 限流键的可选前缀，用于隔离使用同一身份的不同规则
}

// RateLimitHandler 返回限流中间件，应在 ParseTokenHandler 之后挂载以使用已认证的用户 ID。
func RateLimitHandler(cfg RateLimitConfig) gin.HandlerFunc {
	return RateLimitHandlerWithContext(context.Background(), cfg)
}

// RateLimitHandlerWithContext 返回可随 ctx 结束而停止清理循环的限流中间件。
func RateLimitHandlerWithContext(ctx context.Context, cfg RateLimitConfig) gin.HandlerFunc {
	return rateLimitHandlerWithContext(ctx, func(*gin.Context) RateLimitConfig {
		return cfg
	})
}

// rateLimitCallSite 在裸 Gin 请求中记录同一源码位置的限流中间件已执行几次。
type rateLimitCallSite string

// rateLimitHeadersKey 标识本次请求中已选来生成限流响应头的窗口状态。
type rateLimitHeadersKey struct{}

// RateLimit 将每个身份在任意连续 window 内放行的请求数限制为 limit。
// 默认按方法和路由模板分别计数，shared 为 true 时继承同一挂载的接口共用额度。
func RateLimit(limit int, window time.Duration, shared ...bool) gin.HandlerFunc {
	scope := rateLimitScope(shared)
	memory := limiter.NewMemoryWindow(limit, window)
	return func(c *gin.Context) {
		key := scope(c) + ":" + rateLimitIdentity(c)
		result := windowAllowance(c.Request.Context(), memory, key, limit, window)
		writeRateLimitHeaders(c, limit, result)
		if result.RetryAfter > 0 {
			// Retry-After 使用整数秒，向上取整保证客户端重试时最早的记录已经到期。
			seconds := 1 + (result.RetryAfter-1)/time.Second
			c.Header(retryAfterHeader, strconv.FormatInt(int64(seconds), 10))
			c.Header("Cache-Control", "no-store")
			response.Resp().SetHttpCode(http.StatusTooManyRequests).FailCodeByKey(c, http.StatusTooManyRequests, errors.MsgKeyRateLimitExceeded)
			return
		}
		c.Next()
	}
}

// writeRateLimitHeaders 在响应写出前发布同一规则的额度状态，拒绝时以拦截请求的规则为准。
func writeRateLimitHeaders(c *gin.Context, limit int, result limiter.WindowResult) {
	if value, ok := c.Get(rateLimitHeadersKey{}); ok && result.RetryAfter == 0 {
		previous := value.(limiter.WindowResult)
		// 额度相同的规则中，恢复较晚的规则更紧。
		if previous.Remaining < result.Remaining ||
			(previous.Remaining == result.Remaining && !result.ResetAt.After(previous.ResetAt)) {
			return
		}
	}
	c.Set(rateLimitHeadersKey{}, result)
	c.Header(rateLimitLimitHeader, strconv.Itoa(limit))
	c.Header(rateLimitRemainingHeader, strconv.Itoa(result.Remaining))
	// HTTP-date 只到秒，向上对齐避免客户端在额度恢复前重试。
	reset := result.ResetAt.Add(time.Second - time.Nanosecond).UTC().Format(http.TimeFormat)
	c.Header(rateLimitResetHeader, reset)
}

// windowAllowance 返回实际扣减的窗口状态。Redis 故障时复用此挂载的内存窗口。
func windowAllowance(ctx context.Context, memory *limiter.MemoryWindow, key string, limit int, window time.Duration) limiter.WindowResult {
	if cfg := config.GetConfig(); cfg != nil && cfg.Cache.Driver == autoload.CacheDriverRedis {
		// 每次取得当前连接，Redis 恢复或重载后即可重新使用跨实例窗口。
		if client := data.RedisClient(); client != nil {
			// 沿用请求上下文和 Redis 客户端的超时，避免正常并发排队时另开本地额度。
			result, err := limiter.AllowRedisWindow(ctx, client, key, limit, window)
			if err == nil {
				return result
			}
			logger.Logger.Warn("redis sliding window unavailable, using memory", zap.Error(err))
		}
	}
	return memory.Allow(key)
}

// TokenBucket 按每秒 rps 个令牌、最大突发 burst 限流，shared 的含义与 RateLimit 相同。
func TokenBucket(rps float64, burst int, shared ...bool) gin.HandlerFunc {
	if !(rps > 0) || math.IsInf(rps, 1) || burst < 1 {
		panic("TokenBucket requires a finite positive RPS and a positive burst")
	}
	scope := rateLimitScope(shared)
	return rateLimitHandlerWithContext(context.Background(), func(c *gin.Context) RateLimitConfig {
		return RateLimitConfig{Enabled: true, RPS: rps, Burst: burst, Name: scope(c)}
	})
}

// rateLimitScope 在挂载时确定计数范围，默认在请求时补入方法和路由模板。
func rateLimitScope(shared []bool) func(*gin.Context) string {
	if len(shared) > 1 {
		panic("rate limiter accepts at most one shared flag")
	}
	share := len(shared) == 1 && shared[0]
	pc, _, line, _ := runtime.Caller(2)
	site := rateLimitCallSite("gin:" + runtime.FuncForPC(pc).Name() + ":" + strconv.Itoa(line))
	return func(c *gin.Context) string {
		scope := c.GetString(global.ContextKeyMiddlewareMount)
		if scope != "" {
			// 当前限流器已取得自身的挂载标识，后续直接挂在 Gin 上的规则应使用各自的额度。
			c.Delete(global.ContextKeyMiddlewareMount)
		} else {
			// 原生 Gin 不提供路由组挂载信息；声明位置和链内序号可在各副本上复用。
			index := c.GetInt(site)
			c.Set(site, index+1)
			scope = string(site) + ":" + strconv.Itoa(index)
		}
		if !share {
			scope += ":" + c.Request.Method + ":" + c.FullPath()
		}
		return scope
	}
}

// rateLimitIdentity 优先使用已认证的用户 ID，匿名请求使用 Gin 解析的客户端 IP。
func rateLimitIdentity(c *gin.Context) string {
	if principal := auth.GetAuthPrincipal(c); principal != nil && principal.UserID != 0 {
		return "user:" + strconv.FormatUint(uint64(principal.UserID), 10)
	}
	return c.ClientIP()
}

// rateLimitHandlerWithContext 创建随 ctx 结束而停止本地清理循环的限流中间件。
func rateLimitHandlerWithContext(ctx context.Context, provider func(*gin.Context) RateLimitConfig) gin.HandlerFunc {
	if ctx == nil {
		ctx = context.Background()
	}

	// 只做路由编译和元数据收集时，不启动令牌桶的清理协程。
	memoryDriver := sync.OnceValue(func() *limiter.MemoryDriver {
		subCtx, cancel := context.WithCancel(ctx)
		return limiter.NewMemoryDriverWithContext(subCtx, cancel)
	})
	redisDriver := sync.OnceValue(func() *limiter.RedisDriver {
		if client := data.RedisClient(); client != nil {
			return limiter.NewRedisDriver(client)
		}
		return limiter.NewRedisDriver(nil)
	})

	return func(c *gin.Context) {
		cfg := provider(c)
		if !cfg.Enabled {
			c.Next()
			return
		}

		key := rateLimitIdentity(c)
		if cfg.Name != "" {
			key = cfg.Name + ":" + key
		}

		var driver limiter.Driver
		if app := config.GetConfig(); app != nil && app.Cache.Driver == autoload.CacheDriverRedis {
			driver = redisDriver()
		} else {
			driver = memoryDriver()
		}
		allowed, _ := driver.Allow(c.Request.Context(), key, cfg.RPS, cfg.Burst)
		if !allowed {
			response.Resp().SetHttpCode(http.StatusTooManyRequests).FailCodeByKey(c, http.StatusTooManyRequests, errors.MsgKeyRateLimitExceeded)
			return
		}
		c.Next()
	}
}
