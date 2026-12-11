package menu

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/samber/lo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/i18n"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
	utils2 "github.com/wannanbigpig/gin-layout/pkg/utils"
)

// Create 新增菜单。
func (s *MenuService) Create(params *form.CreateMenu, _ string) error {
	_, err := s.applyMenuMutation(&menuMutation{
		Icon:            params.Icon,
		TitleI18n:       params.TitleI18n,
		Code:            params.Code,
		Path:            params.Path,
		Name:            params.Name,
		AnimateEnter:    params.AnimateEnter,
		AnimateLeave:    params.AnimateLeave,
		AnimateDuration: params.AnimateDuration,
		IsShow:          params.IsShow,
		IsAuth:          params.IsAuth,
		IsNewWindow:     params.IsNewWindow,
		Sort:            params.Sort,
		Type:            params.Type,
		Pid:             params.Pid,
		Description:     params.Description,
		ApiList:         params.ApiList,
		ComponentKey:    params.ComponentKey,
		Status:          params.Status,
		Redirect:        params.Redirect,
		IsExternalLinks: params.IsExternalLinks,
	})
	return err
}

// Update 更新菜单。
func (s *MenuService) Update(params *form.UpdateMenu, _ string) error {
	_, err := s.applyMenuMutation(&menuMutation{
		Id:              params.Id,
		Icon:            params.Icon,
		TitleI18n:       params.TitleI18n,
		Code:            params.Code,
		Path:            params.Path,
		Name:            params.Name,
		AnimateEnter:    params.AnimateEnter,
		AnimateLeave:    params.AnimateLeave,
		AnimateDuration: params.AnimateDuration,
		IsShow:          params.IsShow,
		IsAuth:          params.IsAuth,
		IsNewWindow:     params.IsNewWindow,
		Sort:            params.Sort,
		Type:            params.Type,
		Pid:             params.Pid,
		Description:     params.Description,
		ApiList:         params.ApiList,
		ComponentKey:    params.ComponentKey,
		Status:          params.Status,
		Redirect:        params.Redirect,
		IsExternalLinks: params.IsExternalLinks,
	})
	return err
}

// menuMutation 菜单变更参数，用于封装新增/更新菜单的请求数据。
type menuMutation struct {
	Id              uint              // 菜单 ID，0 表示新增
	Icon            string            // 图标
	TitleI18n       map[string]string // 按语言覆盖菜单标题，zh-CN、en-US 至少填写一种
	Code            string            // 权限标识
	Path            string            // 路径
	Name            string            // 路由名称
	AnimateEnter    string            // 进入动画
	AnimateLeave    string            // 离开动画
	AnimateDuration float32           // 动画时长
	IsShow          uint8             // 导航可见性，0=隐藏，1=显示
	IsAuth          uint8             // 授权要求，0=登录可见的基础节点，1=需角色授权
	IsNewWindow     uint8             // 打开方式，0=当前窗口，1=新窗口
	Sort            uint              // 排序权重
	Type            uint8             // 节点类型，1=目录，2=菜单，3=按钮
	Pid             uint              // 上级菜单 ID，0=顶层节点
	Description     string            // 描述
	ApiList         []uint            // 关联的 API ID 列表
	ComponentKey    string            // 组件路径
	Status          uint8             // 菜单状态，0=禁用，1=启用
	Redirect        string            // 重定向路径
	IsExternalLinks uint8             // 链接类型，0=站内路由，1=外部链接
}

// menuEditContext 菜单编辑上下文，保存更新前的状态用于级联判断。
type menuEditContext struct {
	originPids     string // 原始路径
	originPid      uint   // 原始父 ID
	originFullPath string // 原始完整路径
	excludeId      uint   // 排除的当前菜单 ID
}

// applyMenuMutation 记录更新开始时的菜单位置，规范化请求后交给权限事务保存。
func (s *MenuService) applyMenuMutation(params *menuMutation) (*model.Menu, error) {
	menu := model.NewMenu()
	editContext := &menuEditContext{originPids: menuRootPid}
	if params.Id > 0 {
		if err := menu.GetById(params.Id); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, e.NewBusinessError(e.MenuNotFound)
			}
			return nil, err
		}
		if menu.ID == 0 {
			return nil, e.NewBusinessError(e.MenuNotFound)
		}
		editContext.originPids = menu.Pids
		editContext.originPid = menu.Pid
		editContext.originFullPath = menu.FullPath
		editContext.excludeId = params.Id
	}

	if err := s.normalizeMenuTitles(params); err != nil {
		return nil, err
	}

	if err := s.executeEditTransaction(menu, params, editContext); err != nil {
		return nil, err
	}
	return menu, nil
}

