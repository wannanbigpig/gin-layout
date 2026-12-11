package routers

import (
	"sync"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	admin_v1 "github.com/wannanbigpig/gin-layout/internal/controller/admin_v1"
	"github.com/wannanbigpig/gin-layout/internal/model"
)

// ControllerDeps 控制器依赖容器。
// 所有控制器在此集中注册，便于单元测试替换和灰度切换。
type ControllerDeps struct {
	Demo            *controller.DemoController        // 示例路由使用的控制器。
	Login           *admin_v1.LoginController         // 登录与认证路由使用的控制器。
	Common          *admin_v1.CommonController        // 通用服务路由使用的控制器。
	Dashboard       *admin_v1.DashboardController     // 首页工作台路由使用的控制器。
	AdminUser       *admin_v1.AdminUserController     // 管理员路由使用的控制器。
	Api             *admin_v1.ApiController           // API权限路由使用的控制器。
	Menu            *admin_v1.MenuController          // 菜单路由使用的控制器。
	Role            *admin_v1.RoleController          // 角色路由使用的控制器。
	Dept            *admin_v1.DeptController          // 部门路由使用的控制器。
	Position        *admin_v1.PositionController      // 岗位路由使用的控制器。
	WorkOrder       *admin_v1.WorkOrderController     // 工单办理接口
	Workflow        *admin_v1.WorkflowController      // 流程配置接口
	Article         *admin_v1.ArticleController       // 文章路由使用的控制器。
	Tag             *admin_v1.TaxonomyController      // 业务标签路由使用的控制器。
	ArticleTag      *admin_v1.TaxonomyController      // 仅维护文章业务标签的控制器。
	ArticleCategory *admin_v1.TaxonomyController      // 文章类目路由使用的控制器。
	Product         *admin_v1.ProductController       // 产品路由使用的控制器。
	SysConfig       *admin_v1.SysConfigController     // 系统配置路由使用的控制器。
	SysDict         *admin_v1.SysDictController       // 数据字典路由使用的控制器。
	Storage         *admin_v1.StorageConfigController // 存储配置路由使用的控制器。
	SMS             *admin_v1.SMSConfigController     // 短信配置路由使用的控制器。
	AIProvider      *admin_v1.AIProviderController    // AI 供应商配置与默认项的控制器。
	File            *admin_v1.FileResourceController  // 文件资源路由使用的控制器。
	Export          *admin_v1.ExportCenterController  // 导出中心路由使用的控制器。
	Message         *admin_v1.SysMessageController    // 系统消息路由使用的控制器。
	Todo            *admin_v1.UserTodoController      // 个人待办路由使用的控制器。
	Session         *admin_v1.SessionController       // 登录会话路由使用的控制器。
	RequestLog      *admin_v1.RequestLogController    // 请求日志路由使用的控制器。
	LoginLog        *admin_v1.AdminLoginLogController // 登录日志路由使用的控制器。
	TaskCenter      *admin_v1.TaskCenterController    // 任务中心路由使用的控制器。
}

// defaultDepsOnce 确保默认控制器依赖只在首次使用时创建一次。
var defaultDepsOnce sync.Once

// defaultDeps 保存各路由共用的默认控制器，也用于补齐调用方省略的依赖。
var defaultDeps *ControllerDeps

// DefaultControllerDeps 返回默认控制器依赖（生产环境使用）。
// 使用 sync.Once 确保只初始化一次，提升性能。
func DefaultControllerDeps() *ControllerDeps {
	defaultDepsOnce.Do(func() {
		defaultDeps = &ControllerDeps{
			Demo:            controller.NewDemoController(),
			Login:           admin_v1.NewLoginController(),
			Common:          admin_v1.NewCommonController(),
			Dashboard:       admin_v1.NewDashboardController(),
			AdminUser:       admin_v1.NewAdminUserController(),
			Api:             admin_v1.NewApiController(),
			Menu:            admin_v1.NewMenuController(),
			Role:            admin_v1.NewRoleController(),
			Dept:            admin_v1.NewDeptController(),
			Position:        admin_v1.NewPositionController(),
			WorkOrder:       admin_v1.NewWorkOrderController(),
			Workflow:        admin_v1.NewWorkflowController(),
			Article:         admin_v1.NewArticleController(),
			Tag:             admin_v1.NewTagController(),
			ArticleTag:      admin_v1.NewBusinessTagController(model.TagBusinessTypeArticle),
			ArticleCategory: admin_v1.NewArticleCategoryController(),
			Product:         admin_v1.NewProductController(),
			SysConfig:       admin_v1.NewSysConfigController(),
			SysDict:         admin_v1.NewSysDictController(),
			Storage:         admin_v1.NewStorageConfigController(),
			SMS:             admin_v1.NewSMSConfigController(),
			AIProvider:      admin_v1.NewAIProviderController(),
			File:            admin_v1.NewFileResourceController(),
			Export:          admin_v1.NewExportCenterController(),
			Message:         admin_v1.NewSysMessageController(),
			Todo:            admin_v1.NewUserTodoController(),
			Session:         admin_v1.NewSessionController(),
			RequestLog:      admin_v1.NewRequestLogController(),
			LoginLog:        admin_v1.NewAdminLoginLogController(),
			TaskCenter:      admin_v1.NewTaskCenterController(),
		}
	})
	return defaultDeps
}

