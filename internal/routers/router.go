package routers

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/redis/go-redis/v9"
	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	"github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/limiter"
	response2 "github.com/wannanbigpig/gin-layout/internal/pkg/response"
	"github.com/wannanbigpig/gin-layout/internal/queue"
)

// apiThrottle 是引擎默认限流的名称，路由及路由组可按此名称排除它。
const apiThrottle = "api-throttle"

// SetRouters 创建 Gin 引擎并注册全部应用路由。
func SetRouters() (*gin.Engine, error) {
	return SetRoutersWithTree(AppRouteTreeWithOptions(currentBuildOptions()))
}

// SetRoutersWithTree 使用指定路由树创建 Gin 引擎并注册路由。
func SetRoutersWithTree(routeTree RouteGroupDef) (*gin.Engine, error) {
	catalog, err := CompileRouteTree(routeTree)
	if err != nil {
		return nil, fmt.Errorf("route tree validation failed: %w", err)
	}
	return SetRoutersWithCatalog(catalog)
}

// SetRoutersWithCatalog 使用已编译 Catalog 创建 Gin 引擎，供需要复用元数据的调用方使用。
func SetRoutersWithCatalog(catalog *Catalog) (*gin.Engine, error) {
	if catalog == nil {
		return nil, fmt.Errorf("route catalog is nil")
	}
	engine, err := createEngine(catalog)
	if err != nil {
		return nil, err
	}
	RegisterCatalog(engine, catalog)

	// 统一处理 404
	engine.NoRoute(func(c *gin.Context) {
		response2.Resp().SetHttpCode(http.StatusNotFound).FailCode(c, errors.NotFound)
	})

	return engine, nil
}

// createEngine 创建 Gin 引擎，用本次路由目录决定哪些端点跳过具名全局中间件。
func createEngine(catalog *Catalog) (*gin.Engine, error) {
	cfg := config.GetConfig()

	if err := config.ValidateCORSConfig(cfg); err != nil {
		return nil, err
	}

	// 注入限流 RedisClient 提供者
	limiter.DefaultManager().SetRedisClientProvider(func() redis.Cmdable {
		return data.RedisClient()
	})

	debug := cfg != nil && cfg.Debug
	var engine *gin.Engine
	if debug {
		gin.SetMode(gin.DebugMode)
		engine = gin.New()
	} else {
		engine = ReleaseRouter()
	}
	named := middleware.NamedFor(catalog.ExcludesMiddleware)
	middlewares := []gin.HandlerFunc{
		middleware.CorsHandler(),
		middleware.SecurityHeadersHandler(),
		middleware.RequestCostHandler(),
		// 先验证访问令牌，再由限流中间件选取用户或客户端 IP 的额度。
		middleware.ParseTokenHandler(),
		middleware.RequestLocaleHandler(),
		named(apiThrottle, middleware.RateLimit(60, time.Minute)),
		middleware.RequestBodyLimitHandler(catalog.UsesUploadBodyLimit),
	}
	if debug {
		middlewares = append(middlewares, gin.Logger())
	}
	middlewares = append(middlewares, middleware.CustomRecovery(), middleware.CustomLogger())
	engine.Use(middlewares...)
	// 配置受信任代理，决定是否信任 X-Forwarded-For / X-Real-IP 等代理头。
	trustedProxies := []string(nil)
	if cfg != nil {
		trustedProxies = cfg.TrustedProxies
	}
	if err := engine.SetTrustedProxies(trustedProxies); err != nil {
		return nil, fmt.Errorf("set trusted proxies failed: %w", err)
	}

	return engine, nil
}

// ReleaseRouter 生产模式使用官方建议设置为 release 模式
func ReleaseRouter() *gin.Engine {
	// 切换到生产模式
	gin.SetMode(gin.ReleaseMode)

	engine := gin.New()

	return engine
}

// BuildOptions 显式控制构建期条件路由，避免依赖 Gin 进程级 mode。
type BuildOptions struct {
	Debug bool // 是否把调试路由加入本次路由树
}

// currentBuildOptions 根据当前配置的调试开关生成路由构建选项。
func currentBuildOptions() BuildOptions {
	cfg := config.GetConfig()
	return BuildOptions{Debug: cfg != nil && cfg.Debug}
}

// AppRouteTree 返回应用完整路由树。
func AppRouteTree() RouteGroupDef {
	return AppRouteTreeWithOptions(currentBuildOptions())
}

// AppRouteTreeWithOptions 使用显式构建参数返回应用完整路由树。
func AppRouteTreeWithOptions(options BuildOptions) RouteGroupDef {
	return RouteGroupDef{
		Security: SecurityPublic,
		Routes: []RouteDef{
			{
				Method:    http.MethodGet,
				Path:      "ping",
				Title:     "ping",
				Desc:      "服务心跳检测接口",
				TitleI18n: builtInTitleI18n("ping"),
				DescI18n:  builtInDescriptionI18n("服务心跳检测接口"),
				Handlers: []gin.HandlerFunc{func(c *gin.Context) {
					c.String(http.StatusOK, "pong")
				}},
			},
			{
				Method:    http.MethodGet,
				Path:      "health/readiness",
				Title:     "readiness",
				Desc:      "服务依赖就绪状态",
				TitleI18n: builtInTitleI18n("readiness"),
				DescI18n:  builtInDescriptionI18n("服务依赖就绪状态"),
				Handlers: []gin.HandlerFunc{func(c *gin.Context) {
					status := buildReadinessStatus()
					httpCode := http.StatusOK
					if !status.Ready {
						httpCode = http.StatusServiceUnavailable
					}
					c.JSON(httpCode, status)
				}},
			},
		},
		Children: []RouteGroupDef{AdminRouteTreeWithOptions(nil, options)},
	}
}

