package access

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
)

// TestSystemDefaultsEnsureMaintainsRootAccountWithoutRoleTables 验证缺少角色表时仍能维护默认超级管理员、系统部门及两者的唯一绑定。
func TestSystemDefaultsEnsureMaintainsRootAccountWithoutRoleTables(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	for _, statement := range []string{
		"CREATE TABLE admin_user (id integer primary key, username text, status integer, is_super_admin integer, deleted_at integer default 0, updated_at datetime)",
		"CREATE TABLE department (id integer primary key, code text, is_system integer, pid integer, pids text, level integer, deleted_at integer default 0, updated_at datetime)",
		"CREATE TABLE admin_user_department_map (id integer primary key, uid integer, dept_id integer, created_at datetime, updated_at datetime)",
		"INSERT INTO admin_user (id, username, status, is_super_admin) VALUES (1, 'renamed', 0, 0)",
		"INSERT INTO department (id, code, is_system, pid, pids, level) VALUES (7, 'default_department', 0, 0, '0', 1)",
	} {
		require.NoError(t, db.Exec(statement).Error)
	}

	service := NewSystemDefaultsService()
	for i := 0; i < 2; i++ {
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return service.Ensure(tx) }))
	}
	var user model.AdminUser
	require.NoError(t, db.First(&user, global.SuperAdminId).Error)
	require.Equal(t, "super_admin", user.Username)
	require.Equal(t, model.AdminUserStatusEnabled, user.Status)
	require.Equal(t, global.Yes, user.IsSuperAdmin)

	var dept model.Department
	require.NoError(t, db.Where("code = ?", global.DefaultDepartmentCode).First(&dept).Error)
	require.True(t, service.IsProtectedDepartment(&dept))
	var bindings []model.AdminUserDeptMap
	require.NoError(t, db.Where("uid = ?", user.ID).Find(&bindings).Error)
	require.Len(t, bindings, 1)
	require.Equal(t, dept.ID, bindings[0].DeptId)
}

// TestSystemDefaultsServiceProtectedDepartment 验证默认部门受保护，普通部门仍可修改。
func TestSystemDefaultsServiceProtectedDepartment(t *testing.T) {
	service := NewSystemDefaultsService()

	protectedDept := model.NewDepartment()
	protectedDept.Code = global.DefaultDepartmentCode
	protectedDept.IsSystem = global.Yes
	if !service.IsProtectedDepartment(protectedDept) {
		t.Fatal("expected default department to be protected")
	}

	normalDept := model.NewDepartment()
	normalDept.Code = "sales"
	normalDept.IsSystem = global.No
	if service.IsProtectedDepartment(normalDept) {
		t.Fatal("expected normal department to be mutable")
	}
}
