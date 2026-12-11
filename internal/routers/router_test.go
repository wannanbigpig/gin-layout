package routers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/response"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	accesssvc "github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/pkg/utils"
)

func TestSetRoutersRegistersApiMetadata(t *testing.T) {
	routes := CollectRouteMeta(AppRouteTree())

	menuCode := utils.MD5(http.MethodPost + "_/admin/v1/menu/update")
	menuRoute, ok := routes[menuCode]
	if !ok {
		t.Fatalf("missing route metadata for menu update")
	}
	if menuRoute.GroupCode != "menu" {
		t.Fatalf("unexpected group code: %s", menuRoute.GroupCode)
	}
	if menuRoute.Auth != AuthModeAuth {
		t.Fatalf("unexpected auth flag: %d", menuRoute.Auth)
	}
}

func TestAppBodyLimitUsesUploadBudgetForWorkOrder(t *testing.T) {
	defer config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.MaxRequestBodyMB = 1
		cfg.MaxUploadBodyMB = 4
	})()
	engine, err := SetRouters()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path     string
		rejected bool
	}{
		{"/admin/v1/work-order/upload", false},
		{"/admin/v1/article/upload", false},
		{"/admin/v1/work-order/submit", true},
		{"/admin/v1/admin-user/avatar/upload", true},
	} {
		t.Run(tc.path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, tc.path, nil)
			request.ContentLength = 2 << 20
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, request)
			if (response.Code == http.StatusRequestEntityTooLarge) != tc.rejected {
				t.Fatalf("body-limit rejection = %v, status = %d", tc.rejected, response.Code)
			}
		})
	}
}

func TestAdminRouteTreeSeparatesPublicAuthenticatedAndPermissionRoutes(t *testing.T) {
	tree := AdminRouteTree(nil)
	if len(tree.Children) != 2 {
		t.Fatalf("expected public and authenticated route groups, got %d", len(tree.Children))
	}

	public := tree.Children[0]
	assertRouteGroupAuthMode(t, public, AuthModeNone)
	assertRouteGroupExcludesPaths(t, public,
		"/auth/refresh",
		"/auth/logout",
		"/common/ws",
	)

	authenticated := tree.Children[1]
	if len(authenticated.Children) != 2 {
		t.Fatalf("expected no-permission and permission route groups, got %d", len(authenticated.Children))
	}

	noPermission := authenticated.Children[0]
	assertRouteGroupContainsPaths(t, noPermission,
		"/auth/refresh",
		"/auth/logout",
		"/common/ws",
	)
	if len(noPermission.Children) != 3 {
		t.Fatalf("expected session credential, websocket ticket and access-token route groups, got %d", len(noPermission.Children))
	}
	assertRouteGroupAuthMode(t, noPermission.Children[2], AuthModeLogin)
	assertRouteGroupAuthMode(t, authenticated.Children[1], AuthModeAuth)
}

func assertRouteGroupContainsPaths(t *testing.T, group RouteGroupDef, expected ...string) {
	t.Helper()
	paths := collectRouteGroupPaths(group)
	for _, path := range expected {
		if !paths[path] {
			t.Errorf("expected route group to contain path %s", path)
		}
	}
}

func assertRouteGroupExcludesPaths(t *testing.T, group RouteGroupDef, excluded ...string) {
	t.Helper()
	paths := collectRouteGroupPaths(group)
	for _, path := range excluded {
		if paths[path] {
			t.Errorf("expected route group to exclude path %s", path)
		}
	}
}

func collectRouteGroupPaths(group RouteGroupDef) map[string]bool {
	routes := CollectRouteMeta(group)
	paths := make(map[string]bool, len(routes))
	for _, route := range routes {
		paths[route.Path] = true
	}
	return paths
}

