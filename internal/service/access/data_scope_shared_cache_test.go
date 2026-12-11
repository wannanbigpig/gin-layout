package access

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/cache"
	"github.com/wannanbigpig/gin-layout/internal/testutil/redistest"
)

func useDataScopeTestVersion(t *testing.T, initial uint64) *atomic.Uint64 {
	t.Helper()
	previousVersion, previousStore := currentDataScopeCacheVersion, dataScopeStore
	version := &atomic.Uint64{}
	version.Store(initial)
	currentDataScopeCacheVersion = func(context.Context) (uint64, error) { return version.Load(), nil }
	store := cache.NewMemory(64)
	dataScopeStore = func() *cache.Cache { return store }
	t.Cleanup(func() { currentDataScopeCacheVersion, dataScopeStore = previousVersion, previousStore })
	return version
}

// 仅在 Redis 写入完成时插入一次并发撤权，让回填与版本变更按指定时序发生。
type scopeWriteHook struct {
	afterSet func()
}

func (*scopeWriteHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (*scopeWriteHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *scopeWriteHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if err == nil && cmd.Name() == "set" && h.afterSet != nil {
			h.afterSet()
		}
		return err
	}
}

func useDataScopeSharedRedis(t *testing.T) (*redis.Client, *scopeWriteHook) {
	t.Helper()
	client := redistest.Start(t)
	hook := &scopeWriteHook{}
	client.AddHook(hook)
	store := cache.NewRedis(func() *redis.Client { return client })
	dataScopeStore = func() *cache.Cache { return store }
	return client, hook
}

func stubDataScopeCompute(t *testing.T, fn func(*DataScopeFilter, context.Context, uint) (*scopeResult, error)) {
	t.Helper()
	previous := computeScopeForSingleflight
	computeScopeForSingleflight = fn
	t.Cleanup(func() { computeScopeForSingleflight = previous })
}

// TestDataScopeFiltersReuseSharedVersionAndRejectRemoteRevocation 验证多个实例复用同一版本的权限缓存，并在远端撤权后重新计算。
func TestDataScopeFiltersReuseSharedVersionAndRejectRemoteRevocation(t *testing.T) {
	version := useDataScopeTestVersion(t, 1)
	client, _ := useDataScopeSharedRedis(t)
	calls := 0
	stubDataScopeCompute(t, func(_ *DataScopeFilter, _ context.Context, uid uint) (*scopeResult, error) {
		calls++
		if version.Load() == 1 {
			return &scopeResult{ScopeAll: true}, nil
		}
		return &scopeResult{OwnerUID: uid, HasOwnerUID: true}, nil
	})
	peer := redis.NewClient(client.Options())
	t.Cleanup(func() { _ = peer.Close() })
	first, second := NewDataScopeFilter(), &DataScopeFilter{store: cache.NewRedis(func() *redis.Client { return peer })}
	input := DataScopeInput{UID: 701}
	for _, filter := range []*DataScopeFilter{first, second, first, second} {
		cond, _ := filter.Build(context.Background(), input, "dept_id", "owner_id")
		if cond != "" {
			t.Fatalf("expected all scope before revocation, got %q", cond)
		}
	}
	if calls != 1 {
		t.Fatalf("shared cache should need one compute, got %d", calls)
	}
	// 另一进程提交事务，只推进共享版本；即使未收到删除通知也必须重新计算。
	version.Add(1)
	cond, _ := second.Build(context.Background(), input, "dept_id", "owner_id")
	if cond != "owner_id = ?" || calls != 2 {
		t.Fatalf("stale scope survived remote revocation: condition=%q computes=%d", cond, calls)
	}
}

func TestSharedDataScopeIsIsolatedByMySQLDatabase(t *testing.T) {
	useDataScopeTestVersion(t, 7)
	useDataScopeSharedRedis(t)
	filter := NewDataScopeFilter()
	ctx := context.Background()
	const uid = 705
	selectDatabase := func(name string) func() {
		return config.UpdateConfigForTesting(func(cfg *config.Conf) { cfg.Mysql.Database = name })
	}

	restore := selectDatabase("old_db")
	store := filter.cacheStore()
	setScopeToCache(ctx, store, dataScopeCacheKey(store, uid), &scopeResult{DeptIDs: []uint{11}}, 7)
	restore()
	func() {
		restore := selectDatabase("new_db")
		defer restore()
		if _, err := getScopeFromCache(ctx, store, dataScopeCacheKey(store, uid), 7); err == nil {
			t.Fatal("scope shared by different MySQL databases with the same policy version")
		}
		filter.InvalidateAllCache(ctx)
	}()
	restore = selectDatabase("old_db")
	defer restore()
	got, err := getScopeFromCache(ctx, store, dataScopeCacheKey(store, uid), 7)
	if err != nil || len(got.DeptIDs) != 1 || got.DeptIDs[0] != 11 {
		t.Fatalf("other database invalidated its neighbor's scope: scope=%+v err=%v", got, err)
	}
}

