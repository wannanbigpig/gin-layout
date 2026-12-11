package errors

// init 注册岗位业务错误码对应的简体中文提示文案。
func init() {
	mergeZhCNText(map[int]string{
		PositionNotFound:   "岗位不存在",
		PositionCodeExists: "岗位编码已存在",
		PositionInUse:      "该岗位仍有任职人员，请先解除任岗",
		PositionDisabled:   "不能分配已停用的岗位",
	})
}
