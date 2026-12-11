package errors

// init 注册岗位业务错误码对应的英语提示文案。
func init() {
	mergeEnUSText(map[int]string{
		PositionNotFound:   "Position not found",
		PositionCodeExists: "Position code already exists",
		PositionInUse:      "Remove existing assignments before deleting this position",
		PositionDisabled:   "Cannot assign a disabled position",
	})
}
