package errors

// init 注册请求日志模块的英文错误提示。
func init() {
	mergeEnUSTextKey(map[string]string{
		MsgKeyRequestLogOpStatusSuccess: "Success",
		MsgKeyRequestLogOpStatusFailure: "Failure",
	})
}
