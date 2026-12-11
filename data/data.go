package data

import (
	"errors"
	"fmt"
	"sync"

	c "github.com/wannanbigpig/gin-layout/config"
)

var (
	// initMu 串行执行数据源的初始化与关闭。
	initMu sync.Mutex
	// initErr 保存最近一次 InitData 汇总的数据源初始化错误。
	initErr error
)

// InitData 按配置初始化启用的数据源。
func InitData() error {
	initMu.Lock()
	defer initMu.Unlock()

	cfg := c.GetConfig()
	var errs []error

	if cfg.Mysql.Enable {
		if err := ensureMysqlInitialized(cfg); err != nil {
			errs = append(errs, fmt.Errorf("mysql init error: %w", err))
		}
	}

	if cfg.Redis.Enable {
		if err := ensureRedisInitialized(cfg); err != nil {
			errs = append(errs, fmt.Errorf("redis init error: %w", err))
		}
	}

	if cfg.MongoDB.Enable && MongoDB() == nil {
		db, err := openMongoDB(cfg.MongoDB)
		if err != nil {
			errs = append(errs, fmt.Errorf("mongodb init error: %w", err))
		} else {
			mongoDatabase.Store(db)
		}
	}

	if len(errs) > 0 {
		initErr = errors.Join(errs...)
		return initErr
	}

	initErr = nil
	return initErr
}

// Shutdown 关闭当前已初始化的数据源。
func Shutdown() error {
	initMu.Lock()
	defer initMu.Unlock()

	var firstErr error

	if err := CloseRedis(); err != nil && firstErr == nil {
		firstErr = err
	}
	if err := CloseMysql(); err != nil && firstErr == nil {
		firstErr = err
	}
	if db := mongoDatabase.Swap(nil); db != nil {
		if err := disconnectMongoDB(db.Client()); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	return firstErr
}
