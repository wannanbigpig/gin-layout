package config

import (
	"maps"
	"reflect"

	"github.com/wannanbigpig/gin-layout/config/autoload"
)

// QueueBroker 保存当前 Asynq 实际使用的 Redis 连接参数。
type QueueBroker struct {
	autoload.QueueRedisConfig      // Asynq 连接队列 Redis 所需的地址、凭据与库号。
	Enabled                   bool // 所选 Redis 连接是否启用。
}

// QueueBroker 返回当前队列实际使用的 Redis 配置，热更新后优先使用已启动客户端的配置。
func (c *Conf) QueueBroker() QueueBroker {
	if c.activeQueueBroker != nil {
		return *c.activeQueueBroker
	}
	if !c.Queue.UseDefaultRedis {
		return QueueBroker{QueueRedisConfig: c.Queue.Redis, Enabled: true}
	}
	return QueueBroker{
		QueueRedisConfig: autoload.QueueRedisConfig{
			Host: c.Redis.Host, Port: c.Redis.Port, Password: c.Redis.Password, Database: c.Redis.Database,
		},
		Enabled: c.Redis.Enable,
	}
}

// queueWithActiveWorkers 保留已创建的发布器和 worker 的启动参数。审计策略沿用新配置。
func queueWithActiveWorkers(next, active autoload.QueueConfig) autoload.QueueConfig {
	next.Enable = active.Enable
	next.UseDefaultRedis = active.UseDefaultRedis
	next.Redis = active.Redis
	next.Namespace = active.Namespace
	next.Concurrency = active.Concurrency
	next.StrictPriority = active.StrictPriority
	next.ConsumeCronFallback = active.ConsumeCronFallback
	next.Queues = maps.Clone(active.Queues)
	return next
}

