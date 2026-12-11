package form

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	validatorx "github.com/wannanbigpig/gin-layout/internal/validator"
)

func TestRequestLogListAllowsKnownHTTPMethod(t *testing.T) {
	if err := validatorx.InitValidatorTrans("zh"); err != nil {
		t.Fatalf("init validator: %v", err)
	}
	gin.SetMode(gin.TestMode)

	for _, method := range []string{http.MethodGet, http.MethodTrace, http.MethodConnect} {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest(http.MethodGet, "/?method="+method, nil)
		if err := ctx.ShouldBindQuery(NewRequestLogListQuery()); err != nil {
			t.Errorf("list filter %s: %v", method, err)
		}
		if err := ctx.ShouldBindQuery(NewRequestLogExportQuery()); err != nil {
			t.Errorf("export filter %s: %v", method, err)
		}
	}
}

func TestRequestLogListRejectsUnknownHTTPMethod(t *testing.T) {
	if err := validatorx.InitValidatorTrans("zh"); err != nil {
		t.Fatalf("init validator: %v", err)
	}
	gin.SetMode(gin.TestMode)

	req := httptest.NewRequest(http.MethodGet, "/?method=ANY", nil)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req

	payload := NewRequestLogListQuery()
	if err := ctx.ShouldBindQuery(payload); err == nil {
		t.Fatal("expected method=ANY to fail validation")
	}
}

func TestRequestLogListAllowsKnownRequestKind(t *testing.T) {
	if err := validatorx.InitValidatorTrans("zh"); err != nil {
		t.Fatalf("init validator: %v", err)
	}
	gin.SetMode(gin.TestMode)

	req := httptest.NewRequest(http.MethodGet, "/?request_kind=2", nil)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req

	payload := NewRequestLogListQuery()
	if err := ctx.ShouldBindQuery(payload); err != nil {
		t.Fatalf("expected request_kind=2 to pass validation, got %v", err)
	}
}

func TestRequestLogListRejectsUnknownRequestKind(t *testing.T) {
	if err := validatorx.InitValidatorTrans("zh"); err != nil {
		t.Fatalf("init validator: %v", err)
	}
	gin.SetMode(gin.TestMode)

	req := httptest.NewRequest(http.MethodGet, "/?request_kind=99", nil)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req

	payload := NewRequestLogListQuery()
	if err := ctx.ShouldBindQuery(payload); err == nil {
		t.Fatal("expected request_kind=99 to fail validation")
	}
}

func TestRequestLogListAllowsWebsocketAndConnectionScope(t *testing.T) {
	if err := validatorx.InitValidatorTrans("zh"); err != nil {
		t.Fatalf("init validator: %v", err)
	}
	gin.SetMode(gin.TestMode)

	req := httptest.NewRequest(http.MethodGet, "/?request_kind=2&execution_time_scope=2", nil)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req

	payload := NewRequestLogListQuery()
	if err := ctx.ShouldBindQuery(payload); err != nil {
		t.Fatalf("expected websocket/connection query to pass validation, got %v", err)
	}
	if payload.RequestKind != 2 || payload.ExecutionTimeScope != 2 {
		t.Fatalf("unexpected bound filters: %#v", payload)
	}
}

func TestRequestLogListRejectsRemovedSSEKind(t *testing.T) {
	if err := validatorx.InitValidatorTrans("zh"); err != nil {
		t.Fatalf("init validator: %v", err)
	}
	gin.SetMode(gin.TestMode)

	req := httptest.NewRequest(http.MethodGet, "/?request_kind=sse&execution_time_scope=stream", nil)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req

	payload := NewRequestLogListQuery()
	if err := ctx.ShouldBindQuery(payload); err == nil {
		t.Fatal("expected removed sse/stream values to fail validation")
	}
}

func TestRequestLogListRejectsUnknownExecutionTimeScope(t *testing.T) {
	if err := validatorx.InitValidatorTrans("zh"); err != nil {
		t.Fatalf("init validator: %v", err)
	}
	gin.SetMode(gin.TestMode)

	req := httptest.NewRequest(http.MethodGet, "/?execution_time_scope=99", nil)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req

	payload := NewRequestLogListQuery()
	if err := ctx.ShouldBindQuery(payload); err == nil {
		t.Fatal("expected execution_time_scope=99 to fail validation")
	}
}

func TestRequestLogListScopeQueryValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for expected, scope := range []string{"", "1", "2", "3", "4", "5", "6", "7"} {
		t.Run("valid_"+scope, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("GET", "/?scope="+scope, nil)
			params := NewRequestLogListQuery()
			if err := ctx.ShouldBindQuery(params); err != nil {
				t.Fatalf("scope %q should be valid: %v", scope, err)
			}
			if int(params.Scope) != expected {
				t.Fatalf("scope = %d, want %d", params.Scope, expected)
			}
		})
	}

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("GET", "/?scope=unknown", nil)
	if err := ctx.ShouldBindQuery(NewRequestLogListQuery()); err == nil {
		t.Fatal("unknown scope should be rejected")
	}
}