func testDataScopeMutationDuringCompute(t *testing.T, invalidateAll bool) {
	version := useDataScopeTestVersion(t, 1)
	calls := 0
	stubDataScopeCompute(t, func(f *DataScopeFilter, ctx context.Context, uid uint) (*scopeResult, error) {
		calls++
		if calls == 1 {
			version.Add(1) // 模拟另一权限写事务提交，共享版本同步改变。
			if invalidateAll {
				f.InvalidateAllCache(ctx)
			} else {
				f.InvalidateCache(ctx, uid)
			}
			return &scopeResult{ScopeAll: true}, nil
		}
		return &scopeResult{OwnerUID: uid, HasOwnerUID: true}, nil
	})
	cond, _ := NewDataScopeFilter().Build(context.Background(), DataScopeInput{UID: 702}, "dept_id", "owner_id")
	if cond != "owner_id = ?" || calls != 2 {
		t.Fatalf("in-flight revoked result was returned: condition=%q computes=%d", cond, calls)
	}
}

// TestDataScopeRechecksVersionAfterLateCacheWrite 验证写入缓存期间权限版本变化时，查询重新计算后返回收紧的范围。
func TestDataScopeRechecksVersionAfterLateCacheWrite(t *testing.T) {
	version := useDataScopeTestVersion(t, 1)
	_, hook := useDataScopeSharedRedis(t)
	hook.afterSet = func() { version.CompareAndSwap(1, 2) }
	calls := 0
	stubDataScopeCompute(t, func(_ *DataScopeFilter, _ context.Context, uid uint) (*scopeResult, error) {
		calls++
		if version.Load() == 1 {
			return &scopeResult{ScopeAll: true}, nil
		}
		return &scopeResult{OwnerUID: uid, HasOwnerUID: true}, nil
	})
	cond, _ := NewDataScopeFilter().Build(context.Background(), DataScopeInput{UID: 703}, "dept_id", "owner_id")
	if cond != "owner_id = ?" || calls != 2 {
		t.Fatalf("late cache write returned revoked scope: condition=%q computes=%d", cond, calls)
	}
}

// TestDataScopeFailsClosedWhenVersionRecheckFails 验证权限版本复查失败时，过滤条件排除全部记录。
func TestDataScopeFailsClosedWhenVersionRecheckFails(t *testing.T) {
	useDataScopeTestVersion(t, 1)
	stubDataScopeCompute(t, func(_ *DataScopeFilter, _ context.Context, _ uint) (*scopeResult, error) {
		currentDataScopeCacheVersion = func(context.Context) (uint64, error) { return 0, errors.New("version unavailable") }
		return &scopeResult{ScopeAll: true}, nil
	})
	cond, _ := NewDataScopeFilter().Build(context.Background(), DataScopeInput{UID: 704}, "dept_id", "owner_id")
	if cond != "1=0" {
		t.Fatalf("version failure must deny access, got %q", cond)
	}
}

// TestDataScopeRepeatedConcurrentRevocationFailsClosed 验证计算期间权限版本反复变化时，查询拒绝返回数据。
func TestDataScopeRepeatedConcurrentRevocationFailsClosed(t *testing.T) {
	version := useDataScopeTestVersion(t, 1)
	stubDataScopeCompute(t, func(_ *DataScopeFilter, _ context.Context, _ uint) (*scopeResult, error) {
		version.Add(1)
		return &scopeResult{ScopeAll: true}, nil
	})
	cond, _ := NewDataScopeFilter().Build(context.Background(), DataScopeInput{UID: 705}, "dept_id", "owner_id")
	if cond != "1=0" {
		t.Fatalf("unstable version must deny access, got %q", cond)
	}
}

func TestDataScopeIndependentMemoryInstancesRejectRemoteRevocation(t *testing.T) {
	version := useDataScopeTestVersion(t, 1)
	first := &DataScopeFilter{store: cache.NewMemory(8)}
	second := &DataScopeFilter{store: cache.NewMemory(8)}
	calls := 0
	stubDataScopeCompute(t, func(_ *DataScopeFilter, _ context.Context, uid uint) (*scopeResult, error) {
		calls++
		if version.Load() == 1 {
			return &scopeResult{ScopeAll: true}, nil
		}
		return &scopeResult{OwnerUID: uid, HasOwnerUID: true}, nil
	})
	ctx := context.Background()
	input := DataScopeInput{UID: 707}
	for _, filter := range []*DataScopeFilter{first, second, first, second} {
		if cond, _ := filter.Build(ctx, input, "dept_id", "owner_id"); cond != "" {
			t.Fatal(cond)
		}
	}
	if calls != 2 {
		t.Fatalf("each process should cache its own result, got %d source reads", calls)
	}
	version.Add(1)
	first.InvalidateCache(ctx, input.UID)
	if cond, _ := second.Build(ctx, input, "dept_id", "owner_id"); cond != "owner_id = ?" || calls != 3 {
		t.Fatalf("remote permission revocation ignored: %q, source reads=%d", cond, calls)
	}
}

