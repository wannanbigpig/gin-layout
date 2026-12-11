package errors

// 本组中英文响应文案分别在 zh-cn_menu.go 和 en-us_menu.go 中按常量名维护。

// 菜单管理相关错误码（20020-20023, 20039-20045）。
const (
	MenuNotFound          = 20020 // 目标菜单不存在。
	MenuExists            = 20021 // 菜单已存在，不能重复创建。
	MenuHasChildren       = 20022 // 菜单仍有子节点，不能直接删除。
	MenuCannotDelete      = 20023 // 菜单删除或相关权限同步失败。
	MaxMenuDepth          = 20039 // 新增或移动后，菜单树将超过四层。
	ParentMenuNotExists   = 20040 // 指定的上级菜单不存在。
	ParentMenuTypeInvalid = 20041 // 按钮类型的菜单不能作为父节点。
	ParentMenuInvalid     = 20042 // 将自身或下级菜单设为父节点会形成循环。
	MenuCodeExists        = 20043 // 菜单的权限标识已被占用。
	MenuRouteNameExists   = 20044 // 菜单的前端路由名称已被占用。
	MenuPathExists        = 20045 // 菜单的路由路径已被占用。
)