// applyMenuFields 把请求中的可编辑字段赋给已在事务内确认层级的菜单。
func applyMenuFields(menu *model.Menu, params *menuMutation) {
	menu.Icon = params.Icon
	menu.Code = params.Code
	menu.Path = params.Path
	menu.Name = params.Name
	menu.ComponentKey = params.ComponentKey
	menu.Status = params.Status
	menu.Redirect = params.Redirect
	menu.AnimateEnter = params.AnimateEnter
	menu.AnimateLeave = params.AnimateLeave
	menu.AnimateDuration = params.AnimateDuration
	menu.IsShow = params.IsShow
	menu.IsAuth = params.IsAuth
	menu.IsNewWindow = params.IsNewWindow
	menu.Sort = params.Sort
	menu.Type = params.Type
	menu.Description = params.Description
	menu.IsExternalLinks = params.IsExternalLinks
	if params.Type == model.BUTTON {
		menu.FullPath = ""
	}
}

// normalizeMenuTitles 规范化菜单标题输入，要求中英至少一种语言非空。
func (s *MenuService) normalizeMenuTitles(params *menuMutation) error {
	normalized := make(map[string]string, len(params.TitleI18n))
	for locale, title := range params.TitleI18n {
		normalizedLocale := i18n.NormalizeLocale(locale)
		if normalizedLocale != i18n.LocaleZhCN && normalizedLocale != i18n.LocaleEnUS {
			return e.NewBusinessError(e.InvalidParameter)
		}
		trimmedTitle := strings.TrimSpace(title)
		if utf8.RuneCountInString(trimmedTitle) > 60 {
			return e.NewBusinessError(e.InvalidParameter, "菜单标题不能超过60个字符")
		}
		if trimmedTitle == "" {
			continue
		}
		normalized[normalizedLocale] = trimmedTitle
	}

	zhTitle := strings.TrimSpace(normalized[i18n.LocaleZhCN])
	enTitle := strings.TrimSpace(normalized[i18n.LocaleEnUS])
	if zhTitle == "" && enTitle == "" {
		return e.NewBusinessError(e.InvalidParameter)
	}
	params.TitleI18n = normalized
	return nil
}

// resolveMenuHierarchy 在权限事务内根据当前父链校验环路，并计算菜单的层级与完整路径。
func (s *MenuService) resolveMenuHierarchy(tx *gorm.DB, menu *model.Menu, params *menuMutation) error {
	needRefreshByParent := (params.Pid > 0 && params.Pid != menu.Pid) ||
		(params.Pid > 0 && params.Path != menu.Path)
	if !needRefreshByParent {
		// 无需更新父级信息，仅处理顶级菜单场景
		if params.Pid == 0 {
			menu.Level = menuRootLevel
			menu.Pids = menuRootPid
			menu.FullPath = s.buildFullPath(params.Path, rootPath, params.Type)
		}
		menu.Pid = params.Pid
		return nil
	}

	// 验证父菜单是否存在
	var parentMenu model.Menu
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&parentMenu, params.Pid).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return e.NewBusinessError(e.ParentMenuNotExists)
		}
		return err
	}
	if parentMenu.ID == 0 {
		return e.NewBusinessError(e.ParentMenuNotExists)
	}
	// 父菜单不能是按钮类型
	if parentMenu.Type == model.BUTTON {
		return e.NewBusinessError(e.ParentMenuTypeInvalid)
	}
	// 环路检测
	if utils2.WouldCauseCycle(menu.ID, params.Pid, parentMenu.Pids) {
		return e.NewBusinessError(e.ParentMenuInvalid)
	}

	// 计算新的层级和路径
	menu.Level = parentMenu.Level + 1
	menu.Pids = s.buildPids(parentMenu.Pids, parentMenu.ID)
	menu.FullPath = s.buildFullPath(params.Path, parentMenu.FullPath, params.Type)
	menu.Pid = params.Pid
	return nil
}

