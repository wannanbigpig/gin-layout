package data

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"

	c "github.com/wannanbigpig/gin-layout/config"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"go.uber.org/zap"
)

var (
	mysqlDB        *gorm.DB
	mysqlInitError error
	mysqlValue     atomic.Value
	mysqlMu        sync.Mutex
	mysqlHealth    = newRuntimeHealthCache(defaultRuntimeHealthTTL)
	openMysqlFunc  = openMysql
)

type mysqlSlot struct {
	db *gorm.DB
	// revision 标识此次发布的连接，供内存数据权限缓存区分切库前后的取值。
	revision uint64
	// disabled 区分显式禁用与尚未初始化，阻止旧配置触发惰性重建。
	disabled bool
}

const mysqlProbeTimeout = 2 * time.Second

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

// GenerateDSN 生成带固定连接参数的 MySQL DSN。
func GenerateDSN(cfg *c.Conf) string {
	// 防御性编码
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

func ensureMysqlInitialized(cfg *c.Conf) error {
	if currentMysql() != nil || mysqlDisabled() {
		return nil
	}

	mysqlMu.Lock()
	defer mysqlMu.Unlock()

	if currentMysql() != nil || mysqlDisabled() {
		return nil
	}

	next, err := openMysqlFunc(cfg)
	if err != nil {
		mysqlInitError = err
		mysqlHealth.Reset()
		return err
	}

	mysqlDB = next
	mysqlValue.Store(mysqlSlot{db: next, revision: MysqlConnectionRevision() + 1})
	mysqlInitError = nil
	if next != nil {
		mysqlHealth.SeedReady()
	} else {
		mysqlHealth.Reset()
	}
	return nil
}

func reloadMysql(cfg *c.Conf) error {
	mysqlMu.Lock()
	defer mysqlMu.Unlock()

	next, err := openMysqlFunc(cfg)
	if err != nil {
		return err
	}

	old := currentMysql()
	oldSQLDB := getSQLDB(old)
	mysqlDB = next
	mysqlValue.Store(mysqlSlot{db: next, revision: MysqlConnectionRevision() + 1, disabled: cfg == nil || !cfg.Mysql.Enable})
	mysqlInitError = nil
	if next != nil {
		mysqlHealth.SeedReady()
	} else {
		mysqlHealth.Reset()
	}
	if oldSQLDB != nil {
		if err := oldSQLDB.Close(); err != nil {
			log.Logger.Warn("关闭旧 MySQL 连接池失败", zap.Error(err))
		}
	}
	return nil
}

func openMysql(cfg *c.Conf) (*gorm.DB, error) {
	if cfg == nil || !cfg.Mysql.Enable {
		return nil, nil
	}
	// Validate configuration parameters
	if cfg.Mysql.MaxIdleConns < 0 || cfg.Mysql.MaxOpenConns < 0 || cfg.Mysql.MaxLifetime < 0 {
		return nil, fmt.Errorf("invalid MySQL configuration: MaxIdleConns, MaxOpenConns, and MaxLifetime must be non-negative")
	}

	// Initialize logger
	logConfig := logger.New(
		WriterLog{},
		logger.Config{
			SlowThreshold:             0,
			LogLevel:                  logger.LogLevel(cfg.Mysql.LogLevel),
			IgnoreRecordNotFoundError: false,
			Colorful:                  false,
		},
	)

	// Configure GORM settings
	configs := &gorm.Config{
		NamingStrategy: schema.NamingStrategy{
			TablePrefix: cfg.Mysql.TablePrefix,
		},
		Logger:                 logConfig,
		SkipDefaultTransaction: true,
		// 由下方显式 Ping 统一负责失败关闭，避免自动 Ping 丢失候选连接。
		DisableAutomaticPing: true,
	}

	// Open database connection
	dsn := GenerateDSN(cfg)
	db, err := gorm.Open(mysql.Open(dsn), configs)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to MySQL: %s", err.Error())
	}

	// Get underlying sql.DB and configure connection pool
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
	if mysqlDisabled() {
		return nil
	}
	if db := currentMysql(); db != nil {
		return db
	}
	_ = ensureMysqlInitialized(c.GetConfig())
	return currentMysql()
}

// MysqlInitError 返回 MySQL 初始化阶段记录的错误。
func MysqlInitError() error {
	mysqlMu.Lock()
	defer mysqlMu.Unlock()
	return mysqlInitError
}

// MysqlRuntimeStatus 返回带缓存的 MySQL 运行时健康探测结果。
func MysqlRuntimeStatus() RuntimeHealthStatus {
	db := MysqlDB()
	if db == nil {
		mysqlHealth.Reset()
		return RuntimeHealthStatus{
			Ready:     false,
			Error:     mysqlUnavailableError(),
			CheckedAt: time.Now(),
		}
	}
	status := mysqlHealth.Check(func() error {
		return mysqlRuntimeProbe(db)
	})
	if !status.Ready && status.Error == nil {
		status.Error = mysqlUnavailableError()
	}
	return status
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
	mysqlMu.Lock()
	defer mysqlMu.Unlock()

	current := currentMysql()
	mysqlDB = nil
	mysqlValue.Store(mysqlSlot{revision: MysqlConnectionRevision() + 1})
	mysqlInitError = nil
	mysqlHealth.Reset()
	if current == nil {
		return nil
	}

	sqlDB := getSQLDB(current)
	if sqlDB == nil {
		return nil
	}
	return sqlDB.Close()
}

// MysqlConnectionRevision 返回当前进程已发布的连接版本，供与业务库绑定的本地缓存隔离切库前后的结果。
func MysqlConnectionRevision() uint64 {
	slot, _ := mysqlValue.Load().(mysqlSlot)
	return slot.revision
}

func currentMysql() *gorm.DB {
	if slot, ok := mysqlValue.Load().(mysqlSlot); ok {
		return slot.db
	}
	return mysqlDB
}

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

func mysqlUnavailableError() error {
	if initErr := MysqlInitError(); initErr != nil {
		return initErr
	}
	return ErrDBUnavailable
}

// ErrDBUnavailable 表示 MySQL 连接当前不可用。
var ErrDBUnavailable = errors.New("mysql connection is unavailable")

func mysqlDisabled() bool {
	slot, ok := mysqlValue.Load().(mysqlSlot)
	return ok && slot.disabled
}
