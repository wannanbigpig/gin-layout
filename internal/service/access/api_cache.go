package access

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/cache"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
)

const (
	// apiCacheRedisTimeout 限制单次路由缓存读写占用 Redis 连接的时间。
	apiCacheRedisTimeout = 3 * time.Second
	// apiCacheRefreshTotalTimeout 限制刷新整份路由快照的总时长。
	apiCacheRefreshTotalTimeout = 15 * time.Second
)

// 每个进程共用路由缓存的代际，更新入口和请求日志即使独立构造 service 也能互相失效。
var memoryRoutes = cache.NewMemoryRouteMetadata(cache.Default)

// ApiRouteInfo 描述接口路由的鉴权模式和展示名称。
type ApiRouteInfo struct {
	IsAuth uint8  `json:"is_auth"` // 路由凭证策略的兼容值，0=不校验访问令牌（仍可能要求刷新 Cookie 或 WebSocket 票据），1=访问令牌，2=访问令牌及接口授权
	Name   string `json:"name"`    // 注册路由时声明的操作名称
}

// apiRouteCacheMetrics 记录 API 路由缓存的请求、命中、回源及刷新计数。
type apiRouteCacheMetrics struct {
	requestTotal       atomic.Uint64 // 路由元数据查询次数
	cacheHitTotal      atomic.Uint64 // 命中缓存的查询次数
	cacheMissTotal     atomic.Uint64 // 未命中缓存的查询次数
	sourceLoadTotal    atomic.Uint64 // 实际从数据库加载的次数
	singleflightShared atomic.Uint64 // 并发查询共用回源结果的次数
	refreshBatchTotal  atomic.Uint64 // 刷新路由缓存时写入 Redis 的批数
	refreshWriteTotal  atomic.Uint64 // 刷新时写入的路由缓存条目数
}

// ApiRouteCacheMetricsSnapshot 用于观测 API 路由缓存命中与回源情况。
type ApiRouteCacheMetricsSnapshot struct {
	RequestTotal       uint64  `json:"request_total"`             // 路由元数据查询次数
	CacheHitTotal      uint64  `json:"cache_hit_total"`           // 命中缓存的查询次数
	CacheMissTotal     uint64  `json:"cache_miss_total"`          // 未命中缓存的查询次数
	HitRate            float64 `json:"hit_rate"`                  // 缓存命中数除以查询数，取值 0 至 1；尚无查询时为 0
	SourceLoadTotal    uint64  `json:"source_load_total"`         // 实际回源加载接口元数据的累计次数
	SingleflightShared uint64  `json:"singleflight_shared_total"` // 与其他并发查询共享回源结果的累计次数
	RefreshBatchTotal  uint64  `json:"refresh_batch_total"`       // 刷新路由元数据时向 Redis 写入的累计批数
	RefreshWriteTotal  uint64  `json:"refresh_write_total"`       // 刷新时实际写入的路由缓存条目数
}

// ApiRouteCacheService 负责缓存 API 路由元数据。
type ApiRouteCacheService struct {
	loadRouteInfo     func(route string, method string) (*ApiRouteInfo, error) // 按路由模板与方法读取单条接口元数据
	singleflightGroup *singleflight.Group                                      // 合并同一路由和方法的并发回源请求
	metrics           *apiRouteCacheMetrics                                    // 本实例的路由缓存计数器
	configProvider    func() *config.Conf                                      // 提供当前缓存驱动配置
	memoryRoutes      *cache.RouteMetadata                                     // 当前进程共享的路由元数据缓存
	redisClient       func() *redis.Client                                     // 获取当前可用的 Redis 客户端
	loadSnapshot      func() (map[string][]byte, error)                        // 加载整份路由缓存的数据库快照
}

// NewApiRouteCacheService 创建 API 路由缓存服务实例。
func NewApiRouteCacheService() *ApiRouteCacheService {
	return &ApiRouteCacheService{
		singleflightGroup: &singleflight.Group{},
		metrics:           &apiRouteCacheMetrics{},
		configProvider:    config.GetConfig,
		memoryRoutes:      memoryRoutes,
		redisClient:       data.RedisInitializedClient,
		loadSnapshot:      loadRouteSnapshot,
	}
}

