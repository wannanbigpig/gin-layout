package middleware

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mssola/useragent"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/response"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/sensitive"
	accesssvc "github.com/wannanbigpig/gin-layout/internal/service/access"
	auditsvc "github.com/wannanbigpig/gin-layout/internal/service/audit"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
)

// buildRequestAuditLogSnapshot 汇集请求、响应和操作结果，生成普通请求的审计快照。
func buildRequestAuditLogSnapshot(c *gin.Context, recorder *responseRecorder, resp *response.Result) *auditsvc.AuditLogSnapshot {
	if c == nil {
		return nil
	}
	return buildAuditLogSnapshot(c, recorder, operationStatusFromResponse(recorder, resp), buildMaskedResponseBody(recorder), sensitive.GetMaskedResponseHeaders(recorder.Header()))
}

// buildPanicAuditLogSnapshot 为发生 panic 的请求生成异常审计快照。
func buildPanicAuditLogSnapshot(c *gin.Context, panicMessage string) *auditsvc.AuditLogSnapshot {
	if c == nil {
		return nil
	}

	responseBody, err := json.Marshal(response.Result{
		Code:      http.StatusInternalServerError,
		Msg:       panicMessage,
		Data:      map[string]any{},
		RequestId: c.GetString(global.ContextKeyRequestID),
	})
	if err != nil {
		responseBody = []byte{}
	}

	return buildAuditLogSnapshot(c, nil, http.StatusInternalServerError, string(responseBody), "")
}

// auditRequestMeta 从请求提取的路径、客户端信息及审计上下文。
type auditRequestMeta struct {
	requestID       string // 关联本次请求和审计日志的标识
	method          string // HTTP 请求方法
	path            string // 记录到审计快照的请求路径
	ip              string // Gin 按可信代理配置解析的客户端 IP
	userAgent       string // 客户端原始 User-Agent
	os              string // 从 User-Agent 识别的操作系统
	browser         string // 从 User-Agent 识别的浏览器
	requestKind     uint8  // 1=普通请求，2=WebSocket 连接
	operationName   string // 审计列表展示的操作名称
	requestHeaders  string // 脱敏后的请求头
	requestQuery    string // 脱敏后的 URL 查询串
	requestBody     string // 按内容类型和采集上限处理后的请求体摘要
	executionTimeUs int64  // 按 executionScope 计算的耗时，单位为微秒
	executionScope  uint8  // 1=请求处理，2=连接存续，3=不统计
}

// auditOperatorMeta 记录本次操作关联的管理员身份、账号和令牌标识。
type auditOperatorMeta struct {
	operatorID      uint   // 发起请求的管理员 ID
	jwtID           string // 本次请求所用 JWT 的标识
	operatorAccount string // 审计时记录的登录账号
	operatorName    string // 审计时记录的管理员展示名称
}

// requestLogExecutionTimeMaxUs 执行时间记录上限（微秒），约 7 天。
// 用于截断因时钟跳变、goroutine 泄漏等产生的异常超长 duration，同时支持合理的长连接场景。
const requestLogExecutionTimeMaxUs int64 = 604800_000_000

// buildAuditLogSnapshot 组装审计快照（仅负责编排，不包含具体字段提取细节）。
func buildAuditLogSnapshot(c *gin.Context, recorder *responseRecorder, operationStatus int, responseBody string, responseHeader string) *auditsvc.AuditLogSnapshot {
	requestMeta := collectAuditRequestMeta(c)
	if requestMeta == nil {
		return nil
	}

	operatorMeta := collectAuditOperatorMeta(c)
	isHighRisk := resolveAuditHighRisk(c, requestMeta.method)
	changeDiff := resolveAuditChangeDiff(c)

	responseStatus := http.StatusOK
	if recorder != nil {
		responseStatus = recorder.statusCode
	}
	return &auditsvc.AuditLogSnapshot{
		OccurredAt:         time.Now(),
		RequestID:          requestMeta.requestID,
		JwtID:              operatorMeta.jwtID,
		OperatorID:         operatorMeta.operatorID,
		OperatorAccount:    operatorMeta.operatorAccount,
		OperatorName:       operatorMeta.operatorName,
		IP:                 requestMeta.ip,
		UserAgent:          requestMeta.userAgent,
		OS:                 requestMeta.os,
		Browser:            requestMeta.browser,
		RequestKind:        requestMeta.requestKind,
		Method:             requestMeta.method,
		BaseURL:            requestMeta.path,
		OperationName:      requestMeta.operationName,
		OperationStatus:    operationStatus,
		IsHighRisk:         isHighRisk,
		RequestHeaders:     requestMeta.requestHeaders,
		RequestQuery:       requestMeta.requestQuery,
		RequestBody:        requestMeta.requestBody,
		ChangeDiff:         changeDiff,
		ResponseStatus:     responseStatus,
		ResponseBody:       responseBody,
		ResponseHeader:     responseHeader,
		ExecutionTimeUs:    requestMeta.executionTimeUs,
		ExecutionTimeScope: requestMeta.executionScope,
	}
}

