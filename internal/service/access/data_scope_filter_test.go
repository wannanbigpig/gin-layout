package access

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/cache"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/redisutil"
)

// TestDataScopeConstants 验证五种数据权限范围的数值与已有配置兼容。
func TestDataScopeConstants(t *testing.T) {
	if DataScopeAll != 1 {
		t.Fatalf("DataScopeAll = %d, want 1", DataScopeAll)
	}
	if DataScopeDeptAndChildren != 2 {
		t.Fatalf("DataScopeDeptAndChildren = %d, want 2", DataScopeDeptAndChildren)
	}
	if DataScopeDept != 3 {
		t.Fatalf("DataScopeDept = %d, want 3", DataScopeDept)
	}
	if DataScopeSelf != 4 {
		t.Fatalf("DataScopeSelf = %d, want 4", DataScopeSelf)
	}
	if DataScopeCustom != 5 {
		t.Fatalf("DataScopeCustom = %d, want 5", DataScopeCustom)
	}
}

// TestDataScopeFilterBuild_SuperAdminShortCircuit 验证超级管理员查询时无需附加数据范围条件。
func TestDataScopeFilterBuild_SuperAdminShortCircuit(t *testing.T) {
	f := NewDataScopeFilter()
	input := DataScopeInput{UID: 1, IsSuperAdmin: true}
	cond, args := f.Build(context.Background(), input, "dept_id", "created_by")
	if cond != "" {
		t.Fatalf("super admin should get empty condition, got: %s", cond)
	}
	if len(args) != 0 {
		t.Fatalf("super admin should get nil args, got: %v", args)
	}
}

// TestDataScopeFilterBuildFromSnapshot_ScopeAll 验证拥有全部数据权限的快照生成空条件和空参数。
func TestDataScopeFilterBuildFromSnapshot_ScopeAll(t *testing.T) {
	f := NewDataScopeFilter()
	snapshot := DataScopeSnapshot{ScopeAll: true, DeptCol: "dept_id", OwnerCol: "created_by"}
	cond, args := f.BuildFromSnapshot(snapshot)
	if cond != "" {
		t.Fatalf("scope all should get empty condition, got: %s", cond)
	}
	if len(args) != 0 {
		t.Fatalf("scope all should get nil args, got: %v", args)
	}
}

// TestDataScopeFilterBuildFromSnapshot_OnlyOwner 验证仅有本人权限时按创建人 ID 筛选。
func TestDataScopeFilterBuildFromSnapshot_OnlyOwner(t *testing.T) {
	f := NewDataScopeFilter()
	snapshot := DataScopeSnapshot{
		ScopeAll: false,
		OwnerUID: 42,
		DeptCol:  "dept_id",
		OwnerCol: "created_by",
	}
	cond, args := f.BuildFromSnapshot(snapshot)
	expected := "created_by = ?"
	if cond != expected {
		t.Fatalf("expected %q, got %q", expected, cond)
	}
	if len(args) != 1 || args[0] != uint(42) {
		t.Fatalf("expected args [42], got %v", args)
	}
}

// TestDataScopeFilterBuildFromSnapshot_OnlyDepts 验证仅有部门权限时使用部门 ID 列表筛选。
func TestDataScopeFilterBuildFromSnapshot_OnlyDepts(t *testing.T) {
	f := NewDataScopeFilter()
	snapshot := DataScopeSnapshot{
		ScopeAll: false,
		DeptIDs:  []uint{10, 20},
		DeptCol:  "dept_id",
		OwnerCol: "created_by",
	}
	cond, args := f.BuildFromSnapshot(snapshot)
	expected := "dept_id IN (?)"
	if cond != expected {
		t.Fatalf("expected %q, got %q", expected, cond)
	}
	if len(args) != 1 {
		t.Fatalf("expected 1 arg, got %d", len(args))
	}
	deptIDs, ok := args[0].([]uint)
	if !ok {
		t.Fatalf("expected []uint arg, got %T", args[0])
	}
	if len(deptIDs) != 2 {
		t.Fatalf("expected 2 dept IDs, got %d", len(deptIDs))
	}
}

