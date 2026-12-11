package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
)

func setupRateLimitRouter(cfg RateLimitConfig) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RequestLocaleHandler(), RateLimitHandler(cfg))
	r.GET("/test", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
	return r
}

func TestRateLimitUsesResponseEnvelope(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(global.ContextKeyRequestID, "limited-request")
		c.Set(global.ContextKeyRequestStartTime, time.Now())
	})
	r.Use(RequestLocaleHandler(), RateLimitHandlerWithContext(ctx, RateLimitConfig{Enabled: true, RPS: 0.01, Burst: 1}))
	r.GET("/test", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/test", nil))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Accept-Language", "en-US")
	r.ServeHTTP(w, req)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	for _, field := range []string{"code", "msg", "data", "cost", "request_id"} {
		assert.Contains(t, body, field)
	}
	assert.Equal(t, "limited-request", body["request_id"])
	assert.Equal(t, float64(http.StatusTooManyRequests), body["code"])
	assert.Equal(t, "Too Many Requests", body["msg"])
}

func TestRateLimit_Disabled(t *testing.T) {
	r := setupRateLimitRouter(RateLimitConfig{Enabled: false, RPS: 1, Burst: 1})

	// 连续请求均应通过，限流不生效
	for i := 0; i < 10; i++ {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("X-Forwarded-For", "10.0.0.1")
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code, "request %d should pass when disabled", i)
	}
}

func TestRateLimit_Enabled_WithinLimit(t *testing.T) {
	r := setupRateLimitRouter(RateLimitConfig{Enabled: true, RPS: 10, Burst: 10})

	// 请求数未超过 burst，应全部通过
	for i := 0; i < 10; i++ {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("X-Forwarded-For", "10.0.0.1")
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code, "request %d should pass within limit", i)
	}
}

func TestRateLimit_Enabled_ExceedLimit(t *testing.T) {
	r := setupRateLimitRouter(RateLimitConfig{Enabled: true, RPS: 1, Burst: 1})

	// 第一个请求应通过
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Forwarded-For", "10.0.0.1")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// 第二个请求应返回 429
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Forwarded-For", "10.0.0.1")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.Contains(t, w.Body.String(), "请求过于频繁，请稍后再试")
}

func TestRateLimit_DifferentIPs(t *testing.T) {
	r := setupRateLimitRouter(RateLimitConfig{Enabled: true, RPS: 1, Burst: 1})

	// IP-A 第一个请求通过
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Forwarded-For", "10.0.0.1")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// IP-A 第二个请求被限流
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Forwarded-For", "10.0.0.1")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusTooManyRequests, w.Code)

	// IP-B 第一个请求应通过（不同 IP 互不影响）
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Forwarded-For", "10.0.0.2")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestRateLimitUsesAuthenticatedUserID(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := gin.New()
	limit := RateLimitHandlerWithContext(ctx, RateLimitConfig{Enabled: true, RPS: 0.01, Burst: 1})
	for path, uid := range map[string]uint{"/first": 1, "/second": 2} {
		r.GET(path, func(c *gin.Context) {
			auth.StoreAuthPrincipal(c, &auth.AuthPrincipal{UserID: uid})
		}, limit, func(c *gin.Context) { c.Status(http.StatusOK) })
	}
	r.GET("/anonymous", limit, func(c *gin.Context) { c.Status(http.StatusOK) })

	for _, tc := range []struct {
		path   string
		addr   string
		status int
	}{
		{"/first", "192.0.2.1:1234", http.StatusOK},
		{"/second", "192.0.2.1:1234", http.StatusOK},
		{"/first", "192.0.2.2:1234", http.StatusTooManyRequests},
		{"/anonymous", "192.0.2.1:1234", http.StatusOK},
		{"/anonymous", "192.0.2.1:4321", http.StatusTooManyRequests},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.RemoteAddr = tc.addr
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, tc.status, w.Code, "%s from %s", tc.path, tc.addr)
	}
}

func TestRateLimit_WithContextCanBeCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := gin.New()
	r.Use(RateLimitHandlerWithContext(ctx, RateLimitConfig{Enabled: true, RPS: 1, Burst: 1}))
	r.GET("/test", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})

	cancel()

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}

// setRateLimitTestDriver 为当前用例配置隔离的 Redis，并选取实际使用的限流存储。
func setRateLimitTestDriver(t *testing.T, driver string) *miniredis.Miniredis {
	t.Helper()
	server := miniredis.RunT(t)
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Cache.Driver = driver
		cfg.Redis = autoload.RedisConfig{Enable: true, Host: server.Host(), Port: server.Port()}
	}))
	require.NoError(t, data.ReloadRedis(config.GetConfig()))
	t.Cleanup(func() { assert.NoError(t, data.CloseRedis()) })
	return server
}