// 直接用旧协议写入 Redis，验证滚动切换时保留带有效版本的缓存、重新计算缺少版本的老记录。
func TestDataScopeHistoricalRedisPayloads(t *testing.T) {
	useDataScopeTestVersion(t, 7)
	client, _ := useDataScopeSharedRedis(t)
	filter := NewDataScopeFilter()
	ctx := context.Background()
	var calls int
	stubDataScopeCompute(t, func(_ *DataScopeFilter, _ context.Context, uid uint) (*scopeResult, error) {
		calls++
		return &scopeResult{OwnerUID: uid, HasOwnerUID: true}, nil
	})
	for _, tc := range []struct {
		uid       uint
		payload   string
		condition string
	}{
		{711, `{"result":{"scope_all":true},"version":7}`, ""},
		{712, `{"result":{"scope_all":true}}`, "owner_id = ?"},
		{713, `{"result":{"scope_all":true},"version":6}`, "owner_id = ?"},
	} {
		if err := client.Set(ctx, dataScopeCacheKey(filter.cacheStore(), tc.uid), tc.payload, time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		if cond, _ := filter.Build(ctx, DataScopeInput{UID: tc.uid}, "dept_id", "owner_id"); cond != tc.condition {
			t.Fatalf("uid %d: got %q, want %q", tc.uid, cond, tc.condition)
		}
	}
	if calls != 2 {
		t.Fatalf("reload count=%d, want 2", calls)
	}
}

func TestMemoryDataScopeSwitchesDatabaseAtSamePermissionVersion(t *testing.T) {
	useDataScopeTestVersion(t, 1)
	previousRevision := currentDataScopeMysqlRevision
	t.Cleanup(func() { currentDataScopeMysqlRevision = previousRevision })
	var revision atomic.Uint64
	revision.Store(1)
	currentDataScopeMysqlRevision = revision.Load

	started, release := make(chan struct{}), make(chan struct{})
	stubDataScopeCompute(t, func(_ *DataScopeFilter, _ context.Context, uid uint) (*scopeResult, error) {
		if revision.Load() == 1 {
			if uid == 722 {
				close(started)
				<-release
			}
			return &scopeResult{ScopeAll: true}, nil
		}
		return &scopeResult{OwnerUID: uid, HasOwnerUID: true}, nil
	})
	query := func(uid uint) string {
		cond, _ := NewDataScopeFilter().Build(context.Background(), DataScopeInput{UID: uid}, "dept_id", "owner_id")
		return cond
	}
	if cond := query(721); cond != "" {
		t.Fatalf("old database scope=%q", cond)
	}
	oldRequest, newRequest := make(chan string, 1), make(chan string, 1)
	go func() { oldRequest <- query(722) }()
	<-started
	revision.Store(2)
	if cond := query(721); cond != "owner_id = ?" {
		close(release)
		<-oldRequest
		t.Fatalf("reused old database cache: %q", cond)
	}
	// 新库上同 UID、同策略版本的请求也不应加入旧库仍在进行的查询。
	go func() { newRequest <- query(722) }()
	select {
	case cond := <-newRequest:
		close(release)
		if old := <-oldRequest; old != "owner_id = ?" || cond != "owner_id = ?" {
			t.Fatalf("permission after switching database: old request=%q new request=%q", old, cond)
		}
	case <-time.After(2 * time.Second):
		close(release)
		<-oldRequest
		<-newRequest
		t.Fatal("new request joined an in-flight query from the old database")
	}
}

func TestMemoryDataScopeKeepsLateFillInOriginalDatabase(t *testing.T) {
	useDataScopeTestVersion(t, 1)
	previousRevision := currentDataScopeMysqlRevision
	t.Cleanup(func() { currentDataScopeMysqlRevision = previousRevision })
	revision := uint64(1)
	commitAfterCheck := false
	currentDataScopeMysqlRevision = func() uint64 {
		observed := revision
		if commitAfterCheck {
			// 在回填前的最后一次复核已读取旧连接之后，原子发布新连接。
			revision++
			commitAfterCheck = false
		}
		return observed
	}
	loads := 0
	stubDataScopeCompute(t, func(_ *DataScopeFilter, _ context.Context, uid uint) (*scopeResult, error) {
		loads++
		if revision == 1 {
			commitAfterCheck = true
			return &scopeResult{ScopeAll: true}, nil
		}
		return &scopeResult{OwnerUID: uid, HasOwnerUID: true}, nil
	})
	filter := NewDataScopeFilter()
	for range 2 {
		cond, _ := filter.Build(context.Background(), DataScopeInput{UID: 724}, "dept_id", "owner_id")
		if cond != "owner_id = ?" {
			t.Fatalf("late fill returned old database permission: %q", cond)
		}
	}
	if loads != 2 {
		t.Fatalf("expected one load from each database, got %d", loads)
	}
}
