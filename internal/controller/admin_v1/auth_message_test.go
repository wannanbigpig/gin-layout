package admin_v1

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/global"
)

// TestSysMessageWSRejectsQueryTokenFallback 验证 WebSocket 握手拒绝只通过查询参数传递旧访问令牌的请求。
func TestSysMessageWSRejectsQueryTokenFallback(t *testing.T) {
	initControllerAuthTest(t)
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/admin/v1/system/notification/ws?access_token=legacy-token", nil)
	ctx.Set(global.ContextKeyRequestStartTime, time.Now())
	ctx.Set(global.ContextKeyRequestID, "ws-query-token")

	NewSysMessageController().WS(ctx)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected http status 401, got %d", recorder.Code)
	}
}

// TestMaskWSSecret 验证 WebSocket 日志完全遮盖短凭证，长凭证只显示首尾四个字符。
func TestMaskWSSecret(t *testing.T) {
	if got := maskWSSecret("12345678"); got != "***" {
		t.Fatalf("expected short secret mask, got %q", got)
	}
	if got := maskWSSecret("1234567890abcdef"); got != "1234...cdef" {
		t.Fatalf("unexpected masked secret: %q", got)
	}
}
