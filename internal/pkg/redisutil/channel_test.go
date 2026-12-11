package redisutil

import (
	"testing"

	"github.com/wannanbigpig/gin-layout/config"
)

func TestChannelIsolatesLogicalDatabasesAndEnvironments(t *testing.T) {
	restore := config.UpdateConfigForTesting(func(cfg *config.Conf) { cfg.Queue.Namespace = "app"; cfg.AppEnv = "test"; cfg.Redis.Database = 1 })
	first := Channel("events")
	restore()
	restore = config.UpdateConfigForTesting(func(cfg *config.Conf) { cfg.Queue.Namespace = "app"; cfg.AppEnv = "test"; cfg.Redis.Database = 2 })
	second := Channel("events")
	restore()
	restore = config.UpdateConfigForTesting(func(cfg *config.Conf) { cfg.Queue.Namespace = "app"; cfg.AppEnv = "production"; cfg.Redis.Database = 1 })
	defer restore()
	if first == second || first == Channel("events") {
		t.Fatal("Pub/Sub scopes collided")
	}
}

func TestMySQLPermissionKeyUsesStableLogicalSource(t *testing.T) {
	restore := config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Mysql.Host, cfg.Mysql.Port, cfg.Mysql.Database = "mysql.example.com", 3306, "shared"
	})
	t.Cleanup(restore)
	first := MySQLPermissionKey("permission")
	restoreUpdated := config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Mysql.Username, cfg.Mysql.Password = "new-user", "new-password"
		cfg.Mysql.MaxIdleConns++
		cfg.Redis.Database++
	})
	second := MySQLPermissionKey("permission")
	restoreUpdated()
	if first != second {
		t.Fatal("same MySQL database acquired a different key")
	}
	for _, tc := range []struct {
		name   string
		change func(*config.Conf)
	}{
		{"host", func(cfg *config.Conf) { cfg.Mysql.Host = "mysql-other.example.com" }},
		{"port", func(cfg *config.Conf) { cfg.Mysql.Port++ }},
		{"database", func(cfg *config.Conf) { cfg.Mysql.Database = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(config.UpdateConfigForTesting(tc.change))
			if MySQLPermissionKey("permission") == first {
				t.Fatal("different MySQL source reused the cached key")
			}
		})
	}
}
