package admin_v1

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
)

// TestUploadHandlersRejectOversizedChunkedBody 验证公共上传、头像及本地上传均在读取超限的分块请求时返回 HTTP 413。
func TestUploadHandlersRejectOversizedChunkedBody(t *testing.T) {
	initControllerAuthTest(t)
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.MaxRequestBodyMB = 1
		cfg.MaxUploadBodyMB = 1
	}))
	for _, tc := range []struct {
		name, path, field string
		handler           gin.HandlerFunc
	}{
		{"common", "/admin/v1/common/upload", "files", NewCommonController().Upload},
		{"avatar", "/admin/v1/admin-user/avatar/upload", "file", NewAdminUserController().UploadAvatar},
		{"article", "/admin/v1/article/upload", "file", NewArticleController().Upload},
		{"work-order", "/admin/v1/work-order/upload", "file", NewWorkOrderController().Upload},
		{"local", "/admin/v1/system/file/upload/local", "files", FileResourceController{}.UploadLocal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			part, err := writer.CreateFormFile(tc.field, "large.txt")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = part.Write(make([]byte, (1<<20)+1)); err != nil {
				t.Fatal(err)
			}
			if err = writer.Close(); err != nil {
				t.Fatal(err)
			}
			router := gin.New()
			router.POST(tc.path, middleware.RequestBodyLimitHandler(nil), tc.handler)
			request := httptest.NewRequest(http.MethodPost, tc.path, &body)
			request.ContentLength = -1
			request.Header.Set("Content-Type", writer.FormDataContentType())
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("expected 413, got %d: %s", response.Code, response.Body.String())
			}
		})
	}
}
