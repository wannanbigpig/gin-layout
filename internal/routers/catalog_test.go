package routers

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/pkg/i18n"
	"github.com/wannanbigpig/gin-layout/pkg/utils"
)

func TestBuildOptionsControlDemoIndependentlyOfGinMode(t *testing.T) {
	previousMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(previousMode) })

	gin.SetMode(gin.ReleaseMode)
	debugCatalog, err := CompileRouteTree(AppRouteTreeWithOptions(BuildOptions{Debug: true}))
	if err != nil {
		t.Fatalf("compile debug catalog: %v", err)
	}
	if _, ok := debugCatalog.MetaMap()[utils.MD5(http.MethodGet+"_/admin/v1/demo")]; !ok {
		t.Fatal("debug catalog should contain demo route independently of gin mode")
	}

	gin.SetMode(gin.DebugMode)
	releaseCatalog, err := CompileRouteTree(AppRouteTreeWithOptions(BuildOptions{Debug: false}))
	if err != nil {
		t.Fatalf("compile release catalog: %v", err)
	}
	if _, ok := releaseCatalog.MetaMap()[utils.MD5(http.MethodGet+"_/admin/v1/demo")]; ok {
		t.Fatal("release catalog should exclude demo route independently of gin mode")
	}
}

func TestCompileRouteTreeResolvesSecurityAndHandlerOrder(t *testing.T) {
	trace := make([]string, 0, 3)
	middlewareHandler := func(name string) gin.HandlerFunc {
		return func(c *gin.Context) {
			trace = append(trace, name)
			c.Next()
		}
	}
	endpoint := func(c *gin.Context) {
		trace = append(trace, "endpoint")
		c.Status(http.StatusNoContent)
	}
	tree := RouteGroupDef{
		Prefix:     "root",
		GroupCode:  "root",
		Security:   SecurityPublic,
		Middleware: []gin.HandlerFunc{middlewareHandler("root")},
		Children: []RouteGroupDef{{
			Prefix:     "child",
			GroupCode:  "child",
			Security:   SecurityRefreshCookie,
			Middleware: []gin.HandlerFunc{middlewareHandler("child")},
			Routes:     []RouteDef{GET("item", "item", endpoint)},
		}},
	}
	catalog, err := CompileRouteTree(tree)
	if err != nil {
		t.Fatalf("compile catalog: %v", err)
	}
	routes := catalog.Routes()
	if len(routes) != 1 {
		t.Fatalf("expected one route, got %d", len(routes))
	}
	got := routes[0]
	if got.Path != "/root/child/item" || got.GroupCode != "child" || got.Security != SecurityRefreshCookie || got.Auth != AuthModeNone {
		t.Fatalf("unexpected compiled route: %#v", got.RouteMeta)
	}
	if len(got.Handlers) != 3 {
		t.Fatalf("expected 3 effective handlers, got %d", len(got.Handlers))
	}

	engine := gin.New()
	RegisterCatalog(engine, catalog)
	request := httptest.NewRequest(http.MethodGet, got.Path, nil)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("unexpected status: %d", recorder.Code)
	}
	if !reflect.DeepEqual(trace, []string{"root", "child", "endpoint"}) {
		t.Fatalf("unexpected handler order: %#v", trace)
	}
}

func TestRegisterCatalogPublishesTrustedOperationNameBeforeRouteHandlers(t *testing.T) {
	var operationName string
	tree := RouteGroupDef{
		Prefix:   "root",
		Security: SecurityPublic,
		Routes: []RouteDef{GET("item", "可信操作名", func(c *gin.Context) {
			operationName = c.GetString(global.ContextKeyOperationName)
			c.Status(http.StatusNoContent)
		})},
	}
	catalog, err := CompileRouteTree(tree)
	if err != nil {
		t.Fatalf("compile catalog: %v", err)
	}
	engine := gin.New()
	RegisterCatalog(engine, catalog)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/root/item", nil)
	request.Header.Set("X-Operation-Name", "客户端伪造名称")
	engine.ServeHTTP(recorder, request)
	if operationName != "可信操作名" {
		t.Fatalf("operation name = %q, want catalog title", operationName)
	}
}