// BuildConfigDiff 生成配置差异摘要。
func BuildConfigDiff(oldConfig, newConfig *Conf) ConfigDiff {
	diff := ConfigDiff{}
	if oldConfig == nil || newConfig == nil {
		return diff
	}

	diff.LoggerChanged = !reflect.DeepEqual(oldConfig.Logger, newConfig.Logger)
	oldMysql, newMysql := oldConfig.Mysql, newConfig.Mysql
	for _, field := range []struct {
		name    string
		changed bool
	}{
		{"mysql.enable", oldMysql.Enable != newMysql.Enable},
		{"mysql.host", oldMysql.Host != newMysql.Host},
		{"mysql.port", oldMysql.Port != newMysql.Port},
		{"mysql.database", oldMysql.Database != newMysql.Database},
	} {
		if field.changed {
			diff.MysqlSourceChanged = true
			diff.RestartRequiredFields = append(diff.RestartRequiredFields, field.name)
		}
	}
	diff.MysqlChanged = !diff.MysqlSourceChanged && oldMysql != newMysql
	diff.RedisChanged = !reflect.DeepEqual(oldConfig.Redis, newConfig.Redis)
	diff.JWTChanged = !reflect.DeepEqual(oldConfig.Jwt, newConfig.Jwt)
	diff.JWTSecretChanged = oldConfig.Jwt.SecretKey != newConfig.Jwt.SecretKey
	diff.CredentialEncryptionKeyChanged = oldConfig.Security.CredentialEncryptionKey != newConfig.Security.CredentialEncryptionKey
	diff.BaseURLChanged = oldConfig.BaseURL != newConfig.BaseURL
	diff.CORSChanged = !reflect.DeepEqual(oldConfig.CorsOrigins, newConfig.CorsOrigins) ||
		!reflect.DeepEqual(oldConfig.CorsMethods, newConfig.CorsMethods) ||
		!reflect.DeepEqual(oldConfig.CorsHeaders, newConfig.CorsHeaders) ||
		!reflect.DeepEqual(oldConfig.CorsExposeHeaders, newConfig.CorsExposeHeaders) ||
		oldConfig.CorsMaxAge != newConfig.CorsMaxAge ||
		oldConfig.CorsCredentials != newConfig.CorsCredentials
	diff.TrustedProxiesChanged = !reflect.DeepEqual(oldConfig.TrustedProxies, newConfig.TrustedProxies)
	diff.LightAppChanged = oldConfig.BasePath != newConfig.BasePath ||
		oldConfig.AppEnv != newConfig.AppEnv ||
		oldConfig.Debug != newConfig.Debug ||
		oldConfig.WatchConfig != newConfig.WatchConfig ||
		oldConfig.Language != newConfig.Language ||
		oldConfig.AllowDegradedStartup != newConfig.AllowDegradedStartup

	if diff.LoggerChanged {
		diff.ChangedFields = append(diff.ChangedFields, "logger.*")
	}
	if diff.MysqlChanged || diff.MysqlSourceChanged {
		diff.ChangedFields = append(diff.ChangedFields, "mysql.*")
	}
	if oldConfig.MongoDB != newConfig.MongoDB {
		diff.ChangedFields = append(diff.ChangedFields, "mongodb.*")
		diff.RestartRequiredFields = append(diff.RestartRequiredFields, "mongodb.*")
	}
	if diff.RedisChanged {
		diff.ChangedFields = append(diff.ChangedFields, "redis.*")
	}
	if oldConfig.Cache.Driver != newConfig.Cache.Driver {
		diff.ChangedFields = append(diff.ChangedFields, "cache.driver")
		diff.RestartRequiredFields = append(diff.RestartRequiredFields, "cache.driver")
	}
	if !reflect.DeepEqual(queueWithActiveWorkers(newConfig.Queue, oldConfig.Queue), newConfig.Queue) ||
		(oldConfig.Queue.Enable && oldConfig.QueueBroker() != newConfig.QueueBroker()) {
		diff.ChangedFields = append(diff.ChangedFields, "queue.broker/worker")
		diff.RestartRequiredFields = append(diff.RestartRequiredFields, "queue.broker/worker")
	}
	if diff.JWTChanged {
		diff.ChangedFields = append(diff.ChangedFields, "jwt.*")
	}
	if diff.JWTSecretChanged {
		diff.ChangedFields = append(diff.ChangedFields, "jwt.secret_key")
		diff.RestartRequiredFields = append(diff.RestartRequiredFields, "jwt.secret_key")
	}
	if diff.CredentialEncryptionKeyChanged {
		diff.ChangedFields = append(diff.ChangedFields, "security.credential_encryption_key")
		diff.RestartRequiredFields = append(diff.RestartRequiredFields, "security.credential_encryption_key")
	}
	if diff.BaseURLChanged {
		diff.ChangedFields = append(diff.ChangedFields, "app.base_url")
	}
	if diff.CORSChanged {
		diff.ChangedFields = append(diff.ChangedFields, "app.cors_*")
	}
	if diff.TrustedProxiesChanged {
		diff.ChangedFields = append(diff.ChangedFields, "app.trusted_proxies")
		diff.RestartRequiredFields = append(diff.RestartRequiredFields, "app.trusted_proxies")
	}
	if oldConfig.Language != newConfig.Language {
		diff.RestartRequiredFields = append(diff.RestartRequiredFields, "app.language")
	}
	if oldConfig.AllowDegradedStartup != newConfig.AllowDegradedStartup {
		diff.ChangedFields = append(diff.ChangedFields, "app.allow_degraded_startup")
		diff.RestartRequiredFields = append(diff.RestartRequiredFields, "app.allow_degraded_startup")
	}

	return diff
}

// BuildAppliedConfig 返回当前进程应采用的配置快照。
// 对不支持热更新的字段保持旧值，避免配置快照与实际运行状态不一致。
func BuildAppliedConfig(oldConfig, newConfig *Conf, diff ConfigDiff) *Conf {
	if oldConfig == nil {
		return newConfig
	}
	applied := *newConfig
	applied.Cache.Driver = oldConfig.Cache.Driver
	applied.AppConfig = cloneAppConfig(newConfig.AppConfig)
	applied.Queue = queueWithActiveWorkers(newConfig.Queue, oldConfig.Queue)
	if oldConfig.Queue.Enable {
		broker := oldConfig.QueueBroker()
		applied.activeQueueBroker = &broker
	}
	applied.MongoDB = oldConfig.MongoDB
	if diff.MysqlSourceChanged {
		// 新目标的凭据也须等到一起切换，避免用新库的账号访问旧库。
		applied.Mysql = oldConfig.Mysql
	}

	if diff.JWTSecretChanged {
		applied.Jwt.SecretKey = oldConfig.Jwt.SecretKey
	}
	if diff.CredentialEncryptionKeyChanged {
		applied.Security.CredentialEncryptionKey = oldConfig.Security.CredentialEncryptionKey
	}
	if diff.TrustedProxiesChanged {
		applied.TrustedProxies = cloneStringSlice(oldConfig.TrustedProxies)
	}
	if oldConfig.Language != newConfig.Language {
		applied.Language = oldConfig.Language
	}
	if oldConfig.AllowDegradedStartup != newConfig.AllowDegradedStartup {
		applied.AllowDegradedStartup = oldConfig.AllowDegradedStartup
	}

	return &applied
}
