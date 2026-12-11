package access

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/internal/cache"
	"github.com/wannanbigpig/gin-layout/internal/testutil/redistest"
	"gorm.io/gorm"
)

// TestApiRouteCacheServiceDefaultsWithoutDatabase 验证缺少路由元数据且无法回源时，接口名为空并默认要求权限。
func TestApiRouteCacheServiceDefaultsWithoutDatabase(t *testing.T) {
	service := newMemoryRouteTestService()
	service.ResetMetrics()

	if got := service.GetApiName("/missing", "GET"); got != "" {
		t.Fatalf("expected empty api name, got %q", got)
	}

	if got := service.CheckoutRouteIsAuth("/missing", "GET"); !got {
		t.Fatal("expected route to default to auth-required when lookup fails")
	}
}

// TestApiRouteCacheServiceCacheKey 验证路由缓存键由 HTTP 方法和路径组成。
func TestApiRouteCacheServiceCacheKey(t *testing.T) {
	service := newMemoryRouteTestService()
	service.ResetMetrics()
	if got := service.cacheKey("/admin/v1/users", "GET"); got != "GET:/admin/v1/users" {
		t.Fatalf("unexpected cache key: %s", got)
	}
}

// TestApiRouteCacheServiceGetRouteInfoSingleflightDeduplicates 验证并发查询同一路由只回源一次，同时按实际请求次数记录缓存未命中。
func TestApiRouteCacheServiceGetRouteInfoSingleflightDeduplicates(t *testing.T) {
	service := newMemoryRouteTestService()
	service.ResetMetrics()
	service.configProvider = func() *config.Conf {
		return &config.Conf{
			Redis: autoload.RedisConfig{Enable: false},
		}
	}
	var loadCalls atomic.Int32
	service.loadRouteInfo = func(route string, method string) (*ApiRouteInfo, error) {
		loadCalls.Add(1)
		time.Sleep(30 * time.Millisecond)
		return &ApiRouteInfo{IsAuth: 1, Name: "demo"}, nil
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan error, 16)

	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			info, err := service.GetRouteInfo("/admin/v1/demo", "GET")
			if err != nil {
				errCh <- err
				return
			}
			if info == nil || info.Name != "demo" || info.IsAuth != 1 {
				errCh <- fmt.Errorf("unexpected route info: %#v", info)
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if got := loadCalls.Load(); got != 1 {
		t.Fatalf("expected loadRouteInfo to be called once, got %d", got)
	}

	snapshot := service.MetricsSnapshot()
	if snapshot.RequestTotal != 16 {
		t.Fatalf("expected request_total=16, got %d", snapshot.RequestTotal)
	}
	if snapshot.CacheMissTotal != 16 {
		t.Fatalf("expected cache_miss_total=16, got %d", snapshot.CacheMissTotal)
	}
	if snapshot.SourceLoadTotal != 1 {
		t.Fatalf("expected source_load_total=1, got %d", snapshot.SourceLoadTotal)
	}
	if snapshot.SingleflightShared == 0 {
		t.Fatal("expected singleflight_shared_total > 0")
	}
	if snapshot.CacheHitTotal != 0 {
		t.Fatalf("expected cache_hit_total=0, got %d", snapshot.CacheHitTotal)
	}
	if snapshot.HitRate != 0 {
		t.Fatalf("expected hit_rate=0, got %f", snapshot.HitRate)
	}
}

// TestApiRouteCacheServiceResetMetrics 验证重置路由缓存指标后，各项计数和命中率归零。
func TestApiRouteCacheServiceResetMetrics(t *testing.T) {
	service := newMemoryRouteTestService()
	service.ResetMetrics()

	service.metrics.requestTotal.Store(3)
	service.metrics.cacheHitTotal.Store(2)
	service.metrics.cacheMissTotal.Store(1)
	service.metrics.sourceLoadTotal.Store(1)
	service.metrics.singleflightShared.Store(1)
	service.metrics.refreshBatchTotal.Store(2)
	service.metrics.refreshWriteTotal.Store(9)

	service.ResetMetrics()
	snapshot := service.MetricsSnapshot()

	if snapshot.RequestTotal != 0 ||
		snapshot.CacheHitTotal != 0 ||
		snapshot.CacheMissTotal != 0 ||
		snapshot.SourceLoadTotal != 0 ||
		snapshot.SingleflightShared != 0 ||
		snapshot.RefreshBatchTotal != 0 ||
		snapshot.RefreshWriteTotal != 0 ||
		snapshot.HitRate != 0 {
		t.Fatalf("expected metrics reset to zero, got %#v", snapshot)
	}
}

// TestApiRouteCacheServiceCheckoutRouteIsAuthUsesThreeStateMode 验证三种认证模式中仅权限路由需要检查 API 授权。
func TestApiRouteCacheServiceCheckoutRouteIsAuthUsesThreeStateMode(t *testing.T) {
	service := newMemoryRouteTestService()
	service.configProvider = func() *config.Conf {
		return &config.Conf{
			Redis: autoload.RedisConfig{Enable: false},
		}
	}

	service.loadRouteInfo = func(route string, method string) (*ApiRouteInfo, error) {
		switch route {
		case "/public":
			return &ApiRouteInfo{IsAuth: 0, Name: "public"}, nil
		case "/login-only":
			return &ApiRouteInfo{IsAuth: 1, Name: "login"}, nil
		case "/authz":
			return &ApiRouteInfo{IsAuth: 2, Name: "authz"}, nil
		default:
			return nil, fmt.Errorf("unexpected route: %s", route)
		}
	}

	if service.CheckoutRouteIsAuth("/public", "GET") {
		t.Fatal("expected public route to not require api permission")
	}
	if service.CheckoutRouteIsAuth("/login-only", "GET") {
		t.Fatal("expected login-only route to not require api permission")
	}
	if !service.CheckoutRouteIsAuth("/authz", "GET") {
		t.Fatal("expected authz route to require api permission")
	}
}

// TestRedisContextWithTimeoutHonorsParentDeadline 验证 Redis 查询的截止时间受上层请求的截止时间约束。
func TestRedisContextWithTimeoutHonorsParentDeadline(t *testing.T) {
	parent, cancelParent := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelParent()

	ctx, cancel := redisContextWithTimeout(parent, time.Second)
	defer cancel()

	parentDeadline, ok := parent.Deadline()
	if !ok {
		t.Fatal("expected parent deadline")
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("expected derived deadline")
	}
	if deadline.After(parentDeadline) {
		t.Fatalf("expected derived deadline %v to not exceed parent deadline %v", deadline, parentDeadline)
	}
}

func newMemoryRouteTestService() *ApiRouteCacheService {
	store := cache.NewMemory(64)
	service := NewApiRouteCacheService()
	service.configProvider = func() *config.Conf { return &config.Conf{} }
	service.memoryRoutes = cache.NewMemoryRouteMetadata(func() *cache.Cache { return store })
	return service
}

func TestApiRouteCacheIgnoresLateFillAfterRefresh(t *testing.T) {
	for _, driver := range []string{autoload.CacheDriverMemory, autoload.CacheDriverRedis} {
		t.Run(driver, func(t *testing.T) {
			reader, writer := newMemoryRouteTestService(), newMemoryRouteTestService()
			writer.memoryRoutes = reader.memoryRoutes // 同一进程独立 service 共用本地缓存。
			if driver == autoload.CacheDriverRedis {
				first := redistest.Start(t)
				second := redis.NewClient(first.Options())
				t.Cleanup(func() { _ = second.Close() })
				reader.redisClient = func() *redis.Client { return first }
				writer.redisClient = func() *redis.Client { return second }
			}
			cfg := &config.Conf{Cache: autoload.CacheConfig{Driver: driver}}
			reader.configProvider = func() *config.Conf { return cfg }
			writer.configProvider = reader.configProvider
			const route = "/new"
			if driver == autoload.CacheDriverRedis {
				// 历史 Redis 的独立空标记不能掩盖新快照；另一读端在刷新期间回源旧记录。
				client := writer.redisClient()
				if err := client.Set(context.Background(), cache.RouteMetadataHash+":null:GET:/other", cache.RouteNotFound, time.Minute).Err(); err != nil {
					t.Fatal(err)
				}
			}
			writer.loadSnapshot = func() (map[string][]byte, error) {
				return map[string][]byte{"GET:/new": []byte(`{"name":"fresh","is_auth":2}`), "GET:/other": []byte(`{"name":"other","is_auth":1}`)}, nil
			}
			var calls atomic.Int32
			started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			reader.loadRouteInfo = func(string, string) (*ApiRouteInfo, error) {
				if calls.Add(1) == 1 {
					close(started)
					<-release
					return nil, gorm.ErrRecordNotFound
				}
				return &ApiRouteInfo{IsAuth: 2, Name: "fresh"}, nil
			}
			go func() {
				defer close(done)
				_, _ = reader.GetRouteInfo(route, "GET")
			}()
			<-started
			refreshErr := writer.RefreshCache()
			close(release)
			<-done
			if refreshErr != nil {
				t.Fatal(refreshErr)
			}
			for i := 0; i < 2; i++ {
				if got := reader.GetApiName(route, "GET"); got != "fresh" {
					t.Fatalf("late negative fill hid the refreshed route: %q", got)
				}
			}
			if driver == autoload.CacheDriverRedis {
				ctx := context.Background()
				client := writer.redisClient()
				if got := reader.GetApiName("/other", "GET"); got != "other" {
					t.Fatalf("legacy negative marker hid new route: %q", got)
				}
				if n := client.Exists(ctx, cache.RouteMetadataHash+":null:GET:/other").Val(); n != 0 {
					t.Fatal("legacy reader would see an obsolete negative marker")
				}
				if got := client.HGet(ctx, cache.RouteMetadataHash, "GET:/new").Val(); got != `{"name":"fresh","is_auth":2}` {
					t.Fatalf("legacy Redis reader got %q", got)
				}
				if calls.Load() != 1 {
					t.Fatalf("remote snapshot should serve the refreshed route, loads=%d", calls.Load())
				}
			} else if calls.Load() != 2 {
				t.Fatalf("local refresh should load once in the new generation, loads=%d", calls.Load())
			}
		})
	}
}

func TestApiRouteCacheReaderRecoversWhenWriterCannotRefresh(t *testing.T) {
	ctx := context.Background()
	peer := redistest.Start(t)
	writerClient := redis.NewClient(peer.Options())
	t.Cleanup(func() { _ = writerClient.Close() })

	cfg := &config.Conf{Cache: autoload.CacheConfig{Driver: autoload.CacheDriverRedis}}
	writer, reader := NewApiRouteCacheService(), NewApiRouteCacheService()
	writer.configProvider = func() *config.Conf { return cfg }
	reader.configProvider = writer.configProvider
	writer.redisClient = func() *redis.Client { return writerClient }
	reader.redisClient = func() *redis.Client { return peer }
	writer.loadSnapshot = func() (map[string][]byte, error) {
		return map[string][]byte{"GET:/edited": []byte(`{"name":"before","is_auth":2}`)}, nil
	}
	if err := writer.RefreshCache(); err != nil {
		t.Fatal(err)
	}
	assertDeadline := func(upper time.Duration) {
		t.Helper()
		ttl, err := peer.PTTL(ctx, cache.RouteMetadataHash).Result()
		if err != nil || ttl <= 0 || ttl > upper {
			t.Fatalf("expected positive TTL within %v, got %v (%v)", upper, ttl, err)
		}
	}
	assertDeadline(30 * time.Second)

	// 模拟升级前已经存在的永久 Hash。读端先从旧格式命中，并为其设置有限寿命。
	if err := peer.Persist(ctx, cache.RouteMetadataHash).Err(); err != nil {
		t.Fatal(err)
	}
	editedLoads := 0
	reader.loadRouteInfo = func(route, method string) (*ApiRouteInfo, error) {
		if route == "/edited" {
			editedLoads++
			return &ApiRouteInfo{Name: "after", IsAuth: 2}, nil
		}
		return &ApiRouteInfo{Name: "other"}, nil
	}
	if got := reader.GetApiName("/edited", "GET"); got != "before" {
		t.Fatalf("expected to read legacy hash, got %q", got)
	}
	assertDeadline(30 * time.Second)

	// A 已提交改名却无法刷新，B 的 Redis 连接仍可用。
	if err := writerClient.Close(); err != nil {
		t.Fatal(err)
	}
	if err := writer.RefreshCache(); err == nil {
		t.Fatal("expected disconnected writer to fail refreshing Redis")
	}
	if err := peer.PExpire(ctx, cache.RouteMetadataHash, 5*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	if got := reader.GetApiName("/edited", "GET"); got != "before" {
		t.Fatalf("expected cached name until expiry, got %q", got)
	}
	assertDeadline(5 * time.Second)
	if got := reader.GetApiName("/other", "GET"); got != "other" {
		t.Fatalf("missing field was not filled: %q", got)
	}
	assertDeadline(5 * time.Second)

	// 压缩真实等待时间；期间持续读旧字段不得续期。过期后的正常入口必须回源一次。
	if err := peer.PExpire(ctx, cache.RouteMetadataHash, 20*time.Millisecond).Err(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for reader.GetApiName("/edited", "GET") != "after" {
		if time.Now().After(deadline) {
			t.Fatal("reader continued serving stale metadata after the writer lost Redis")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := reader.GetApiName("/edited", "GET"); got != "after" || editedLoads != 1 {
		t.Fatalf("expected refreshed cache after one source read, got %q after %d reads", got, editedLoads)
	}
	assertDeadline(30 * time.Second)
}
