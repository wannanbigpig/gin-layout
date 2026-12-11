package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
)

func TestCorsHandlerAllowsWildcardOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)

	restoreConfig := config.ReplaceConfigForTesting(&config.Conf{
		AppConfig: autoload.AppConfig{
			CorsOrigins:     []string{"*"},
			CorsCredentials: false,
		},
	})
	t.Cleanup(restoreConfig)

	recorder := httptest.NewRecorder()
	ctx, engine := gin.CreateTestContext(recorder)
	engine.Use(CorsHandler())
	engine.GET("/demo", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/demo", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	ctx.Request = req

	engine.HandleContext(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", recorder.Code)
	}
	if got := recorder.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("expected wildcard allow origin, got %q", got)
	}
}

func TestCorsHandlerReflectsOriginWhenCredentialsEnabled(t *testing.T) {
	gin.SetMode(gin.TestMode)

	restoreConfig := config.ReplaceConfigForTesting(&config.Conf{
		AppConfig: autoload.AppConfig{
			CorsOrigins:     []string{"http://localhost:3000"},
			CorsCredentials: true,
		},
	})
	t.Cleanup(restoreConfig)

	recorder := httptest.NewRecorder()
	ctx, engine := gin.CreateTestContext(recorder)
	engine.Use(CorsHandler())
	engine.GET("/demo", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/demo", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	ctx.Request = req

	engine.HandleContext(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", recorder.Code)
	}
	if got := recorder.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:3000" {
		t.Fatalf("expected reflected allow origin, got %q", got)
	}
	if got := recorder.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("expected credentials header true, got %q", got)
	}
}

func TestCorsHandlerVariesResponsesByOrigin(t *testing.T) {
	restore := config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.CorsOrigins = []string{"https://admin.example.com"}
		cfg.CorsCredentials = true
	})
	t.Cleanup(restore)
	engine := gin.New()
	engine.Use(func(c *gin.Context) { c.Header("Vary", "Accept-Encoding") }, CorsHandler())
	engine.GET("/demo", func(c *gin.Context) { c.Status(http.StatusOK) })
	for _, tc := range []struct {
		name, method, origin string
		status               int
	}{
		{"same-origin", http.MethodGet, "", http.StatusOK},
		{"allowed", http.MethodGet, "https://admin.example.com", http.StatusOK},
		{"denied", http.MethodGet, "https://other.example.com", http.StatusForbidden},
		{"preflight", http.MethodOptions, "https://admin.example.com", http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/demo", nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, req)
			if vary := response.Header().Values("Vary"); response.Code != tc.status || len(vary) != 2 || vary[0] != "Accept-Encoding" || vary[1] != "Origin" {
				t.Fatalf("status=%d Vary=%v", response.Code, vary)
			}
		})
	}
}

func TestCorsHandlerRejectsUnknownOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)

	restoreConfig := config.ReplaceConfigForTesting(&config.Conf{
		AppConfig: autoload.AppConfig{
			CorsOrigins: []string{"https://example.com"},
		},
	})
	t.Cleanup(restoreConfig)

	recorder := httptest.NewRecorder()
	ctx, engine := gin.CreateTestContext(recorder)
	engine.Use(CorsHandler())
	engine.GET("/demo", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/demo", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	ctx.Request = req

	engine.HandleContext(ctx)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("expected status 403, got %d", recorder.Code)
	}
}

func TestCorsHandlerAllowsWildcardMethodsAndHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)

	restoreConfig := config.ReplaceConfigForTesting(&config.Conf{
		AppConfig: autoload.AppConfig{
			CorsOrigins: []string{"*"},
			CorsMethods: []string{"*"},
			CorsHeaders: []string{"*"},
		},
	})
	t.Cleanup(restoreConfig)

	recorder := httptest.NewRecorder()
	ctx, engine := gin.CreateTestContext(recorder)
	engine.Use(CorsHandler())
	engine.OPTIONS("/demo", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodOptions, "/demo", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	req.Header.Set("Access-Control-Request-Method", http.MethodPatch)
	req.Header.Set("Access-Control-Request-Headers", "Authorization,Content-Type")
	ctx.Request = req

	engine.HandleContext(ctx)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d", recorder.Code)
	}
	if got := recorder.Header().Get("Access-Control-Allow-Methods"); got != "GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS" {
		t.Fatalf("unexpected allow methods: %q", got)
	}
	if got := recorder.Header().Get("Access-Control-Allow-Headers"); got != "Authorization, Content-Type, Accept, Origin, X-Requested-With, Accept-Language, X-CSRF-Token, X-Request-ID" {
		t.Fatalf("unexpected allow headers: %q", got)
	}
}