// TestDataScopeFilterBuildFromSnapshot_DeptsAndOwner 验证部门权限和本人权限取并集。
func TestDataScopeFilterBuildFromSnapshot_DeptsAndOwner(t *testing.T) {
	f := NewDataScopeFilter()
	snapshot := DataScopeSnapshot{
		ScopeAll: false,
		DeptIDs:  []uint{10, 20},
		OwnerUID: 42,
		DeptCol:  "t.dept_id",
		OwnerCol: "t.created_by",
	}
	cond, args := f.BuildFromSnapshot(snapshot)
	expected := "(t.dept_id IN (?) OR t.created_by = ?)"
	if cond != expected {
		t.Fatalf("expected %q, got %q", expected, cond)
	}
	if len(args) != 2 {
		t.Fatalf("expected 2 args, got %d", len(args))
	}
}

// TestDataScopeFilterBuildFromSnapshot_EmptyDenyAll 验证既无部门也无本人权限时，查询排除全部记录。
func TestDataScopeFilterBuildFromSnapshot_EmptyDenyAll(t *testing.T) {
	f := NewDataScopeFilter()
	snapshot := DataScopeSnapshot{
		ScopeAll: false,
		DeptIDs:  nil,
		OwnerUID: 0,
		DeptCol:  "dept_id",
		OwnerCol: "created_by",
	}
	cond, _ := f.BuildFromSnapshot(snapshot)
	if cond != "1=0" {
		t.Fatalf("empty scope should return 1=0, got: %s", cond)
	}
}

// TestDataScopeFilterBuild_NonSuperAdminNoCache 验证普通用户在缓存和数据库均不可用时无法查询任何记录。
func TestDataScopeFilterBuild_NonSuperAdminNoCache(t *testing.T) {
	f := NewDataScopeFilter()
	input := DataScopeInput{UID: 999, IsSuperAdmin: false}
	// Build will try cache then DB; without DB it should deny access (1=0)
	cond, _ := f.Build(context.Background(), input, "dept_id", "created_by")
	// Without DB/Redis, computeScope will fail → 1=0
	if cond != "1=0" {
		t.Fatalf("expected 1=0 when DB unavailable, got: %q", cond)
	}
}

// TestDataScopeFilterBuildSingleflightSharedAcrossInstances 验证不同过滤器同时查询同一用户时共享一次权限计算。
func TestDataScopeFilterBuildSingleflightSharedAcrossInstances(t *testing.T) {
	useDataScopeTestVersion(t, 1)
	previousCompute := computeScopeForSingleflight
	defer func() {
		computeScopeForSingleflight = previousCompute
	}()

	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	computeScopeForSingleflight = func(_ *DataScopeFilter, _ context.Context, uid uint) (*scopeResult, error) {
		if uid != 42 {
			t.Fatalf("unexpected uid: %d", uid)
		}
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return &scopeResult{
			OwnerUID:    uid,
			HasOwnerUID: true,
		}, nil
	}

	input := DataScopeInput{UID: 42, IsSuperAdmin: false}
	results := make(chan string, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		cond, _ := NewDataScopeFilter().Build(context.Background(), input, "dept_id", "created_by")
		results <- cond
	}()
	<-started
	go func() {
		defer wg.Done()
		cond, _ := NewDataScopeFilter().Build(context.Background(), input, "dept_id", "created_by")
		results <- cond
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	close(results)

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected one shared compute call, got %d", got)
	}
	for cond := range results {
		if cond != "created_by = ?" {
			t.Fatalf("unexpected condition: %s", cond)
		}
	}
}

// TestDataScopeFilterResolveDepartmentScopeUsesMergedScope 验证部门范围查询返回合并后的授权部门 ID。
func TestDataScopeFilterResolveDepartmentScopeUsesMergedScope(t *testing.T) {
	useDataScopeTestVersion(t, 1)
	previousCompute := computeScopeForSingleflight
	defer func() {
		computeScopeForSingleflight = previousCompute
	}()

	uid := uint(900004)
	computeScopeForSingleflight = func(_ *DataScopeFilter, _ context.Context, gotUID uint) (*scopeResult, error) {
		if gotUID != uid {
			t.Fatalf("unexpected uid: %d", gotUID)
		}
		return &scopeResult{
			DeptIDs:    []uint{10, 20},
			HasDeptIDs: true,
			OwnerUID:   uid,
		}, nil
	}

	scopeAll, deptIDs, err := NewDataScopeFilter().ResolveDepartmentScope(context.Background(), DataScopeInput{UID: uid})
	if err != nil {
		t.Fatalf("resolve department scope failed: %v", err)
	}
	if scopeAll {
		t.Fatal("expected restricted department scope")
	}
	if len(deptIDs) != 2 || deptIDs[0] != 10 || deptIDs[1] != 20 {
		t.Fatalf("unexpected department scope: %v", deptIDs)
	}
}

