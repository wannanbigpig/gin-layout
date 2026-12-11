package middleware

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/response"
)

// RequestBodyLimitHandler 在绑定和日志读取前限制请求体的大小和读取时限，也覆盖 chunked 请求。
func RequestBodyLimitHandler(usesUploadBudget func(method, fullPath string) bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		limitMB := int64(16)
		cfg := config.GetConfig()
		readTimeout := autoload.App.RequestBodyReadTimeout
		if cfg != nil {
			if cfg.MaxRequestBodyMB > 0 {
				limitMB = cfg.MaxRequestBodyMB
			}
			if cfg.RequestBodyReadTimeout > 0 {
				readTimeout = cfg.RequestBodyReadTimeout
			}
		}
		if usesUploadBudget != nil && usesUploadBudget(c.Request.Method, c.FullPath()) {
			limitMB = config.UploadBodyLimitMB()
			readTimeout = autoload.App.UploadBodyReadTimeout
			if cfg != nil && cfg.UploadBodyReadTimeout > 0 {
				readTimeout = cfg.UploadBodyReadTimeout
			}
		}
		// 限制配置换算，避免溢出导致负数限制。
		if limitMB > 1<<30 {
			limitMB = 1 << 30
		}
		limit := limitMB << 20
		if c.Request.ContentLength > limit {
			response.Resp().SetHttpCode(http.StatusRequestEntityTooLarge).FailCode(c, e.InvalidParameter)
			return
		}
		// 分块传输可能没有 Content-Length，实际读取请求体时仍须限制字节数。
		if c.Request.Body != nil && c.Request.Body != http.NoBody {
			controller := http.NewResponseController(c.Writer)
			if err := controller.SetReadDeadline(time.Now().Add(readTimeout)); err == nil {
				defer controller.SetReadDeadline(time.Time{})
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}