// ensureRuntimeDeps 补齐路由权限缓存所用的并发请求合并器、指标和配置来源。
func (s *ApiRouteCacheService) ensureRuntimeDeps() {
	if s.singleflightGroup == nil {
		s.singleflightGroup = &singleflight.Group{}
	}
	if s.metrics == nil {
		s.metrics = &apiRouteCacheMetrics{}
	}
	if s.configProvider == nil {
		s.configProvider = config.GetConfig
	}
	if s.memoryRoutes == nil {
		s.memoryRoutes = memoryRoutes
	}
	if s.redisClient == nil {
		s.redisClient = data.RedisInitializedClient
	}
	if s.loadSnapshot == nil {
		s.loadSnapshot = loadRouteSnapshot
	}
}

// currentConfig 从当前配置提供方读取路由缓存使用的运行配置。
func (s *ApiRouteCacheService) currentConfig() *config.Conf {
	s.ensureRuntimeDeps()
	return config.GetConfigFrom(s.configProvider)
}

// MetricsSnapshot 返回当前 API 路由缓存指标快照。
func (s *ApiRouteCacheService) MetricsSnapshot() ApiRouteCacheMetricsSnapshot {
	s.ensureRuntimeDeps()

	requestTotal := s.metrics.requestTotal.Load()
	cacheHitTotal := s.metrics.cacheHitTotal.Load()
	cacheMissTotal := s.metrics.cacheMissTotal.Load()

	hitRate := 0.0
	if requestTotal > 0 {
		hitRate = float64(cacheHitTotal) / float64(requestTotal)
	}

	return ApiRouteCacheMetricsSnapshot{
		RequestTotal:       requestTotal,
		CacheHitTotal:      cacheHitTotal,
		CacheMissTotal:     cacheMissTotal,
		HitRate:            hitRate,
		SourceLoadTotal:    s.metrics.sourceLoadTotal.Load(),
		SingleflightShared: s.metrics.singleflightShared.Load(),
		RefreshBatchTotal:  s.metrics.refreshBatchTotal.Load(),
		RefreshWriteTotal:  s.metrics.refreshWriteTotal.Load(),
	}
}

// ResetMetrics 清空 API 路由缓存指标。
func (s *ApiRouteCacheService) ResetMetrics() {
	s.ensureRuntimeDeps()

	s.metrics.requestTotal.Store(0)
	s.metrics.cacheHitTotal.Store(0)
	s.metrics.cacheMissTotal.Store(0)
	s.metrics.sourceLoadTotal.Store(0)
	s.metrics.singleflightShared.Store(0)
	s.metrics.refreshBatchTotal.Store(0)
	s.metrics.refreshWriteTotal.Store(0)
}

// cacheKey 用请求方法和路由组成权限缓存的字段名。
func (s *ApiRouteCacheService) cacheKey(route string, method string) string {
	return fmt.Sprintf("%s:%s", method, route)
}

// redisContextWithTimeout 将缓存访问限制在上层请求和自身的超时时间内。
func redisContextWithTimeout(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, timeout)
}

// RefreshCache 在当前实例立即失效内存路由，并更新启用中的共享 Redis 快照。
func (s *ApiRouteCacheService) RefreshCache() error {
	cfg := s.currentConfig()
	ctx, cancel := redisContextWithTimeout(context.Background(), apiCacheRefreshTotalTimeout)
	defer cancel()
	_, _, _ = s.memoryRoutes.Refresh(ctx, nil)
	redisDriver := cfg.Cache.Driver == autoload.CacheDriverRedis
	if !redisDriver && !cfg.Redis.Enable {
		return nil
	}
	client := s.redisClient()
	if client == nil && !redisDriver {
		return nil
	}
	batches, count, err := cache.NewRedisRouteMetadata(client).Refresh(ctx, s.loadSnapshot)
	if err != nil {
		if !redisDriver {
			// 滚动切换过程中更新还在读取旧 Hash 的实例，本地驱动不依赖 Redis。
			if log.Logger != nil {
				log.Logger.Warn("刷新兼容 API 路由缓存失败", zap.Error(err))
			}
			return nil
		}
		return err
	}
	s.metrics.refreshBatchTotal.Add(batches)
	s.metrics.refreshWriteTotal.Add(count)
	return nil
}

