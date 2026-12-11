package tests

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	migrateDatabase "github.com/golang-migrate/migrate/v4/database"
	migrateMySQL "github.com/golang-migrate/migrate/v4/database/mysql"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
)

// testMySQLTimeout 为多个进程同时执行测试库 DDL 和迁移预留时间。
const testMySQLTimeout = 2 * time.Minute

// prepareTestMySQL 在测试配置指向的服务器上创建并迁移本进程专用数据库。
// cfg 必须是本进程的配置副本，返回的清理函数只删除本次成功创建的数据库。
func prepareTestMySQL(ctx context.Context, cfg *config.Conf) (cleanup func() error, err error) {
	if cfg == nil || !cfg.Mysql.Enable {
		return nil, errors.New("接口测试必须在专用配置中启用真实 MySQL")
	}
	serverDSN, err := mysqlDriver.ParseDSN(data.GenerateDSN(cfg))
	if err != nil || serverDSN.Addr == "" || serverDSN.DBName == "" {
		return nil, errors.New("接口测试必须配置 mysql.host 和 mysql.database")
	}
	serverDSN.DBName = ""
	serverDSN.ReadTimeout = testMySQLTimeout
	serverDSN.WriteTimeout = testMySQLTimeout
	server, err := sql.Open("mysql", serverDSN.FormatDSN())
	if err != nil {
		return nil, fmt.Errorf("打开测试 MySQL 连接: %w", err)
	}

	id, err := uuid.NewRandom()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("生成临时测试库名称: %w", err), server.Close())
	}
	schema := fmt.Sprintf("go_layout_test_%x", id[:])
	// 名称只含固定前缀与 UUID 十六进制字符。创建失败时不能清理，避免删除尚未拥有的数据库。
	if _, err := server.ExecContext(ctx, "CREATE DATABASE `"+schema+"` CHARACTER SET utf8mb4"); err != nil {
		return nil, errors.Join(fmt.Errorf("创建临时测试库 %s（需要 CREATE DATABASE 权限）: %w", schema, err), server.Close())
	}
	cleanup = sync.OnceValue(func() error {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), testMySQLTimeout)
		defer cancel()
		_, dropErr := server.ExecContext(cleanupCtx, "DROP DATABASE IF EXISTS `"+schema+"`")
		if dropErr != nil {
			dropErr = fmt.Errorf("清理临时测试库 %s: %w", schema, dropErr)
		}
		return errors.Join(dropErr, server.Close())
	})

	migrationDSN := *serverDSN
	migrationDSN.DBName = schema
	migrationDSN.MultiStatements = true
	if err := migrateTestMySQL(ctx, &migrationDSN); err != nil {
		return nil, errors.Join(fmt.Errorf("初始化临时测试库 %s: %w", schema, err), cleanup())
	}
	cfg.Mysql.Database = schema
	return cleanup, nil
}

// migrateTestMySQL 使用仓库的向上迁移为新建数据库准备表结构和初始数据。
func migrateTestMySQL(ctx context.Context, dsn *mysqlDriver.Config) (err error) {
	rootPath, err := projectRootPath()
	if err != nil {
		return err
	}
	source, err := iofs.New(os.DirFS(filepath.Join(rootPath, "data")), "migrations")
	if err != nil {
		return fmt.Errorf("读取测试库迁移目录: %w", err)
	}
	defer func() { err = errors.Join(err, source.Close()) }()

	pool, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, pool.Close()) }()
	conn, err := pool.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	// 每个进程拥有不同的数据库，迁移无需争用 MySQL 全局命名锁。
	driver, err := migrateMySQL.WithConnection(ctx, conn, &migrateMySQL.Config{
		DatabaseName:     dsn.DBName,
		NoLock:           true,
		StatementTimeout: testMySQLTimeout,
	})
	if err != nil {
		return err
	}
	migrator, err := migrate.NewWithInstance("iofs", source, "mysql", driver)
	if err != nil {
		return err
	}
	err = migrator.Up()
	var migrationErr migrateDatabase.Error
	if errors.As(err, &migrationErr) && migrationErr.OrigErr != nil {
		// 驱动错误里的 Query 可能包含整份迁移文件，只保留底层错误。
		return migrationErr.OrigErr
	}
	return err
}