// collectAuditRequestMeta 提取请求侧审计信息（请求标识、UA、请求体、耗时等）。
func collectAuditRequestMeta(c *gin.Context) *auditRequestMeta {
	requestID := c.GetString(global.ContextKeyRequestID)
	if requestID == "" {
		return nil
	}

	method := c.Request.Method
	path := c.Request.URL.Path
	userAgentStr := c.Request.UserAgent()
	ua := useragent.New(userAgentStr)
	browser, _ := ua.Browser()
	requestKind := resolveAuditRequestKind(c)
	executionTimeUs, executionScope := calculateExecutionTimeMeta(c, requestKind)

	return &auditRequestMeta{
		requestID:       requestID,
		method:          method,
		path:            path,
		ip:              c.ClientIP(),
		userAgent:       userAgentStr,
		os:              ua.OS(),
		browser:         browser,
		requestKind:     requestKind,
		operationName:   getOperationName(c, path, method),
		requestHeaders:  sensitive.GetMaskedRequestHeaders(c.Request.Header),
		requestQuery:    sensitive.MaskQueryString(c.Request.URL.RawQuery),
		requestBody:     resolveAuditRequestBody(c),
		executionTimeUs: executionTimeUs,
		executionScope:  executionScope,
	}
}

// resolveAuditRequestKind 判定请求所属的审计分类。
func resolveAuditRequestKind(c *gin.Context) uint8 {
	if c == nil || c.Request == nil {
		return model.RequestKindHTTP
	}
	path := c.Request.URL.Path
	if _, ok := websocketLoggingPaths[path]; ok {
		return model.RequestKindWebSocket
	}
	return model.RequestKindHTTP
}

// collectAuditOperatorMeta 提取操作者信息（优先 principal，回退到上下文 uid）。
func collectAuditOperatorMeta(c *gin.Context) auditOperatorMeta {
	if principal := auth.GetAuthPrincipal(c); principal != nil {
		return auditOperatorMeta{
			operatorID:      principal.UserID,
			jwtID:           principal.JWTID,
			operatorAccount: principal.Username,
			operatorName:    principal.Nickname,
		}
	}

	return auditOperatorMeta{
		operatorID: c.GetUint(global.ContextKeyUID),
	}
}

// calculateExecutionTimeMeta 计算审计日志的微秒耗时及其统计范围。
func calculateExecutionTimeMeta(c *gin.Context, requestKind uint8) (int64, uint8) {
	scope := model.ExecutionTimeScopeRequest
	switch requestKind {
	case model.RequestKindWebSocket:
		scope = model.ExecutionTimeScopeConnection
	}
	if c == nil {
		return 0, model.ExecutionTimeScopeNone
	}
	startTime := c.GetTime(global.ContextKeyRequestStartTime)
	if startTime.IsZero() {
		return 0, model.ExecutionTimeScopeNone
	}
	duration := time.Since(startTime)
	executionTimeUs := duration.Microseconds()
	if executionTimeUs < 0 {
		return 0, model.ExecutionTimeScopeNone
	}
	if executionTimeUs > requestLogExecutionTimeMaxUs {
		return requestLogExecutionTimeMaxUs, scope
	}
	return executionTimeUs, scope
}