func TestRateLimitWindowHeaders(t *testing.T) {
	for _, backend := range []struct {
		name      string
		driver    string
		failRedis bool
	}{
		{"memory", autoload.CacheDriverMemory, false},
		{"redis", autoload.CacheDriverRedis, false},
		{"redis_fallback", autoload.CacheDriverRedis, true},
	} {
		t.Run(backend.name, func(t *testing.T) {
			server := setRateLimitTestDriver(t, backend.driver)
			redisTime := time.Date(2026, time.December, 3, 3, 0, 0, 250_000_000, time.UTC)
			server.SetTime(redisTime)
			if backend.failRedis {
				server.SetError("ERR simulated command failure")
			}
			router := gin.New()
			router.Use(RateLimit(2, time.Minute))
			router.GET("/items", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

			before := time.Now()
			var firstReset string
			for _, tc := range []struct {
				status    int
				remaining string
			}{
				{http.StatusOK, "1"},
				{http.StatusOK, "0"},
				{http.StatusTooManyRequests, "0"},
			} {
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/items", nil))
				require.Equal(t, tc.status, w.Code)
				headers := w.Result().Header
				require.Equal(t, "2", headers.Get("X-RateLimit-Limit"))
				require.Equal(t, tc.remaining, headers.Get("X-RateLimit-Remaining"))
				reset := headers.Get("X-RateLimit-Reset")
				resetTime, err := time.Parse(http.TimeFormat, reset)
				require.NoError(t, err)
				if firstReset == "" {
					firstReset = reset
					if backend.driver == autoload.CacheDriverRedis && !backend.failRedis {
						require.Equal(t, "Thu, 03 Dec 2026 03:01:01 GMT", reset)
					} else {
						require.False(t, resetTime.Before(before.Add(time.Minute)))
						require.False(t, resetTime.After(time.Now().Add(time.Minute+time.Second)))
					}
				}
				require.Equal(t, firstReset, reset)
				if tc.status == http.StatusTooManyRequests {
					seconds, err := strconv.Atoi(headers.Get("Retry-After"))
					require.NoError(t, err)
					require.Positive(t, seconds)
					require.LessOrEqual(t, seconds, 60)
					require.Equal(t, "no-store", headers.Get("Cache-Control"))
				} else {
					require.Empty(t, headers.Get("Retry-After"))
				}
			}
		})
	}
}

func TestStackedRateLimitsReportSelectedRule(t *testing.T) {
	setRateLimitTestDriver(t, autoload.CacheDriverMemory)
	router := gin.New()
	router.Use(RateLimit(3, time.Minute, true))
	ok := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	router.GET("/tight", RateLimit(1, 10*time.Second), ok)
	router.GET("/loose", RateLimit(5, time.Minute), ok)

	for _, tc := range []struct {
		path      string
		status    int
		limit     string
		remaining string
	}{
		{"/tight", http.StatusNoContent, "1", "0"},
		{"/tight", http.StatusTooManyRequests, "1", "0"},
		{"/loose", http.StatusNoContent, "3", "0"},
		{"/loose", http.StatusTooManyRequests, "3", "0"},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		require.Equal(t, tc.status, w.Code)
		require.Equal(t, tc.limit, w.Header().Get("X-RateLimit-Limit"))
		require.Equal(t, tc.remaining, w.Header().Get("X-RateLimit-Remaining"))
	}
}

func TestRateLimitFollowsCacheDriverAcrossInstances(t *testing.T) {
	for _, tc := range []struct {
		driver       string
		peerStatus   int
		sharedBucket bool
	}{
		{autoload.CacheDriverMemory, http.StatusOK, false},
		{autoload.CacheDriverRedis, http.StatusTooManyRequests, true},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			server := setRateLimitTestDriver(t, tc.driver)

			newEngine := func() *gin.Engine {
				r := gin.New()
				r.Use(func(c *gin.Context) { auth.StoreAuthPrincipal(c, &auth.AuthPrincipal{UserID: 7}) })
				r.GET("/test", RateLimit(1, time.Minute, true), func(c *gin.Context) { c.Status(http.StatusOK) })
				return r
			}
			request := func(engine *gin.Engine) int {
				w := httptest.NewRecorder()
				engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/test", nil))
				return w.Code
			}
			first, peer := newEngine(), newEngine()
			require.Equal(t, http.StatusOK, request(first))
			require.Equal(t, http.StatusTooManyRequests, request(first))
			require.Equal(t, tc.peerStatus, request(peer))
			if tc.sharedBucket {
				keys := server.Keys()
				require.Len(t, keys, 1)
				assert.True(t, strings.HasSuffix(keys[0], ":user:7"), "unexpected bucket: %s", keys[0])
			} else {
				assert.Empty(t, server.Keys())
			}
		})
	}
}