// buildPids 构建子节点的 pids 路径：父 pids + 父 ID。
func (s *MenuService) buildPids(parentPids string, parentID uint) string {
	return strings.TrimPrefix(fmt.Sprintf("%s,%d", parentPids, parentID), ",")
}

// buildFullPath 构建菜单的完整路径。
// 规则：
// 1. 按钮类型无 full_path
// 2. 已有完整路径前缀（/、http、https）则直接使用
// 3. 否则拼接父路径 + 当前路径
func (s *MenuService) buildFullPath(path, parentPath string, menuType uint8) string {
	if menuType == model.BUTTON {
		return ""
	}
	if parentPath == "" {
		parentPath = rootPath
	}
	if strings.HasPrefix(path, rootPath) ||
		strings.HasPrefix(path, "https://") ||
		strings.HasPrefix(path, "http://") {
		return path
	}
	if !strings.HasSuffix(parentPath, "/") {
		parentPath += "/"
	}
	return parentPath + path
}

// validateUniqueFields 按原顺序检查菜单的 code、name、full_path，写入时由唯一索引处理并发冲突。
func (s *MenuService) validateUniqueFields(tx *gorm.DB, menu *model.Menu, params *menuMutation, excludeId uint) error {
	checkModel := model.NewMenu()
	checkModel.SetDB(tx)

	// 验证 code 唯一性
	if params.Code != "" {
		codeExists, err := checkModel.ExistsExcludeId("code", params.Code, excludeId)
		if err != nil {
			return err
		}
		if codeExists {
			return e.NewBusinessError(e.MenuCodeExists)
		}
	}

	// 验证 name 唯一性
	if params.Name != "" {
		nameExists, err := checkModel.ExistsExcludeId("name", params.Name, excludeId)
		if err != nil {
			return err
		}
		if nameExists {
			return e.NewBusinessError(e.MenuRouteNameExists)
		}
	}

	// 验证 full_path 唯一性（按钮类型除外）
	if params.Type != model.BUTTON && menu.Path != "" {
		pathExists, err := checkModel.ExistsExcludeId("full_path", menu.FullPath, excludeId)
		if err != nil {
			return err
		}
		if pathExists {
			return e.NewBusinessError(e.MenuPathExists)
		}
	}
	return nil
}

// executeEditTransaction 执行菜单编辑事务。
// 处理逻辑：
// 1. 在权限事务内检查当前菜单层级和唯一字段
// 2. 保存菜单数据
// 3. 级联更新子菜单的 level、pids、full_path
// 4. 更新原父菜单和新父菜单的子菜单数量
// 5. 更新菜单关联的 API 权限
// 6. 同步受影响用户的权限缓存
func (s *MenuService) executeEditTransaction(menu *model.Menu, params *menuMutation, editContext *menuEditContext) error {
	db, err := menu.GetDB()
	if err != nil {
		return err
	}

	coordinator := access.NewPermissionSyncCoordinator()
	err = coordinator.RunAfterCommitWithCode(db, e.FAILURE, func(tx *gorm.DB) error {
		if params.Id > 0 {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(menu, params.Id).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return e.NewBusinessError(e.MenuNotFound)
				}
				return err
			}
			// 同一节点已被并发移动时拒绝旧请求，避免把它挂回原父节点。
			if menu.Pid != editContext.originPid || menu.Pids != editContext.originPids || menu.FullPath != editContext.originFullPath {
				return e.NewBusinessError(e.InvalidParameter, "菜单层级已变更，请刷新后重试")
			}
			if params.Type == model.BUTTON && menu.Type != model.BUTTON {
				// 挂入子节点也持有权限版本行锁，事务内看到的子节点关系在提交前保持稳定。
				var children []uint
				if err := tx.Model(&model.Menu{}).
					Where("pid = ?", menu.ID).Limit(1).Pluck("id", &children).Error; err != nil {
					return err
				}
				if len(children) > 0 {
					return e.NewBusinessError(e.ParentMenuTypeInvalid)
				}
			}
		}
		// 拿到权限版本锁后再读取目标父链，串行化交叉移动以及父节点改名。
		if err := s.resolveMenuHierarchy(tx, menu, params); err != nil {
			return err
		}
		if menu.Level > maxMenuLevel {
			return e.NewBusinessError(e.MaxMenuDepth)
		}
		if utf8.RuneCountInString(menu.FullPath) > 255 {
			return e.NewBusinessError(e.InvalidParameter, "菜单完整路径不能超过255个字符")
		}
		applyMenuFields(menu, params)
		if err := s.validateUniqueFields(tx, menu, params, editContext.excludeId); err != nil {
			return err
		}
		var writeErr error
		if params.Id == 0 {
			writeErr = tx.Create(menu).Error
		} else {
			// 子节点数量由子节点的编辑事务维护，菜单编辑只写请求字段和层级。
			writeErr = tx.Model(menu).Select("icon", "code", "path", "full_path", "is_show", "is_new_window", "sort", "type", "pid", "level", "pids",
				"description", "is_auth", "is_external_links", "name", "component_key", "animate_enter", "animate_leave", "animate_duration", "status", "redirect").Updates(menu).Error
		}
		if writeErr != nil {
			if businessErr := menuUniqueConstraintBusinessError(writeErr); businessErr != nil {
				return businessErr
			}
			return writeErr
		}
		if err := model.NewMenuI18n().UpsertMenuTitles(menu.ID, params.TitleI18n, tx); err != nil {
			return err
		}
		// 级联更新子菜单
		if err := s.updateChildrenLevels(menu, editContext.originPids, editContext.originFullPath, tx); err != nil {
			return err
		}
		if err := s.updateParentChildrenNum(menu, editContext, tx); err != nil {
			return err
		}
		// 更新菜单关联的 API 权限，并在同一事务内同步受影响用户策略。
		apiIDs := params.ApiList
		if len(apiIDs) > 0 {
			apiModel := model.NewApi()
			apiModel.SetDB(tx)
			apis, err := apiModel.FindByIds(apiIDs)
			if err != nil {
				return err
			}
			apiIDs = lo.Map(apis, func(api model.Api, _ int) uint { return api.ID })
		}
		if err := s.updateMenuPermissions(menu, apiIDs, tx); err != nil {
			return err
		}
		return coordinator.SyncUsersAffectedByMenus([]uint{menu.ID}, tx)
	})
	return err
}

