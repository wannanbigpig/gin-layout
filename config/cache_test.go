package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wannanbigpig/gin-layout/config/autoload"
)

func TestLoadBusinessCacheDriver(t *testing.T) {
	previousV := V
	t.Cleanup(func() { V = previousV })
	for _, tc := range []struct {
		name, yaml, want, errorField string
	}{
		{"old config with Redis", "redis:\n  enable: true", "memory", ""},
		{"explicit Redis", "cache:\n  driver: redis\nredis:\n  enable: true", "redis", ""},
		{"disabled Redis", "cache:\n  driver: redis", "redis", "redis.enable"},
		{"independent queue Redis", "cache:\n  driver: redis\nqueue:\n  enable: true\n  use_default_redis: false", "redis", "redis.enable"},
		{"unknown driver", "cache:\n  driver: external", "external", "cache.driver"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte("jwt:\n  secret_key: local-test-key\n"+tc.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := load(path)
			if err != nil || cfg.Cache.Driver != tc.want {
				t.Fatalf("load: cfg=%v, err=%v", cfg != nil, err)
			}
			err = validateConfig(cfg)
			if tc.errorField == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.errorField) {
				t.Fatalf("validation error = %v, want %s", err, tc.errorField)
			}
		})
	}
}

func TestCacheDriverReloadKeepsActiveRedisUntilRestart(t *testing.T) {
	previousV := V
	t.Cleanup(func() { V = previousV })
	active := cloneDefaultConfig()
	active.Cache.Driver, active.Redis.Enable = autoload.CacheDriverRedis, true
	t.Cleanup(ReplaceConfigForTesting(active))
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("jwt:\n  secret_key: local-test-key\ncache:\n  driver: memory\nredis:\n  enable: false"), 0o600); err != nil {
		t.Fatal(err)
	}
	next, err := load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(BuildConfigDiff(active, next).RestartRequiredFields, "cache.driver") {
		t.Fatal("cache.driver change must require restart")
	}
	if err := reloadConfigFromWatcher(); err == nil || !strings.Contains(err.Error(), "cache.driver") {
		t.Fatalf("reload bypassed the active cache dependency: %v", err)
	}
	if got := GetConfig(); got.Cache.Driver != autoload.CacheDriverRedis || !got.Redis.Enable {
		t.Fatal("rejected reload replaced the active Redis cache configuration")
	}
	next.Redis.Enable = true
	applied := BuildAppliedConfig(active, next, BuildConfigDiff(active, next))
	if applied.Cache.Driver != active.Cache.Driver {
		t.Fatal("cache backend changed without a restart")
	}
}
