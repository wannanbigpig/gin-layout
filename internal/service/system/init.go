package system

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/i18n"
	"github.com/wannanbigpig/gin-layout/internal/routers"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/menu"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
	"github.com/wannanbigpig/gin-layout/pkg/utils"
)

const (
	// defaultSort 是初始化系统 API 元数据时采用的默认排序值。
	defaultSort = 100
)

// InitApiRoutes 初始化API路由
func InitApiRoutes() error {
	// 检查数据库连接
	if err := checkDatabaseConnection(); err != nil {
		return err
	}

	// 初始化验证器
	if err := validator.InitValidatorTrans("zh"); err != nil {
		return fmt.Errorf("初始化验证器失败: %w", err)
	}

	routeTree := routers.AppRouteTree()
	catalog, err := routers.CompileRouteTree(routeTree)
	if err != nil {
		return fmt.Errorf("编译路由失败: %w", err)
	}
	engine, err := routers.SetRoutersWithCatalog(catalog)
	if err != nil {
		return fmt.Errorf("初始化路由失败: %w", err)
	}

	// 构建API数据
	apiData, err := buildApiData(engine.Routes(), catalog.Routes())
	if err != nil {
		return fmt.Errorf("构建 API 路由数据失败: %w", err)
	}

	// 保存API数据
	if err := saveApiData(apiData); err != nil {
		return fmt.Errorf("保存API数据失败: %w", err)
	}
	if err := ensureFileShowHiddenPermission(); err != nil {
		return fmt.Errorf("登记隐藏目录按钮权限失败: %w", err)
	}
	if err := ensureArticlePublishImmediatelyPermission(); err != nil {
		return fmt.Errorf("登记文章立即发布按钮权限失败: %w", err)
	}
	if err := ensureWorkOrderTransferPermission(); err != nil {
		return fmt.Errorf("登记工单移交按钮权限失败: %w", err)
	}
	if err := access.NewPermissionSyncCoordinator().SyncAll(); err != nil {
		return fmt.Errorf("同步权限策略闭环失败: %w", err)
	}
	return nil
}

// ensureFileShowHiddenPermission 为文件资源菜单补齐隐藏目录权限。文件接口自行检查该权限。
func ensureFileShowHiddenPermission() error {
	params := form.NewCreateMenuForm()
	params.Code = global.FileShowHiddenPermission
	params.TitleI18n = map[string]string{i18n.LocaleZhCN: "显示隐藏目录", i18n.LocaleEnUS: "Show hidden folders"}
	params.Icon = "ant-design:eye-outlined"
	params.Sort = 65
	return ensureDefaultButtonPermission(model.Menu{FullPath: "/system/file", Type: model.MENU}, params)
}

// ensureArticlePublishImmediatelyPermission 在文章管理下补齐立即发布按钮，API 绑定由默认映射同步。
func ensureArticlePublishImmediatelyPermission() error {
	params := form.NewCreateMenuForm()
	params.Code = "article:publishImmediately"
	params.TitleI18n = map[string]string{i18n.LocaleZhCN: "立即发布", i18n.LocaleEnUS: "Publish immediately"}
	params.Icon = "ep:promotion"
	params.Sort = 65
	return ensureDefaultButtonPermission(model.Menu{Code: "article", Type: model.MENU}, params)
}

// ensureWorkOrderTransferPermission 在工单中心补齐独立的移交按钮权限。
func ensureWorkOrderTransferPermission() error {
	params := form.NewCreateMenuForm()
	params.Code = "workOrder:transfer"
	params.TitleI18n = map[string]string{i18n.LocaleZhCN: "移交工单", i18n.LocaleEnUS: "Transfer work order"}
	params.Icon = "ep:switch"
	params.Sort = 110
	return ensureDefaultButtonPermission(model.Menu{Code: "workOrder", Type: model.MENU}, params)
}

