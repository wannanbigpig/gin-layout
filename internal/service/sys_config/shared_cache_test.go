package sys_config

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/internal/cache"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/sensitive"
	"github.com/wannanbigpig/gin-layout/internal/testutil/redistest"
)

func newParameterTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "params.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	if err := db.Exec(`CREATE TABLE sys_config (
		id integer primary key, config_key text, config_value text, value_type text default 'string',
		group_code text default 'test', is_sensitive integer default 0, sort integer default 0,
		status integer default 1, deleted_at integer default 0
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO sys_config(config_key, config_value) VALUES ('example', 'old')").Error; err != nil {
		t.Fatal(err)
	}
	previous := sensitive.GetSensitiveFieldsConfig()
	t.Cleanup(func() { sensitive.LoadSensitiveFieldsConfig(previous) })
	return db
}

func newParameterTestService(db *gorm.DB, store *cache.Cache) *SysConfigService {
	return &SysConfigService{parameters: &parameterCache{
		store: func() *cache.Cache { return store },
		newModel: func() *model.SysConfig {
			row := model.NewSysConfig()
			row.SetDB(db)
			return row
		},
	}}
}

func requireParameter(t *testing.T, s *SysConfigService, want string) {
	t.Helper()
	item, err := s.Value("example")
	if err != nil || item.ConfigValue != want {
		t.Fatalf("Value(example) = %+v, %v; want %q", item, err, want)
	}
}

// 两个进程使用独立客户端和本机状态，读端不启动订阅，只通过共享缓存见到更新。
func TestSharedParameterChangeAndRecovery(t *testing.T) {
	t.Cleanup(config.ReplaceConfigForTesting(&config.Conf{Cache: autoload.CacheConfig{Driver: autoload.CacheDriverRedis}}))
	ctx := context.Background()
	first := redistest.Start(t)
	second := redis.NewClient(first.Options())
	t.Cleanup(func() { _ = second.Close() })
	var connection, readConnection atomic.Pointer[redis.Client]
	connection.Store(first)
	readConnection.Store(second)
	db := newParameterTestDB(t)
	writer := newParameterTestService(db, cache.NewRedis(connection.Load))
	reader := newParameterTestService(db, cache.NewRedis(readConnection.Load))
	for _, s := range []*SysConfigService{writer, reader} {
		if err := s.refreshCache(false); err != nil {
			t.Fatal(err)
		}
	}
	requireParameter(t, reader, "old")
	// 事务提交后执行各系统参数写入口共用的刷新动作，另一实例没有收到通知。
	resetSysConfigSubscriberStateForTesting(t)
	refresh := func(value string, secret int) {
		t.Helper()
		if err := db.Exec("UPDATE sys_config SET config_value=?,is_sensitive=? WHERE config_key='example'", value, secret).Error; err != nil {
			t.Fatal(err)
		}
		if err := writer.RefreshCache(); err != nil {
			t.Fatal(err)
		}
	}
	refresh("changed", 0)
	requireParameter(t, reader, "changed")
	// 断线期间写入先回源，恢复后由同一周期校准入口重新发布失效。
	connection.Store(nil)
	// Only the writer loses Redis. The reader still has a cached public value when its
	// classification changes in MySQL, so the HTTP view must check the committed row.
	refresh("changed", 1)
	public, err := reader.PublicValue("example")
	if err != nil || public.IsSensitive != 1 || public.ConfigValue != maskedConfigValue {
		t.Fatalf("classification change during writer outage was not masked: sensitive=%d err=%v", public.IsSensitive, err)
	}
	refresh("offline-change", 0)
	requireParameter(t, writer, "offline-change")
	readConnection.Store(nil)
	requireParameter(t, reader, "offline-change")
	readConnection.Store(second)
	requireParameter(t, reader, "offline-change")
	connection.Store(first)
	if err := writer.refreshCache(false); err != nil {
		t.Fatal(err)
	}
	if err := reader.refreshCache(false); err != nil {
		t.Fatal(err)
	}
	requireParameter(t, reader, "offline-change")

	refresh("secret-only-in-db", 1)
	requireParameter(t, reader, "secret-only-in-db")
	masked, err := reader.PublicValue("example")
	if err != nil || masked.ConfigValue != maskedConfigValue {
		t.Fatalf("PublicValue(example) = %+v, %v", masked, err)
	}
	keys, err := first.Keys(ctx, "*").Result()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		raw, err := first.Get(ctx, key).Result()
		if err != nil || strings.Contains(raw, "secret-only-in-db") {
			t.Fatalf("sensitive parameter must bypass cache: key=%q err=%v", key, err)
		}
	}
}