func assertRouteGroupAuthMode(t *testing.T, group RouteGroupDef, expected AuthMode) {
	t.Helper()

	if group.Security == SecurityInherit {
		switch expected {
		case AuthModeLogin:
			group.Security = SecurityAccessToken
		case AuthModeAuth:
			group.Security = SecurityAccessTokenPermission
		default:
			group.Security = SecurityPublic
		}
	}
	catalog, err := CompileRouteTree(group)
	if err != nil {
		t.Fatalf("compile route group: %v", err)
	}
	routes := catalog.Routes()
	if len(routes) == 0 {
		t.Errorf("expected route group for auth mode %d to contain routes", expected)
	}
	for _, route := range routes {
		if route.Auth != expected {
			t.Errorf("route %s %s has auth mode %d, expected %d", route.Method, route.Path, route.Auth, expected)
		}
	}
}

func TestSetRoutersRegistersPermissionCriticalRoutes(t *testing.T) {
	routes := CollectRouteMeta(AppRouteTree())

	personalDashboardCode := utils.MD5(http.MethodGet + "_/admin/v1/dashboard/personal")
	if route, ok := routes[personalDashboardCode]; !ok || route.Auth != AuthModeLogin {
		t.Fatalf("missing or invalid personal dashboard route: %#v", route)
	}

	selfRequestLogListCode := utils.MD5(http.MethodGet + "_/admin/v1/log/request/self-list")
	if route, ok := routes[selfRequestLogListCode]; !ok || route.Auth != AuthModeLogin {
		t.Fatalf("missing or invalid self request log list route: %#v", route)
	}

	selfRequestLogDetailCode := utils.MD5(http.MethodGet + "_/admin/v1/log/request/self-detail")
	if route, ok := routes[selfRequestLogDetailCode]; !ok || route.Auth != AuthModeLogin {
		t.Fatalf("missing or invalid self request log detail route: %#v", route)
	}

	dashboardOverviewCode := utils.MD5(http.MethodGet + "_/admin/v1/dashboard/overview")
	if route, ok := routes[dashboardOverviewCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid dashboard overview route: %#v", route)
	}

	dashboardStatisticsCode := utils.MD5(http.MethodGet + "_/admin/v1/dashboard/statistics")
	if route, ok := routes[dashboardStatisticsCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid dashboard statistics route: %#v", route)
	}

	requestLogListCode := utils.MD5(http.MethodGet + "_/admin/v1/log/request/list")
	if route, ok := routes[requestLogListCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid request log list route: %#v", route)
	}

	requestLogDetailCode := utils.MD5(http.MethodGet + "_/admin/v1/log/request/detail")
	if route, ok := routes[requestLogDetailCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid request log detail route: %#v", route)
	}

	checkTokenCode := utils.MD5(http.MethodGet + "_/admin/v1/auth/check-token")
	if route, ok := routes[checkTokenCode]; !ok || route.Auth != AuthModeLogin {
		t.Fatalf("missing or invalid auth check-token route: %#v", route)
	}

	updateProfileCode := utils.MD5(http.MethodPost + "_/admin/v1/admin-user/update-profile")
	if route, ok := routes[updateProfileCode]; !ok || route.Auth != AuthModeLogin {
		t.Fatalf("missing or invalid update-profile route: %#v", route)
	}

	commonUploadCode := utils.MD5(http.MethodPost + "_/admin/v1/common/upload")
	if route, ok := routes[commonUploadCode]; !ok || route.Auth != AuthModeLogin {
		t.Fatalf("missing or invalid common upload route: %#v", route)
	}

	fileCode := utils.MD5(http.MethodGet + "_/admin/v1/file/:uuid")
	if route, ok := routes[fileCode]; !ok || route.Auth != AuthModeNone {
		t.Fatalf("missing or invalid file route: %#v", route)
	}

	storageConfigCode := utils.MD5(http.MethodGet + "_/admin/v1/system/storage/config")
	if route, ok := routes[storageConfigCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid storage config route: %#v", route)
	}

	storageSecretCode := utils.MD5(http.MethodGet + "_/admin/v1/system/storage/secret")
	if route, ok := routes[storageSecretCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid storage secret route: %#v", route)
	}

	fileDestroyCode := utils.MD5(http.MethodPost + "_/admin/v1/system/file/trash/destroy")
	if route, ok := routes[fileDestroyCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid file destroy route: %#v", route)
	}

	fileBatchDeleteCode := utils.MD5(http.MethodPost + "_/admin/v1/system/file/batch-delete")
	if route, ok := routes[fileBatchDeleteCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid file batch-delete route: %#v", route)
	}

	credentialBatchCode := utils.MD5(http.MethodPost + "_/admin/v1/system/file/upload/credential/batch")
	if route, ok := routes[credentialBatchCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid credential batch route: %#v", route)
	}

	completeBatchCode := utils.MD5(http.MethodPost + "_/admin/v1/system/file/upload/complete/batch")
	if route, ok := routes[completeBatchCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid complete batch route: %#v", route)
	}

	multipartInitCode := utils.MD5(http.MethodPost + "_/admin/v1/system/file/upload/multipart/init")
	if route, ok := routes[multipartInitCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid multipart init route: %#v", route)
	}

	multipartCompleteCode := utils.MD5(http.MethodPost + "_/admin/v1/system/file/upload/multipart/complete")
	if route, ok := routes[multipartCompleteCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid multipart complete route: %#v", route)
	}

	multipartAbortCode := utils.MD5(http.MethodPost + "_/admin/v1/system/file/upload/multipart/abort")
	if route, ok := routes[multipartAbortCode]; !ok || route.Auth != AuthModeAuth {
		t.Fatalf("missing or invalid multipart abort route: %#v", route)
	}

	notificationListCode := utils.MD5(http.MethodGet + "_/admin/v1/system/notification/list")
	if route, ok := routes[notificationListCode]; !ok || route.Auth != AuthModeLogin {
		t.Fatalf("missing or invalid notification list route: %#v", route)
	}

	notificationWSCode := utils.MD5(http.MethodGet + "_/admin/v1/common/ws")
	if route, ok := routes[notificationWSCode]; !ok || route.Auth != AuthModeNone || route.GroupCode != "common_ws" {
		t.Fatalf("missing or invalid notification ws route: %#v", route)
	}

	refreshCode := utils.MD5(http.MethodPost + "_/admin/v1/auth/refresh")
	if route, ok := routes[refreshCode]; !ok || route.Auth != AuthModeNone || route.GroupCode != "auth_public" {
		t.Fatalf("missing or invalid refresh route: %#v", route)
	}

	logoutCode := utils.MD5(http.MethodPost + "_/admin/v1/auth/logout")
	if route, ok := routes[logoutCode]; !ok || route.Auth != AuthModeNone || route.GroupCode != "auth_public" {
		t.Fatalf("missing or invalid logout route: %#v", route)
	}
}

