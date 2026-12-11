package position

import (
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/i18n"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// RolesByPosition 批量读取岗位绑定的角色，保留已停用角色用于回显。
func RolesByPosition(db *gorm.DB, positionIDs []uint) (map[uint][]resources.PositionRole, error) {
	ids := access.UniqueUintSlice(positionIDs)
	result := make(map[uint][]resources.PositionRole, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	for _, id := range ids {
		result[id] = []resources.PositionRole{}
	}
	var rows []struct {
		resources.PositionRole      // 该岗位绑定的角色资料
		PositionID             uint // 该角色所属绑定关系的岗位 ID
	}
	err := db.Model(&model.Role{}).Select("role.id, role.code, role.name, role.status, m.position_id").
		Joins("JOIN position_role_map m ON m.role_id = role.id").Where("m.position_id IN ?", ids).Order("role.id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.PositionID] = append(result[row.PositionID], row.PositionRole)
	}
	return result, nil
}

// Detail 返回岗位、任岗人数及角色授权详情，超级管理员可额外预览拟绑定角色。
func (s *Service) Detail(params *form.PositionDetail, locale string) (*resources.PositionDetail, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	requested := append(append([]uint{}, params.RoleIDs...), params.BracketRoleIDs...)
	if params.PreviewRoles == 0 && len(requested) > 0 {
		return nil, e.NewBusinessError(e.InvalidParameter)
	}
	result := resources.PositionDetail{RoleIDs: []uint{}, Roles: []resources.PositionRolePreview{}}
	err = db.WithContext(s.ctx).Transaction(func(tx *gorm.DB) error {
		p, err := findPosition(tx, params.ID)
		if err != nil {
			return err
		}
		result.Position = positionResource(p)
		if params.PreviewRoles != 0 {
			if err := s.requireSuperAdmin(tx); err != nil {
				return err
			}
		}
		if err := tx.Model(&model.AdminUserPositionMap{}).Where("position_id = ?", p.ID).
			Distinct("uid").Count(&result.AssignedUserCount).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.PositionRoleMap{}).Where("position_id = ?", p.ID).Order("role_id").Pluck("role_id", &result.RoleIDs).Error; err != nil {
			return err
		}
		chosen := access.UniqueUintSlice(requested)
		all := append([]uint{}, result.RoleIDs...)
		all = access.UniqueUintSlice(append(all, chosen...))
		roles, err := loadRolePreviews(tx, all, locale)
		if err != nil {
			return err
		}
		for _, id := range result.RoleIDs {
			if role, ok := roles[id]; ok {
				result.Roles = append(result.Roles, *role)
			}
		}
		if params.PreviewRoles != 0 {
			preview := make([]resources.PositionRolePreview, 0, len(chosen))
			for _, id := range chosen {
				role, ok := roles[id]
				if !ok {
					return e.NewBusinessError(e.RoleNotFound)
				}
				preview = append(preview, *role)
			}
			result.PreviewRoles = &preview
		}
		return nil
	})
	return &result, err
}

// loadRolePreviews 批量组装角色的菜单及自定义范围部门，并按语言回填菜单标题。
func loadRolePreviews(tx *gorm.DB, ids []uint, locale string) (map[uint]*resources.PositionRolePreview, error) {
	byID := make(map[uint]*resources.PositionRolePreview, len(ids))
	if len(ids) == 0 {
		return byID, nil
	}
	var roles []resources.PositionRolePreview
	if err := tx.Model(&model.Role{}).Select("id, code, name, status, data_scope").Where("id IN ?", ids).Scan(&roles).Error; err != nil {
		return nil, err
	}
	for i := range roles {
		role := &roles[i]
		role.Menus = []resources.PositionMenu{}
		role.Departments = []resources.PositionScopeDepartment{}
		byID[role.ID] = role
	}
	var menus []struct {
		resources.PositionMenu      // 角色可访问的菜单信息
		RoleID                 uint // 该菜单对应的授权角色 ID
	}
	err := tx.Model(&model.Menu{}).Select("menu.id, menu.code, menu.type, menu.status, m.role_id").
		Joins("JOIN role_menu_map m ON m.menu_id = menu.id").Where("m.role_id IN ?", ids).Order("menu.sort DESC, menu.id").Scan(&menus).Error
	if err != nil {
		return nil, err
	}
	menuIDs := make([]uint, 0, len(menus))
	for _, m := range menus {
		menuIDs = append(menuIDs, m.ID)
	}
	titles := model.NewMenuI18n()
	titles.SetDB(tx)
	localized, err := titles.LocalizedTitleMapByMenuIDs(access.UniqueUintSlice(menuIDs), []string{i18n.NormalizeLocale(locale), i18n.LocaleZhCN, i18n.LocaleEnUS})
	if err != nil {
		return nil, err
	}
	for _, m := range menus {
		if role := byID[m.RoleID]; role != nil {
			m.Title = localized[m.ID]
			role.Menus = append(role.Menus, m.PositionMenu)
		}
	}
	var depts []struct {
		resources.PositionScopeDepartment      // 角色自定义范围中的部门信息
		RoleID                            uint // 该部门所属的数据范围角色 ID
	}
	err = tx.Model(&model.Department{}).Select("department.id, department.name, m.role_id").
		Joins("JOIN role_data_scope_dept m ON m.dept_id = department.id").Where("m.role_id IN ?", ids).Order("department.id").Scan(&depts).Error
	if err != nil {
		return nil, err
	}
	for _, d := range depts {
		if role := byID[d.RoleID]; role != nil && role.DataScope == access.DataScopeCustom {
			role.Departments = append(role.Departments, d.PositionScopeDepartment)
		}
	}
	return byID, nil
}