// TestWindowConcurrentRequestsAcrossEngines 验证正常排队的并发请求都使用同一份 Redis 额度。
func TestWindowConcurrentRequestsAcrossEngines(t *testing.T) {
	setRateLimitTestDriver(t, autoload.CacheDriverRedis)
	var engines [2]*gin.Engine
	for i := range engines {
		engine := gin.New()
		engine.Use(RateLimit(60, time.Minute))
		engine.GET("/items", func(c *gin.Context) { c.Status(http.StatusOK) })
		engines[i] = engine
	}

	var wg sync.WaitGroup
	var statuses [100]int
	start := make(chan struct{})
	for i := range statuses {
		wg.Go(func() {
			<-start
			w := httptest.NewRecorder()
			engines[i%len(engines)].ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/items", nil))
			statuses[i] = w.Code
		})
	}
	close(start)
	wg.Wait()

	accepted := 0
	for _, status := range statuses {
		if status == http.StatusOK {
			accepted++
		} else {
			require.Equal(t, http.StatusTooManyRequests, status)
		}
	}
	require.Equal(t, 60, accepted)
}

// TestNamedEngineRateLimit 验证具名挂载跨实例共享 Redis 额度，排除请求及后续原生挂载独立计数。
func TestNamedEngineRateLimit(t *testing.T) {
	store := setRateLimitTestDriver(t, autoload.CacheDriverRedis)
	named := NamedFor(func(method, path, name string) bool {
		return method == http.MethodGet && path == "/skip/:id" && name == "api-throttle"
	})
	ok := func(c *gin.Context) { c.Status(http.StatusOK) }
	first := gin.New()
	first.Use(named("api-throttle", RateLimit(1, time.Minute, true)))
	first.GET("/skip/:id", ok)
	first.GET("/items", RateLimit(1, time.Minute, true), ok)
	second := gin.New()
	second.Use(named("api-throttle", RateLimit(1, time.Minute, true)))
	second.GET("/items", ok)

	request := func(engine *gin.Engine, path string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "192.0.2.99:12345"
		engine.ServeHTTP(w, req)
		return w.Code
	}
	require.Equal(t, http.StatusOK, request(first, "/skip/1"))
	require.Empty(t, store.Keys())
	require.Equal(t, http.StatusOK, request(first, "/items"))
	require.Len(t, store.Keys(), 2)
	require.Contains(t, store.Keys(), "rate_limit:window:engine:api-throttle:192.0.2.99")
	require.Equal(t, http.StatusTooManyRequests, request(second, "/items"))
}

// TestNativeRateLimitMounts 验证原生 Gin 的组共享、接口独立和同一链重复挂载在 Redis 中分别计数。
func TestNativeRateLimitMounts(t *testing.T) {
	setRateLimitTestDriver(t, autoload.CacheDriverRedis)
	r := gin.New()
	ok := func(c *gin.Context) { c.Status(http.StatusOK) }
	first := r.Group("/first", RateLimit(1, time.Minute, true))
	first.GET("/one", ok)
	first.GET("/two", ok)
	second := r.Group("/second", RateLimit(1, time.Minute, true))
	second.GET("/one", ok)
	separate := r.Group("/separate", RateLimit(1, time.Minute))
	separate.GET("/:id", ok)
	separate.POST("/:id", ok)
	repeated := RateLimit(1, time.Minute)
	r.GET("/stacked", repeated, repeated, ok)

	for _, tc := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodGet, "/first/one", http.StatusOK},
		{http.MethodGet, "/first/two", http.StatusTooManyRequests},
		{http.MethodGet, "/second/one", http.StatusOK},
		{http.MethodGet, "/separate/1", http.StatusOK},
		{http.MethodPost, "/separate/1", http.StatusOK},
		{http.MethodGet, "/separate/2", http.StatusTooManyRequests},
		{http.MethodGet, "/stacked", http.StatusOK},
		{http.MethodGet, "/stacked", http.StatusTooManyRequests},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		require.Equal(t, tc.status, w.Code, "%s %s", tc.method, tc.path)
	}
}
