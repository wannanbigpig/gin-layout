package admin_test

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	sysconfig "github.com/wannanbigpig/gin-layout/internal/service/sys_config"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func TestSystemConfigUpdateCannotResurrectDeletedRow(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	config := model.SysConfig{ConfigKey: uniqueCompactTestName("configrace"), ConfigValue: "before"}
	require.NoError(t, db.Create(&config).Error)
	t.Cleanup(func() {
		require.NoError(t, model.NewSysConfigI18n().DeleteByConfigIDs([]uint{config.ID}, db))
		require.NoError(t, db.Unscoped().Delete(&config).Error)
	})
	require.NoError(t, model.NewSysConfigI18n().UpsertConfigNames(config.ID, map[string]string{"zh-CN": "修改前"}, db))

	reached, release := make(chan struct{}), make(chan struct{})
	var paused atomic.Bool
	var resumeOnce sync.Once
	resume := func() { resumeOnce.Do(func() { close(release) }) }
	callback := uniqueTestName("pause_config_write")
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "sys_config" && paused.CompareAndSwap(false, true) {
			close(reached)
			<-release
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Update().Remove(callback)) })
	defer resume()

	service := sysconfig.NewSysConfigService()
	updated := make(chan error, 1)
	go func() {
		_, err := service.UpdateWithAuditDiff(&form.UpdateSysConfig{Id: config.ID, SysConfigPayload: form.SysConfigPayload{
			ConfigKey: config.ConfigKey, ConfigValue: "after", ConfigNameI18n: map[string]string{"en-US": "After"},
		}})
		updated <- err
	}()
	awaitFileQuery(t, reached)

	// 根据能否取得行锁稳定选择顺序。旧写法到达写入时未锁定记录，此时先完成删除。
	lockErr := db.Transaction(func(tx *gorm.DB) error {
		return tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).First(&model.SysConfig{}, config.ID).Error
	})
	if lockErr == nil {
		_, err := service.DeleteWithAuditDiff(config.ID)
		require.NoError(t, err)
	} else {
		require.ErrorIs(t, lockErr, gorm.ErrRecordNotFound)
	}
	resume()
	var updateErr error
	select {
	case updateErr = <-updated:
	case <-time.After(5 * time.Second):
		t.Fatal("system config update did not finish")
	}
	if lockErr == nil {
		var business *e.BusinessError
		require.True(t, errors.As(updateErr, &business), "update after deletion must return not found, got %v", updateErr)
		require.Equal(t, e.NotFound, business.GetCode())
	} else {
		require.NoError(t, updateErr)
		_, err := service.DeleteWithAuditDiff(config.ID)
		require.NoError(t, err)
	}

	var stored model.SysConfig
	require.NoError(t, db.Unscoped().First(&stored, config.ID).Error)
	require.NotZero(t, stored.DeletedAt)
	names, err := model.NewSysConfigI18n().LocaleNameMapByConfigID(config.ID)
	require.NoError(t, err)
	require.Empty(t, names)
}
