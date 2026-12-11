package errors

// 本组中英文响应文案分别在 zh-cn_common.go 和 en-us_common.go 中按常量名维护。

// 通用错误码（0-10999）。
const (
	SUCCESS                   = 0     // 统一响应的业务成功码。
	FAILURE                   = 1     // 未指定具体业务码时使用的通用失败码。
	AuthorizationErr          = 403   // 当前身份缺少执行该操作所需的权限。
	NotFound                  = 404   // 请求的资源不存在。
	CaptchaErr                = 400   // 登录时图形验证码校验失败。
	NotLogin                  = 401   // 请求缺少有效的登录身份。
	ServerErr                 = 500   // 未归类的服务端内部错误。
	InvalidParameter          = 10000 // 请求参数未通过格式或业务规则校验。
	UserDoesNotExist          = 10001 // 目标用户账号不存在。
	UserDisable               = 10002 // 账号处于禁用状态，无法继续使用。
	ServiceDependencyNotReady = 10003 // 请求所需的数据库、缓存或队列等依赖尚未就绪。
	NoExportData              = 10004 // 按当前筛选条件没有可导出的记录。
	ExportTaskDisabled        = 10005 // 异步导出已停用，拒绝新提交。
	TooManyRequests           = 10102 // 请求频率超过限流阈值。
)

// MsgKeyRateLimitExceeded 用于响应码为 429 的中间件限流提示。
const MsgKeyRateLimitExceeded = "common.rate_limit.exceeded"
