package data

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	c "github.com/wannanbigpig/gin-layout/config"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"go.uber.org/zap"
)

var (
	// mysqlConnection 管理进程共享的 MySQL 连接、建连失败冷却和就绪探测。
	mysqlConnection = connectionState[gorm.DB]{health: newRuntimeHealthCache(defaultRuntimeHealthTTL)}
	// openMysqlFunc 为初始化和配置重载创建并探测 MySQL 连接，测试可替换此函数。
	openMysqlFunc = openMysql
)

// mysqlProbeTimeout 为 MySQL 就绪探测设置超时。
const mysqlProbeTimeout = 2 * time.Second

// mysqlRuntimeProbe 在探测超时内向 MySQL 连接池发送 Ping，返回当前连接是否可用。
var mysqlRuntimeProbe = func(db *gorm.DB) error {
	sqlDB := getSQLDB(db)
	if sqlDB == nil {
		return errors.New("mysql sql.DB is unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), mysqlProbeTimeout)
	defer cancel()
	return sqlDB.PingContext(ctx)
}

// Writer 定义 GORM 自定义日志写入接口。
type Writer interface {
	// Printf 按格式写入数据库日志消息。
	Printf(string, ...interface{})
}

// WriterLog 将 GORM SQL 日志转发到项目日志组件。
type WriterLog struct{}

// Printf 实现 GORM logger.Writer 接口。
func (w WriterLog) Printf(format string, args ...interface{}) {
	if c.GetConfig().Mysql.PrintSql {
		log.Logger.Sugar().Infof(format, args...)
	}
}

// GenerateDSN 生成 MySQL DSN，未指定主机或数据库时返回空串。
func GenerateDSN(cfg *c.Conf) string {
	if cfg == nil || cfg.Mysql.Host == "" || cfg.Mysql.Database == "" {
		return ""
	}

	// 使用驱动自身的 DSN 编码；凭据不是 URL query，不能预先 QueryEscape。
	dsn := driver.NewConfig()
	dsn.User = cfg.Mysql.Username
	dsn.Passwd = cfg.Mysql.Password
	dsn.Net = "tcp"
	dsn.Addr = net.JoinHostPort(strings.Trim(cfg.Mysql.Host, "[]"), strconv.Itoa(int(cfg.Mysql.Port)))
	dsn.DBName = cfg.Mysql.Database
	dsn.Params = map[string]string{"charset": "utf8mb4"}
	dsn.ParseTime = true
	dsn.Loc = time.Local
	dsn.Timeout = 5 * time.Second
	dsn.ReadTimeout = 30 * time.Second
	dsn.WriteTimeout = 60 * time.Second
	return dsn.FormatDSN()
}

// ensureMysqlInitialized 在需要时初始化共享 MySQL 连接，并向调用方返回初始化错误。
func ensureMysqlInitialized(cfg *c.Conf) error {
	_, err := mysqlConnection.getOrOpen(cfg, openMysqlFunc)
	return err
}

// reloadMysql 按新配置重建或停用 MySQL 连接并更新运行状态。
func reloadMysql(cfg *c.Conf) error {
	mysqlConnection.mu.Lock()
	defer mysqlConnection.mu.Unlock()

	next, err := openMysqlFunc(cfg)
	if err != nil {
		return err
	}

	old := currentMysql()
	oldSQLDB := getSQLDB(old)
	mysqlConnection.publishLocked(next, cfg == nil || !cfg.Mysql.Enable)
	if oldSQLDB != nil {
		if err := oldSQLDB.Close(); err != nil {
			log.Logger.Warn("关闭旧 MySQL 连接池失败", zap.Error(err))
		}
	}
	return nil
}

// openMysql 按配置打开并检查 MySQL 连接，设置 GORM 和底层连接池。
func openMysql(cfg *c.Conf) (*gorm.DB, error) {
	if cfg == nil || !cfg.Mysql.Enable {
		return nil, nil
	}
	if cfg.Mysql.MaxIdleConns < 0 || cfg.Mysql.MaxOpenConns < 0 || cfg.Mysql.MaxLifetime < 0 {
		return nil, fmt.Errorf("invalid MySQL configuration: MaxIdleConns, MaxOpenConns, and MaxLifetime must be non-negative")
	}
	dsn := GenerateDSN(cfg)
	if dsn == "" {
		return nil, errors.New("mysql.host and mysql.database must both be set when MySQL is enabled")
	}

	logConfig := logger.New(
		WriterLog{},
		logger.Config{
			SlowThreshold:             0,
			LogLevel:                  logger.LogLevel(cfg.Mysql.LogLevel),
			IgnoreRecordNotFoundError: false,
			ParameterizedQueries:      true,
			Colorful:                  false,
		},
	)

	configs := &gorm.Config{
		Logger:                 logConfig,
		SkipDefaultTransaction: true,
		// 由下方显式 Ping 统一负责失败关闭，避免自动 Ping 丢失候选连接。
		DisableAutomaticPing: true,
	}

	db, err := gorm.Open(mysql.Open(dsn), configs)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to MySQL: %s", err.Error())
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("failed to get sql.DB: %s", err.Error())
	}

	sqlDB.SetMaxIdleConns(cfg.Mysql.MaxIdleConns)
	sqlDB.SetMaxOpenConns(cfg.Mysql.MaxOpenConns)
	sqlDB.SetConnMaxLifetime(cfg.Mysql.MaxLifetime)
	if err := sqlDB.Ping(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("failed to ping MySQL: %s", err.Error())
	}

	return db, nil
}

// MysqlDB 返回当前生效的 MySQL 连接实例。
func MysqlDB() *gorm.DB {
	db, _ := mysqlConnection.getOrOpen(c.GetConfig(), openMysqlFunc)
	return db
}

// MysqlConnectionRevision 返回当前进程已发布的连接版本，供与业务库绑定的本地缓存隔离切库前后的结果。
func MysqlConnectionRevision() uint64 {
	return mysqlConnection.current().revision
}

// MysqlInitError 返回 MySQL 初始化阶段记录的错误。
func MysqlInitError() error {
	return mysqlConnection.current().initErr
}

// MysqlRuntimeStatus 返回带缓存的 MySQL 运行时健康探测结果。
func MysqlRuntimeStatus() RuntimeHealthStatus {
	db, err := mysqlConnection.getOrOpen(c.GetConfig(), openMysqlFunc)
	if db == nil {
		if err == nil {
			err = ErrDBUnavailable
		}
		return RuntimeHealthStatus{Error: err, CheckedAt: time.Now()}
	}
	return mysqlConnection.health.Check(func() error {
		return mysqlRuntimeProbe(db)
	})
}

// MysqlReady 判断 MySQL 当前是否可用。
func MysqlReady() bool {
	return MysqlRuntimeStatus().Ready
}

// ReloadMysql 重新加载 MySQL 连接。
func ReloadMysql(cfg *c.Conf) error {
	return reloadMysql(cfg)
}

// CloseMysql 关闭当前 MySQL 连接池。
func CloseMysql() error {
	mysqlConnection.mu.Lock()
	defer mysqlConnection.mu.Unlock()

	current := currentMysql()
	mysqlConnection.publishLocked(nil, false)
	if current == nil {
		return nil
	}

	sqlDB := getSQLDB(current)
	if sqlDB == nil {
		return nil
	}
	return sqlDB.Close()
}

// currentMysql 读取当前发布的 GORM 连接。
func currentMysql() *gorm.DB {
	return mysqlConnection.current().conn
}

// getSQLDB 从 GORM 句柄取得底层 SQL 连接池，无法取得时返回 nil。
func getSQLDB(db *gorm.DB) *sql.DB {
	if db == nil {
		return nil
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil
	}
	return sqlDB
}

// ErrDBUnavailable 表示 MySQL 连接当前不可用。
var ErrDBUnavailable = errors.New("mysql connection is unavailable")
