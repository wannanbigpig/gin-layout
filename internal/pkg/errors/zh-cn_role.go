package errors

// init 注册角色模块的中文错误提示。
func init() {
	mergeZhCNText(map[int]string{
		RoleNotFound:     "角色不存在",
		RoleExists:       "角色已存在",
		RoleCannotDelete: "删除角色失败",
	})
}
