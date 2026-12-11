package admin_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

func TestPositionsAndDepartmentAssignments(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	const base = "/admin/v1/"
	post := func(route string, input any, want int) {
		t.Helper()
		body := mustJSONBody(t, input)
		resp := postRequest(base+route, &body)
		require.Equal(t, want, decodeResult(t, resp).Code, "%s: %s", route, resp.Body.String())
	}
	read := func(route string, result any) {
		t.Helper()
		resp := getRequest(base+route, nil)
		require.Equal(t, http.StatusOK, resp.Code, "%s: %s", route, resp.Body.String())
		data, err := json.Marshal(decodeResult(t, resp).Data)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(data, result))
	}
	user := model.AdminUser{Username: uniqueCompactTestName("pos"), Nickname: "岗位测试", Status: 1, CountryCode: "86", PhoneNumber: "13812345678", Email: uniqueCompactTestName("pos") + "@example.com"}
	require.NoError(t, db.Create(&user).Error)
	t.Cleanup(func() {
		db.Where("uid = ?", user.ID).Delete(&model.AdminUserDeptMap{})
		db.Where("uid = ?", user.ID).Delete(&model.AdminUserRoleMap{})
		require.NoError(t, access.NewUserPermissionSyncService().ClearUser(user.ID))
		db.Unscoped().Delete(&user)
	})
	newDept := func() uint {
		t.Helper()
		key := uniqueCompactTestName("dept")
		dept := model.Department{Code: key, Name: key, Level: 1, Pids: "0"}
		require.NoError(t, db.Create(&dept).Error)
		t.Cleanup(func() { db.Unscoped().Delete(&dept) })
		return dept.ID
	}
	a, b, outside := newDept(), newDept(), newDept()
	require.NoError(t, db.Create(&[]model.AdminUserDeptMap{{Uid: user.ID, DeptId: a}, {Uid: user.ID, DeptId: b}}).Error)
	newRole := func() uint {
		t.Helper()
		key := uniqueCompactTestName("role")
		role := model.Role{Code: key, Name: key, Status: 1, DataScope: access.DataScopeDept}
		require.NoError(t, db.Create(&role).Error)
		t.Cleanup(func() { db.Unscoped().Delete(&role) })
		return role.ID
	}
	firstRole, secondRole := newRole(), newRole()

	newPosition := func() model.Position {
		t.Helper()
		code := uniqueCompactTestName("job")
		input := map[string]any{"name": code, "code": code}
		post("position/create", input, e.SUCCESS)
		var pos model.Position
		require.NoError(t, db.Where("code = ?", code).First(&pos).Error)
		t.Cleanup(func() {
			db.Where("position_id = ?", pos.ID).Delete(&model.AdminUserPositionMap{})
			db.Where("position_id = ?", pos.ID).Delete(&model.PositionRoleMap{})
			db.Unscoped().Delete(&pos)
		})
		post("position/create", input, e.PositionCodeExists)
		var page struct {
			Rows []resources.Position `json:"data"`
		}
		read("position/list?keyword="+url.QueryEscape(code), &page)
		require.Len(t, page.Rows, 1)
		require.Equal(t, pos.ID, page.Rows[0].ID)
		return pos
	}
	editor, reviewer := newPosition(), newPosition()
	setRoles := func(id uint, roles ...uint) {
		t.Helper()
		post("position/bind-role", map[string]any{"position_id": id, "role_ids": roles}, e.SUCCESS)
	}
	assign := func(dept uint, ids []uint, want int) {
		t.Helper()
		post("admin-user/bind-position", map[string]any{"user_id": user.ID, "dept_id": dept, "position_ids": ids}, want)
	}
	effective := func(roles ...uint) {
		t.Helper()
		got, err := access.NewUserPermissionSyncService().EffectiveRoleIDs(user.ID, db)
		require.NoError(t, err)
		require.ElementsMatch(t, roles, got)
	}
	setRoles(editor.ID, firstRole, secondRole)
	setRoles(reviewer.ID, secondRole)
	assign(a, []uint{editor.ID}, e.SUCCESS)
	assign(b, []uint{reviewer.ID}, e.SUCCESS)
	assign(a, []uint{editor.ID}, e.SUCCESS)
	assign(outside, []uint{editor.ID}, e.AuthorizationErr)
	effective(firstRole, secondRole)
	post("position/delete", map[string]any{"id": editor.ID}, e.PositionInUse)

	var assignments resources.UserPositions
	read(fmt.Sprintf("admin-user/positions?user_id=%d", user.ID), &assignments)
	require.Len(t, assignments.Departments, 2)
	for _, department := range assignments.Departments {
		require.Len(t, department.Positions, 1)
		expected := map[uint]uint{a: editor.ID, b: reviewer.ID}
		require.Equal(t, expected[department.DeptID], department.Positions[0].ID)
	}
	var users struct{ Data []resources.AdminUserListItem }
	read(fmt.Sprintf("admin-user/list?id=%d", user.ID), &users)
	require.Len(t, users.Data, 1)
	require.Len(t, users.Data[0].Positions, 2)
	require.Contains(t, users.Data[0].PhoneNumber, "*")
	require.Contains(t, users.Data[0].Email, "*")
	require.Zero(t, users.Data[0].DeptId)

	var detail resources.PositionDetail
	read(fmt.Sprintf("position/detail?id=%d", editor.ID), &detail)
	require.ElementsMatch(t, []uint{firstRole, secondRole}, detail.RoleIDs)
	require.EqualValues(t, 1, detail.AssignedUserCount)
	read(fmt.Sprintf("position/detail?id=%d&preview_roles=1&role_ids=%d", editor.ID, secondRole), &detail)
	require.NotNil(t, detail.PreviewRoles)
	require.Len(t, *detail.PreviewRoles, 1)
	require.Equal(t, secondRole, (*detail.PreviewRoles)[0].ID)

	post("admin-user/update", map[string]any{"id": user.ID, "nickname": "岗位测试更新"}, e.SUCCESS)
	post("admin-user/bind-role", map[string]any{"user_id": user.ID, "role_ids": []uint{firstRole}}, e.SUCCESS)
	assign(a, []uint{}, e.SUCCESS)
	effective(firstRole, secondRole) // 第一项来自直接角色，第二项仍由乙部门岗位授予。
	post("admin-user/bind-role", map[string]any{"user_id": user.ID, "role_ids": []uint{}}, e.SUCCESS)
	effective(secondRole)
	assign(a, []uint{reviewer.ID}, e.SUCCESS)
	setStatus := func(status uint8) {
		t.Helper()
		post("position/update", map[string]any{"id": reviewer.ID, "name": reviewer.Name, "code": reviewer.Code, "status": status}, e.SUCCESS)
	}
	setStatus(0)
	effective()
	var options struct{ Result []resources.PositionOption }
	read("position/options?keyword="+reviewer.Code, &options)
	require.Empty(t, options.Result)
	assign(a, []uint{}, e.SUCCESS)
	assign(a, []uint{reviewer.ID}, e.PositionDisabled)
	setStatus(1)
	effective(secondRole)
	post("admin-user/update", map[string]any{"id": user.ID, "dept_ids": []uint{a}}, e.SUCCESS)
	effective()
	post("admin-user/update", map[string]any{"id": user.ID, "dept_ids": []uint{a, b}}, e.SUCCESS)
	effective() // 重新加入部门不会恢复离开部门时已经解除的任岗。
	post("position/delete", map[string]any{"id": reviewer.ID}, e.SUCCESS)
	post("position/delete", map[string]any{"id": editor.ID}, e.SUCCESS)
}