func TestAuthModeAuthRoutesHaveDefaultMenuAPIBindingOrExemption(t *testing.T) {
	routes := CollectRouteMeta(AppRouteTree())
	bindings := accesssvc.DefaultMenuAPIBindingRouteSet()
	exemptions := map[string]string{}

	var missing []string
	for _, route := range routes {
		if route.Auth != AuthModeAuth {
			continue
		}
		key := route.Method + " " + route.Path
		if _, ok := bindings[key]; ok {
			continue
		}
		if _, ok := exemptions[key]; ok {
			continue
		}
		missing = append(missing, key)
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("missing default menu API bindings or explicit exemptions:\n%s", strings.Join(missing, "\n"))
	}
}

func TestSetRoutersRegistersCriticalRoutes(t *testing.T) {
	engine, err := SetRouters()
	if err != nil {
		t.Fatalf("SetRouters returned error: %v", err)
	}
	routeMap := make(map[string]bool)
	for _, route := range engine.Routes() {
		routeMap[route.Method+" "+route.Path] = true
	}

	required := []string{
		http.MethodGet + " /ping",
		http.MethodGet + " /admin/v1/dashboard/overview",
		http.MethodGet + " /admin/v1/dashboard/statistics",
		http.MethodGet + " /admin/v1/admin-user/list",
		http.MethodPost + " /admin/v1/permission/update",
		http.MethodGet + " /admin/v1/menu/list",
		http.MethodGet + " /admin/v1/role/list",
		http.MethodGet + " /admin/v1/department/list",
		http.MethodGet + " /admin/v1/log/request/list",
		http.MethodGet + " /admin/v1/log/login/list",
		http.MethodGet + " /admin/v1/common/ws",
		http.MethodGet + " /admin/v1/system/notification/list",
		http.MethodGet + " /admin/v1/system/notification/unread-count",
		http.MethodPost + " /admin/v1/system/notification/read",
		http.MethodPost + " /admin/v1/system/notification/read-all",
		http.MethodGet + " /admin/v1/system/storage/secret",
		http.MethodPost + " /admin/v1/system/file/upload/credential/batch",
		http.MethodPost + " /admin/v1/system/file/upload/complete/batch",
		http.MethodPost + " /admin/v1/system/file/upload/multipart/init",
		http.MethodPost + " /admin/v1/system/file/upload/multipart/complete",
		http.MethodPost + " /admin/v1/system/file/upload/multipart/abort",
	}

	for _, route := range required {
		if !routeMap[route] {
			t.Fatalf("missing registered route: %s", route)
		}
	}
}

