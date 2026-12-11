package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/data"
)

func TestRateLimitRecoversFromRedisFailure(t *testing.T) {
	server := setRateLimitTestDriver(t, autoload.CacheDriverRedis)
	require.NoError(t, data.CloseRedis())
	server.SetError("ERR simulated startup failure")

	router := gin.New()
	router.GET("/test", RateLimit(1, time.Minute), func(c *gin.Context) { c.Status(http.StatusOK) })
	request := func(ip string) int {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.RemoteAddr = ip + ":1234"
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response.Code
	}

	const firstIP, secondIP = "192.0.2.1", "192.0.2.2"
	// Redis 首次建连失败时只消耗本地额度。
	require.Equal(t, http.StatusOK, request(firstIP))
	require.Equal(t, http.StatusTooManyRequests, request(firstIP))
	require.Empty(t, server.Keys())

	// 继续发送请求即可在建连冷却期结束后恢复 Redis，原先耗尽的本地额度与之独立。
	server.SetError("")
	require.Eventually(t, func() bool {
		return request(firstIP) == http.StatusOK
	}, 5*time.Second, 50*time.Millisecond)
	require.Equal(t, http.StatusTooManyRequests, request(firstIP))
	require.NotEmpty(t, server.Keys())

	// 已连接的 Redis 执行失败时，同一身份多次请求仍受本地窗口限制。
	server.SetError("ERR simulated command failure")
	require.Equal(t, http.StatusOK, request(secondIP))
	require.Equal(t, http.StatusTooManyRequests, request(secondIP))

	// 原连接恢复后保留故障前的 Redis 记录，也能消费故障期间仅在本地用过的额度。
	server.SetError("")
	require.Equal(t, http.StatusTooManyRequests, request(firstIP))
	require.Equal(t, http.StatusOK, request(secondIP))
	require.Equal(t, http.StatusTooManyRequests, request(secondIP))

	// 热更新发布全新客户端后，额度应写入新实例。
	replacement := miniredis.RunT(t)
	next := config.CloneConf(config.GetConfig())
	next.Redis.Host, next.Redis.Port = replacement.Host(), replacement.Port()
	require.NoError(t, data.ReloadRedis(next))
	require.Equal(t, http.StatusOK, request(secondIP))
	require.Equal(t, http.StatusTooManyRequests, request(secondIP))
	require.NotEmpty(t, replacement.Keys())
}
