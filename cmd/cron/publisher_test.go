package cron

import (
	"errors"
	"testing"

	"github.com/robfig/cron/v3"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/cmd/bootstrapx"
	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/taskoutbox"
)

func TestCronPublisherLifecycle(t *testing.T) {
	t.Cleanup(func() { require.NoError(t, queue.Shutdown()) })
	t.Cleanup(config.ReplaceConfigForTesting(&config.Conf{}))
	require.NoError(t, bootstrapx.InitializePublisher())
	require.Nil(t, queue.PublisherOrNil())
	t.Cleanup(config.UpdateConfigForTesting(func(c *config.Conf) { c.Queue.Enable = true }))
	require.Error(t, bootstrapx.InitializePublisher())
	require.Error(t, queue.PublisherInitError())
	require.Nil(t, queue.InspectorOrNil())
	t.Cleanup(config.UpdateConfigForTesting(func(c *config.Conf) {
		c.Queue.Redis.Host = "127.0.0.1"
		c.Queue.Redis.Port = "6379"
	}))
	require.NoError(t, bootstrapx.InitializePublisher())
	require.NoError(t, queue.PublisherInitError())
	require.NotNil(t, queue.PublisherOrNil())
	require.Nil(t, queue.InspectorOrNil())
	require.NoError(t, queue.Shutdown())
	require.Nil(t, queue.PublisherOrNil())
}

// TestDeliveryRecoveryRechecksTransientErrors 覆盖取连接失败、表检查中断、恢复后补投和旧库退出。
func TestDeliveryRecoveryRechecksTransientErrors(t *testing.T) {
	t.Cleanup(log.ReplaceLoggerForTesting(zap.NewNop()))
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	c := cron.New()
	getDB := func() (*gorm.DB, error) { return db, nil }
	scheduleDeliveryRecovery(t.Context(), c, getDB)
	c.Entries()[0].Job.Run()
	require.Empty(t, c.Entries(), "未迁移的旧库应移除补投任务")

	require.NoError(t, db.Exec("CREATE TABLE task_runs (id INTEGER PRIMARY KEY, task_code TEXT, kind INTEGER, status INTEGER, created_at DATETIME, cancel_requested_at DATETIME)").Error)
	require.NoError(t, db.AutoMigrate(&struct {
		model.TaskOutbox
		ID uint `gorm:"primaryKey;autoIncrement"`
	}{}))
	item := model.TaskOutbox{Kind: taskoutbox.Publish, RunID: 1, DedupeKey: "export", Status: taskoutbox.Pending, Attempts: 5}
	require.NoError(t, db.Create(&item).Error)
	checks := 0
	require.NoError(t, db.Callback().Row().Before("gorm:row").Register("test:metadata", func(tx *gorm.DB) {
		checks++
		if checks == 1 {
			tx.AddError(errors.New("metadata lookup interrupted"))
		}
	}))
	connected := false
	scheduleDeliveryRecovery(t.Context(), c, func() (*gorm.DB, error) {
		if !connected {
			return nil, model.ErrDBUninitialized
		}
		return db, nil
	})
	run := func() {
		require.Len(t, c.Entries(), 1)
		c.Entries()[0].Job.Run()
	}
	run()
	connected = true
	run()
	require.NoError(t, db.First(&item, item.ID).Error)
	require.Equal(t, taskoutbox.Pending, item.Status)
	run()
	require.NoError(t, db.First(&item, item.ID).Error)
	require.Equal(t, taskoutbox.Failed, item.Status, "下一轮应使用同一入口恢复到期记录")
	run()
	require.Equal(t, 2, checks, "同一连接正常运行后不再轮询元数据")
}