func TestCorsHandlerDoesNotReflectArbitraryRequestHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)

	restoreConfig := config.ReplaceConfigForTesting(&config.Conf{
		AppConfig: autoload.AppConfig{
			CorsOrigins: []string{"*"},
			CorsHeaders: []string{"*"},
		},
	})
	t.Cleanup(restoreConfig)

	recorder := httptest.NewRecorder()
	ctx, engine := gin.CreateTestContext(recorder)
	engine.Use(CorsHandler())
	engine.OPTIONS("/demo", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodOptions, "/demo", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	req.Header.Set("Access-Control-Request-Headers", "X-Evil-Header")
	ctx.Request = req

	engine.HandleContext(ctx)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d", recorder.Code)
	}
	if got := recorder.Header().Get("Access-Control-Allow-Headers"); got == "X-Evil-Header" {
		t.Fatalf("expected safe default headers, got reflected header %q", got)
	}
}

func TestGetExposeHeadersSupportsWildcard(t *testing.T) {
	cfg := &config.Conf{
		AppConfig: autoload.AppConfig{
			CorsExposeHeaders: []string{"*"},
		},
	}

	if got := getExposeHeaders(cfg); got != "*" {
		t.Fatalf("expected wildcard expose headers, got %q", got)
	}
}

func TestCorsHandlerExposesRateLimitHeaders(t *testing.T) {
	const origin = "https://app.example.com"
	for _, tc := range []struct {
		name        string
		credentials bool
		expose      []string
		wantExpose  string
	}{
		{
			name: "credentialed default", credentials: true,
			wantExpose: "*, X-RateLimit-Limit, X-RateLimit-Remaining, X-RateLimit-Reset, Retry-After",
		},
		{
			name: "credentialed wildcard", credentials: true, expose: []string{"*"},
			wantExpose: "*, X-RateLimit-Limit, X-RateLimit-Remaining, X-RateLimit-Reset, Retry-After",
		},
		{
			name: "custom list", expose: []string{"X-Request-ID", "x-ratelimit-remaining"},
			wantExpose: "X-Request-ID, x-ratelimit-remaining, X-RateLimit-Limit, X-RateLimit-Reset, Retry-After",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(config.ReplaceConfigForTesting(&config.Conf{
				AppConfig: autoload.AppConfig{
					CorsOrigins:       []string{origin},
					CorsCredentials:   tc.credentials,
					CorsExposeHeaders: tc.expose,
				},
			}))
			engine := gin.New()
			engine.Use(CorsHandler(), RateLimit(1, time.Minute))
			engine.GET("/demo", func(c *gin.Context) { c.Status(http.StatusOK) })

			for _, status := range []int{http.StatusOK, http.StatusTooManyRequests} {
				req := httptest.NewRequest(http.MethodGet, "/demo", nil)
				req.Header.Set("Origin", origin)
				if tc.credentials {
					req.AddCookie(&http.Cookie{Name: "session", Value: "example"})
				}
				w := httptest.NewRecorder()
				engine.ServeHTTP(w, req)
				if w.Code != status {
					t.Fatalf("expected status %d, got %d", status, w.Code)
				}
				if actual := w.Result().Header.Get("Access-Control-Expose-Headers"); actual != tc.wantExpose {
					t.Fatalf("HTTP %d expose headers = %q, want %q", status, actual, tc.wantExpose)
				}
				if status == http.StatusTooManyRequests && w.Result().Header.Get("Retry-After") == "" {
					t.Fatal("429 should also carry the Retry-After value")
				}
			}
		})
	}
}