// menuUniqueConstraintBusinessError 识别菜单编码、名称和完整路径的唯一约束冲突，并转换为业务错误。
func menuUniqueConstraintBusinessError(err error) error {
	if err == nil {
		return nil
	}
	const (
		codeKey = "uniq_menu_code_active"      // 有效菜单权限标识的唯一索引
		nameKey = "uniq_menu_name_active"      // 有效菜单路由名称的唯一索引
		pathKey = "uniq_menu_full_path_active" // 有效菜单完整路径的唯一索引
	)
	message := err.Error()
	var mysqlErr *mysqlDriver.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
		message = mysqlErr.Message
	}
	switch {
	case strings.Contains(message, codeKey):
		return e.NewBusinessError(e.MenuCodeExists)
	case strings.Contains(message, nameKey):
		return e.NewBusinessError(e.MenuRouteNameExists)
	case strings.Contains(message, pathKey):
		return e.NewBusinessError(e.MenuPathExists)
	case strings.Contains(message, "UNIQUE constraint failed") && strings.Contains(message, "menu.active_code_unique"):
		return e.NewBusinessError(e.MenuCodeExists)
	case strings.Contains(message, "UNIQUE constraint failed") && strings.Contains(message, "menu.active_name_unique"):
		return e.NewBusinessError(e.MenuRouteNameExists)
	case strings.Contains(message, "UNIQUE constraint failed") && strings.Contains(message, "menu.active_full_path_unique"):
		return e.NewBusinessError(e.MenuPathExists)
	default:
		return nil
	}
}

// updateParentChildrenNum 在父节点变更后刷新原父与新父的 children_num。
func (s *MenuService) updateParentChildrenNum(menu *model.Menu, editContext *menuEditContext, tx *gorm.DB) error {
	// 原父节点的子节点数减一
	if editContext.originPid > 0 && editContext.originPid != menu.Pid {
		if err := model.UpdateChildrenNum(model.NewMenu(), editContext.originPid, tx); err != nil {
			return err
		}
	}
	// 新父节点的子节点数加一
	if menu.Pid > 0 && menu.Pid != editContext.originPid {
		if err := model.UpdateChildrenNum(model.NewMenu(), menu.Pid, tx); err != nil {
			return err
		}
	}
	return nil
}