// ensureDefaultButtonPermission 只补齐缺少的按钮节点，保留现有设置和角色授权。
func ensureDefaultButtonPermission(parentFilter model.Menu, params *form.CreateMenu) error {
	menuModel := model.NewMenu()
	buttons, err := menuModel.FindIdsByCodes([]string{params.Code})
	if err != nil || len(buttons) != 0 {
		return err
	}
	db, err := menuModel.GetDB()
	if err != nil {
		return err
	}
	var parent model.Menu
	err = db.Where(&parentFilter).Take(&parent).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	params.Pid = parent.ID
	params.Type = model.BUTTON
	params.Status = global.Yes
	params.IsAuth = global.Yes
	params.IsShow = global.Yes
	err = menu.NewMenuService().Create(params, i18n.LocaleZhCN)
	var businessErr *e.BusinessError
	if errors.As(err, &businessErr) && businessErr.GetCode() == e.MenuCodeExists {
		return nil
	}
	return err
}

// RebuildUserPermissions 按数据库关系全量重建用户最终 API 权限。
func RebuildUserPermissions() error {
	// 检查数据库连接
	if err := checkDatabaseConnection(); err != nil {
		return err
	}

	// 在方案A中，菜单-API 关系以数据库关系表为准，这里改为全量重建用户最终 API 权限
	return access.NewPermissionSyncCoordinator().SyncAll()
}

// buildApiData 为每条路由声明生成一条 API 记录，并核对所有实际注册的方法。
func buildApiData(routes []gin.RouteInfo, declared []routers.CompiledRoute) ([]map[string]any, error) {
	type endpoint struct{ method, path string }
	registered := make(map[endpoint]int, len(routes))
	for i, route := range routes {
		registered[endpoint{route.Method, route.Path}] = i
	}
	date := time.Now().Format(time.DateTime)
	apiData := make([]map[string]any, len(routes))
	for _, meta := range declared {
		// 保留 Gin 原有的入库顺序；ANY 只占用首个实际方法的位置，共用一个权限 ID。
		first := len(routes)
		for _, method := range meta.HTTPMethods() {
			key := endpoint{method, meta.Path}
			i, ok := registered[key]
			if !ok {
				return nil, fmt.Errorf("missing registered route for %s %s", method, meta.Path)
			}
			first = min(first, i)
			delete(registered, key)
		}
		if first == len(routes) {
			return nil, fmt.Errorf("invalid route method %q for %s", meta.Method, meta.Path)
		}
		handler := routes[first].Handler
		apiData[first] = map[string]any{
			"code":             utils.MD5(meta.Method + "_" + meta.Path),
			"name":             meta.Title,
			"name_i18n":        i18n.MarshalLocaleMap(meta.TitleI18n),
			"route":            meta.Path,
			"method":           meta.Method,
			"func":             extractHandlerName(handler),
			"func_path":        handler,
			"is_auth":          int(meta.Auth),
			"description":      meta.Desc,
			"description_i18n": i18n.MarshalLocaleMap(meta.DescI18n),
			"sort":             defaultSort,
			"is_effective":     1,
			"created_at":       date,
			"updated_at":       date,
			"group_code":       meta.GroupCode,
		}
	}
	for key := range registered {
		return nil, fmt.Errorf("missing route metadata for %s %s", key.method, key.path)
	}
	return slices.DeleteFunc(apiData, func(row map[string]any) bool { return row == nil }), nil
}

// extractHandlerName 提取处理器名称
func extractHandlerName(handler string) string {
	parts := strings.Split(handler, ".")
	if len(parts) == 0 {
		return handler
	}
	handlerName := parts[len(parts)-1]
	// 移除方法接收器的后缀 "-fm"
	return strings.TrimSuffix(handlerName, "-fm")
}

// saveApiData 保存API数据到数据库
func saveApiData(apiData []map[string]any) error {
	apiModel := model.NewApi()
	date := time.Now().Format(time.DateTime)
	if err := apiModel.InitRegisters(apiData, date); err != nil {
		return err
	}
	return access.NewApiRouteCacheService().RefreshCache()
}

// checkDatabaseConnection 检查数据库连接
func checkDatabaseConnection() error {
	db := data.MysqlDB()
	if db == nil {
		return fmt.Errorf("数据库连接未初始化，请检查配置")
	}

	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("获取数据库连接失败: %w", err)
	}

	if err := sqlDB.Ping(); err != nil {
		return fmt.Errorf("数据库连接测试失败: %w", err)
	}

	return nil
}
