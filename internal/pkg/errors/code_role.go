package errors

// 本组中英文响应文案分别在 zh-cn_role.go 和 en-us_role.go 中按常量名维护。

// 角色管理相关错误码（20012-20014）。
const (
	RoleNotFound     = 20012 // 目标角色不存在。
	RoleExists       = 20013 // 角色编码已被占用。
	RoleCannotDelete = 20014 // 角色删除或相关权限同步失败。
)
