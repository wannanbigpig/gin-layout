package position

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/resources"
)

func TestPositionRolePreviewAndOptions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	for _, sql := range []string{
		"CREATE TABLE position (id INTEGER PRIMARY KEY, code TEXT, name TEXT, status INTEGER, deleted_at INTEGER DEFAULT 0)",
		"CREATE TABLE role (id INTEGER PRIMARY KEY, code TEXT, name TEXT, status INTEGER, data_scope INTEGER, deleted_at INTEGER DEFAULT 0)",
		"CREATE TABLE position_role_map (position_id INTEGER, role_id INTEGER)",
		"CREATE TABLE menu (id INTEGER PRIMARY KEY, code TEXT, type INTEGER, status INTEGER, sort INTEGER, deleted_at INTEGER DEFAULT 0)",
		"CREATE TABLE role_menu_map (role_id INTEGER, menu_id INTEGER)",
		"CREATE TABLE menu_i18n (id INTEGER PRIMARY KEY, menu_id INTEGER, locale TEXT, title TEXT)",
		"CREATE TABLE department (id INTEGER PRIMARY KEY, name TEXT, deleted_at INTEGER DEFAULT 0)",
		"CREATE TABLE role_data_scope_dept (role_id INTEGER, dept_id INTEGER)",
		"INSERT INTO position VALUES (10,'editor','编辑岗',1,0),(11,'old','旧岗位',0,0),(12,'deleted','已删除',1,1)",
		"INSERT INTO role VALUES (21,'reports','报表角色',0,5,0),(22,'local','本部门',1,3,0),(23,'deleted','软删除角色',1,1,1)",
		"INSERT INTO position_role_map VALUES (10,21),(10,22),(11,21)",
		"INSERT INTO menu VALUES (30,'report:view',3,1,10,0),(31,'report:edit',3,0,9,0)",
		"INSERT INTO role_menu_map VALUES (21,30),(21,31)",
		"INSERT INTO menu_i18n VALUES (1,30,'zh-CN','查看'),(2,30,'en-US','View'),(3,31,'zh-CN','编辑')",
		"INSERT INTO department VALUES (8,'运营部',0)",
		"INSERT INTO role_data_scope_dept VALUES (21,8),(22,8)",
	} {
		require.NoError(t, db.Exec(sql).Error)
	}
	roles, err := RolesByPosition(db, []uint{10, 11, 14, 10})
	require.NoError(t, err)
	require.Equal(t, []resources.PositionRole{
		{RoleOptionResources: resources.RoleOptionResources{ID: 21, Name: "报表角色", Code: "reports"}, Status: 0},
		{RoleOptionResources: resources.RoleOptionResources{ID: 22, Name: "本部门", Code: "local"}, Status: 1},
	}, roles[10])
	require.Empty(t, roles[14])
	var options []resources.PositionOption
	require.NoError(t, OptionQuery(db).Where("position.status = 1").Scan(&options).Error)
	require.Len(t, options, 1)
	require.True(t, options[0].HasRoles)
	previews, err := loadRolePreviews(db, []uint{21, 22, 23}, "en-US")
	require.NoError(t, err)
	require.Len(t, previews, 2)
	require.Equal(t, uint8(5), previews[21].DataScope)
	require.Equal(t, uint8(0), previews[21].Status)
	require.Equal(t, []resources.PositionMenu{
		{ID: 30, Code: "report:view", Type: 3, Status: 1, Title: "View"},
		{ID: 31, Code: "report:edit", Type: 3, Status: 0, Title: "编辑"},
	}, previews[21].Menus)
	require.Equal(t, []resources.PositionScopeDepartment{{ID: 8, Name: "运营部"}}, previews[21].Departments)
	require.Empty(t, previews[22].Departments)
}
