package errors

// 本组中英文响应文案分别在 zh-cn_request_log.go 和 en-us_request_log.go 中按常量名维护。

// 请求日志相关文案 key。
const (
	// MsgKeyRequestLogOpStatusSuccess 解析“操作成功”的多语言文案。
	MsgKeyRequestLogOpStatusSuccess = "request_log.operation_status.success"
	// MsgKeyRequestLogOpStatusFailure 解析“操作失败”的多语言文案。
	MsgKeyRequestLogOpStatusFailure = "request_log.operation_status.failure"
)
