package redisutil

import (
	"crypto/sha256"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/wannanbigpig/gin-layout/config"
)

// Channel 隔离共享 Redis 实例中的应用、环境和逻辑库；Pub/Sub 本身不隔离 DB。
func Channel(name string) string {
	cfg := config.GetConfig()
	database := 0
	if cfg != nil {
		database = cfg.Redis.Database
	}
	return fmt.Sprintf("%s:db%d:%s", deploymentNamespace(cfg), database, name)
}

// MySQLPermissionKey 按部署和 MySQL 数据源区分权限缓存。同库的各进程共享键，凭据和连接池设置不会影响键名。
func MySQLPermissionKey(name string) string {
	cfg := config.GetConfig()
	source := ""
	if cfg != nil {
		mysql := cfg.Mysql
		address := net.JoinHostPort(strings.Trim(mysql.Host, "[]"), strconv.Itoa(int(mysql.Port)))
		source = address + "\x00" + mysql.Database
	}
	// Redis 本身已隔离不同逻辑库，键不依赖可能正在热切的 Redis 配置。
	return fmt.Sprintf("%s:mysql:%x:%s", deploymentNamespace(cfg), sha256.Sum256([]byte(source)), name)
}

// deploymentNamespace 返回应用和环境的缓存命名空间，保留两个名称各自的边界。
func deploymentNamespace(cfg *config.Conf) string {
	namespace, environment := "go_layout", "default"
	if cfg != nil {
		if value := strings.TrimSpace(cfg.Queue.Namespace); value != "" {
			namespace = value
		}
		if value := strings.TrimSpace(cfg.AppEnv); value != "" {
			environment = value
		}
	}
	return url.PathEscape(namespace) + ":" + url.PathEscape(environment)
}
