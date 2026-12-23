package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/pkg/response"
)

// requestBodyCache 缓存请求体样本、实际字节数及是否截断，供审计复用。
type requestBodyCache struct {
	body       []byte // 供审计读取的请求体前缀
	totalBytes int    // 截断提示使用的请求体字节数
	truncated  bool   // 是否有未保留在快照中的请求内容
}

// responseRecorder 响应记录器，用于记录响应内容。
type responseRecorder struct {
	gin.ResponseWriter               // 继续向客户端写出响应的原始 Gin writer。
	captureBody        bool          // 本次请求是否需要保留响应体供审计
	body               *bytes.Buffer // 已缓存的响应体前缀
	statusCode         int           // 此次响应的 HTTP 状态码
	responseBytes      int           // 响应写入过程中累计的字节数
	truncated          bool          // 响应体是否超过审计缓存上限
}

// Write 写入响应数据。
func (r *responseRecorder) Write(b []byte) (int, error) {
	r.cacheBody(b)
	return r.ResponseWriter.Write(b)
}

// WriteString 写入字符串响应。
func (r *responseRecorder) WriteString(s string) (int, error) {
	r.cacheBody([]byte(s))
	return r.ResponseWriter.WriteString(s)
}

// WriteHeader 写入HTTP状态码。
func (r *responseRecorder) WriteHeader(statusCode int) {
	r.statusCode = statusCode
	r.ResponseWriter.WriteHeader(statusCode)
}

// cacheRequestBody 缓存请求体到上下文。
func cacheRequestBody(c *gin.Context) {
	if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead {
		return
	}
	if _, exists := c.Get(global.ContextKeyRequestBodyCache); exists {
		return
	}
	if c.Request.Body == nil {
		return
	}
	if shouldSkipRequestBodyCache(c) {
		return
	}

	bodyBytes, totalBytes, truncated, err := snapshotRequestBody(c.Request)
	if err != nil || len(bodyBytes) == 0 {
		return
	}
	c.Set(global.ContextKeyRequestBodyCache, &requestBodyCache{
		body:       truncateBytes(bodyBytes, maxRequestBodySize),
		totalBytes: totalBytes,
		truncated:  truncated,
	})
}

// createResponseRecorder 创建响应记录器。
func createResponseRecorder(c *gin.Context) *responseRecorder {
	return &responseRecorder{
		ResponseWriter: c.Writer,
		captureBody:    shouldCaptureResponseBody(c),
		body:           bytes.NewBuffer(nil),
		statusCode:     defaultStatusCode,
	}
}

// cacheBody 在采集开启时累计响应大小，并按上限缓存用于审计的响应片段。
func (r *responseRecorder) cacheBody(b []byte) {
	if !r.captureBody {
		return
	}
	r.responseBytes += len(b)
	if r.truncated || len(b) == 0 {
		return
	}

	remaining := maxResponseBodySize - r.body.Len()
	if remaining <= 0 {
		r.truncated = true
		return
	}
	if len(b) <= remaining {
		_, _ = r.body.Write(b)
		return
	}

	_, _ = r.body.Write(b[:remaining])
	r.truncated = true
}

// parseResponse 优先读取统一响应的业务错误码，未记录时从已采集的 JSON 正文解析。
func parseResponse(c *gin.Context, recorder *responseRecorder) *response.Result {
	if code := c.GetInt(global.ContextKeyResponseCode); code != 0 {
		return &response.Result{Code: code}
	}
	if recorder == nil || !recorder.captureBody || recorder.body.Len() == 0 {
		return nil
	}
	if !strings.Contains(strings.ToLower(recorder.Header().Get("Content-Type")), "json") {
		return nil
	}
	var resp response.Result
	if err := json.Unmarshal(recorder.body.Bytes(), &resp); err != nil {
		return nil
	}

	return &resp
}

// shouldCaptureResponseBody 根据请求方法和路径决定是否缓存响应用于审计。
func shouldCaptureResponseBody(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return true
	}
	if _, skip := skipLogPaths[c.Request.URL.Path]; skip {
		return false
	}
	return c.Request.Method != http.MethodGet
}

// readRequestBody 读取请求体缓存。
func readRequestBody(c *gin.Context) []byte {
	if body, exists := c.Get(global.ContextKeyRequestBodyCache); exists {
		if cached, ok := body.(*requestBodyCache); ok && len(cached.body) > 0 {
			return cached.body
		}
	}

	if c.Request.Body == nil {
		return nil
	}
	if shouldSkipRequestBodyCache(c) {
		return nil
	}

	bodyBytes, totalBytes, truncated, err := snapshotRequestBody(c.Request)
	if err != nil || len(bodyBytes) == 0 {
		return nil
	}

	cached := &requestBodyCache{
		body:       truncateBytes(bodyBytes, maxRequestBodySize),
		totalBytes: totalBytes,
		truncated:  truncated,
	}
	c.Set(global.ContextKeyRequestBodyCache, cached)
	return cached.body
}

// getRequestBodyCache 从请求上下文读取已缓存的请求体及截断信息。
func getRequestBodyCache(c *gin.Context) *requestBodyCache {
	if body, exists := c.Get(global.ContextKeyRequestBodyCache); exists {
		if cached, ok := body.(*requestBodyCache); ok {
			return cached
		}
	}
	return nil
}

// truncateBytes 将字节切片限制在给定长度内。
func truncateBytes(body []byte, maxSize int) []byte {
	if len(body) <= maxSize {
		return body
	}
	return body[:maxSize]
}

// shouldSkipRequestBodyCache 跳过上传数据以及由文章版本权限管理的正文、审核意见。
func shouldSkipRequestBodyCache(c *gin.Context) bool {
	if strings.HasPrefix(c.FullPath(), "/admin/v1/article/") {
		return true
	}
	contentType := strings.ToLower(c.GetHeader("Content-Type"))
	switch {
	case strings.HasPrefix(contentType, "multipart/form-data"):
		return true
	case strings.HasPrefix(contentType, "application/octet-stream"):
		return true
	default:
		return false
	}
}

// snapshotRequestBody 截取审计所需的请求体并恢复请求流，供后续处理器继续读取。
func snapshotRequestBody(req *http.Request) ([]byte, int, bool, error) {
	if req == nil || req.Body == nil {
		return nil, 0, false, nil
	}

	if req.ContentLength >= 0 && req.ContentLength <= maxRequestBodySize {
		bodyBytes, err := io.ReadAll(req.Body)
		if err != nil || len(bodyBytes) == 0 {
			return nil, 0, false, err
		}
		req.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		return bodyBytes, len(bodyBytes), false, nil
	}

	peekLimit := int64(maxRequestBodySize + 1)
	bodyBytes, err := io.ReadAll(io.LimitReader(req.Body, peekLimit))
	if err != nil || len(bodyBytes) == 0 {
		return nil, 0, false, err
	}

	req.Body = io.NopCloser(io.MultiReader(bytes.NewReader(bodyBytes), req.Body))

	truncated := len(bodyBytes) > maxRequestBodySize
	totalBytes := len(bodyBytes)
	if req.ContentLength > int64(totalBytes) {
		totalBytes = int(req.ContentLength)
		truncated = true
	}

	return bodyBytes, totalBytes, truncated, nil
}
