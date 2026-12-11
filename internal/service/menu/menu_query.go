package menu

import (
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/i18n"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// ListPage 分页查询菜单列表
func (s *MenuService) ListPage(params *form.ListMenu) (*resources.Collection, error) {
	condition, args := s.buildListCondition(params, false)
	menu := model.NewMenu()
	total, collection, err := model.ListPageE(menu, params.Page, params.PerPage, condition, args)
	if err != nil {
		return nil, err
	}
	return resources.NewMenuTransformer().ToCollectionWithTitles(params.Page, params.PerPage, total, collection, nil), nil
}

// List 查询菜单树形列表
func (s *MenuService) List(params *form.ListMenu, locale string) (any, error) {
	condition, args := s.buildListCondition(params, true)
	menus, err := model.ListE(model.NewMenu(), condition, args, model.ListOptionalParams{
		OrderBy: "sort desc, id desc",
	})
	if err != nil {
		return nil, err
	}
	localeTitles, err := s.loadLocalizedTitles(menus, locale)
	if err != nil {
		return nil, err
	}
	return resources.BuildMenuTree(menus, 0, localeTitles), nil
}

// Delete 删除菜单
func (s *MenuService) Delete(id uint) error {
	menu := model.NewMenu()
	if err := menu.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return e.NewBusinessError(e.MenuNotFound)
		}
		return err
	}
	if menu.ID == 0 {
		return e.NewBusinessError(e.MenuNotFound)
	}
	if menu.ChildrenNum > 0 {
		return e.NewBusinessError(e.MenuHasChildren)
	}

	db, err := menu.GetDB()
	if err != nil {
		return err
	}
	var affectedUserIDs []uint
	coordinator := access.NewPermissionSyncCoordinator()
	err = access.RunPermissionTransaction(db, func(tx *gorm.DB) error {
		menu.SetDB(tx)
		// 事务内加 FOR UPDATE 排他行锁并重检，防止并发添加子节点导致的 TOCTOU 孤儿数据风险
		var current model.Menu
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&current).Error; err != nil {
			return err
		}
		if current.ChildrenNum > 0 {
			return e.NewBusinessError(e.MenuHasChildren)
		}
		var childCount int64
		if err := tx.Model(&model.Menu{}).Where("pid = ?", id).Count(&childCount).Error; err != nil {
			return err
		}
		if childCount > 0 {
			return e.NewBusinessError(e.MenuHasChildren)
		}

		var err error
		affectedUserIDs, err = access.NewAffectedUsersResolver().Resolve(access.PermissionChangeScope{MenuIDs: []uint{id}}, tx)
		if err != nil {
			return err
		}
		parentID := current.Pid
		menuApiMap := model.NewMenuApiMap()
		menuApiMap.SetDB(tx)
		if err := menuApiMap.DeleteWhere("menu_id = ?", id); err != nil {
			return err
		}
		roleMenuMap := model.NewRoleMenuMap()
		roleMenuMap.SetDB(tx)
		if err := roleMenuMap.DeleteWhere("menu_id = ?", id); err != nil {
			return err
		}
		if _, deleteErr := menu.DeleteByID(id); deleteErr != nil {
			return deleteErr
		}
		if err := model.NewMenuI18n().DeleteByMenuIDs([]uint{id}, tx); err != nil {
			return err
		}
		if parentID > 0 {
			if err := model.UpdateChildrenNum(model.NewMenu(), parentID, tx); err != nil {
				return err
			}
		}
		return coordinator.SyncUsers(affectedUserIDs, tx)
	})
	if err != nil {
		return err
	}
	return coordinator.ReloadPolicyCacheWithCode(e.MenuCannotDelete)
}

// Detail 获取菜单详情
func (s *MenuService) Detail(id uint, _ string) (any, error) {
	menu := model.NewMenu()
	if err := menu.GetAllById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.MenuNotFound)
		}
		return nil, err
	}
	if menu.ID == 0 {
		return nil, e.NewBusinessError(e.MenuNotFound)
	}
	titleI18n, err := model.NewMenuI18n().LocaleTitleMapByMenuID(menu.ID)
	if err != nil {
		return nil, err
	}
	return resources.NewMenuTransformer().ToStructWithTitles(menu, "", titleI18n), nil
}

// buildListCondition 根据菜单列表请求构造查询条件，并按调用方要求纳入状态筛选。
func (s *MenuService) buildListCondition(params *form.ListMenu, includeStatus bool) (string, []any) {
	qb := query_builder.New()
	if params.Keyword != "" {
		qb.AddCondition("(id IN (SELECT menu_id FROM menu_i18n WHERE title like ?) OR path like ? OR code = ?)", "%"+params.Keyword+"%", "%"+params.Keyword+"%", params.Keyword)
	}
	qb.AddEq("is_auth", params.IsAuth)
	if includeStatus && params.Status != nil && *params.Status != allStatus {
		qb.AddEq("status", params.Status)
	}
	return qb.Build()
}

// loadLocalizedTitles 批量读取菜单的本地化标题，供列表按请求语言展示。
func (s *MenuService) loadLocalizedTitles(menus []*model.Menu, locale string) (map[uint]string, error) {
	menuIDs := make([]uint, 0, len(menus))
	for _, menu := range menus {
		if menu == nil {
			continue
		}
		menuIDs = append(menuIDs, menu.ID)
	}
	if len(menuIDs) == 0 {
		return map[uint]string{}, nil
	}
	return model.NewMenuI18n().LocalizedTitleMapByMenuIDs(menuIDs, menuLocalePriority(locale))
}

// menuLocalePriority 返回菜单标题的语言选择顺序，优先请求语言，再回退到中文和英文。
func menuLocalePriority(locale string) []string {
	return []string{
		i18n.NormalizeLocale(locale),
		i18n.LocaleZhCN,
		i18n.LocaleEnUS,
	}
}