// normalizeControllerDeps 补齐路由注册所需的控制器依赖。
func normalizeControllerDeps(deps *ControllerDeps) *ControllerDeps {
	defaultDeps := DefaultControllerDeps()
	if deps == nil {
		return defaultDeps
	}
	if deps.Demo == nil {
		deps.Demo = defaultDeps.Demo
	}
	if deps.Login == nil {
		deps.Login = defaultDeps.Login
	}
	if deps.Common == nil {
		deps.Common = defaultDeps.Common
	}
	if deps.Dashboard == nil {
		deps.Dashboard = defaultDeps.Dashboard
	}
	if deps.AdminUser == nil {
		deps.AdminUser = defaultDeps.AdminUser
	}
	if deps.Api == nil {
		deps.Api = defaultDeps.Api
	}
	if deps.Menu == nil {
		deps.Menu = defaultDeps.Menu
	}
	if deps.Role == nil {
		deps.Role = defaultDeps.Role
	}
	if deps.Dept == nil {
		deps.Dept = defaultDeps.Dept
	}
	if deps.Position == nil {
		deps.Position = defaultDeps.Position
	}
	if deps.Tag == nil {
		deps.Tag = defaultDeps.Tag
	}
	if deps.ArticleTag == nil {
		deps.ArticleTag = defaultDeps.ArticleTag
	}
	if deps.ArticleCategory == nil {
		deps.ArticleCategory = defaultDeps.ArticleCategory
	}
	if deps.WorkOrder == nil {
		deps.WorkOrder = defaultDeps.WorkOrder
	}
	if deps.Workflow == nil {
		deps.Workflow = defaultDeps.Workflow
	}
	if deps.Article == nil {
		deps.Article = defaultDeps.Article
	}
	if deps.Product == nil {
		deps.Product = defaultDeps.Product
	}
	if deps.SysConfig == nil {
		deps.SysConfig = defaultDeps.SysConfig
	}
	if deps.SysDict == nil {
		deps.SysDict = defaultDeps.SysDict
	}
	if deps.Storage == nil {
		deps.Storage = defaultDeps.Storage
	}
	if deps.AIProvider == nil {
		deps.AIProvider = defaultDeps.AIProvider
	}
	if deps.SMS == nil {
		deps.SMS = defaultDeps.SMS
	}
	if deps.File == nil {
		deps.File = defaultDeps.File
	}
	if deps.Export == nil {
		deps.Export = defaultDeps.Export
	}
	if deps.Message == nil {
		deps.Message = defaultDeps.Message
	}
	if deps.Todo == nil {
		deps.Todo = defaultDeps.Todo
	}
	if deps.Session == nil {
		deps.Session = defaultDeps.Session
	}
	if deps.RequestLog == nil {
		deps.RequestLog = defaultDeps.RequestLog
	}
	if deps.LoginLog == nil {
		deps.LoginLog = defaultDeps.LoginLog
	}
	if deps.TaskCenter == nil {
		deps.TaskCenter = defaultDeps.TaskCenter
	}
	return deps
}

// MockControllerDeps 返回测试用控制器依赖（可传入 mock 实现）。
func MockControllerDeps(deps *ControllerDeps) *ControllerDeps {
	if deps == nil {
		return DefaultControllerDeps()
	}
	return normalizeControllerDeps(deps)
}