func TestLoginRouteReturnsDependencyNotReadyWhenMysqlUnavailable(t *testing.T) {
	restoreMysql := disableMysqlForRouterTest(t)
	defer restoreMysql()

	engine, err := SetRouters()
	if err != nil {
		t.Fatalf("SetRouters returned error: %v", err)
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/admin/v1/login", strings.NewReader(`{}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status %d, got %d", http.StatusServiceUnavailable, recorder.Code)
	}

	var result routeResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatalf("unmarshal login response: %v", err)
	}
	if result.Code != e.ServiceDependencyNotReady {
		t.Fatalf("expected code %d, got %d", e.ServiceDependencyNotReady, result.Code)
	}
}

func TestLoginCaptchaRouteRemainsAvailableWithoutMysql(t *testing.T) {
	restoreMysql := disableMysqlForRouterTest(t)
	defer restoreMysql()

	engine, err := SetRouters()
	if err != nil {
		t.Fatalf("SetRouters returned error: %v", err)
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/admin/v1/login-captcha", nil)
	engine.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}

	var result routeResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatalf("unmarshal login captcha response: %v", err)
	}
	if result.Code != e.SUCCESS {
		t.Fatalf("expected code %d, got %d", e.SUCCESS, result.Code)
	}
}

func TestLoginCaptchaRateLimitLocale(t *testing.T) {
	t.Cleanup(disableMysqlForRouterTest(t))
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Cache.Driver = autoload.CacheDriverMemory
	}))
	engine, err := SetRouters()
	if err != nil {
		t.Fatal(err)
	}
	getCaptcha := func(locale string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/admin/v1/login-captcha", nil)
		req.Header.Set("Accept-Language", locale)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w
	}
	// 耗尽同一客户端的额度，之后切换语言应立即得到对应的限流文案。
	for range 60 {
		w := getCaptcha("zh-CN")
		if w.Code != http.StatusOK {
			t.Fatalf("captcha returned %d: %s", w.Code, w.Body.String())
		}
	}
	for _, tc := range []struct{ locale, message string }{
		{"zh-CN", "请求过于频繁，请稍后再试"},
		{"en-US", "Too Many Requests"},
	} {
		w := getCaptcha(tc.locale)
		var body response.Result
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusTooManyRequests || body.Code != http.StatusTooManyRequests || body.Msg != tc.message || w.Header().Get("Retry-After") == "" {
			t.Errorf("%s: HTTP %d, code=%d, msg=%q, Retry-After=%q", tc.locale, w.Code, body.Code, body.Msg, w.Header().Get("Retry-After"))
		}
	}
}