// buildMaskedRequestBody 根据内容类型脱敏已缓存的请求体，并标明截断状态。
func buildMaskedRequestBody(c *gin.Context) string {
	cached := getRequestBodyCache(c)
	if cached == nil {
		bodyBytes := readRequestBody(c)
		if bodyBytes == nil {
			return ""
		}
		cached = getRequestBodyCache(c)
	}
	if cached == nil || len(cached.body) == 0 {
		return ""
	}

	contentType := c.Request.Header.Get("Content-Type")
	if !cached.truncated {
		return sensitive.GetMaskedRequestBody(cached.body, contentType)
	}

	return sensitive.GetMaskedRequestBody(cached.body, contentType) + "...(truncated,total_size=" + strconv.Itoa(cached.totalBytes) + "B)"
}

// resolveAuditRequestBody 优先使用上下文提供的审计正文，否则取脱敏后的请求体。
func resolveAuditRequestBody(c *gin.Context) string {
	if c != nil {
		if raw, exists := c.Get(global.ContextKeyAuditRequestBody); exists {
			if value, ok := raw.(string); ok && strings.TrimSpace(value) != "" {
				return value
			}
		}
	}
	return buildMaskedRequestBody(c)
}

// buildMaskedResponseBody 脱敏已采集的响应内容，并在截断时附带原始长度。
func buildMaskedResponseBody(recorder *responseRecorder) string {
	if recorder == nil {
		return ""
	}
	bodyBytes := recorder.body.Bytes()
	if len(bodyBytes) == 0 {
		return ""
	}

	if !recorder.truncated {
		return sensitive.GetMaskedResponseBody(bodyBytes)
	}

	return sensitive.GetMaskedResponseBody(bodyBytes) + "...(truncated,total_size=" + strconv.Itoa(recorder.responseBytes) + "B)"
}

// resolveAuditHighRisk 读取请求的高风险操作标记，缺省时按请求方法判断。
func resolveAuditHighRisk(c *gin.Context, method string) uint8 {
	if c != nil {
		if raw, exists := c.Get(global.ContextKeyAuditHighRisk); exists {
			switch value := raw.(type) {
			case bool:
				if value {
					return 1
				}
				return 0
			case uint8:
				if value > 0 {
					return 1
				}
				return 0
			case int:
				if value > 0 {
					return 1
				}
				return 0
			case string:
				if strings.EqualFold(value, "1") || strings.EqualFold(value, "true") {
					return 1
				}
				if strings.EqualFold(value, "0") || strings.EqualFold(value, "false") {
					return 0
				}
			}
		}
	}

	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return 0
	default:
		return 1
	}
}

// resolveAuditChangeDiff 返回本次请求的变更差异 JSON。
// 只返回显式通过 SetAuditChangeDiff / SetAuditChangeDiffRaw 写入的值；
// 对于未显式设置的高危操作，不再自动填充 request_body / response_body，
// 因为"变更差异"应只在真正修改数据时才有意义。
func resolveAuditChangeDiff(c *gin.Context) string {
	if c == nil {
		return ""
	}
	raw, exists := c.Get(global.ContextKeyAuditChangeDiff)
	if !exists {
		return ""
	}
	switch value := raw.(type) {
	case string:
		if strings.TrimSpace(value) != "" {
			return value
		}
	default:
		bytes, err := json.Marshal(value)
		if err == nil {
			return string(bytes)
		}
	}
	return ""
}

// operationStatusFromResponse 优先取响应业务码，其次从 HTTP 错误状态判断操作结果。
func operationStatusFromResponse(recorder *responseRecorder, resp *response.Result) int {
	if resp != nil {
		return resp.Code
	}
	if recorder != nil && recorder.statusCode >= http.StatusBadRequest {
		return recorder.statusCode
	}
	return 0
}

// lookupOperationName 按方法和路由从接口元数据缓存查询操作名称。
var lookupOperationName = accesssvc.NewApiRouteCacheService().GetApiName

// getOperationName 从请求上下文或路由元数据取得操作名称，缺省时返回路由路径。
func getOperationName(c *gin.Context, route string, method string) string {
	lookupRoute := route
	if c != nil {
		if operationName := strings.TrimSpace(c.GetString(global.ContextKeyOperationName)); operationName != "" {
			return operationName
		}
		if c.GetString(global.ContextKeyAPIMethod) == global.APIMethodAny {
			// Any 的元数据以路由模板和 ANY 为键，审计记录本身仍使用实际请求路径和方法。
			method = global.APIMethodAny
			lookupRoute = c.FullPath()
		}
	}
	if operationName := lookupOperationName(lookupRoute, method); operationName != "" {
		return operationName
	}
	return route
}