// readinessStatus 就绪探测的总体结果、检查时间及各依赖明细。
type readinessStatus struct {
	Ready        bool               `json:"ready"`        // MySQL 以及已启用的 Redis、队列均就绪时为 true
	Timestamp    string             `json:"timestamp"`    // 本次探测结果的生成时间，格式为 RFC3339Nano
	Dependencies readinessComponent `json:"dependencies"` // 各依赖的独立探测结果
}

// readinessComponent 汇总 MySQL、Redis 和队列的就绪情况。
type readinessComponent struct {
	Mysql dependencyStatus `json:"mysql"` // 必需的数据库连接状态
	Redis dependencyStatus `json:"redis"` // 按当前配置探测的共享 Redis 状态
	Queue dependencyStatus `json:"queue"` // 按当前配置探测的任务队列状态
}

// dependencyStatus 描述单个依赖是否启用、是否必需、就绪状态和失败原因。
type dependencyStatus struct {
	Enabled  bool   `json:"enabled"`           // 当前配置是否启用此依赖
	Required bool   `json:"required"`          // 此依赖是否为服务必需
	Ready    bool   `json:"ready"`             // 本次依赖探测是否通过
	Message  string `json:"message,omitempty"` // 补充说明停用或未就绪的原因
}

// buildReadinessStatus 汇总 MySQL、Redis 和任务队列的就绪状态。
func buildReadinessStatus() readinessStatus {
	cfg := config.GetConfig()
	mysqlStatus := buildMySQLReadiness(cfg)
	redisStatus := buildRedisReadiness(cfg)
	queueStatus := buildQueueReadiness(cfg)

	ready := mysqlStatus.Ready
	if (redisStatus.Enabled || redisStatus.Required) && !redisStatus.Ready {
		ready = false
	}
	if queueStatus.Enabled && !queueStatus.Ready {
		ready = false
	}

	return readinessStatus{
		Ready:     ready,
		Timestamp: time.Now().Format(time.RFC3339Nano),
		Dependencies: readinessComponent{
			Mysql: mysqlStatus,
			Redis: redisStatus,
			Queue: queueStatus,
		},
	}
}

// buildMySQLReadiness 检查必需的 MySQL 依赖并生成就绪探针结果。
func buildMySQLReadiness(cfg *config.Conf) dependencyStatus {
	if cfg == nil || !cfg.Mysql.Enable {
		return dependencyStatus{
			Enabled:  false,
			Required: true,
			Ready:    false,
			Message:  "mysql is disabled",
		}
	}

	mysqlStatus := data.MysqlRuntimeStatus()
	if mysqlStatus.Ready {
		return dependencyStatus{
			Enabled:  true,
			Required: true,
			Ready:    true,
		}
	}

	message := "mysql connection is unavailable"
	if mysqlStatus.Error == nil {
		message = "ok"
	}
	return dependencyStatus{
		Enabled:  true,
		Required: true,
		Ready:    false,
		Message:  message,
	}
}

// buildRedisReadiness 根据 Redis 启用状态及连接情况生成就绪探针结果。
func buildRedisReadiness(cfg *config.Conf) dependencyStatus {
	required := cfg != nil && cfg.Cache.Driver == autoload.CacheDriverRedis
	if cfg == nil || !cfg.Redis.Enable {
		return dependencyStatus{
			Enabled:  false,
			Required: required,
			Ready:    false,
			Message:  "redis is disabled",
		}
	}

	redisStatus := data.RedisRuntimeStatus()
	if redisStatus.Ready {
		return dependencyStatus{
			Enabled:  true,
			Required: required,
			Ready:    true,
		}
	}

	message := "redis client is unavailable"
	if redisStatus.Error == nil {
		message = "ok"
	}
	return dependencyStatus{
		Enabled:  true,
		Required: required,
		Ready:    false,
		Message:  message,
	}
}

// buildQueueReadiness 根据任务队列的配置和可用状态生成就绪探针结果。
func buildQueueReadiness(cfg *config.Conf) dependencyStatus {
	if cfg == nil || !cfg.Queue.Enable {
		return dependencyStatus{
			Enabled:  false,
			Required: false,
			Ready:    false,
			Message:  "queue is disabled",
		}
	}

	probe, ok := queue.PublisherOrNil().(interface {
		// Ping 探测发布器实际使用的 Redis，队列可单独配置连接。
		Ping() error
	})
	if !ok {
		return dependencyStatus{Enabled: true, Message: "queue publisher is unavailable"}
	}
	if err := probe.Ping(); err != nil {
		return dependencyStatus{Enabled: true, Message: "queue Redis is unavailable"}
	}
	return dependencyStatus{Enabled: true, Ready: true}
}
