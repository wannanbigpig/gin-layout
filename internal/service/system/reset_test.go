package system

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	driver "github.com/go-sql-driver/mysql"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
)

// TestResetSystemDataReturnsErrorWhenMysqlUnavailable 验证 MySQL 尚未初始化时，系统重置返回数据库未初始化错误。
func TestResetSystemDataReturnsErrorWhenMysqlUnavailable(t *testing.T) {
	t.Cleanup(func() {
		if err := data.CloseMysql(); err != nil {
			t.Fatalf("close mysql on cleanup: %v", err)
		}
	})
	if err := data.CloseMysql(); err != nil {
		t.Fatalf("close mysql: %v", err)
	}

	err := NewResetService().ResetSystemData()
	if !errors.Is(err, model.ErrDBUninitialized) {
		t.Fatalf("expected %v, got %v", model.ErrDBUninitialized, err)
	}
}

// TestBuildDatabaseURLUsesInjectedConfig 验证重置服务使用注入的 MySQL 配置构建迁移连接地址。
func TestBuildDatabaseURLUsesInjectedConfig(t *testing.T) {
	service := NewResetServiceWithDeps(ResetServiceDeps{
		ConfigProvider: func() *config.Conf {
			return &config.Conf{
				Mysql: autoload.MysqlConfig{
					Host:     "127.0.0.1",
					Port:     3307,
					Database: "demo",
					Username: "tester",
					Password: "secret",
				},
			}
		},
	})

	got := service.buildDatabaseURL()
	want := "mysql://tester:secret@tcp(127.0.0.1:3307)/demo?charset=utf8mb4&parseTime=True&loc=Local"
	if got != want {
		t.Fatalf("expected %s, got %s", want, got)
	}
}

func TestBuildDatabaseURLPreservesCredentials(t *testing.T) {
	cfg := &config.Conf{Mysql: autoload.MysqlConfig{
		Username: "user+ops", Password: "a+b%20 @:/?", Host: "::1", Port: 3307, Database: "db #1",
	}}
	service := NewResetServiceWithDeps(ResetServiceDeps{ConfigProvider: func() *config.Conf { return cfg }})
	dsn, err := driver.ParseDSN(strings.TrimPrefix(service.buildDatabaseURL(), "mysql://"))
	if err != nil {
		t.Fatal(err)
	}
	user, userErr := url.QueryUnescape(dsn.User)
	password, passwordErr := url.QueryUnescape(dsn.Passwd)
	if userErr != nil || passwordErr != nil || user != cfg.Mysql.Username || password != cfg.Mysql.Password {
		t.Fatal("migration driver did not recover the original credentials")
	}
	if dsn.Addr != "[::1]:3307" || dsn.DBName != cfg.Mysql.Database {
		t.Fatalf("unexpected migration target %s/%s", dsn.Addr, dsn.DBName)
	}
}
