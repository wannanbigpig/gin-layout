package role

import (
	"errors"
	"regexp"
	"testing"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/plugin/soft_delete"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestGenerateRoleCodeUsesUniqueDefaultPrefix 验证新角色编码以 role_ 开头、长度固定，连续生成的值不同。
func TestGenerateRoleCodeUsesUniqueDefaultPrefix(t *testing.T) {
	service := NewRoleService()

	first := service.generateRoleCode()
	second := service.generateRoleCode()

	if first == "" || second == "" {
		t.Fatal("expected generated role code")
	}
	if first == second {
		t.Fatalf("expected different role codes, got %s", first)
	}
	pattern := regexp.MustCompile(`^role_[A-Za-z0-9]{12}$`)
	if !pattern.MatchString(first) || !pattern.MatchString(second) {
		t.Fatalf("expected 17-character role code, got %s and %s", first, second)
	}
}

// TestIsRoleCodeDuplicateErrRecognizesMySQLDuplicate 验证角色编码唯一索引冲突能识别为角色重码。
func TestIsRoleCodeDuplicateErrRecognizesMySQLDuplicate(t *testing.T) {
	err := &mysqlDriver.MySQLError{
		Number:  1062,
		Message: "Duplicate entry '12-0' for key 'role.uniq_code_active'",
	}
	if !isRoleCodeDuplicateErr(err) {
		t.Fatal("expected role duplicate error to be recognized")
	}
}

// TestIsRoleCodeDuplicateErrIgnoresOtherErrors 验证其他表的唯一索引冲突不会被认作角色重码。
func TestIsRoleCodeDuplicateErrIgnoresOtherErrors(t *testing.T) {
	err := &mysqlDriver.MySQLError{
		Number:  1062,
		Message: "Duplicate entry '12-0' for key 'menu.uniq_code_active'",
	}
	if isRoleCodeDuplicateErr(err) {
		t.Fatal("expected non-role duplicate error to be ignored")
	}
}

// TestUpdateRejectsImmutableCodeBeforeDBLookup 验证修改角色编码会在查询数据库前返回业务错误。
func TestUpdateRejectsImmutableCodeBeforeDBLookup(t *testing.T) {
	code := "auditor_new"
	err := NewRoleService().Update(&form.UpdateRole{Id: 1, Code: &code})

	var businessErr *e.BusinessError
	if !errors.As(err, &businessErr) {
		t.Fatalf("expected business error, got %T: %v", err, err)
	}
	if businessErr.GetCode() != e.InvalidParameter {
		t.Fatalf("expected code %d, got %d", e.InvalidParameter, businessErr.GetCode())
	}
}

// TestRoleMutationUpdateFieldsOnlyContainsEditableColumns 验证角色更新只写可编辑字段，排除编码和系统标记。
func TestRoleMutationUpdateFieldsOnlyContainsEditableColumns(t *testing.T) {
	fields := roleMutationUpdateFields(&roleMutation{
		Code:        "must-not-change",
		Name:        "auditor",
		Description: "read only",
		Status:      0,
		Sort:        10,
		DataScope:   access.DataScopeSelf,
	}, access.DataScopeDept)

	want := map[string]any{
		"name":        "auditor",
		"description": "read only",
		"status":      uint8(0),
		"sort":        uint(10),
		"data_scope":  uint8(access.DataScopeSelf),
	}
	if len(fields) != len(want) {
		t.Fatalf("expected only editable columns, got %#v", fields)
	}
	for key, value := range want {
		if fields[key] != value {
			t.Fatalf("unexpected %s: got %#v want %#v", key, fields[key], value)
		}
	}
	if _, ok := fields["code"]; ok {
		t.Fatal("role code must not be updated")
	}
	if _, ok := fields["is_system"]; ok {
		t.Fatal("system marker must not be updated")
	}
}

// TestRoleMutationUpdateFieldsKeepsExistingScopeWhenOmitted 验证更新请求省略数据范围时保留角色当前范围。
func TestRoleMutationUpdateFieldsKeepsExistingScopeWhenOmitted(t *testing.T) {
	fields := roleMutationUpdateFields(&roleMutation{}, access.DataScopeCustom)
	if fields["data_scope"] != uint8(access.DataScopeCustom) {
		t.Fatalf("expected existing data scope, got %#v", fields["data_scope"])
	}
}

// TestRoleMutationKeepsCustomDepartmentMappingsWhenScopeOmitted 验证省略数据范围时保留已授权的自定义部门关系。
func TestRoleMutationKeepsCustomDepartmentMappingsWhenScopeOmitted(t *testing.T) {
	db := newRoleSQLiteDB(t)
	if err := db.Create(&[]model.RoleDataScopeDept{
		{RoleId: 9, DeptId: 11},
		{RoleId: 9, DeptId: 12},
	}).Error; err != nil {
		t.Fatalf("create existing mappings failed: %v", err)
	}

	params := &roleMutation{Id: 9}
	if err := NewRoleService().updateRoleDataScopeDeptForMutation(9, params, access.DataScopeCustom, db); err != nil {
		t.Fatalf("preserve omitted data scope mappings failed: %v", err)
	}

	var got []uint
	if err := db.Model(&model.RoleDataScopeDept{}).Where("role_id = ?", 9).Order("dept_id").Pluck("dept_id", &got).Error; err != nil {
		t.Fatalf("query mappings failed: %v", err)
	}
	if len(got) != 2 || got[0] != 11 || got[1] != 12 {
		t.Fatalf("expected custom mappings unchanged, got %v", got)
	}
}

// TestUpdateRoleDataScopeDeptRejectsMissingOrDeletedDepartments 验证部门不存在或已删除时拒绝授权更新，并保留原有关系。
func TestUpdateRoleDataScopeDeptRejectsMissingOrDeletedDepartments(t *testing.T) {
	db := newRoleSQLiteDB(t)
	activeDept := model.Department{Name: "active"}
	deletedDept := model.Department{
		Name: "deleted",
		ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{
			DeletedAt: soft_delete.DeletedAt(1),
		},
	}
	if err := db.Create(&activeDept).Error; err != nil {
		t.Fatalf("create active department failed: %v", err)
	}
	if err := db.Create(&deletedDept).Error; err != nil {
		t.Fatalf("create deleted department failed: %v", err)
	}
	if err := db.Create(&[]model.RoleDataScopeDept{
		{RoleId: 7, DeptId: deletedDept.ID},
		{RoleId: 7, DeptId: 999},
	}).Error; err != nil {
		t.Fatalf("create existing mappings failed: %v", err)
	}

	err := NewRoleService().updateRoleDataScopeDept(7, access.DataScopeCustom, []uint{activeDept.ID, deletedDept.ID, 1000}, db)
	var businessErr *e.BusinessError
	if !errors.As(err, &businessErr) || businessErr.GetCode() != e.DepartmentNotFound {
		t.Fatalf("expected department not found, got %T: %v", err, err)
	}

	var got []uint
	if err := db.Model(&model.RoleDataScopeDept{}).Where("role_id = ?", 7).Order("dept_id").Pluck("dept_id", &got).Error; err != nil {
		t.Fatalf("query mappings failed: %v", err)
	}
	if len(got) != 2 || got[0] != deletedDept.ID || got[1] != 999 {
		t.Fatalf("expected mappings unchanged after validation failure, got %v", got)
	}
}

// TestUpdateRoleDataScopeDeptRejectsEmptyCustomScope 验证自定义数据范围必须包含部门。
func TestUpdateRoleDataScopeDeptRejectsEmptyCustomScope(t *testing.T) {
	db := newRoleSQLiteDB(t)
	err := NewRoleService().updateRoleDataScopeDept(7, access.DataScopeCustom, nil, db)
	var businessErr *e.BusinessError
	if !errors.As(err, &businessErr) || businessErr.GetCode() != e.InvalidParameter {
		t.Fatalf("expected invalid parameter, got %T: %v", err, err)
	}
}

// TestUpdateRoleDataScopeDeptClearsWhenScopeIsNotCustom 验证切换为非自定义数据范围时清空旧部门关系。
func TestUpdateRoleDataScopeDeptClearsWhenScopeIsNotCustom(t *testing.T) {
	db := newRoleSQLiteDB(t)
	if err := db.Create(&model.RoleDataScopeDept{RoleId: 8, DeptId: 1}).Error; err != nil {
		t.Fatalf("create existing mapping failed: %v", err)
	}

	err := NewRoleService().updateRoleDataScopeDept(8, access.DataScopeDept, []uint{1}, db)
	if err != nil {
		t.Fatalf("update role data scope dept failed: %v", err)
	}

	var count int64
	if err := db.Model(&model.RoleDataScopeDept{}).Where("role_id = ?", 8).Count(&count).Error; err != nil {
		t.Fatalf("count mappings failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected mappings cleared, got count=%d", count)
	}
}

func newRoleSQLiteDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := createRoleSQLiteTables(db); err != nil {
		t.Fatalf("migrate role tables failed: %v", err)
	}
	return db
}

func createRoleSQLiteTables(db *gorm.DB) error {
	if err := db.Exec(`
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
)`).Error; err != nil {
		return err
	}
	return db.Exec(`
CREATE TABLE role_data_scope_dept (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	created_at datetime,
	updated_at datetime,
	role_id INTEGER NOT NULL DEFAULT 0,
	dept_id INTEGER NOT NULL DEFAULT 0
)`).Error
}