func TestEngineRateLimitPerMethodAndRoute(t *testing.T) {
	t.Cleanup(disableMysqlForRouterTest(t))
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Cache.Driver = autoload.CacheDriverMemory
	}))
	tree := AppRouteTree()
	ok := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	tree.Routes = append(tree.Routes, Any("items/:id", "按接口限流", ok))
	engine, err := SetRoutersWithTree(tree)
	if err != nil {
		t.Fatal(err)
	}

	check := func(method, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		request := httptest.NewRequest(method, path, nil)
		request.RemoteAddr = "10.10.0.3:1234"
		request.Header.Set("Accept-Language", "en-US")
		engine.ServeHTTP(w, request)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, want)
		}
		return w
	}
	for i := 1; i <= 60; i++ {
		check(http.MethodGet, "/items/"+strconv.Itoa(i), http.StatusNoContent)
	}
	w := check(http.MethodGet, "/items/61", http.StatusTooManyRequests)
	var body response.Result
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	fields, isObject := body.Data.(map[string]any)
	if body.Code != http.StatusTooManyRequests || body.Msg != "Too Many Requests" || body.RequestId == "" || body.Cost == "" || !isObject || len(fields) != 0 {
		t.Fatalf("unexpected 429 response: %s", w.Body.String())
	}
	if seconds, err := strconv.Atoi(w.Header().Get("Retry-After")); err != nil || seconds < 1 || seconds > 60 {
		t.Fatalf("Retry-After = %q, want 1 to 60 seconds", w.Header().Get("Retry-After"))
	}
	check(http.MethodPost, "/items/61", http.StatusNoContent)
	check(http.MethodGet, "/ping", http.StatusOK)
	for range 60 {
		check(http.MethodGet, "/unregistered", http.StatusNotFound)
	}
	check(http.MethodGet, "/unregistered", http.StatusTooManyRequests)

	for _, path := range []string{"/admin/v1/login", "/admin/v1/login/sms/send-code", "/admin/v1/login/sms"} {
		// 禁用 MySQL 后，未限流的请求都会到达依赖守卫并返回 503。
		for i := 0; i < 60; i++ {
			check(http.MethodPost, path, http.StatusServiceUnavailable)
		}
		check(http.MethodPost, path, http.StatusTooManyRequests)
	}
}

func TestEngineRateLimitNamedExclusions(t *testing.T) {
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Cache.Driver = autoload.CacheDriverMemory
	}))
	const name = "api-throttle"
	ok := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	bulk := RouteGroupDef{
		Prefix: "bulk",
		Routes: []RouteDef{GET("counter", "共享组额度", ok)},
		Children: []RouteGroupDef{{
			Prefix: "nested",
			Routes: []RouteDef{
				Any("work/:id", "继承组额度", ok),
				GET("preview", "免除组额度", ok).WithoutMiddleware(name),
			},
		}},
	}.WithoutMiddleware(name).UseNamedMiddleware(name, middleware.RateLimit(120, time.Minute, true))
	tree := RouteGroupDef{
		Security: SecurityPublic,
		Routes: []RouteDef{
			GET("entry/:id", "排除全局限流", ok).WithoutMiddleware(name),
			POST("entry/:id", "使用全局限流", ok).WithoutMiddleware("other"),
		},
		Children: []RouteGroupDef{
			bulk,
			{Prefix: "bulk", Routes: []RouteDef{GET("sibling", "同前缀兄弟组", ok)}},
		},
	}
	engine, err := SetRoutersWithTree(tree)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		method string
		path   string
		count  int
		status int
	}{
		{http.MethodGet, "/entry/7", 61, http.StatusNoContent},
		{http.MethodPost, "/entry/7", 60, http.StatusNoContent},
		{http.MethodPost, "/entry/8", 1, http.StatusTooManyRequests},
		// 已排除的 preview 不消耗共享额度，子组和父组随后仍可合计放行 120 次。
		{http.MethodGet, "/bulk/nested/preview", 121, http.StatusNoContent},
		{http.MethodTrace, "/bulk/nested/work/1", 61, http.StatusNoContent},
		{http.MethodGet, "/bulk/nested/work/2", 58, http.StatusNoContent},
		{http.MethodGet, "/bulk/counter", 1, http.StatusNoContent},
		{http.MethodGet, "/bulk/counter", 1, http.StatusTooManyRequests},
		{http.MethodGet, "/bulk/sibling", 60, http.StatusNoContent},
		{http.MethodGet, "/bulk/sibling", 1, http.StatusTooManyRequests},
	} {
		for i := range tc.count {
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != tc.status {
				t.Fatalf("%s %s request %d returned %d, want %d", tc.method, tc.path, i+1, w.Code, tc.status)
			}
		}
	}
}

