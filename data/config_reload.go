package data

import (
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/wannanbigpig/gin-layout/config"
	"gorm.io/gorm"
)

// ReloadDrainDuration 配置热更后旧连接池保持可用以排空在途请求的等待时长。
var ReloadDrainDuration = 10 * time.Second

// PreparedReload 持有尚未发布的连接；准备失败不能影响当前实例。
type PreparedReload struct {
	// 记录此次是否更换对应的数据源连接。
	mysqlChanged, redisChanged bool
	// 新配置是否停用相应数据源，提交时随连接快照一起发布。
	mysqlDisabled, redisDisabled bool
	// MySQL 的候选及原有连接，原连接在整体发布后排空。
	mysql, previousMysql *gorm.DB
	// Redis 的候选及原有客户端，原客户端在整体发布后排空。
	redis, previousRedis *redis.Client
}

// PrepareReload 为发生配置变更的依赖准备新连接，准备失败时关闭候选连接。
func PrepareReload(cfg *config.Conf, diff config.ConfigDiff) (*PreparedReload, error) {
	p := &PreparedReload{
		mysqlChanged: diff.MysqlChanged, redisChanged: diff.RedisChanged,
		mysqlDisabled: cfg == nil || !cfg.Mysql.Enable,
		redisDisabled: cfg == nil || !cfg.Redis.Enable,
	}
	var err error
	if p.mysqlChanged {
		p.mysql, err = openMysqlFunc(cfg)
		if err != nil {
			p.Abort()
			return nil, fmt.Errorf("mysql prepare failed: %w", err)
		}
	}
	if p.redisChanged {
		p.redis, err = openRedisFunc(cfg)
		if err != nil {
			p.Abort()
			return nil, fmt.Errorf("redis prepare failed: %w", err)
		}
	}
	return p, nil
}

// MysqlDB 返回候选连接，供权限快照在提交前完成校验。
func (p *PreparedReload) MysqlDB() *gorm.DB {
	if p.mysqlChanged {
		return p.mysql
	}
	return currentMysql()
}

// Commit 发布准备好的连接和健康状态，保留旧连接供后续排空。
func (p *PreparedReload) Commit() {
	if p.mysqlChanged {
		mysqlConnection.mu.Lock()
		p.previousMysql = currentMysql()
		mysqlConnection.publishLocked(p.mysql, p.mysqlDisabled)
		mysqlConnection.mu.Unlock()
	}
	if p.redisChanged {
		redisConnection.mu.Lock()
		p.previousRedis = currentRedis()
		redisConnection.publishLocked(p.redis, p.redisDisabled)
		redisConnection.mu.Unlock()
	}
}

// Abort 关闭尚未发布的候选 MySQL 和 Redis 连接。
func (p *PreparedReload) Abort() {
	closePreparedMysql(p.mysql)
	if p.redis != nil {
		_ = p.redis.Close()
	}
}

// Finalize 只在配置与所有依赖均已发布后平滑关闭旧连接。
func (p *PreparedReload) Finalize() {
	oldMysql := p.previousMysql
	oldRedis := p.previousRedis
	mysqlChanged := oldMysql != nil && oldMysql != p.mysql
	redisChanged := oldRedis != nil && oldRedis != p.redis
	if !mysqlChanged && !redisChanged {
		return
	}

	closeOld := func() {
		if mysqlChanged {
			closePreparedMysql(oldMysql)
		}
		if redisChanged {
			_ = oldRedis.Close()
		}
	}

	if ReloadDrainDuration <= 0 {
		closeOld()
		return
	}
	time.AfterFunc(ReloadDrainDuration, closeOld)
}

// closePreparedMysql 关闭候选 GORM 连接背后的 SQL 连接池。
func closePreparedMysql(db *gorm.DB) {
	if conn := getSQLDB(db); conn != nil {
		_ = conn.Close()
	}
}
