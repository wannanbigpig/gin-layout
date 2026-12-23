package global

const (
	// ContextKeyMiddlewareMount 标识当前中间件的引擎或路由挂载位置，供有状态的中间件隔离额度。
	ContextKeyMiddlewareMount = "middleware_mount"
	// ContextKeyUID 请求上下文中当前管理员的数字 ID。
	ContextKeyUID = "uid"
	// ContextKeyAdminUser 请求上下文中缓存的管理员记录。
	ContextKeyAdminUser = "admin_user"
	// ContextKeyAuthPrincipal 请求上下文中提取的认证主体。
	ContextKeyAuthPrincipal = "auth_principal"
	// ContextKeyLocale 请求上下文中的响应语言。
	ContextKeyLocale = "locale"
	// ContextKeyRequestID 标识本次请求，供日志和响应关联。
	ContextKeyRequestID = "requestId"
	// ContextKeyResponseCode 记录统一响应的业务错误码，供不采集正文的请求审计使用。
	ContextKeyResponseCode = "responseCode"
	// ContextKeyRequestStartTime 记录请求起始时间，供计算耗时。
	ContextKeyRequestStartTime = "requestStartTime"
	// ContextKeyAuditChangeDiff 在请求与审计写入之间传递业务变更差异。
	ContextKeyAuditChangeDiff = "auditChangeDiff"
	// ContextKeyAuditHighRisk 标记需要作为高风险操作记录的请求。
	ContextKeyAuditHighRisk = "auditHighRisk"
	// ContextKeyAuditRequestBody 在请求上下文中保存供审计使用的请求体。
	ContextKeyAuditRequestBody = "auditRequestBody"
	// ContextKeyRequestBodyCache 在请求上下文中保存可复用的请求体样本。
	ContextKeyRequestBodyCache = "requestBody"
	// ContextKeyOperationName 当前请求在操作日志中使用的业务操作名称。
	ContextKeyOperationName = "operationName"
	// ContextKeyAPIMethod 保存已匹配路由声明的接口方法，供鉴权和元数据查询使用。
	ContextKeyAPIMethod = "apiMethod"
)
