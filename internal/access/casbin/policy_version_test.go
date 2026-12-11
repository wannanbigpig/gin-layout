package casbinx

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/casbin/casbin/v3"
	casbinmodel "github.com/casbin/casbin/v3/model"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/testutil/redistest"
)

type fakePolicyVersionAccess struct {
	currentVersion uint64
	currentErr     error
	snapshot       *casbin.Enforcer
	loadedVersion  uint64
	loadErr        error
	loads          atomic.Int32
}

func (f *fakePolicyVersionAccess) Current(context.Context) (uint64, error) {
	return f.currentVersion, f.currentErr
}

func (f *fakePolicyVersionAccess) LoadSnapshot(context.Context, casbinmodel.Model) (*casbin.Enforcer, uint64, error) {
	f.loads.Add(1)
	if f.loadErr != nil {
		return nil, 0, f.loadErr
	}
	return f.snapshot, f.loadedVersion, nil
}

func (*fakePolicyVersionAccess) RecordLoaded(context.Context, uint64) error { return nil }
func (*fakePolicyVersionAccess) CacheVersion(context.Context, uint64) error { return nil }

func TestEnforceReloadsOutdatedPolicyOnceForConcurrentRequests(t *testing.T) {
	oldSnapshot := newVersionTestEnforcer(t, false)
	newSnapshot := newVersionTestEnforcer(t, true)
	versions := &fakePolicyVersionAccess{currentVersion: 2, snapshot: newSnapshot, loadedVersion: 2}
	managed := &CasbinEnforcer{
		Enforcer:     oldSnapshot,
		policyState:  &sharedPolicyState{loadedVersion: 1},
		versionStore: versions,
	}

	const concurrency = 24
	start := make(chan struct{})
	errs := make(chan error, concurrency)
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			allowed, err := managed.Enforce("user", "/resource", "GET")
			if err != nil {
				errs <- err
				return
			}
			if !allowed {
				errs <- errors.New("expected refreshed policy to allow request")
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if got := versions.loads.Load(); got != 1 {
		t.Fatalf("expected one policy reload, got %d", got)
	}
}

func TestEnforceFailsClosedWhenVersionCannotBeRead(t *testing.T) {
	managed := &CasbinEnforcer{
		Enforcer:    newVersionTestEnforcer(t, true),
		policyState: &sharedPolicyState{loadedVersion: 1},
		versionStore: &fakePolicyVersionAccess{
			currentErr: errors.New("version unavailable"),
		},
	}
	allowed, err := managed.Enforce("user", "/resource", "GET")
	if err == nil || allowed {
		t.Fatalf("expected fail-closed version check, allowed=%v err=%v", allowed, err)
	}
}

func newPolicyVersionWriteTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE permission_policy_versions (id integer primary key, version integer not null, updated_at datetime)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO permission_policy_versions (id, version) VALUES (1, 1)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE casbin_rule (id integer primary key autoincrement, ptype text, v0 text, v1 text, v2 text, v3 text, v4 text, v5 text)`).Error; err != nil {
		t.Fatal(err)
	}

	previous := defaultPolicyVersionStore
	defaultPolicyVersionStore = &policyVersionStore{
		dbProvider:    func() *gorm.DB { return db },
		redisProvider: func() *redis.Client { return nil },
		cacheTTL:      policyVersionCacheTTL,
		dirtyTTL:      policyVersionDirtyTTL,
	}
	t.Cleanup(func() { defaultPolicyVersionStore = previous })

	return db
}

func TestReplacePermissionsAdvancesVersionInSameTransaction(t *testing.T) {
	db := newPolicyVersionWriteTestDB(t)

	if err := db.Transaction(func(tx *gorm.DB) error {
		return replacePermissionsInDB(tx, map[string][][]string{"user": {{"/one", "GET"}}})
	}); err != nil {
		t.Fatal(err)
	}
	assertStoredPolicyVersion(t, db, 2, "/one")

	wantRollback := errors.New("rollback")
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := replacePermissionsInDB(tx, map[string][][]string{"user": {{"/two", "POST"}}}); err != nil {
			return err
		}
		return wantRollback
	})
	if !errors.Is(err, wantRollback) {
		t.Fatalf("expected rollback marker, got %v", err)
	}
	assertStoredPolicyVersion(t, db, 2, "/one")
}

func TestPolicyVersionRedisFailureUsesCooldown(t *testing.T) {
	store := &policyVersionStore{}
	store.markRedisFailure()
	if store.shouldTryRedis() {
		t.Fatal("expected Redis attempts to pause during cooldown")
	}
	store.redisRetryAt.Store(time.Now().Add(-time.Millisecond).UnixNano())
	if !store.shouldTryRedis() {
		t.Fatal("expected Redis attempts to resume after cooldown")
	}
}

func TestRedisPolicyVersionIsIsolatedByMySQLDatabase(t *testing.T) {
	client := redistest.Start(t)
	store := &policyVersionStore{
		dbProvider: func() *gorm.DB { return nil }, redisProvider: func() *redis.Client { return client },
		cacheTTL: policyVersionCacheTTL,
	}
	ctx := context.Background()
	for _, tc := range []struct {
		database string
		version  uint64
	}{
		{"old_db", 88}, {"restored_db", 3}, {"old_db", 88},
	} {
		t.Run(tc.database, func(t *testing.T) {
			restore := config.UpdateConfigForTesting(func(cfg *config.Conf) { cfg.Mysql.Database = tc.database })
			t.Cleanup(restore)
			if err := store.RecordLoaded(ctx, tc.version); err != nil {
				t.Fatal(err)
			}
			if got, err := store.Current(ctx); err != nil || got != tc.version {
				t.Fatalf("database %q read policy version %d, want %d, err=%v", tc.database, got, tc.version, err)
			}
		})
	}
}

func TestPolicyReloadsDuringRedisCooldown(t *testing.T) {
	db := newPolicyVersionWriteTestDB(t)
	if err := db.Exec("UPDATE permission_policy_versions SET version = 2 WHERE id = 1").Error; err != nil {
		t.Fatal(err)
	}
	client := redistest.Start(t)
	ctx := context.Background()
	_, versionKey := policyVersionKeys()
	if err := client.Set(ctx, versionKey, 1, 0).Err(); err != nil {
		t.Fatal(err)
	}
	store := defaultPolicyVersionStore
	store.redisProvider = func() *redis.Client { return client }
	store.redisRetryAt.Store(time.Now().Add(time.Hour).UnixNano())
	managed := &CasbinEnforcer{
		Enforcer:     newVersionTestEnforcer(t, true),
		model:        newVersionTestEnforcer(t, false).GetModel(),
		policyState:  &sharedPolicyState{loadedVersion: 1},
		versionStore: store,
	}

	allowed, version, err := managed.EnforceContextVersion(ctx, "user", "/resource", "GET")
	if err != nil || allowed || version != 2 {
		t.Fatalf("revoked policy after request reload: allowed=%v version=%d err=%v", allowed, version, err)
	}
	if got, err := client.Get(ctx, versionKey).Result(); err != nil || got != "1" {
		t.Fatalf("request should skip publishing during cooldown: Redis version=%q err=%v", got, err)
	}
	if err := managed.reloadPolicy(); err != nil {
		t.Fatal(err)
	}
	if got, err := client.Get(ctx, versionKey).Result(); err != nil || got != "2" {
		t.Fatalf("explicit reload should publish during cooldown: Redis version=%q err=%v", got, err)
	}
}

func TestSharedDataScopeVersionAdvancesWithoutPolicyRowsAndRollsBack(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE permission_policy_versions (id integer primary key, version integer not null, updated_at datetime)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO permission_policy_versions (id, version) VALUES (1, 7)`).Error; err != nil {
		t.Fatal(err)
	}
	previous := defaultPolicyVersionStore
	defaultPolicyVersionStore = &policyVersionStore{
		dbProvider:    func() *gorm.DB { return db },
		redisProvider: func() *redis.Client { return nil },
		cacheTTL:      policyVersionCacheTTL,
		dirtyTTL:      policyVersionDirtyTTL,
	}
	t.Cleanup(func() { defaultPolicyVersionStore = previous })
	assertVersion := func(want uint64) {
		t.Helper()
		got, err := CurrentPermissionVersion(context.Background())
		if err != nil || got != want {
			t.Fatalf("DB fallback version=%d want=%d err=%v", got, want, err)
		}
	}
	assertVersion(7)
	if err := db.Transaction(AdvancePermissionVersion); err != nil {
		t.Fatal(err)
	}
	assertVersion(8)
	rollback := errors.New("tree change failed")
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := AdvancePermissionVersion(tx); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("expected rollback, got %v", err)
	}
	assertVersion(8)
	if err := db.Exec(`DROP TABLE permission_policy_versions`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := CurrentPermissionVersion(context.Background()); err == nil {
		t.Fatal("missing authority must not return a usable version")
	}
}