type delayedParameterFill struct {
	cache.Store
	blockKey string
	reached  chan struct{}
	resume   chan struct{}
}

func (s *delayedParameterFill) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if key == s.blockKey {
		close(s.reached)
		<-s.resume
	}
	return s.Store.Set(ctx, key, value, ttl)
}

func TestOldParameterReadCannotRepopulateCurrentGeneration(t *testing.T) {
	t.Cleanup(config.ReplaceConfigForTesting(&config.Conf{Cache: autoload.CacheConfig{Driver: autoload.CacheDriverRedis}}))
	db := newParameterTestDB(t)
	first := redistest.Start(t)
	second := redis.NewClient(first.Options())
	t.Cleanup(func() { _ = second.Close() })
	store := cache.NewRedis(func() *redis.Client { return first })
	writer := newParameterTestService(db, store)
	if err := writer.parameters.refresh(true); err != nil {
		t.Fatal(err)
	}
	epoch, ok, err := store.Get(context.Background(), configEpochKey())
	if err != nil || !ok {
		t.Fatalf("missing epoch: %v", err)
	}
	delay := &delayedParameterFill{
		Store:    cache.NewRedis(func() *redis.Client { return second }),
		blockKey: configValueKey(epoch, "example"), reached: make(chan struct{}), resume: make(chan struct{}),
	}
	reader := newParameterTestService(db, &cache.Cache{Store: delay})
	if err := reader.refreshCache(false); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := reader.Value("example")
		done <- err
	}()
	defer func() {
		close(delay.resume)
		if err := <-done; err != nil {
			t.Errorf("old read: %v", err)
		}
		requireParameter(t, reader, "new")
	}()
	select {
	case <-delay.reached:
	case <-time.After(3 * time.Second):
		t.Fatal("old read did not reach cache fill")
	}
	if err := db.Exec("UPDATE sys_config SET config_value='new'").Error; err != nil {
		t.Fatal(err)
	}
	if err := writer.parameters.refresh(true); err != nil {
		t.Fatal(err)
	}
	requireParameter(t, writer, "new")
}

// 已验证的本机参数和脱敏规则在下一次重载失败时继续生效。
func TestMemoryParametersKeepLastGoodRefresh(t *testing.T) {
	t.Cleanup(config.ReplaceConfigForTesting(&config.Conf{Cache: autoload.CacheConfig{Driver: autoload.CacheDriverMemory}}))
	db := newParameterTestDB(t)
	s := newParameterTestService(db, cache.NewMemory(16))
	if err := s.refreshCache(false); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE sys_config SET config_value='unpublished'").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO sys_config(config_key,config_value,value_type) VALUES(?,?,?)", AuditSensitiveFieldsConfigKey, "{", model.SysConfigValueTypeJSON).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.refreshCache(false); err == nil {
		t.Fatal("expected invalid audit config to fail refresh")
	}
	requireParameter(t, s, "old")
}

// 普通业务缓存只有一个槽位且数据库停机时，系统参数仍保留整份上次生效的快照。
func TestMemoryParametersSurviveLRUEvictionAndDatabaseOutage(t *testing.T) {
	t.Cleanup(config.ReplaceConfigForTesting(&config.Conf{Cache: autoload.CacheConfig{Driver: autoload.CacheDriverMemory}}))
	db := newParameterTestDB(t)
	if err := db.Exec("INSERT INTO sys_config(config_key, config_value, is_sensitive) VALUES ('second', 'two', 0), ('third', 'three', 0), ('credential', 'db-only', 1)").Error; err != nil {
		t.Fatal(err)
	}
	store := cache.NewMemory(1)
	s := newParameterTestService(db, store)
	if err := s.refreshCache(false); err != nil {
		t.Fatal(err)
	}
	if marker, ok := s.parameters.memory.Get("credential"); !ok || marker != (ConfigCacheItem{IsSensitive: 1}) {
		t.Fatal("memory snapshot must store only the sensitive marker")
	}
	if err := store.Set(context.Background(), "another-domain", []byte("busy"), time.Minute); err != nil {
		t.Fatal(err)
	}

	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.refreshCache(false); err == nil {
		t.Fatal("expected refresh to fail with closed database")
	}
	for key, want := range map[string]string{"example": "old", "second": "two", "third": "three"} {
		got, err := s.Value(key)
		if err != nil || got.ConfigValue != want {
			t.Errorf("Value(%s) = %+v, %v; want %q from last valid snapshot", key, got, err, want)
		}
	}
	if _, err := s.PublicValue("example"); err == nil {
		t.Fatal("public endpoint should verify the latest sensitivity against the database")
	}
	if _, err := s.Value("credential"); err == nil {
		t.Fatal("sensitive value should require an available database")
	}
}
