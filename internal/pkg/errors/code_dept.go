package errors

// 本组中英文响应文案分别在 zh-cn_dept.go 和 en-us_dept.go 中按常量名维护。

// 部门管理相关错误码（20024-20030）。
const (
	DepartmentNotFound     = 20024 // 目标部门不存在。
	DepartmentExists       = 20025 // 部门已存在，不能重复创建。
	DepartmentHasChildren  = 20026 // 部门仍有下级，不能直接删除。
	DepartmentCannotDelete = 20027 // 部门删除操作被拒绝或执行失败。
	ParentDeptNotExists    = 20028 // 指定的上级部门不存在。
	ParentDeptInvalid      = 20029 // 将自身或下级部门设为上级会形成循环。
	MaxDeptDepth           = 20030 // 新增或移动部门会使部门树超出层级限制。
)
