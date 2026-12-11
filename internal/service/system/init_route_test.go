package system

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/pkg/i18n"
	"github.com/wannanbigpig/gin-layout/internal/routers"
	"github.com/wannanbigpig/gin-layout/pkg/utils"
)

// TestBuildAPIDataFailsWhenRuntimeRouteMissingMetadata 验证缺少元数据时标明对应的方法和路径，并丢弃不完整的 API 数据。
func TestBuildAPIDataFailsWhenRuntimeRouteMissingMetadata(t *testing.T) {
	routes := []gin.RouteInfo{{Method: http.MethodGet, Path: "/missing", Handler: "test.handler"}}
	data, err := buildApiData(routes, nil)
	if err == nil {
		t.Fatal("expected missing metadata error")
	}
	if data != nil {
		t.Fatalf("expected no partial API data, got %#v", data)
	}
	if !strings.Contains(err.Error(), "GET /missing") {
		t.Fatalf("error should identify missing route, got %v", err)
	}
}

func TestBuildAPIDataUsesDeclaredMethod(t *testing.T) {
	handler := func(*gin.Context) {}
	catalog, err := routers.CompileRouteTree(routers.RouteGroupDef{
		Security: routers.SecurityAccessTokenPermission,
		Routes: []routers.RouteDef{
			routers.Any("all", "所有方法", handler),
			routers.GET("resource", "读取", handler),
			routers.POST("resource", "写入", handler),
		},
	})
	require.NoError(t, err)
	engine := gin.New()
	routers.RegisterCatalog(engine, catalog)
	rows, err := buildApiData(engine.Routes(), catalog.Routes())
	require.NoError(t, err)
	require.Len(t, rows, 3)
	methods := make(map[string][]string)
	for _, row := range rows {
		path, method := row["route"].(string), row["method"].(string)
		require.Equal(t, utils.MD5(method+"_"+path), row["code"])
		require.Contains(t, row["func_path"], "TestBuildAPIDataUsesDeclaredMethod")
		methods[path] = append(methods[path], method)
	}
	require.Equal(t, []string{global.APIMethodAny}, methods["/all"])
	require.ElementsMatch(t, []string{http.MethodGet, http.MethodPost}, methods["/resource"])

	// 运行时若只注册了 GET，不能用不完整的 ANY 声明覆盖库内权限。
	rows, err = buildApiData([]gin.RouteInfo{{Method: http.MethodGet, Path: "/all"}}, catalog.Routes())
	require.ErrorContains(t, err, "missing registered route for POST /all")
	require.Nil(t, rows)
}

// TestBuildAPIDataPersistsCatalogLocalizationSnapshots 验证构建 API 数据时，保留路由目录中的英文名称和描述。
func TestBuildAPIDataPersistsCatalogLocalizationSnapshots(t *testing.T) {
	routes := []gin.RouteInfo{{Method: http.MethodGet, Path: "/example", Handler: "test.handler"}}
	meta := []routers.CompiledRoute{
		{RouteMeta: routers.RouteMeta{
			Method:    http.MethodGet,
			Path:      "/example",
			Title:     "示例",
			Desc:      "示例描述",
			TitleI18n: map[string]string{i18n.LocaleZhCN: "示例", i18n.LocaleEnUS: "Example"},
			DescI18n:  map[string]string{i18n.LocaleZhCN: "示例描述", i18n.LocaleEnUS: "Example description"},
		}},
	}

	data, err := buildApiData(routes, meta)
	if err != nil {
		t.Fatalf("build API data: %v", err)
	}
	if len(data) != 1 {
		t.Fatalf("unexpected API row count: %d", len(data))
	}
	if got := i18n.ParseLocaleMap(data[0]["name_i18n"].(string))[i18n.LocaleEnUS]; got != "Example" {
		t.Fatalf("unexpected English name snapshot: %q", got)
	}
	if got := i18n.ParseLocaleMap(data[0]["description_i18n"].(string))[i18n.LocaleEnUS]; got != "Example description" {
		t.Fatalf("unexpected English description snapshot: %q", got)
	}
}