func TestMiddlewareInheritanceAndNamedExclusions(t *testing.T) {
	var trace []string
	mark := func(name string) gin.HandlerFunc {
		return func(*gin.Context) { trace = append(trace, name) }
	}
	endpoint := func(c *gin.Context) {
		trace = append(trace, "endpoint")
		c.Status(http.StatusNoContent)
	}
	replace := GET("replace", "替换本接口的审计", endpoint).
		WithoutMiddleware("audit").UseNamedMiddleware("audit", mark("route audit")).UseMiddleware(mark("route tail"))
	drop := GET("drop", "移除已挂载的审计", endpoint).
		UseNamedMiddleware("audit", mark("route audit")).UseMiddleware(mark("route tail")).WithoutMiddleware("audit")
	child := RouteGroupDef{
		Prefix: "child",
		Routes: []RouteDef{replace, drop, GET("inherit", "继承子组审计", endpoint)},
		Children: []RouteGroupDef{{
			Prefix: "nested", Routes: []RouteDef{GET("inherit", "跨级继承", endpoint)},
		}},
	}.WithoutMiddleware("audit").WithoutMiddleware("engine").
		UseNamedMiddleware("audit", mark("child audit")).UseMiddleware(mark("child first")).UseMiddleware(mark("child second"))
	engineHandler := mark("engine")
	tree := RouteGroupDef{
		Security: SecurityPublic,
		Children: []RouteGroupDef{
			child,
			RouteGroupDef{
				Prefix: "sibling", Routes: []RouteDef{GET("inherit", "兄弟组继承", endpoint)},
			}.UseNamedMiddleware("audit", mark("sibling audit")),
		},
	}.UseMiddleware(mark("root")).UseNamedMiddleware("engine", engineHandler).UseNamedMiddleware("audit", mark("root audit"))
	engine := gin.New()
	engine.Use(engineHandler)
	RegisterRoutes(engine, tree)

	for _, tc := range []struct {
		path string
		want []string
	}{
		{"/child/replace", []string{"engine", "root", "child first", "child second", "route audit", "route tail", "endpoint"}},
		{"/child/drop", []string{"engine", "root", "child first", "child second", "route tail", "endpoint"}},
		{"/child/inherit", []string{"engine", "root", "child audit", "child first", "child second", "endpoint"}},
		{"/child/nested/inherit", []string{"engine", "root", "child audit", "child first", "child second", "endpoint"}},
		{"/sibling/inherit", []string{"engine", "root", "engine", "root audit", "sibling audit", "endpoint"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			trace = nil
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if response.Code != http.StatusNoContent || !reflect.DeepEqual(trace, tc.want) {
				t.Fatalf("status %d, handlers %v; want %d, %v", response.Code, trace, http.StatusNoContent, tc.want)
			}
		})
	}
}

func TestApplicationCatalogSecurityProjection(t *testing.T) {
	catalog, err := CompileRouteTree(AppRouteTreeWithOptions(BuildOptions{}))
	if err != nil {
		t.Fatalf("compile application catalog: %v", err)
	}
	cases := []struct {
		method   string
		path     string
		security SecurityPolicy
		auth     AuthMode
	}{
		{http.MethodPost, "/admin/v1/login", SecurityPublic, AuthModeNone},
		{http.MethodPost, "/admin/v1/auth/refresh", SecurityRefreshCookie, AuthModeNone},
		{http.MethodGet, "/admin/v1/common/ws", SecurityWebSocketTicket, AuthModeNone},
		{http.MethodGet, "/admin/v1/auth/check-token", SecurityAccessToken, AuthModeLogin},
		{http.MethodGet, "/admin/v1/system/export/list", SecurityAccessToken, AuthModeLogin},
		{http.MethodGet, "/admin/v1/system/export/summary", SecurityAccessToken, AuthModeLogin},
		{http.MethodGet, "/admin/v1/system/export/detail", SecurityAccessToken, AuthModeLogin},
		{http.MethodGet, "/admin/v1/dashboard/overview", SecurityAccessTokenPermission, AuthModeAuth},
	}
	for _, tc := range cases {
		meta := catalog.MetaMap()[utils.MD5(tc.method+"_"+tc.path)]
		if meta == nil {
			t.Fatalf("missing %s %s", tc.method, tc.path)
		}
		if meta.Security != tc.security || meta.Auth != tc.auth {
			t.Errorf("%s %s security/auth = %s/%d, want %s/%d", tc.method, tc.path, meta.Security, meta.Auth, tc.security, tc.auth)
		}
	}
}

func TestDebugCatalogIsReleaseCatalogPlusDemo(t *testing.T) {
	debugCatalog, err := CompileRouteTree(AppRouteTreeWithOptions(BuildOptions{Debug: true}))
	if err != nil {
		t.Fatalf("compile debug catalog: %v", err)
	}
	releaseCatalog, err := CompileRouteTree(AppRouteTreeWithOptions(BuildOptions{Debug: false}))
	if err != nil {
		t.Fatalf("compile release catalog: %v", err)
	}
	releaseRoutes := make(map[string]struct{}, len(releaseCatalog.Routes()))
	for _, route := range releaseCatalog.Routes() {
		releaseRoutes[route.Method+" "+route.Path] = struct{}{}
	}
	var extra []string
	for _, route := range debugCatalog.Routes() {
		key := route.Method + " " + route.Path
		if _, ok := releaseRoutes[key]; !ok {
			extra = append(extra, key)
		}
	}
	if !reflect.DeepEqual(extra, []string{"GET /admin/v1/demo"}) {
		t.Fatalf("unexpected debug-only routes: %#v", extra)
	}
}

