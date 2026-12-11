package middleware

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/casbin/casbin/v3"
	casbinmodel "github.com/casbin/casbin/v3/model"
	"github.com/gin-gonic/gin"

	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/global"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/response"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
)

func TestAdminLoginHandlerAllowsAuthenticatedRequestWithoutPermissionCheck(t *testing.T) {
	gin.SetMode(gin.TestMode)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.StoreAuthPrincipal(c, &auth.AuthPrincipal{
			UserID:       2,
			IsSuperAdmin: global.No,
		})
		c.Next()
	})
	router.Use(AdminLoginHandler())
	router.GET("/login-only", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/login-only", nil)
	router.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}
	if recorder.Body.String() != "ok" {
		t.Fatalf("expected body ok, got %q", recorder.Body.String())
	}
}

func TestAdminPermissionHandlerWithDepsReturnsServerErrWhenEnforcerLoadFails(t *testing.T) {
	gin.SetMode(gin.TestMode)

	deps := permissionDeps{
		loadEnforcer: func() (*casbinx.CasbinEnforcer, error) {
			return nil, errors.New("casbin unavailable")
		},
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.StoreAuthPrincipal(c, &auth.AuthPrincipal{
			UserID:       2,
			IsSuperAdmin: global.No,
		})
		c.Next()
	})
	router.Use(AdminPermissionHandlerWithDeps(deps))
	router.GET("/protected", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	router.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("expected status %d, got %d", http.StatusInternalServerError, recorder.Code)
	}

	result := decodeResult(t, recorder.Body.Bytes())
	if result.Code != e.ServerErr {
		t.Fatalf("expected code %d, got %d", e.ServerErr, result.Code)
	}
	if result.Msg != "权限验证初始化失败" {
		t.Fatalf("expected localized msg, got %q", result.Msg)
	}
}

func TestAdminPermissionHandlerWithDepsReturnsAuthorizationMessageWhenDenied(t *testing.T) {
	gin.SetMode(gin.TestMode)

	enforcer := buildTestEnforcer(t)
	deps := permissionDeps{
		loadEnforcer: func() (*casbinx.CasbinEnforcer, error) {
			return &casbinx.CasbinEnforcer{Enforcer: enforcer}, nil
		},
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.StoreAuthPrincipal(c, &auth.AuthPrincipal{
			UserID:       2,
			IsSuperAdmin: global.No,
		})
		c.Next()
	})
	router.Use(AdminPermissionHandlerWithDeps(deps))
	router.GET("/protected", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	router.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, recorder.Code)
	}

	result := decodeResult(t, recorder.Body.Bytes())
	if result.Code != e.AuthorizationErr {
		t.Fatalf("expected code %d, got %d", e.AuthorizationErr, result.Code)
	}
	if result.Msg != "暂无接口操作权限" {
		t.Fatalf("expected localized msg, got %q", result.Msg)
	}
}

func TestAdminPermissionHandlerUsesFullPathForDynamicRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)

	enforcer := buildTestEnforcer(t)
	// 授权策略配置的是动态路由模板 /user/:id，而不是具体实例 /user/123
	_, err := enforcer.AddPolicy("adminUser:2", "/user/:id", http.MethodGet)
	if err != nil {
		t.Fatalf("add policy failed: %v", err)
	}

	deps := permissionDeps{
		loadEnforcer: func() (*casbinx.CasbinEnforcer, error) {
			return &casbinx.CasbinEnforcer{Enforcer: enforcer}, nil
		},
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.StoreAuthPrincipal(c, &auth.AuthPrincipal{
			UserID:       2,
			IsSuperAdmin: global.No,
		})
		c.Next()
	})
	router.Use(AdminPermissionHandlerWithDeps(deps))
	router.GET("/user/:id", func(c *gin.Context) {
		c.String(http.StatusOK, "user-"+c.Param("id"))
	})

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/user/123", nil)
	router.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d on dynamic route with FullPath, got %d (body: %s)", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	if recorder.Body.String() != "user-123" {
		t.Fatalf("expected body user-123, got %q", recorder.Body.String())
	}
}

func TestAdminPermissionMatchesDeclaredMethod(t *testing.T) {
	const path = "/item/:id"
	for _, tc := range []struct {
		name, declaration, policy string
		request                   string
		want                      int
	}{
		{"any allows GET", global.APIMethodAny, global.APIMethodAny, http.MethodGet, http.StatusOK},
		{"any allows POST", global.APIMethodAny, global.APIMethodAny, http.MethodPost, http.StatusOK},
		{"any allows TRACE", global.APIMethodAny, global.APIMethodAny, http.MethodTrace, http.StatusOK},
		{"any requires its own grant", global.APIMethodAny, http.MethodGet, http.MethodGet, http.StatusForbidden},
		{"single method ignores stale ANY grant", http.MethodGet, global.APIMethodAny, http.MethodGet, http.StatusForbidden},
		{"GET grant does not authorize POST", http.MethodPost, http.MethodGet, http.MethodPost, http.StatusForbidden},
		{"direct Gin route uses request method", "", http.MethodGet, http.MethodGet, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enforcer := buildTestEnforcer(t)
			if _, err := enforcer.AddPolicy("adminUser:2", path, tc.policy); err != nil {
				t.Fatal(err)
			}
			guard := AdminPermissionHandlerWithDeps(permissionDeps{loadEnforcer: func() (*casbinx.CasbinEnforcer, error) {
				return &casbinx.CasbinEnforcer{Enforcer: enforcer}, nil
			}})
			router := gin.New()
			router.Handle(tc.request, path, func(c *gin.Context) {
				auth.StoreAuthPrincipal(c, &auth.AuthPrincipal{UserID: 2})
				if tc.declaration != "" {
					c.Set(global.ContextKeyAPIMethod, tc.declaration)
				}
			}, guard, func(c *gin.Context) {
				c.String(http.StatusOK, c.Request.Method)
			})
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(tc.request, "/item/42", nil))
			if w.Code != tc.want || (w.Code == http.StatusOK && w.Body.String() != tc.request) {
				t.Fatalf("got %d %q, want status %d and the original request method on success", w.Code, w.Body.String(), tc.want)
			}
		})
	}
}

func buildTestEnforcer(t *testing.T) *casbin.Enforcer {
	t.Helper()

	m, err := casbinmodel.NewModelFromString(`
[request_definition]
r = sub, obj, act
[policy_definition]
p = sub, obj, act
[policy_effect]
e = some(where (p.eft == allow))
[matchers]
m = r.sub == p.sub && r.obj == p.obj && r.act == p.act
`)
	if err != nil {
		t.Fatalf("build casbin model failed: %v", err)
	}

	enforcer, err := casbin.NewEnforcer(m)
	if err != nil {
		t.Fatalf("build casbin enforcer failed: %v", err)
	}
	return enforcer
}

func decodeResult(t *testing.T, body []byte) *response.Result {
	t.Helper()

	result := new(response.Result)
	if err := json.Unmarshal(body, result); err != nil {
		t.Fatalf("decode response failed: %v, body=%s", err, string(body))
	}
	return result
}
