package admin_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

func TestClearAndRebindUserAndDepartmentRoles(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)

	dept := model.Department{
		Code:  uniqueCompactTestName("binddept"),
		Name:  uniqueTestName("binddept"),
		Pids:  "0",
		Level: 1,
	}
	require.NoError(t, db.Create(&dept).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Where("dept_id = ?", dept.ID).Delete(&model.DeptRoleMap{}).Error)
		assert.NoError(t, db.Unscoped().Delete(&dept).Error)
	})
	user := model.AdminUser{
		Username:    uniqueCompactTestName("binduser"),
		Nickname:    "绑定角色测试",
		CountryCode: "86",
		Status:      global.Yes,
	}
	require.NoError(t, db.Create(&user).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Where("uid = ?", user.ID).Delete(&model.AdminUserRoleMap{}).Error)
		assert.NoError(t, db.Where("uid = ?", user.ID).Delete(&model.AdminUserDeptMap{}).Error)
		assert.NoError(t, access.NewUserPermissionSyncService().ClearUser(user.ID))
		assert.NoError(t, db.Unscoped().Delete(&user).Error)
	})
	require.NoError(t, db.Create(&model.AdminUserDeptMap{Uid: user.ID, DeptId: dept.ID}).Error)

	bind := func(route, idField string, id uint, roleIDs []uint) {
		t.Helper()
		body := mustJSONBody(t, map[string]any{idField: id, "role_ids": roleIDs})
		resp := postRequest(route, &body)
		require.Equal(t, http.StatusOK, resp.Code, "%s: %s", route, resp.Body.String())
		require.Equal(t, e.SUCCESS, decodeResult(t, resp).Code)
	}
	checkBindings := func(direct, inherited []uint) {
		t.Helper()
		actualDirect, err := model.NewAdminUserRoleMap().RoleIdsByUid(user.ID)
		require.NoError(t, err)
		require.ElementsMatch(t, direct, actualDirect)
		memberships, err := model.NewAdminUserDeptMap().DeptIdsByUid(user.ID)
		require.NoError(t, err)
		require.ElementsMatch(t, []uint{dept.ID}, memberships)
		actualInherited, err := model.NewDeptRoleMap().RoleIdsByDeptIds(memberships)
		require.NoError(t, err)
		require.ElementsMatch(t, inherited, actualInherited)
	}

	roleIDs := []uint{firstActiveRoleID(t)}
	const userRoute = "/admin/v1/admin-user/bind-role"
	const deptRoute = "/admin/v1/department/bind-role"
	bind(deptRoute, "dept_id", dept.ID, roleIDs)
	bind(userRoute, "user_id", user.ID, roleIDs)
	checkBindings(roleIDs, roleIDs)
	bind(userRoute, "user_id", user.ID, []uint{})
	checkBindings(nil, roleIDs)
	bind(userRoute, "user_id", user.ID, roleIDs)
	bind(deptRoute, "dept_id", dept.ID, []uint{})
	checkBindings(roleIDs, nil)
	bind(deptRoute, "dept_id", dept.ID, roleIDs)
	checkBindings(roleIDs, roleIDs)
}

func TestDefaultAdminRejectsRoleAndIdentityChanges(t *testing.T) {
	requireWritableDB(t)
	mappings := model.NewAdminUserRoleMap()
	before, err := mappings.RoleIdsByUid(global.SuperAdminId)
	require.NoError(t, err)

	for _, roleIDs := range [][]uint{{}, {firstActiveRoleID(t)}} {
		body := mustJSONBody(t, map[string]any{"user_id": global.SuperAdminId, "role_ids": roleIDs})
		resp := postRequest("/admin/v1/admin-user/bind-role", &body)
		require.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())
		require.Equal(t, e.SuperAdminMustKeepRole, decodeResult(t, resp).Code)
	}
	after, err := mappings.RoleIdsByUid(global.SuperAdminId)
	require.NoError(t, err)
	require.ElementsMatch(t, before, after)

	body := mustJSONBody(t, map[string]any{"id": global.SuperAdminId, "is_super_admin": 0})
	resp := postRequest("/admin/v1/admin-user/update", &body)
	require.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())
	require.Equal(t, e.SuperAdminCannotModify, decodeResult(t, resp).Code)
	user := model.NewAdminUsers()
	require.NoError(t, user.GetById(global.SuperAdminId))
	require.Equal(t, uint8(global.Yes), user.IsSuperAdmin)
}