func TestPolicyVersionCurrentCoalescesConcurrentDBFallback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:policy_version_singleflight?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE permission_policy_versions (id integer primary key, version integer not null, updated_at datetime)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO permission_policy_versions (id, version) VALUES (1, 9)`).Error; err != nil {
		t.Fatal(err)
	}

	var queries atomic.Int32
	queryEntered := make(chan struct{})
	releaseQuery := make(chan struct{})
	if err := db.Callback().Query().Before("gorm:query").Register("test:count_policy_version_query", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "permission_policy_versions" {
			if queries.Add(1) == 1 {
				close(queryEntered)
				<-releaseQuery
			}
		}
	}); err != nil {
		t.Fatal(err)
	}

	store := &policyVersionStore{
		dbProvider:    func() *gorm.DB { return db },
		redisProvider: func() *redis.Client { return nil },
		cacheTTL:      policyVersionCacheTTL,
		dirtyTTL:      policyVersionDirtyTTL,
	}
	const concurrency = 32
	start := make(chan struct{})
	results := make(chan uint64, concurrency)
	errs := make(chan error, concurrency)
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			version, err := store.Current(context.Background())
			if err != nil {
				errs <- err
				return
			}
			results <- version
		}()
	}
	close(start)
	select {
	case <-queryEntered:
	case <-time.After(time.Second):
		t.Fatal("DB fallback query did not start")
	}
	time.Sleep(20 * time.Millisecond)
	close(releaseQuery)
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	for version := range results {
		if version != 9 {
			t.Errorf("unexpected version %d", version)
		}
	}
	if got := queries.Load(); got != 1 {
		t.Fatalf("expected one coalesced DB query, got %d", got)
	}
}

func newVersionTestEnforcer(t *testing.T, allowed bool) *casbin.Enforcer {
	t.Helper()
	m, err := casbinmodel.NewModelFromString("[request_definition]\nr = sub, obj, act\n[policy_definition]\np = sub, obj, act\n[policy_effect]\ne = some(where (p.eft == allow))\n[matchers]\nm = r.sub == p.sub && r.obj == p.obj && r.act == p.act")
	if err != nil {
		t.Fatal(err)
	}
	enforcer, err := casbin.NewEnforcer(m)
	if err != nil {
		t.Fatal(err)
	}
	if allowed {
		if ok, err := enforcer.AddPolicy("user", "/resource", "GET"); err != nil || !ok {
			t.Fatalf("add policy: ok=%v err=%v", ok, err)
		}
	}
	return enforcer
}

func assertStoredPolicyVersion(t *testing.T, db *gorm.DB, version uint64, route string) {
	t.Helper()
	var row permissionPolicyVersion
	if err := db.First(&row, policyVersionRowID).Error; err != nil {
		t.Fatal(err)
	}
	if row.Version != version {
		t.Fatalf("unexpected version: got %d want %d", row.Version, version)
	}
	var count int64
	if err := db.Model(&casbinPolicyRule{}).Where("v0 = ? AND v1 = ?", "user", route).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("expected persisted route %s, got count %d", route, count)
	}
}

func TestBulkPolicyReplacementCommitsOrRollsBackAllBatches(t *testing.T) {
	db := newPolicyVersionWriteTestDB(t)
	replace := func(rows [][]string) error {
		return db.Transaction(func(tx *gorm.DB) error {
			return replacePermissionsInDB(tx, map[string][][]string{"user": rows})
		})
	}
	policies := make([][]string, 10000)
	for i := range policies {
		policies[i] = []string{fmt.Sprintf("/old/%d", i), "GET"}
	}
	if err := replace(policies); err != nil {
		t.Fatal(err)
	}
	assertStoredPolicyVersion(t, db, 2, "/old/9999")
	// 第一批成功写入后，让下一批因数据库约束而失败。
	const rejectPolicyTrigger = "CREATE TRIGGER reject_policy BEFORE INSERT ON casbin_rule " +
		"WHEN NEW.v1 = '/reject' BEGIN SELECT RAISE(ABORT, 'rejected policy'); END"
	if err := db.Exec(rejectPolicyTrigger).Error; err != nil {
		t.Fatal(err)
	}
	updates := make([][]string, policyWriteBatchSize+1)
	for i := range updates {
		updates[i] = []string{fmt.Sprintf("/new/%d", i), "GET"}
	}
	updates[policyWriteBatchSize][0] = "/reject"
	if err := replace(updates); err == nil || !strings.Contains(err.Error(), "rejected policy") {
		t.Fatalf("expected second batch to fail, got %v", err)
	}
	assertStoredPolicyVersion(t, db, 2, "/old/0")
	for _, tc := range []struct {
		pattern string
		want    int64
	}{
		{"/old/%", 10000},
		{"/new/%", 0},
	} {
		var count int64
		if err := db.Model(&casbinPolicyRule{}).
			Where("v0 = ? AND v1 LIKE ?", "user", tc.pattern).
			Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count != tc.want {
			t.Fatalf("after rollback, %s count = %d, want %d", tc.pattern, count, tc.want)
		}
	}
}
