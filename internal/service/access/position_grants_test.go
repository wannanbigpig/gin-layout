package access

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPositionRolesStayBoundToActiveMembershipAndOperation(t *testing.T) {
	db := newPermissionClosureTestDB(t)
	for _, statement := range []string{
		"INSERT INTO admin_user(id) VALUES(7)",
		"INSERT INTO department(id) VALUES(10),(20),(30)",
		"INSERT INTO admin_user_department_map(uid,dept_id) VALUES (7,10),(7,20)",
		"INSERT INTO position(id,status) VALUES (1,1),(2,1),(3,0),(4,1)",
		"INSERT INTO role(id,data_scope) VALUES (100,1),(101,1),(102,4),(103,5),(104,1)",
		"INSERT INTO position_role_map VALUES(1,101),(2,102),(2,103),(3,104),(4,104)",
		"INSERT INTO role_data_scope_dept VALUES(103,10)",
		"INSERT INTO admin_user_position_map VALUES(7,10,1),(7,20,2),(7,20,3),(7,30,4)",
		"INSERT INTO admin_user_role_map(uid,role_id) VALUES(7,100)",
		"INSERT INTO menu(id,status) VALUES(1,1),(2,1),(3,1),(4,1),(5,1)",
		"INSERT INTO role_menu_map(role_id,menu_id) VALUES(100,1),(101,1),(101,2),(102,3),(103,4),(104,5)",
		"INSERT INTO api(id,route,method) VALUES(1,'/rows/list','GET'),(2,'/rows/edit','POST'),(3,'/rows/delete','POST'),(4,'/rows/restore','POST'),(5,'/invalid','POST'),(6,'/rows/item','ANY')",
		"INSERT INTO menu_api_map(menu_id,api_id) VALUES(1,1),(2,2),(3,3),(4,4),(5,5),(2,6)",
	} {
		execPermissionClosureSQL(t, db, statement)
	}

	syncer := NewUserPermissionSyncService()
	ids, err := syncer.EffectiveRoleIDs(7, db)
	require.NoError(t, err)
	require.ElementsMatch(t, []uint{100, 101, 102, 103}, ids)
	menus, err := syncer.AccessibleMenuIDs(7, false, db)
	require.NoError(t, err)
	require.ElementsMatch(t, []uint{1, 2, 3, 4}, menus)
	want := []string{"GET /rows/list", "POST /rows/edit", "POST /rows/delete", "POST /rows/restore", "ANY /rows/item"}
	single, err := syncer.collectUserPolicies(7, db)
	require.NoError(t, err)
	assertPolicySet(t, single, want)
	batch, err := syncer.collectPoliciesForUsers([]uint{7}, db)
	require.NoError(t, err)
	assertPolicySet(t, batch[7], want)
	affected, err := NewAffectedUsersResolver().Resolve(PermissionChangeScope{APIIDs: []uint{3}}, db)
	require.NoError(t, err)
	require.Equal(t, []uint{7}, affected)

	// 同一主体有可查看全部行的直接角色，但其改、删、恢复分别来自三个不同的岗位授权。
	positions, err := positionOperationScopes(db, 7, []uint{100})
	require.NoError(t, err)
	result := &scopeResult{ScopeAll: true, Positions: positions}
	cases := []struct {
		method, route string
		want          []uint
	}{
		{"GET", "/rows/list", []uint{1, 2, 3, 4}},
		{"POST", "/rows/edit", []uint{1, 2}},
		{"ANY", "/rows/item", []uint{1, 2}},
		{"POST", "/rows/delete", []uint{3}},
		{"POST", "/rows/restore", nil}, // 自定义范围不含任职部门。
	}
	execPermissionClosureSQL(t, db, "CREATE TABLE items(id integer, dept_id integer, owner_id integer)")
	execPermissionClosureSQL(t, db, "INSERT INTO items VALUES(1,10,7),(2,10,8),(3,20,7),(4,20,8)")
	for _, tc := range cases {
		scoped := result.forOperation(WithPermissionOperation(context.Background(), tc.method, tc.route), 7)
		condition, args := scoped.condition("dept_id", "owner_id")
		var ids []uint
		require.NoError(t, db.Table("items").Where(condition, args...).Pluck("id", &ids).Error)
		require.ElementsMatch(t, tc.want, ids, tc.route)
	}
	execPermissionClosureSQL(t, db, "UPDATE position SET status=0 WHERE id=1")
	after, err := syncer.collectUserPolicies(7, db)
	require.NoError(t, err)
	assertPolicySet(t, after, []string{"GET /rows/list", "POST /rows/delete", "POST /rows/restore"})
}

func TestPositionScopeRejectsOldCacheAndChangedAuthorizationVersion(t *testing.T) {
	useDataScopeTestVersion(t, 3)
	f := NewDataScopeFilter()
	store := f.cacheStore()
	key := dataScopeCacheKey(store, 17)
	ctx := WithVerifiedPermission(context.Background(), "POST", "/admin/v1/product/update", 3)
	require.NoError(t, store.Set(ctx, key, []byte(`{"version":3,"result":{"scope_all":true}}`), time.Minute))
	loads := 0
	stubDataScopeCompute(t, func(*DataScopeFilter, context.Context, uint) (*scopeResult, error) {
		loads++
		return &scopeResult{ScopeAll: true, Positions: map[string]*positionOperationScope{"POST /admin/v1/product/update": {DeptIDs: []uint{10}}}}, nil
	})
	for range 2 {
		cond, args := f.Build(ctx, DataScopeInput{UID: 17}, "dept", "owner")
		require.Equal(t, "dept IN (?)", cond)
		require.Equal(t, []any{[]uint{10}}, args)
	}
	require.Equal(t, 1, loads)
	stale := WithVerifiedPermission(context.Background(), "POST", "/admin/v1/product/update", 2)
	cond, _ := f.Build(stale, DataScopeInput{UID: 17}, "dept", "owner")
	require.Equal(t, "1=0", cond)
}
