package cron

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/robfig/cron/v3"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/cmd/bootstrapx"
	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	_ "github.com/wannanbigpig/gin-layout/internal/queue/asynqx"
	"github.com/wannanbigpig/gin-layout/internal/service/taskcenter"
	"github.com/wannanbigpig/gin-layout/internal/taskoutbox"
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

	if err := bootstrapx.InitializePublisher(); err != nil {
		log.Logger.Warn("队列发布器初始化失败，直接执行的定时任务继续运行", zap.Error(err))
	}
	if config.GetConfig().Queue.Enable {
		scheduleDeliveryRecovery(cronCtx, crontab, func() (*gorm.DB, error) { return model.GetDB() })
	}

	// 先启动调度器，使首次载入任务时可以读取每个已登记条目的实际下次调度时间。
	crontab.Start()
	startRuntimeDefinitionSync(cronCtx, crontab)

	log.Logger.Info("Cron service started successfully")

	// 优雅关闭
	waitForShutdown()
	if err := stopScheduler(crontab, cancelCron, cronShutdownTimeout); err != nil {
		log.Logger.Warn("Cron scheduler shutdown timed out", zap.Error(err), zap.Duration("timeout", cronShutdownTimeout))
	}
	if err := errors.Join(queue.Shutdown(), data.Shutdown()); err != nil {
		return fmt.Errorf("shutdown cron resources failed: %w", err)
	}
	log.Logger.Info("Cron service stopped gracefully")
	return nil
}

// scheduleDeliveryRecovery 只注册一个补投入口。数据库暂不可用时下轮重查，确认旧库才移除调度。
func scheduleDeliveryRecovery(ctx context.Context, crontab *cron.Cron, getDB func() (*gorm.DB, error)) {
	var id cron.EntryID
	var checked *gorm.DB
	var lastCheck time.Time
	job := cron.SkipIfStillRunning(&cronLogger{})(cron.FuncJob(func() {
		db, err := getDB()
		if err != nil {
			log.Logger.Warn("任务投递数据库暂不可用，下次调度重试", zap.Error(err))
			return
		}
		if db != checked {
			installed, err := taskoutbox.Available(db.WithContext(ctx))
			if err != nil {
				log.Logger.Warn("检查任务投递表失败，下次调度重试", zap.Error(err))
				return
			}
			if !installed {
				log.Logger.Warn("缺少 task_outbox 表，可靠投递恢复未启用，请执行数据库迁移后重启")
				crontab.Remove(id)
				return
			}
			checked = db
		}
		// 复用补投入口，低频检查积压和缺少退出回执的取消申请。
		if time.Since(lastCheck) >= taskWaitWarning {
			lastCheck = time.Now()
			warnDelayedTasks(ctx, db, lastCheck)
		}
		svc := taskcenter.NewTaskCenterServiceWithDeps(taskcenter.TaskCenterServiceDeps{DB: db})
		if err := svc.RecoverDeliveries(ctx); err != nil && ctx.Err() == nil {
			log.Logger.Warn("任务投递恢复失败", zap.Error(err))
		}
	}))
	id = crontab.Schedule(cron.Every(5*time.Second), job)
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

// taskWaitWarning 为最早排队任务和取消申请的日志告警间隔，不作为判定任务失败的时限。
const taskWaitWarning = 5 * time.Minute

// warnDelayedTasks 只检查最早仍在等待的运行，告警不推断业务终态。
func warnDelayedTasks(ctx context.Context, db *gorm.DB, now time.Time) {
	for _, status := range []uint8{model.TaskRunStatusPending, model.TaskRunStatusCanceling} {
		since := "created_at"
		if status == model.TaskRunStatusCanceling {
			since = "cancel_requested_at"
		}
		var run model.TaskRun
		err := db.WithContext(ctx).Select("id", "task_code", since).Where("kind = ? AND status = ? AND "+since+" <= ?", model.TaskKindAsync, status, now.Add(-taskWaitWarning)).Order(since).Limit(1).Find(&run).Error
		if err != nil {
			log.Logger.Warn("检查异步任务等待时间失败", zap.Error(err))
		} else if run.ID != 0 {
			log.Logger.Warn("异步任务排队或等待取消确认超过五分钟", zap.Uint("run_id", run.ID), zap.String("task_code", run.TaskCode), zap.Uint8("status", status))
		}
	}
}