func TestRegisterRoutesDoesNotMountEngineRateLimit(t *testing.T) {
	engine := gin.New()
	RegisterRoutes(engine, AppRouteTree())
	for i := 1; i <= 61; i++ {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ping", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET /ping request %d returned %d, want 200", i, w.Code)
		}
	}
}

func TestRouteRateLimitOverridesAndInheritsGroup(t *testing.T) {
	ok := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	override := GET("items/:id", "单路由限流", ok).
		WithoutMiddleware("quota").UseNamedMiddleware("quota", middleware.RateLimit(2, time.Minute))
	unlimited := GET("unlimited", "不限流", ok).WithoutMiddleware("quota")
	tree := RouteGroupDef{
		Security: SecurityPublic,
		Routes:   []RouteDef{GET("root", "根组限流", ok)},
		Children: []RouteGroupDef{
			RouteGroupDef{
				Prefix:   "group",
				Routes:   []RouteDef{GET("first", "组限流", ok), override, unlimited},
				Children: []RouteGroupDef{{Prefix: "nested", Routes: []RouteDef{GET("second", "继承组限流", ok)}}},
			}.WithoutMiddleware("quota").UseNamedMiddleware("quota", middleware.RateLimit(1, time.Minute, true)),
			RouteGroupDef{
				Prefix: "group",
				Routes: []RouteDef{GET("other", "组内独立限流", ok), GET("another", "组内独立限流", ok)},
			}.WithoutMiddleware("quota").UseNamedMiddleware("quota", middleware.RateLimit(1, time.Minute)),
		},
	}.UseNamedMiddleware("quota", middleware.RateLimit(1, time.Minute, true))
	engine, err := SetRoutersWithTree(tree)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path   string
		status int
	}{
		{"/group/first", http.StatusNoContent},
		{"/group/nested/second", http.StatusTooManyRequests},
		{"/group/items/1", http.StatusNoContent},
		{"/group/items/2", http.StatusNoContent},
		{"/group/items/3", http.StatusTooManyRequests},
		{"/group/other", http.StatusNoContent},
		{"/group/other", http.StatusTooManyRequests},
		{"/group/another", http.StatusNoContent},
		{"/group/another", http.StatusTooManyRequests},
		{"/group/unlimited", http.StatusNoContent},
		{"/group/unlimited", http.StatusNoContent},
		{"/root", http.StatusNoContent},
		{"/root", http.StatusTooManyRequests},
	} {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if w.Code != tc.status {
			t.Fatalf("GET %s returned %d, want %d", tc.path, w.Code, tc.status)
		}
	}
}

func TestSharedRateLimitBucketsBelongToEachMount(t *testing.T) {
	server := miniredis.RunT(t)
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Cache.Driver = autoload.CacheDriverRedis
		cfg.Redis = autoload.RedisConfig{Enable: true, Host: server.Host(), Port: server.Port()}
	}))
	if err := data.ReloadRedis(config.GetConfig()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := data.CloseRedis(); err != nil {
			t.Error(err)
		}
	})

	limit := middleware.RateLimit(1, time.Minute, true)
	ok := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	reused := RouteGroupDef{
		Prefix: "leaf", Routes: []RouteDef{GET("a", "入口 A", ok), GET("b", "入口 B", ok)},
	}.UseMiddleware(limit)
	samePrefix := RouteGroupDef{
		Prefix: "leaf", Routes: []RouteDef{GET("sibling", "同前缀兄弟组", ok)},
	}.UseMiddleware(limit)
	tree := RouteGroupDef{Security: SecurityPublic, Children: []RouteGroupDef{
		RouteGroupDef{Prefix: "first", Children: []RouteGroupDef{reused}}.UseMiddleware(limit),
		{Prefix: "second", Children: []RouteGroupDef{reused, samePrefix}},
	}}
	engine := gin.New()
	RegisterRoutes(engine, tree)
	for _, tc := range []struct {
		path    string
		status  int
		buckets int
	}{
		{"/first/leaf/a", http.StatusNoContent, 2},
		{"/first/leaf/b", http.StatusTooManyRequests, 2},
		{"/second/leaf/a", http.StatusNoContent, 3},
		{"/second/leaf/b", http.StatusTooManyRequests, 3},
		{"/second/leaf/sibling", http.StatusNoContent, 4},
		{"/second/leaf/sibling", http.StatusTooManyRequests, 4},
	} {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if keys := server.Keys(); response.Code != tc.status || len(keys) != tc.buckets {
			t.Fatalf("GET %s returned %d, Redis keys %v; want %d and %d buckets", tc.path, response.Code, keys, tc.status, tc.buckets)
		}
	}
}

