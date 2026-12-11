package admin_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/pkg/utils"
)

func TestAPIRouteSyncReplacesMethodWithOneActiveAnyPermission(t *testing.T) {
	requireMySQL(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	require.NoError(t, db.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{})
		// 同步会停用清单外的记录，在当前连接用与 api 相同结构的临时表验证完整同步。
		const table = "test_api_route_sync"
		require.NoError(t, conn.Exec("CREATE TEMPORARY TABLE "+table+" LIKE api").Error)
		defer func() { require.NoError(t, conn.Exec("DROP TEMPORARY TABLE "+table).Error) }()
		api := model.NewApi()
		api.SetDB(conn.Table(table).Session(&gorm.Session{}))
		const date, path = "2026-01-01 00:00:00", "/example"
		syncMethod := func(method string) {
			t.Helper()
			rows := []map[string]any{{
				"code": utils.MD5(method + "_" + path), "route": path, "method": method,
				"is_auth": global.ApiAuthModeAuth, "is_effective": 1, "updated_at": date,
			}}
			require.NoError(t, api.InitRegisters(rows, date))
		}
		load := func(method string) model.Api {
			t.Helper()
			var row model.Api
			require.NoError(t, conn.Table(table).Where("method = ?", method).Take(&row).Error)
			return row
		}

		syncMethod(http.MethodGet)
		old := load(http.MethodGet)
		syncMethod(global.APIMethodAny)
		anyRow := load(global.APIMethodAny)
		require.NotEqual(t, old.ID, anyRow.ID, "原有 GET 授权不能继承到 ANY")
		require.Equal(t, uint8(0), load(http.MethodGet).IsEffective)
		syncMethod(global.APIMethodAny)
		require.Equal(t, anyRow.ID, load(global.APIMethodAny).ID)
		var active int64
		require.NoError(t, conn.Table(table).Where("is_effective = 1").Count(&active).Error)
		require.EqualValues(t, 1, active)
		return nil
	}))
}
