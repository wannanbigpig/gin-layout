package routers

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	"github.com/wannanbigpig/gin-layout/internal/pkg/i18n"
	"github.com/wannanbigpig/gin-layout/pkg/utils"
)

func TestAnyRouteRegistersSupportedMethods(t *testing.T) {
	const title, description = "验证码", "获取登录验证码"
	prepare := func(c *gin.Context) { c.Set("method", c.Request.Method) }
	handle := func(c *gin.Context) {
		c.Header("X-Handled-Method", c.GetString("method"))
		c.Status(http.StatusNoContent)
	}
	catalog, err := CompileRouteTree(RouteGroupDef{
		Prefix: "api", Security: SecurityPublic, GroupCode: "common",
		Routes: []RouteDef{Any("item", title, prepare, handle).WithDesc(description)},
	})
	if err != nil {
		t.Fatal(err)
	}
	meta := catalog.MetaMap()
	if len(catalog.Routes()) != 1 || len(meta) != 1 {
		t.Fatalf("expected one logical route, got %d routes and %d metadata entries", len(catalog.Routes()), len(meta))
	}
	const path = "/api/item"
	route := meta[utils.MD5("ANY_"+path)]
	if route == nil || route.Method != "ANY" || route.Path != path || route.GroupCode != "common" || route.Security != SecurityPublic {
		t.Fatalf("unexpected ANY metadata: %+v", route)
	}
	if route.Title != title || route.Desc != description || route.TitleI18n[i18n.LocaleEnUS] == "" || route.DescI18n[i18n.LocaleEnUS] == "" {
		t.Fatalf("missing title, description or translation: %+v", route)
	}
	engine := gin.New()
	RegisterCatalog(engine, catalog)
	native := gin.New()
	native.Any(path, prepare, handle)
	expected := native.Routes()
	methods := catalog.Routes()[0].HTTPMethods()
	if len(engine.Routes()) != len(expected) || len(methods) != len(expected) {
		t.Fatalf("native Gin registers %d methods, catalog reports %v and registers %d", len(expected), methods, len(engine.Routes()))
	}
	for _, registered := range expected {
		method := registered.Method
		t.Run(method, func(t *testing.T) {
			if !slices.Contains(methods, method) {
				t.Fatalf("catalog does not report Gin method %s", method)
			}
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, httptest.NewRequest(method, path, nil))
			if response.Code != http.StatusNoContent || response.Header().Get("X-Handled-Method") != method {
				t.Fatalf("handler chain returned status %d and headers %v", response.Code, response.Header())
			}
		})
	}
}

func TestAnyRouteUsesGlobalOptionsHandling(t *testing.T) {
	engine, err := SetRoutersWithTree(RouteGroupDef{
		Security: SecurityPublic,
		Routes: []RouteDef{Any("item", "示例", func(c *gin.Context) {
			c.String(http.StatusOK, c.GetString(global.ContextKeyAPIMethod))
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method string
		status int
		body   string
	}{
		{http.MethodPost, http.StatusOK, "ANY"},
		{http.MethodOptions, http.StatusNoContent, ""},
	} {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(tc.method, "/item", nil))
		if recorder.Code != tc.status || recorder.Body.String() != tc.body {
			t.Errorf("%s: got %d %q, want %d %q", tc.method, recorder.Code, recorder.Body.String(), tc.status, tc.body)
		}
	}
}

func TestAnyRouteConflicts(t *testing.T) {
	handler := func(*gin.Context) {}
	all := Any("item", "通用", handler)
	post := POST("item", "提交", handler)
	for _, tc := range []struct {
		name     string
		routes   []RouteDef
		wantPath string
	}{
		{"Any then POST", []RouteDef{all, post}, "POST:/item"},
		{"POST then Any", []RouteDef{post, all}, "POST:/item"},
		{"Any then Any", []RouteDef{all, all}, "ANY:/item"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileRouteTree(RouteGroupDef{Security: SecurityPublic, Routes: tc.routes})
			routeErr, ok := err.(*RouteTreeError)
			if !ok || routeErr.Path != tc.wantPath || routeErr.Message != "duplicate route definition" {
				t.Fatalf("expected duplicate route at %s, got %v", tc.wantPath, err)
			}
		})
	}
}

func TestAnyRouteRateLimitAcrossMethods(t *testing.T) {
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Cache.Driver = autoload.CacheDriverMemory
	}))
	ok := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	catalog, err := CompileRouteTree(RouteGroupDef{
		Security: SecurityPublic,
		Routes: []RouteDef{
			Any("independent", "按方法限流", ok).UseMiddleware(middleware.RateLimit(1, time.Minute)),
			Any("shared", "跨方法限流", ok).UseMiddleware(middleware.RateLimit(1, time.Minute, true)),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	RegisterCatalog(engine, catalog)
	for _, tc := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodGet, "/independent", http.StatusNoContent},
		{http.MethodPost, "/independent", http.StatusNoContent},
		{http.MethodPost, "/independent", http.StatusTooManyRequests},
		{http.MethodGet, "/shared", http.StatusNoContent},
		{http.MethodPost, "/shared", http.StatusTooManyRequests},
	} {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
		if response.Code != tc.status {
			t.Fatalf("%s %s returned %d, want %d", tc.method, tc.path, response.Code, tc.status)
		}
	}
}

func TestExplicitRouteMethodConstructors(t *testing.T) {
	for method, construct := range map[string]func(string, string, ...gin.HandlerFunc) RouteDef{
		http.MethodGet: GET, http.MethodPost: POST, http.MethodPut: PUT, http.MethodPatch: PATCH,
		http.MethodDelete: DELETE, http.MethodHead: HEAD, http.MethodOptions: OPTIONS,
	} {
		t.Run(method, func(t *testing.T) {
			route := construct("item", "验证码", func(*gin.Context) {})
			catalog, err := CompileRouteTree(RouteGroupDef{Security: SecurityPublic, Routes: []RouteDef{route}})
			if err != nil {
				t.Fatal(err)
			}
			got := catalog.Routes()
			if len(got) != 1 || got[0].Method != method || got[0].Path != "/item" || got[0].Title != "验证码" {
				t.Fatalf("unexpected compiled routes: %+v", got)
			}
		})
	}
}

func TestRouteDefRejectsInvalidMethod(t *testing.T) {
	for _, method := range []string{"", "*", http.MethodTrace} {
		route := RouteDef{Method: method, Path: "item", Handlers: []gin.HandlerFunc{func(*gin.Context) {}}}
		_, err := CompileRouteTree(RouteGroupDef{Security: SecurityPublic, Routes: []RouteDef{route}})
		routeErr, ok := err.(*RouteTreeError)
		if !ok || routeErr.Message != "invalid HTTP method: "+method {
			t.Errorf("method %q: expected invalid HTTP method error, got %v", method, err)
		}
	}
}