// TestDataScopeFilterCacheKey 验证缓存键使用应用命名空间，并按用户 ID 隔离。
func TestDataScopeFilterCacheKey(t *testing.T) {
	store := cache.NewRedis(nil)
	k1 := dataScopeCacheKey(store, 1)
	k2 := dataScopeCacheKey(store, 2)
	if k1 == k2 {
		t.Fatalf("different UIDs should produce different cache keys")
	}
	expected := redisutil.MySQLPermissionKey("data_scope:1")
	if k1 != expected {
		t.Fatalf("expected %q, got %q", expected, k1)
	}
}

// TestDataScopeCacheInvalidationMakesCapturedVersionStale 验证用户权限在计算期间失效时重新计算并返回收紧后的范围。
func TestDataScopeCacheInvalidationMakesCapturedVersionStale(t *testing.T) {
	testDataScopeMutationDuringCompute(t, false)
}

// TestDataScopeGlobalInvalidationMakesAllCapturedVersionsStale 验证全局缓存失效后重新计算进行中的查询，应用新的本人权限。
func TestDataScopeGlobalInvalidationMakesAllCapturedVersionsStale(t *testing.T) {
	testDataScopeMutationDuringCompute(t, true)
}

// TestBuildFromSnapshot_TablePrefixColumns 验证生成部门筛选条件时保留列名的表别名。
func TestBuildFromSnapshot_TablePrefixColumns(t *testing.T) {
	f := NewDataScopeFilter()
	snapshot := DataScopeSnapshot{
		ScopeAll: false,
		DeptIDs:  []uint{5},
		OwnerCol: "created_by",
		DeptCol:  "p.dept_id",
	}
	cond, _ := f.BuildFromSnapshot(snapshot)
	if cond != "p.dept_id IN (?)" {
		t.Fatalf("expected table-prefixed column, got: %s", cond)
	}
}

// TestCollectDeptAndChildrenFromDBUsesParentTree 验证按父子关系收集指定部门及其多级子部门，排除其他根节点。
func TestCollectDeptAndChildrenFromDBUsesParentTree(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := createDepartmentSQLiteTable(db); err != nil {
		t.Fatalf("create department table failed: %v", err)
	}
	rows := []model.Department{
		{ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 1}}, Name: "root-a", Pid: 0},
		{ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 2}}, Name: "child-a", Pid: 1},
		{ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 3}}, Name: "grand-a", Pid: 2},
		{ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 4}}, Name: "root-b", Pid: 0},
		{ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 5}}, Name: "child-b", Pid: 4},
		{ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 6}}, Name: "other", Pid: 0},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed departments failed: %v", err)
	}

	got, err := collectDeptAndChildrenFromDB(db, []uint{1, 4})
	if err != nil {
		t.Fatalf("collect dept children failed: %v", err)
	}
	want := map[uint]struct{}{1: {}, 2: {}, 3: {}, 4: {}, 5: {}}
	if len(got) != len(want) {
		t.Fatalf("unexpected dept ids: got=%v want=%v", got, want)
	}
	for _, id := range got {
		if _, ok := want[id]; !ok {
			t.Fatalf("unexpected dept id %d in %v", id, got)
		}
	}
}

func createDepartmentSQLiteTable(db *gorm.DB) error {
	return db.Exec(`
CREATE TABLE department (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	created_at datetime,
	updated_at datetime,
	deleted_at INTEGER NOT NULL DEFAULT 0,
	code TEXT NOT NULL DEFAULT '',
	is_system INTEGER NOT NULL DEFAULT 0,
	pid INTEGER NOT NULL DEFAULT 0,
	pids TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	level INTEGER NOT NULL DEFAULT 1,
	sort INTEGER NOT NULL DEFAULT 0,
	children_num INTEGER NOT NULL DEFAULT 0,
	user_number INTEGER NOT NULL DEFAULT 0
)`).Error
}
