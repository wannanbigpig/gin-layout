package tests

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
)

// TestSeedMenuRollback 验证整份种子回滚先保护自定义子菜单，再精确清理预置菜单的所有关联。
func TestSeedMenuRollback(t *testing.T) {
	require.NoError(t, prepareTestEnvironmentOnce())
	cfg := config.CloneConf(config.GetConfig())
	cleanup, err := prepareTestMySQL(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cleanup()) })

	dsn, err := mysql.ParseDSN(data.GenerateDSN(cfg))
	require.NoError(t, err)
	dsn.MultiStatements = true
	db, err := sql.Open("mysql", dsn.FormatDSN())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	// 迁移被拦住后关闭该次连接，回滚事务并释放本次回滚的临时表。
	db.SetMaxIdleConns(0)
	root, err := projectRootPath()
	require.NoError(t, err)
	down, err := os.ReadFile(filepath.Join(root, "data", "migrations", "20260425000002_init_data.down.sql"))
	require.NoError(t, err)
	exec := func(statement string) {
		t.Helper()
		_, err := db.ExecContext(t.Context(), statement)
		require.NoError(t, err)
	}
	scalar := func(query string) string {
		t.Helper()
		var value string
		require.NoError(t, db.QueryRowContext(t.Context(), query).Scan(&value))
		return value
	}

	require.Equal(t, "1", scalar("SELECT COUNT(*) FROM menu WHERE id=152 AND code='workFlow:delete' AND pid=135"))
	require.Equal(t, "5", scalar("SELECT children_num FROM menu WHERE id=135"))

	// 102 属于历史空号；较早候选库的 140 可能已用作自定义菜单。
	exec(`INSERT INTO menu (id, code, pid) VALUES (102, 'customChild', 42);
	      UPDATE menu SET pid=0, code='customRoot' WHERE id=140;
	      INSERT INTO menu_i18n (menu_id, locale, title) VALUES (102, 'zh-CN', '自定义子菜单');
	      INSERT INTO admin_user (id, username) VALUES (10001, 'rollback_operator');
	      INSERT INTO role (id, code, name) VALUES (10001, 'rollback_role', '回滚测试');
	      INSERT INTO api (id, code, route, method) VALUES (1, 'cron_incidents', '/admin/v1/task/cron/incidents', 'GET');
	      INSERT INTO menu_api_map (menu_id, api_id, is_default) VALUES (56,1,1),(94,1,1),(141,1,0),(146,1,1),(151,1,0),(152,1,1),(102,1,0),(140,1,0);
	      INSERT INTO role_menu_map (menu_id, role_id) SELECT menu_id,10001 FROM menu_api_map;
	      INSERT INTO admin_user_menu_map (menu_id, uid) SELECT menu_id,10001 FROM menu_api_map;
	      UPDATE workflow SET version=2 WHERE code='expense'`)

	_, err = db.ExecContext(t.Context(), string(down))
	var guardErr *mysql.MySQLError
	require.ErrorAs(t, err, &guardErr)
	require.EqualValues(t, 1062, guardErr.Number)
	require.Contains(t, guardErr.Message, "42")
	require.Equal(t, "4", scalar("SELECT COUNT(*) FROM workflow"))
	require.Equal(t, "1", scalar("SELECT COUNT(*) FROM menu WHERE id=42"))
	maps := []string{"menu_api_map", "role_menu_map", "admin_user_menu_map"}
	for _, table := range maps {
		require.Equal(t, "8", scalar("SELECT COUNT(*) FROM "+table), table)
	}

	exec("UPDATE menu SET pid=140 WHERE id=102")
	exec(string(down))
	require.Equal(t, "102,140", scalar("SELECT GROUP_CONCAT(id ORDER BY id) FROM menu"))
	for _, table := range maps {
		require.Equal(t, "102,140", scalar("SELECT GROUP_CONCAT(menu_id ORDER BY menu_id) FROM "+table), table)
	}
	require.Equal(t, "102,140,140", scalar("SELECT GROUP_CONCAT(menu_id ORDER BY menu_id) FROM menu_i18n"))
	require.Equal(t, "expense", scalar("SELECT GROUP_CONCAT(code) FROM workflow"))
}
