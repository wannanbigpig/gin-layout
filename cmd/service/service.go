package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/cmd/bootstrapx"
	"github.com/wannanbigpig/gin-layout/data"
	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	_ "github.com/wannanbigpig/gin-layout/internal/queue/asynqx"
	"github.com/wannanbigpig/gin-layout/internal/routers"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
	"github.com/wannanbigpig/gin-layout/internal/service/dashboard"
	"github.com/wannanbigpig/gin-layout/internal/service/notification"
	"github.com/wannanbigpig/gin-layout/internal/service/sys_config"
)

const (
	// HTTP 服务默认绑定的监听地址。
	defaultHost = "0.0.0.0"
	// HTTP 服务默认监听端口。
	defaultPort = 9001
	// HTTP 服务优雅关闭时允许等待的时长。
	gracefulShutdownTimout = 10 * time.Second
	// 停机时等待审计日志写入队列排空的时长。
	auditDrainTimeout = 5 * time.Second
	// 登录日志排空超过此时长时告警，实际退出仍等待消费完成。
	loginLogDrainWarnAfter = 3 * time.Second
	// 停机时等待实时连接服务退出的时长。
	realtimeShutdownTimeout = 5 * time.Second
	// 停机时等待在途请求结束的时长。
	httpRequestDrainTimeout = 5 * time.Second
	// 读取请求头的默认时间上限。
	defaultReadHeaderTimeout = 5 * time.Second
	// 保持空闲 HTTP 连接的最长时间。
	defaultIdleTimeout = 120 * time.Second
	// 单次请求的默认请求头字节上限。
	defaultMaxHeaderBytes = 1 << 20
	// 单次请求允许的请求头值数量上限，沿用标准库默认值。
	defaultMaxHeaderValueCount = http.DefaultMaxHeaderValueCount
)

var (
	// Cmd 启动提供 HTTP API 的服务进程。
	Cmd = bootstrapx.WrapCommand(&cobra.Command{
		Use:     "service",
		Short:   "Start API service",
		Example: "go-layout service -c config.yml",
		RunE: func(cmd *cobra.Command, args []string) error {
			return run()
		},
	}, bootstrapx.Requirements{Data: true, Cache: true, Validator: true, Queue: true, AllowDegradedStartup: true})
	// host 指定 HTTP 服务绑定的主机地址。
	host string
	// port 指定 HTTP 服务监听的 TCP 端口。
	port int
)

// init 注册 HTTP 服务子命令的启动参数。
func init() {
	registerFlags()
}

// registerFlags 注册命令行标志
func registerFlags() {
	Cmd.Flags().StringVarP(&host, "host", "H", defaultHost, "监听服务器地址")
	Cmd.Flags().IntVarP(&port, "port", "P", defaultPort, "监听服务器端口")
}

// run 运行服务器
func run() (err error) {
	requestLifecycle := newHTTPRequestLifecycle()
	defer func() { err = errors.Join(err, shutdownBackgroundServices(requestLifecycle)) }()
	// 注入会话强踢发布器：auth 触发强踢时经此派发到 WebSocket 连接池及跨实例广播，
	// 保持 auth → notification 单向依赖，规避包循环依赖。
	auth.SessionControlPublisher = notification.PublishSessionControl

	notification.EnsureRealtimeDispatcherStarted()
	dashboard.EnsureMonitorPushStarted()

	engine, err := routers.SetRouters()
	if err != nil {
		return fmt.Errorf("build router failed: %w", err)
	}
	casbinx.StartPolicySync()
	address := fmt.Sprintf("%s:%d", host, port)
	server := newHTTPServer(address, requestLifecycle.wrap(engine))

	errChan := make(chan error, 1)
	go func() {
		log.Logger.Info("API service starting", zap.String("address", address))
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
		close(errChan)
	}()

	return waitForShutdown(server, errChan)
}

// newHTTPServer 使用指定地址和处理器创建 HTTP 服务，并设置超时及请求头限制。
func newHTTPServer(address string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:                address,
		Handler:             handler,
		ReadHeaderTimeout:   defaultReadHeaderTimeout,
		IdleTimeout:         defaultIdleTimeout,
		MaxHeaderBytes:      defaultMaxHeaderBytes,
		MaxHeaderValueCount: defaultMaxHeaderValueCount,
	}
}

// waitForShutdown 等待停机信号或服务退出，并协调 HTTP 服务关闭。
func waitForShutdown(server *http.Server, errChan <-chan error) error {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	select {
	case err, ok := <-errChan:
		if ok && err != nil {
			return err
		}
		return nil
	case sig := <-sigChan:
		log.Logger.Warn("Received API shutdown signal", zap.String("signal", sig.String()))
	}

	ctx, cancel := context.WithTimeout(context.Background(), gracefulShutdownTimout)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		return errors.Join(fmt.Errorf("shutdown http server failed: %w", err), server.Close())
	}
	return nil
}

// shutdownBackgroundServices 也在监听失败和 HTTP 排空超时时执行，先落审计再关闭队列和数据库。
func shutdownBackgroundServices(requestLifecycle *httpRequestLifecycle) error {
	casbinx.StopPolicySync(gracefulShutdownTimout)
	notification.StopRealtimeSubscriber(realtimeShutdownTimeout)
	dashboard.StopMonitorPush(gracefulShutdownTimout)
	if !notification.ShutdownRealtimeDispatcher(realtimeShutdownTimeout) {
		log.Logger.Warn("WebSocket 连接未在全局截止时间内完成关闭")
	}
	if drained, remaining := requestLifecycle.drainAndWait(httpRequestDrainTimeout); !drained {
		// 活跃 handler 仍可能提交业务写入或在 defer 中生成审计；此时关闭队列或数据库
		// 会把可恢复的慢请求转化为确定的数据/审计丢失。保留资源并让进程退出接管最终回收。
		auth.StopLoginLogWorker(loginLogDrainWarnAfter)
		return fmt.Errorf("http request drain timed out with %d active handlers; audit queues and data resources left open", remaining)
	}
	manualNotificationsDrained := notification.StopManualNotificationDelivery(realtimeShutdownTimeout)
	if !middleware.WaitWebSocketAudits(auditDrainTimeout) {
		log.Logger.Warn("等待 WebSocket 断连审计超时")
	}
	auditsDrained, pending := middleware.StopAuditLogQueueDrain(auditDrainTimeout)
	auth.StopLoginLogWorker(loginLogDrainWarnAfter)
	if !auditsDrained {
		// audit worker 可能仍持有 DB 连接；不能再调用 data.Shutdown，
		// 否则会把 drain 超时转化为资源关闭竞态。进程退出时由 OS 最终回收。
		return fmt.Errorf("audit log drain timed out with %d buffered records; data resources left open", pending)
	}
	sys_config.StopSysConfigCacheSyncSubscriber(gracefulShutdownTimout)
	if !manualNotificationsDrained {
		return errors.New("manual notification delivery timed out; data resources left open")
	}
	queueErr := queue.Shutdown()
	if dataErr := data.Shutdown(); dataErr != nil {
		return errors.Join(queueErr, fmt.Errorf("shutdown data resources failed: %w", dataErr))
	}
	if queueErr != nil {
		return queueErr
	}

	log.Logger.Info("API service stopped gracefully")
	return nil
}
