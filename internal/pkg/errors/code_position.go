package errors

const (
	PositionNotFound   = 20100 // 岗位不存在。
	PositionCodeExists = 20101 // 岗位编码被其他岗位占用。
	PositionInUse      = 20102 // 岗位仍有任职人员。
	PositionDisabled   = 20103 // 停用岗位不能新分配。
)