func TestReadinessRouteReportsMysqlUnavailable(t *testing.T) {
	restoreState := disableDependenciesForReadinessTest(t)
	defer restoreState()

	engine, err := SetRouters()
	if err != nil {
		t.Fatalf("SetRouters returned error: %v", err)
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/health/readiness", nil)
	engine.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status %d, got %d", http.StatusServiceUnavailable, recorder.Code)
	}

	var status readinessStatus
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("unmarshal readiness response: %v", err)
	}
	if status.Ready {
		t.Fatal("expected readiness to be false when mysql is unavailable")
	}
	if status.Dependencies.Mysql.Ready {
		t.Fatal("expected mysql readiness to be false")
	}
	if !status.Dependencies.Mysql.Required {
		t.Fatal("expected mysql to be marked as required")
	}
}

type routeResult struct {
	Code int `json:"code"`
}

func disableMysqlForRouterTest(t *testing.T) func() {
	t.Helper()

	restoreConfig := config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Mysql.Enable = false
	})
	if err := data.CloseMysql(); err != nil {
		t.Fatalf("close mysql: %v", err)
	}

	return func() {
		restoreConfig()
		if err := data.CloseMysql(); err != nil {
			t.Fatalf("close mysql: %v", err)
		}
	}
}

func disableDependenciesForReadinessTest(t *testing.T) func() {
	t.Helper()

	restoreConfig := config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Mysql.Enable = false
		cfg.Redis.Enable = false
		cfg.Queue.Enable = false
	})
	if err := data.CloseMysql(); err != nil {
		t.Fatalf("close mysql: %v", err)
	}
	if err := data.CloseRedis(); err != nil {
		t.Fatalf("close redis: %v", err)
	}

	return func() {
		restoreConfig()
		if err := data.CloseRedis(); err != nil {
			t.Fatalf("close redis: %v", err)
		}
		if err := data.CloseMysql(); err != nil {
			t.Fatalf("close mysql: %v", err)
		}
	}
}

type readinessPublisher struct {
	queue.Publisher
	err error
}

func (p *readinessPublisher) Ping() error { return p.err }

func TestQueueReadinessChecksConfiguredPublisher(t *testing.T) {
	cfg := &config.Conf{}
	cfg.Queue.Enable = true
	pub := &readinessPublisher{}
	t.Cleanup(queue.SetPublisherForTesting(pub))
	if status := buildQueueReadiness(cfg); !status.Enabled || !status.Ready {
		t.Fatal(status)
	}
	pub.err = errors.New("broker unavailable")
	if status := buildQueueReadiness(cfg); !status.Enabled || status.Ready {
		t.Fatal(status)
	}
}

func TestRedisReadinessRequiresOnlySelectedCacheDriver(t *testing.T) {
	for _, tc := range []struct {
		driver   string
		required bool
	}{{"memory", false}, {"redis", true}} {
		cfg := &config.Conf{}
		cfg.Cache.Driver = tc.driver
		if got := buildRedisReadiness(cfg); got.Required != tc.required || got.Ready {
			t.Fatalf("disabled Redis with cache.driver=%s: %+v", tc.driver, got)
		}
	}
}
