package errors

// init 注册角色模块的英文错误提示。
func init() {
	mergeEnUSText(map[int]string{
		RoleNotFound:     "Role not found",
		RoleExists:       "Role already exists",
		RoleCannotDelete: "Failed to delete role",
	})
}
