package menu

import "github.com/wannanbigpig/gin-layout/internal/service"

const (
	// menuRootPid 表示菜单没有上级节点时使用的父级路径标识。
	menuRootPid = "0"
	// menuRootLevel 是顶层菜单的层级值。
	menuRootLevel = 1
	maxMenuLevel  = 4 // 最多4层菜单
	// allStatus 是查询专用的状态值，2 表示同时包含启用和禁用菜单。
	allStatus = 2
	// rootPath 是菜单路径计算使用的根路径。
	rootPath = "/"
)

// MenuService 菜单服务
type MenuService struct {
	service.Base // 当前请求上下文及操作管理员身份
}

// NewMenuService 创建菜单服务实例
func NewMenuService() *MenuService {
	return &MenuService{}
}