// updateChildrenLevels 更新子菜单的层级信息（pids, level, full_path）。
// 当菜单的 pids 或 full_path 变更时，需要级联更新所有子代菜单。
func (s *MenuService) updateChildrenLevels(menu *model.Menu, originPids string, originFullPath string, tx *gorm.DB) error {
	// pids 和 full_path 都未变更，无需级联更新
	if menu.Pids == originPids && menu.FullPath == originFullPath {
		return nil
	}

	// 查询所有子代菜单
	descendantModel := model.NewMenu()
	descendantModel.SetDB(tx)
	descendants, err := descendantModel.FindDescendantsById(menu.ID)
	if err != nil {
		return err
	}
	if len(descendants) == 0 {
		return nil
	}

	// 按 pid 分组，便于递归重建。使用索引取址，避免 range 临时变量地址复用。
	childrenByPID := make(map[uint][]*model.Menu, len(descendants))
	for i := range descendants {
		child := &descendants[i]
		childrenByPID[child.Pid] = append(childrenByPID[child.Pid], child)
	}
	return s.rebuildMenuDescendants(tx, menu, childrenByPID)
}

// rebuildMenuDescendants 递归重建子代菜单的层级信息。
func (s *MenuService) rebuildMenuDescendants(tx *gorm.DB, parent *model.Menu, childrenByPID map[uint][]*model.Menu) error {
	menuModel := model.NewMenu()
	menuModel.SetDB(tx)
	for _, child := range childrenByPID[parent.ID] {
		// 重建子菜单的 pids、level、full_path
		child.Pids = s.buildPids(parent.Pids, parent.ID)
		child.Level = parent.Level + 1
		if child.Level > maxMenuLevel {
			return e.NewBusinessError(e.MaxMenuDepth)
		}
		child.FullPath = s.buildFullPath(child.Path, parent.FullPath, child.Type)
		if child.Type == model.BUTTON {
			child.FullPath = ""
		}
		if utf8.RuneCountInString(child.FullPath) > 255 {
			return e.NewBusinessError(e.InvalidParameter, "菜单完整路径不能超过255个字符")
		}
		// 批量更新数据库
		if err := menuModel.UpdateById(child.ID, map[string]any{
			"pids":      child.Pids,
			"level":     child.Level,
			"full_path": child.FullPath,
		}); err != nil {
			if businessErr := menuUniqueConstraintBusinessError(err); businessErr != nil {
				return businessErr
			}
			return err
		}
		// 递归处理下一级子菜单
		if err := s.rebuildMenuDescendants(tx, child, childrenByPID); err != nil {
			return err
		}
	}
	return nil
}

// updateMenuPermissions 更新菜单关联的 API 权限。
// 使用差分算法：计算需要删除和新增的 API ID，只变更差异部分。
func (s *MenuService) updateMenuPermissions(menu *model.Menu, apiList []uint, tx ...*gorm.DB) error {
	menuApiMap := model.NewMenuApiMap()
	if len(tx) > 0 {
		menuApiMap.SetDB(tx[0])
	}

	// 查询菜单当前已关联的 API ID 列表
	existingMaps, err := model.ListE(menuApiMap, "menu_id = ?", []any{menu.ID}, model.ListOptionalParams{
		SelectFields: []string{"api_id"},
	})
	if err != nil {
		return err
	}

	existingIDs := lo.Map(existingMaps, func(m *model.MenuApiMap, _ int) uint {
		return m.ApiId
	})
	apiList = lo.Uniq(apiList)
	// 计算差异
	toDelete, toAdd := lo.Difference(existingIDs, apiList)

	// 删除差异 API 关联
	if len(toDelete) > 0 {
		if err := menuApiMap.DeleteWhere("menu_id = ? AND api_id IN (?)", []any{menu.ID, toDelete}...); err != nil {
			return err
		}
	}
	if len(toAdd) == 0 {
		return nil
	}

	// 新增 API 关联
	newMappings := lo.Map(toAdd, func(apiID uint, _ int) *model.MenuApiMap {
		return &model.MenuApiMap{MenuId: menu.ID, ApiId: apiID}
	})
	return menuApiMap.CreateBatch(newMappings)
}

// UpdateAllMenuPermissions 批量更新所有菜单的权限到 Casbin。
func (s *MenuService) UpdateAllMenuPermissions() error {
	return access.NewPermissionSyncCoordinator().SyncAll()
}