// loadRouteSnapshot 读取数据库中的接口，按方法与路由生成可写入缓存的元数据快照。
func loadRouteSnapshot() (map[string][]byte, error) {
	apis, err := model.ListE(model.NewApi(), "", nil)
	if err != nil {
		return nil, err
	}
	entries := make(map[string][]byte, len(apis))
	for _, api := range apis {
		value, err := json.Marshal(ApiRouteInfo{IsAuth: api.IsAuth, Name: api.Name})
		if err != nil {
			return nil, err
		}
		entries[api.Method+":"+api.Route] = value
	}
	return entries, nil
}

// GetRouteInfo 返回指定路由的方法元数据。
func (s *ApiRouteCacheService) GetRouteInfo(route string, method string) (*ApiRouteInfo, error) {
	cfg := s.currentConfig()
	s.metrics.requestTotal.Add(1)
	field := s.cacheKey(route, method)
	store := s.memoryRoutes
	if cfg.Cache.Driver == autoload.CacheDriverRedis {
		store = cache.NewRedisRouteMetadata(s.redisClient())
	}
	ctx, cancel := redisContextWithTimeout(context.Background(), apiCacheRedisTimeout)
	value, generation, lookupErr := store.Lookup(ctx, field)
	cancel()
	if lookupErr != nil {
		logError("API 路由缓存查询失败", lookupErr, route, method)
	} else if len(value) > 0 {
		if string(value) == cache.RouteNotFound {
			s.metrics.cacheHitTotal.Add(1)
			return nil, gorm.ErrRecordNotFound
		}
		var info ApiRouteInfo
		if err := json.Unmarshal(value, &info); err == nil {
			s.metrics.cacheHitTotal.Add(1)
			return &info, nil
		} else {
			logError("API 路由缓存反序列化失败", err, route, method)
		}
	}

	s.metrics.cacheMissTotal.Add(1)
	result, err, shared := s.singleflightGroup.Do(generation+":"+field, func() (any, error) {
		s.metrics.sourceLoadTotal.Add(1)
		load := s.loadRouteInfo
		if load == nil {
			load = loadRouteInfoFromSource
		}
		info, err := load(route, method)
		if err == nil && info == nil {
			return nil, fmt.Errorf("empty route info")
		}
		if lookupErr != nil || (err != nil && !errors.Is(err, gorm.ErrRecordNotFound)) {
			return info, err
		}

		value := []byte(cache.RouteNotFound)
		if err == nil {
			var encodeErr error
			value, encodeErr = json.Marshal(info)
			if encodeErr != nil {
				return nil, encodeErr
			}
		}
		ctx, cancel := redisContextWithTimeout(context.Background(), apiCacheRedisTimeout)
		defer cancel()
		if fillErr := store.Fill(ctx, field, generation, value); fillErr != nil {
			logError("API 路由缓存写入失败", fillErr, route, method)
		}
		return info, err
	})
	if shared {
		s.metrics.singleflightShared.Add(1)
	}
	if err != nil {
		return nil, err
	}
	return result.(*ApiRouteInfo), nil
}

// loadRouteInfoFromSource 按方法和路径查询数据库中有效的路由记录。
func loadRouteInfoFromSource(route, method string) (*ApiRouteInfo, error) {
	api := model.NewApi()
	if err := api.GetDetail("route = ? AND method = ? AND deleted_at = 0", route, method); err != nil {
		return nil, err
	}
	return &ApiRouteInfo{IsAuth: api.IsAuth, Name: api.Name}, nil
}

// CheckoutRouteIsAuth 判断指定路由是否要求 API 权限校验。
func (s *ApiRouteCacheService) CheckoutRouteIsAuth(route string, method string) bool {
	cacheInfo, err := s.GetRouteInfo(route, method)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			logError("api表数据库查询出错", err, route, method)
		}
		return true
	}
	return global.ApiAuthMode(cacheInfo.IsAuth).RequiresAPIPermission()
}

// GetApiName 返回指定路由的人类可读名称。
func (s *ApiRouteCacheService) GetApiName(route string, method string) string {
	cacheInfo, err := s.GetRouteInfo(route, method)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			logError("api名称数据库查询出错", err, route, method)
		}
		return ""
	}
	return cacheInfo.Name
}

// logError 记录路由缓存错误，同时附上请求方法和路由。
func logError(message string, err error, route string, method string) {
	if log.Logger == nil {
		return
	}
	log.Logger.Error(message, zap.Error(err), zap.String("route", route), zap.String("method", method))
}
