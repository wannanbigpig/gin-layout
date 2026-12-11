package admin_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

// 同一账号同时在甲乙部门任职，旧直接角色可以看全公司产品，甲部门的岗位只能修改甲部门产品和人员。
func TestPositionScopeSeparatesExistingReadFromDepartmentWrites(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	dept := func() *model.Department {
		name := uniqueCompactTestName("pdept")
		item := &model.Department{Code: name, Name: name, Pids: "0", Level: 1}
		require.NoError(t, db.Create(item).Error)
		t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(item).Error) })
		return item
	}
	a, b := dept(), dept()
	role := func(codes ...string) *model.Role {
		name := uniqueCompactTestName("prole")
		item := &model.Role{Code: name, Name: name, Status: 1, DataScope: access.DataScopeAll}
		require.NoError(t, db.Create(item).Error)
		t.Cleanup(func() {
			assert.NoError(t, db.Where("role_id = ?", item.ID).Delete(&model.RoleMenuMap{}).Error)
			assert.NoError(t, db.Unscoped().Delete(item).Error)
		})
		for _, code := range codes {
			require.NoError(t, db.Create(&model.RoleMenuMap{RoleId: item.ID, MenuId: findMenuByCode(t, code).ID}).Error)
		}
		return item
	}
	reader, writer := role("product:list"), role("product:update", "adminUser:list", "adminUser:add", "adminUser:update", "adminUser:bindRole", "department:bindRole")
	p := &model.Position{Code: uniqueCompactTestName("pos"), Name: "乙部门无此任岗", Status: 1}
	require.NoError(t, db.Create(p).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Where("position_id = ?", p.ID).Delete(&model.PositionRoleMap{}).Error)
		assert.NoError(t, db.Unscoped().Delete(p).Error)
	})
	require.NoError(t, db.Create(&model.PositionRoleMap{PositionID: p.ID, RoleID: writer.ID}).Error)
	user := func(depts ...uint) *model.AdminUser {
		name := uniqueCompactTestName("puser")
		item := &model.AdminUser{Username: name, Nickname: name, Status: 1, CountryCode: "86"}
		require.NoError(t, db.Create(item).Error)
		t.Cleanup(func() {
			assert.NoError(t, db.Where("uid = ?", item.ID).Delete(&model.AdminUserPositionMap{}).Error)
			assert.NoError(t, db.Where("uid = ?", item.ID).Delete(&model.AdminUserDeptMap{}).Error)
			assert.NoError(t, db.Where("uid = ?", item.ID).Delete(&model.AdminUserRoleMap{}).Error)
			assert.NoError(t, db.Unscoped().Delete(item).Error)
		})
		for _, dept := range depts {
			require.NoError(t, db.Create(&model.AdminUserDeptMap{Uid: item.ID, DeptId: dept}).Error)
		}
		return item
	}
	actor, other, shared, inDept := user(a.ID, b.ID), user(b.ID), user(a.ID, b.ID), user(a.ID)
	require.NoError(t, db.Create(&model.DeptRoleMap{DeptId: a.ID, RoleId: reader.ID}).Error)
	t.Cleanup(func() { assert.NoError(t, db.Where("dept_id = ?", a.ID).Delete(&model.DeptRoleMap{}).Error) })
	require.NoError(t, db.Create(&model.AdminUserRoleMap{Uid: actor.ID, RoleId: reader.ID}).Error)
	require.NoError(t, db.Create(&model.AdminUserPositionMap{UID: actor.ID, DeptID: a.ID, PositionID: p.ID}).Error)
	require.NoError(t, access.NewPermissionSyncCoordinator().SyncUser(actor.ID))
	t.Cleanup(func() { assert.NoError(t, access.NewPermissionSyncCoordinator().ClearUser(actor.ID)) })
	claims := token.NewAdminCustomClaims(actor)
	jwt, err := token.Generate(claims)
	require.NoError(t, err)
	session := &model.AdminLoginLogs{UID: actor.ID, Username: actor.Username, JwtID: claims.ID, LoginStatus: model.LoginStatusSuccess, Type: model.LoginTypeLogin, IsRevoked: model.IsRevokedNo, TokenExpires: &utils.FormatDate{Time: claims.ExpiresAt.Time}}
	require.NoError(t, db.Create(session).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(session).Error) })
	bearer := "Bearer " + jwt
	product := func(dept uint) *model.Product {
		item := &model.Product{Name: uniqueTestName("px"), DeptId: dept, Status: 1, CreatedBy: actor.ID}
		require.NoError(t, db.Create(item).Error)
		t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(item).Error) })
		return item
	}
	inside, outside := product(a.ID), product(b.ID)
	check := func(method, path string, body *string, code int) {
		t.Helper()
		resp := performRequest(method, path, body, bearer)
		require.Equal(t, code, decodeResult(t, resp).Code, "%s %s", path, resp.Body.String())
	}
	check(http.MethodGet, fmt.Sprintf("/admin/v1/product/detail?id=%d", outside.ID), nil, e.SUCCESS)
	update := func(item *model.Product, dept uint, code int) {
		body := mustJSONBody(t, map[string]any{"id": item.ID, "name": "updated-" + item.Name, "dept_id": dept, "status": 1})
		check(http.MethodPost, "/admin/v1/product/update", &body, code)
	}
	update(inside, a.ID, e.SUCCESS)
	update(outside, b.ID, e.NotFound)
	update(inside, b.ID, e.InvalidParameter)
	check(http.MethodGet, fmt.Sprintf("/admin/v1/admin-user/detail?id=%d", shared.ID), nil, e.SUCCESS)
	check(http.MethodGet, fmt.Sprintf("/admin/v1/admin-user/detail?id=%d", other.ID), nil, e.AuthorizationErr)
	body := mustJSONBody(t, map[string]any{"id": shared.ID, "nickname": "cross-dept"})
	check(http.MethodPost, "/admin/v1/admin-user/update", &body, e.AuthorizationErr)
	bind := mustJSONBody(t, map[string]any{"user_id": shared.ID, "role_ids": []uint{writer.ID}})
	check(http.MethodPost, "/admin/v1/admin-user/bind-role", &bind, e.AuthorizationErr)
	// 即使目标只属于甲部门，也不能把岗位授予的权限复制为长期个人直接角色。
	bind = mustJSONBody(t, map[string]any{"user_id": inDept.ID, "role_ids": []uint{writer.ID}})
	check(http.MethodPost, "/admin/v1/admin-user/bind-role", &bind, e.AuthorizationErr)
	profile := performRequest(http.MethodGet, "/admin/v1/admin-user/get", nil, bearer)
	personal, ok := decodeResult(t, profile).Data.(map[string]any)
	require.True(t, ok, profile.Body.String())
	require.Equal(t, false, personal["can_bind_direct_roles"])
	require.Equal(t, false, personal["can_bind_department_roles"])
	require.ElementsMatch(t, []any{float64(reader.ID)}, personal["role_list"])
	require.ElementsMatch(t, []any{float64(reader.ID), float64(writer.ID)}, personal["effective_role_ids"])
	// 可改本部门普通资料，不能借创建新账号将其加入一个会授予直接生效角色的部门。
	edit := mustJSONBody(t, map[string]any{"id": inDept.ID, "nickname": "部门内资料修改"})
	check(http.MethodPost, "/admin/v1/admin-user/update", &edit, e.SUCCESS)
	account := uniqueCompactTestName("grant")
	create := mustJSONBody(t, map[string]any{"username": account, "password": "TestPass123!", "nickname": "受限账号", "dept_ids": []uint{a.ID}})
	check(http.MethodPost, "/admin/v1/admin-user/create", &create, e.AuthorizationErr)
	var count int64
	require.NoError(t, db.Model(&model.AdminUser{}).Where("username = ?", account).Count(&count).Error)
	require.Zero(t, count)
	var stored model.AdminUser
	require.NoError(t, db.First(&stored, shared.ID).Error)
	require.Equal(t, shared.Nickname, stored.Nickname)
	var storedProduct model.Product
	require.NoError(t, db.First(&storedProduct, outside.ID).Error)
	require.Equal(t, outside.Name, storedProduct.Name)

	// 同一 JWT、接口和目标部门，仅切换角色授权来源。
	targetDept := dept()
	t.Cleanup(func() {
		assert.NoError(t, db.Where("dept_id IN ?", []uint{b.ID, targetDept.ID}).Delete(&model.DeptRoleMap{}).Error)
	})
	deptBind := mustJSONBody(t, map[string]any{"dept_id": targetDept.ID, "role_ids": []uint{reader.ID}})
	check(http.MethodPost, "/admin/v1/department/bind-role", &deptBind, e.AuthorizationErr)
	require.NoError(t, db.Model(&model.DeptRoleMap{}).Where("dept_id = ?", targetDept.ID).Count(&count).Error)
	require.Zero(t, count)
	delegator := role("department:bindRole")
	direct := model.AdminUserRoleMap{Uid: actor.ID, RoleId: delegator.ID}
	require.NoError(t, db.Create(&direct).Error)
	require.NoError(t, access.NewPermissionSyncCoordinator().SyncUser(actor.ID))
	check(http.MethodPost, "/admin/v1/department/bind-role", &deptBind, e.SUCCESS)
	profile = performRequest(http.MethodGet, "/admin/v1/admin-user/get", nil, bearer)
	personal, ok = decodeResult(t, profile).Data.(map[string]any)
	require.True(t, ok, profile.Body.String())
	require.Equal(t, true, personal["can_bind_department_roles"])
	require.Equal(t, false, personal["can_bind_direct_roles"])
	actual, err := model.NewDeptRoleMap().RoleIdsByDeptIds([]uint{targetDept.ID})
	require.NoError(t, err)
	require.Equal(t, []uint{reader.ID}, actual)
	require.NoError(t, db.Delete(&direct).Error)
	require.NoError(t, db.Create(&model.DeptRoleMap{DeptId: b.ID, RoleId: delegator.ID}).Error)
	require.NoError(t, access.NewPermissionSyncCoordinator().SyncUser(actor.ID))
	clearDept := mustJSONBody(t, map[string]any{"dept_id": targetDept.ID, "role_ids": []uint{}})
	check(http.MethodPost, "/admin/v1/department/bind-role", &clearDept, e.SUCCESS)
	actual, err = model.NewDeptRoleMap().RoleIdsByDeptIds([]uint{targetDept.ID})
	require.NoError(t, err)
	require.Empty(t, actual)
}
