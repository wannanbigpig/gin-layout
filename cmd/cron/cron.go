package cron

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/robfig/cron/v3"
	"github.com/spf13/cobra"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/cmd/bootstrapx"
	"github.com/wannanbigpig/gin-layout/data"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
)

var (
	// Cmd 启动定时调度进程，按任务定义执行或投递任务。
	Cmd = bootstrapx.WrapCommand(&cobra.Command{
		Use:     "cron",
		Short:   "Starting a scheduled task",
		Example: "go-layout cron",
		RunE: func(cmd *cobra.Command, args []string) error {
			return Start()
		},
	}, bootstrapx.Requirements{Data: true, Cache: true})
)

// cronShutdownTimeout 为调度器退出时等待在途任务设置最长时间。
const cronShutdownTimeout = 10 * time.Second

// Start 启动定时任务服务
func Start() error {
	crontab, err := newScheduler()
	if err != nil {
		return err
	}
	cronCtx, cancelCron := context.WithCancel(context.Background())
	defer cancelCron()

	// 先启动调度器，使首次载入任务时可以读取每个已登记条目的实际下次调度时间。
	crontab.Start()
	startRuntimeDefinitionSync(cronCtx, crontab)

	log.Logger.Info("Cron service started successfully")

	// 优雅关闭
	waitForShutdown()
	if err := stopScheduler(crontab, cancelCron, cronShutdownTimeout); err != nil {
		log.Logger.Warn("Cron scheduler shutdown timed out", zap.Error(err), zap.Duration("timeout", cronShutdownTimeout))
	}
	if err := data.Shutdown(); err != nil {
		return fmt.Errorf("shutdown data resources failed: %w", err)
	}
	log.Logger.Info("Cron service stopped gracefully")
	return nil
}

// stopScheduler 取消调度上下文，停止触发新任务并等待在途任务结束。
func stopScheduler(crontab *cron.Cron, cancel context.CancelFunc, timeout time.Duration) error {
	if cancel != nil {
		cancel()
	}
	if crontab == nil {
		return nil
	}
	stopCtx := crontab.Stop()
	return waitForCronStop(stopCtx, timeout)
}

// waitForCronStop 等待调度器完成停机，超出指定时限时返回错误。
func waitForCronStop(stopCtx context.Context, timeout time.Duration) error {
	if stopCtx == nil {
		return nil
	}
	if timeout <= 0 {
		<-stopCtx.Done()
		return nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-stopCtx.Done():
		return nil
	case <-timer.C:
		return fmt.Errorf("cron jobs did not stop within %s", timeout)
	}
}

// newScheduler 创建支持秒级表达式并能捕获任务 panic 的调度器。
func newScheduler() (*cron.Cron, error) {
	logger := &cronLogger{}
	scheduler := cron.New(
		cron.WithSeconds(),
		cron.WithChain(cron.Recover(logger)),
	)
	if scheduler == nil {
		return nil, fmt.Errorf("创建定时任务调度器失败")
	}
	return scheduler, nil
}

// waitForShutdown 等待关闭信号，实现优雅关闭
func waitForShutdown() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go handleSignals(cancel)
	<-ctx.Done()
}

// handleSignals 处理系统信号（SIGINT、SIGTERM）
func handleSignals(cancel context.CancelFunc) {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	sig := <-sigChan
	log.Logger.Warn("Received shutdown signal", zap.String("signal", sig.String()))
	cancel()
}

// cronLogger 定时任务日志记录器
type cronLogger struct{}

// Info 记录信息日志
func (cl *cronLogger) Info(msg string, keysAndValues ...interface{}) {
	log.Logger.Sugar().Infow(msg, keysAndValues...)
}

// Error 将 cron 报告的错误和键值字段写入应用日志。
func (cl *cronLogger) Error(err error, msg string, keysAndValues ...interface{}) {
	log.Logger.With(zap.Error(err)).Sugar().Errorw(msg, keysAndValues...)
}
