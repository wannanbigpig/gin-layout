package errors

// init 注册请求日志模块的中文错误提示。
func init() {
	mergeZhCNTextKey(map[string]string{
		MsgKeyRequestLogOpStatusSuccess: "成功",
		MsgKeyRequestLogOpStatusFailure: "失败",
	})
}
