package config

import (
	"slices"
	"testing"

	. "github.com/wannanbigpig/gin-layout/config/autoload"
)

func TestBuildConfigDiff(t *testing.T) {
	oldCfg := &Conf{
		AppConfig: App,
		Mysql:     Mysql,
		Redis:     Redis,
		Logger:    Logger,
		Jwt:       Jwt,
	}
	newCfg := &Conf{
		AppConfig: App,
		Mysql:     Mysql,
		Redis:     Redis,
		Logger:    Logger,
		Jwt:       Jwt,
	}

	newCfg.Logger.Output = "stderr"
	newCfg.Redis.Enable = true
	newCfg.BaseURL = "https://example.com"
	newCfg.CorsOrigins = []string{"https://ui.example.com"}
	newCfg.TrustedProxies = []string{"10.0.0.0/8"}
	newCfg.Jwt.TTL = 999
	newCfg.Jwt.SecretKey = "new-secret"
	newCfg.Security.CredentialEncryptionKey = "new-credential-secret"
	newCfg.Language = "en"

	diff := BuildConfigDiff(oldCfg, newCfg)
	if !diff.LoggerChanged {
		t.Fatalf("expected logger change")
	}
	if !diff.RedisChanged {
		t.Fatalf("expected redis change")
	}
	if !diff.JWTChanged {
		t.Fatalf("expected jwt ttl change")
	}
	if !diff.JWTSecretChanged {
		t.Fatalf("expected jwt secret change")
	}
	if !diff.CredentialEncryptionKeyChanged {
		t.Fatalf("expected credential encryption key change")
	}
	if !diff.BaseURLChanged {
		t.Fatalf("expected base_url change")
	}
	if !diff.CORSChanged {
		t.Fatalf("expected cors change")
	}
	if !diff.TrustedProxiesChanged {
		t.Fatalf("expected trusted proxies change")
	}
	if len(diff.RestartRequiredFields) == 0 {
		t.Fatalf("expected restart-required fields")
	}
}

func TestBuildAppliedConfigKeepsUnsupportedFields(t *testing.T) {
	oldCfg := &Conf{
		AppConfig: App,
		Mysql:     Mysql,
		Redis:     Redis,
		Logger:    Logger,
		Jwt: JwtConfig{
			TTL:        100,
			RefreshTTL: 10,
			SecretKey:  "old-secret",
		},
	}
	oldCfg.TrustedProxies = []string{"127.0.0.1"}
	oldCfg.Security.CredentialEncryptionKey = "old-credential-secret"
	oldCfg.Language = "zh_CN"

	newCfg := &Conf{
		AppConfig: App,
		Mysql:     Mysql,
		Redis:     Redis,
		Logger:    Logger,
		Jwt: JwtConfig{
			TTL:        200,
			RefreshTTL: 20,
			SecretKey:  "new-secret",
		},
	}
	newCfg.TrustedProxies = []string{"10.0.0.0/8"}
	newCfg.Security.CredentialEncryptionKey = "new-credential-secret"
	newCfg.Language = "en"
	newCfg.BaseURL = "https://cdn.example.com"

	diff := BuildConfigDiff(oldCfg, newCfg)
	applied := BuildAppliedConfig(oldCfg, newCfg, diff)

	if applied.Jwt.SecretKey != "old-secret" {
		t.Fatalf("expected jwt secret to remain old, got %q", applied.Jwt.SecretKey)
	}
	if applied.Security.CredentialEncryptionKey != "old-credential-secret" {
		t.Fatalf("expected credential encryption key to remain old, got %q", applied.Security.CredentialEncryptionKey)
	}
	if applied.Language != "zh_CN" {
		t.Fatalf("expected language to remain old, got %q", applied.Language)
	}
	if len(applied.TrustedProxies) != 1 || applied.TrustedProxies[0] != "127.0.0.1" {
		t.Fatalf("expected trusted proxies to remain old, got %#v", applied.TrustedProxies)
	}
	if applied.BaseURL != "https://cdn.example.com" {
		t.Fatalf("expected supported field base_url to update, got %q", applied.BaseURL)
	}
	if applied.Jwt.TTL != 200 {
		t.Fatalf("expected supported jwt ttl to update, got %v", applied.Jwt.TTL)
	}
}

func TestQueueReloadRetainsActiveBrokerAndWorkerSettings(t *testing.T) {
	old := cloneDefaultConfig()
	old.Queue.Enable, old.Queue.UseDefaultRedis, old.Redis.Enable = true, true, true
	old.Redis.Host, old.Queue.Namespace = "original", "old"
	next := CloneConf(old)
	next.Redis.Host, next.Queue.Namespace = "updated", "new"
	next.Queue.AuditMaxRetry++
	next.Queue.Queues["new"] = 1
	for range 2 {
		diff := BuildConfigDiff(old, next)
		got := BuildAppliedConfig(old, next, diff)
		if len(diff.RestartRequiredFields) == 0 || got.QueueBroker().Host != "original" || got.Redis.Host != "updated" ||
			got.Queue.Namespace != "old" || got.Queue.Queues["new"] != 0 || got.Queue.AuditMaxRetry != next.Queue.AuditMaxRetry {
			t.Fatal("reload must retain the existing worker and broker while applying independent settings")
		}
		old = got
	}
}

func TestMysqlReloadKeepsLogicalDatabaseUntilRestart(t *testing.T) {
	old := cloneDefaultConfig()
	old.Mysql.Enable = true
	for _, tc := range []struct {
		name   string
		change func(*MysqlConfig)
	}{
		{"enable", func(cfg *MysqlConfig) { cfg.Enable = false }},
		{"host", func(cfg *MysqlConfig) { cfg.Host = "mysql-next" }},
		{"port", func(cfg *MysqlConfig) { cfg.Port++ }},
		{"database", func(cfg *MysqlConfig) { cfg.Database = "restored_db" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := CloneConf(old)
			tc.change(&next.Mysql)
			next.Mysql.Password = "new-password"
			next.Redis.Host = "redis-next"
			next.CorsOrigins = []string{"https://admin.example.com"}
			diff := BuildConfigDiff(old, next)
			if diff.MysqlChanged || !slices.Contains(diff.RestartRequiredFields, "mysql."+tc.name) {
				t.Fatalf("logical database changes should require restart without reconnecting: %#v", diff)
			}
			applied := BuildAppliedConfig(old, next, diff)
			if applied.Mysql != old.Mysql || !diff.RedisChanged || applied.Redis != next.Redis || !slices.Equal(applied.CorsOrigins, next.CorsOrigins) {
				t.Fatal("reload must retain the active MySQL connection settings and apply independent changes")
			}
		})
	}
	next := CloneConf(old)
	next.Mysql.Password = "new-password"
	next.Mysql.MaxIdleConns++
	diff := BuildConfigDiff(old, next)
	if !diff.MysqlChanged || len(diff.RestartRequiredFields) != 0 || BuildAppliedConfig(old, next, diff).Mysql != next.Mysql {
		t.Fatal("credentials and pool settings for the active database should still support hot reload")
	}
}