func TestApplicationCatalogHasCompleteBuiltInEnglishMetadata(t *testing.T) {
	catalog, err := CompileRouteTree(AppRouteTreeWithOptions(BuildOptions{Debug: true}))
	if err != nil {
		t.Fatalf("compile application catalog: %v", err)
	}
	seenTitles := make(map[string]struct{})
	seenDescriptions := make(map[string]struct{})
	for _, route := range catalog.Routes() {
		seenTitles[route.Title] = struct{}{}
		if route.TitleI18n[i18n.LocaleZhCN] != route.Title {
			t.Errorf("%s %s Chinese title snapshot = %q, want %q", route.Method, route.Path, route.TitleI18n[i18n.LocaleZhCN], route.Title)
		}
		englishTitle := route.TitleI18n[i18n.LocaleEnUS]
		switch englishTitle {
		case "":
			t.Errorf("%s %s is missing English title metadata for %q", route.Method, route.Path, route.Title)
		case route.Title:
			t.Errorf("%s %s English title was not translated from %q", route.Method, route.Path, route.Title)
		}
		if route.Desc == "" {
			continue
		}
		seenDescriptions[route.Desc] = struct{}{}
		if route.DescI18n[i18n.LocaleZhCN] != route.Desc {
			t.Errorf("%s %s Chinese description snapshot = %q, want %q", route.Method, route.Path, route.DescI18n[i18n.LocaleZhCN], route.Desc)
		}
		englishDescription := route.DescI18n[i18n.LocaleEnUS]
		switch englishDescription {
		case "":
			t.Errorf("%s %s is missing English description metadata for %q", route.Method, route.Path, route.Desc)
		case route.Desc:
			t.Errorf("%s %s English description was not translated from %q", route.Method, route.Path, route.Desc)
		}
	}
	for title := range builtInAPIEnglishTitles {
		if _, ok := seenTitles[title]; !ok {
			t.Errorf("stale built-in English title mapping: %q", title)
		}
	}
	for description := range builtInAPIEnglishDescriptions {
		if _, ok := seenDescriptions[description]; !ok {
			t.Errorf("stale built-in English description mapping: %q", description)
		}
	}
}

func TestRouteCatalogCounts(t *testing.T) {
	counts := make(map[bool]int)
	for _, debug := range []bool{true, false} {
		catalog, err := CompileRouteTree(AppRouteTreeWithOptions(BuildOptions{Debug: debug}))
		if err != nil {
			t.Fatal(err)
		}
		counts[debug] = len(catalog.Routes())
		t.Logf("debug=%v: %d routes", debug, counts[debug])
	}
	if counts[true] != counts[false]+1 {
		t.Fatalf("only the demo route should differ: debug=%d release=%d", counts[true], counts[false])
	}
}

func TestCatalogMiddlewareExclusionsRequireDistinctGinTemplates(t *testing.T) {
	handler := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	literal := GET(`items/\:id`, "字面量路径", handler)
	parameter := GET("items/:id", "参数路径", handler)
	onlyLiteral := literal.WithoutMiddleware(apiThrottle)
	for _, routes := range [][]RouteDef{{onlyLiteral, parameter}, {parameter, onlyLiteral}} {
		_, err := CompileRouteTree(RouteGroupDef{Security: SecurityPublic, Routes: routes})
		if err == nil || !strings.Contains(err.Error(), "conflicting middleware exclusions") {
			t.Fatalf("expected a middleware exclusion conflict for identical Gin templates, got %v", err)
		}
	}

	for _, routes := range [][]RouteDef{
		{literal, parameter},
		{onlyLiteral, parameter.WithoutMiddleware(apiThrottle, apiThrottle)},
	} {
		catalog, err := CompileRouteTree(RouteGroupDef{Security: SecurityPublic, Routes: routes})
		if err != nil {
			t.Fatal(err)
		}
		engine := gin.New()
		var templates []string
		engine.Use(func(c *gin.Context) { templates = append(templates, c.FullPath()) })
		RegisterCatalog(engine, catalog)
		for _, requestPath := range []string{"/items/:id", "/items/7"} {
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, requestPath, nil))
			if w.Code != http.StatusNoContent {
				t.Fatalf("GET %s returned %d, want 204", requestPath, w.Code)
			}
		}
		if !reflect.DeepEqual(templates, []string{"/items/:id", "/items/:id"}) {
			t.Fatalf("Gin templates = %q, want both /items/:id", templates)
		}
	}
}
