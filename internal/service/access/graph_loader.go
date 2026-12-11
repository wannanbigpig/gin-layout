package access

import (
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
)

// -------------------- 单用户权限展开链路 --------------------

// collectUserPolicies 根据数据库关系展开单个用户的最终接口权限。
func (s *UserPermissionSyncService) collectUserPolicies(userID uint, tx ...*gorm.DB) ([][]string, error) {
	userInfo := model.NewAdminUsers()
	if t := FirstTx(tx); t != nil {
		userInfo.SetDB(t)
	}
	if err := userInfo.GetById(userID); err != nil {
		return nil, err
	}
	if userInfo.ID == 0 || userInfo.Status != model.AdminUserStatusEnabled || userInfo.ID == global.SuperAdminId {
		return nil, nil
	}

	roleIDs, err := s.EffectiveRoleIDs(userID, tx...)
	if err != nil {
		return nil, err
	}

	menuIDs, err := s.RoleMenuIDs(roleIDs, tx...)
	if err != nil {
		return nil, err
	}

	if len(menuIDs) == 0 {
		return nil, nil
	}
	menuApiMapModel := model.NewMenuApiMap()
	if t := FirstTx(tx); t != nil {
		menuApiMapModel.SetDB(t)
	}
	permissions, err := menuApiMapModel.ApiPermissionsByMenuIds(menuIDs)
	if err != nil {
		return nil, err
	}
	policies := make([][]string, 0, len(permissions))
	for _, permission := range permissions {
		if permission.Route != "" && permission.Method != "" {
			policies = append(policies, []string{permission.Route, permission.Method})
		}
	}
	return policies, nil
}

// -------------------- 批量用户权限同步链路 --------------------

// collectPoliciesForUsers 批量加载用户的角色、菜单与接口关系，按用户汇总应同步的授权策略。
func (s *UserPermissionSyncService) collectPoliciesForUsers(userIDs []uint, tx *gorm.DB) (map[uint][][]string, error) {
	uniqueIDs := UniqueUintSlice(userIDs)
	result := make(map[uint][][]string, len(uniqueIDs))
	if len(uniqueIDs) == 0 {
		return result, nil
	}

	userModel := model.NewAdminUsers()
	userModel.SetDB(tx)
	users, err := userModel.SyncUserRows(uniqueIDs)
	if err != nil {
		return nil, err
	}
	activeUserIDs := make([]uint, 0, len(users))
	for _, user := range users {
		if user.Status != model.AdminUserStatusEnabled || user.ID == global.SuperAdminId || user.IsSuperAdmin == global.Yes {
			result[user.ID] = nil
			continue
		}
		activeUserIDs = append(activeUserIDs, user.ID)
	}
	if len(activeUserIDs) == 0 {
		return result, nil
	}

	userRoleMap := make(map[uint][]uint, len(activeUserIDs))
	roleMapModel := model.NewAdminUserRoleMap()
	roleMapModel.SetDB(tx)
	directRoles, err := roleMapModel.UserRoleMapByUids(activeUserIDs)
	if err != nil {
		return nil, err
	}
	for userID, roleIDs := range directRoles {
		userRoleMap[userID] = append(userRoleMap[userID], roleIDs...)
	}
	deptMapModel := model.NewAdminUserDeptMap()
	deptMapModel.SetDB(tx)
	userDepts, deptIDs, err := deptMapModel.UserDeptMapByUids(activeUserIDs)
	if err != nil {
		return nil, err
	}
	if len(deptIDs) > 0 {
		deptRoleMapModel := model.NewDeptRoleMap()
		deptRoleMapModel.SetDB(tx)
		deptRoleMap, err := deptRoleMapModel.DeptRoleMapByDeptIds(deptIDs)
		if err != nil {
			return nil, err
		}
		for userID, userDeptIDs := range userDepts {
			for _, deptID := range userDeptIDs {
				userRoleMap[userID] = append(userRoleMap[userID], deptRoleMap[deptID]...)
			}
			userRoleMap[userID] = UniqueUintSlice(userRoleMap[userID])
		}
	}
	positionRoles, err := positionRolesByUser(tx, activeUserIDs)
	if err != nil {
		return nil, err
	}
	for uid, roles := range positionRoles {
		userRoleMap[uid] = append(userRoleMap[uid], roles...)
	}
	if len(userRoleMap) == 0 {
		return result, nil
	}

	userExpandedRoles, allRoleIDs := expandUserRoles(userRoleMap)
	if len(allRoleIDs) == 0 {
		return result, nil
	}
	roleModel := model.NewRole()
	roleModel.SetDB(tx)
	enabledRoleIDs, err := roleModel.EnabledIdsByIds(allRoleIDs)
	if err != nil {
		return nil, err
	}
	enabledRoles := make(map[uint]struct{}, len(enabledRoleIDs))
	for _, roleID := range enabledRoleIDs {
		enabledRoles[roleID] = struct{}{}
	}
	userExpandedRoles, allRoleIDs = filterUserRolesByEnabledSet(userExpandedRoles, enabledRoles)
	if len(allRoleIDs) == 0 {
		return result, nil
	}

	roleMenuMapModel := model.NewRoleMenuMap()
	roleMenuMapModel.SetDB(tx)
	roleMenus, err := roleMenuMapModel.RoleMenuMapByRoleIds(allRoleIDs)
	if err != nil || len(roleMenus) == 0 {
		return result, err
	}
	roleMenuMap := roleMenuIDMap(roleMenus)

	menuIDs := make([]uint, 0)
	for _, roleMenuIDs := range roleMenuMap {
		menuIDs = append(menuIDs, roleMenuIDs...)
	}
	menuIDs = UniqueUintSlice(menuIDs)
	menuModel := model.NewMenu()
	menuModel.SetDB(tx)
	enabledMenuIDs, err := menuModel.EnabledIdsByIds(menuIDs)
	if err != nil {
		return nil, err
	}
	enabledMenus := make(map[uint]struct{}, len(enabledMenuIDs))
	for _, menuID := range enabledMenuIDs {
		enabledMenus[menuID] = struct{}{}
	}
	menuApiMapModel := model.NewMenuApiMap()
	menuApiMapModel.SetDB(tx)
	rows, err := menuApiMapModel.MenuApiPermissionsByMenuIds(menuIDs)
	if err != nil {
		return nil, err
	}
	menuPolicies := make(map[uint][][]string, len(menuIDs))
	for _, row := range rows {
		if row.Route != "" && row.Method != "" {
			menuPolicies[row.MenuId] = append(menuPolicies[row.MenuId], []string{row.Route, row.Method})
		}
	}

	for userID, roleIDs := range userExpandedRoles {
		result[userID] = buildUserPolicies(roleIDs, roleMenuMap, enabledMenus, menuPolicies)
	}

	return result, nil
}

// EffectiveRoleIDs 合并直接、部门及有效岗位授予的角色。
func (s *UserPermissionSyncService) EffectiveRoleIDs(uid uint, tx ...*gorm.DB) ([]uint, error) {
	db := FirstTx(tx)
	if db == nil {
		var err error
		db, err = model.GetDB()
		if err != nil {
			return nil, err
		}
	}
	legacyIDs, _, err := legacyRolesAndDepartments(db, uid)
	if err != nil {
		return nil, err
	}
	return effectiveRoleIDs(db, uid, legacyIDs)
}

// effectiveRoleIDs 合并直接、部门和有效岗位角色，返回去重后的角色 ID。
func effectiveRoleIDs(db *gorm.DB, uid uint, legacyIDs []uint) ([]uint, error) {
	positions, err := positionRolesByUser(db, []uint{uid})
	if err != nil {
		return nil, err
	}
	return UniqueUintSlice(append(legacyIDs, positions[uid]...)), nil
}

// legacyRolesAndDepartments 单独保留直接/部门角色及用户成员部门，用于计算原有数据范围。
func legacyRolesAndDepartments(db *gorm.DB, userID uint) ([]uint, []uint, error) {
	roleMap := model.NewAdminUserRoleMap()
	roleMap.SetDB(db)
	direct, err := roleMap.RoleIdsByUid(userID)
	if err != nil {
		return nil, nil, err
	}
	members := model.NewAdminUserDeptMap()
	members.SetDB(db)
	depts, err := members.DeptIdsByUid(userID)
	if err != nil {
		return nil, nil, err
	}
	deptRoles := model.NewDeptRoleMap()
	deptRoles.SetDB(db)
	inherited, err := deptRoles.RoleIdsByDeptIds(depts)
	if err != nil {
		return nil, nil, err
	}
	role := model.NewRole()
	role.SetDB(db)
	ids, err := role.EnabledIdsByIds(UniqueUintSlice(append(direct, inherited...)))
	return ids, depts, err
}

// RoleMenuIDs 根据角色列表解析出启用状态的菜单 ID。
func (s *UserPermissionSyncService) RoleMenuIDs(roleIDs []uint, tx ...*gorm.DB) ([]uint, error) {
	if len(roleIDs) == 0 {
		return nil, nil
	}

	roleMenuMapModel := model.NewRoleMenuMap()
	menuModel := model.NewMenu()
	if t := FirstTx(tx); t != nil {
		roleMenuMapModel.SetDB(t)
		menuModel.SetDB(t)
	}

	menuIDs, err := roleMenuMapModel.MenuIdsByRoleIds(roleIDs)
	if err != nil || len(menuIDs) == 0 {
		return nil, err
	}

	return menuModel.EnabledIdsByIds(UniqueUintSlice(menuIDs))
}

// expandMenuIDsWithParents 将菜单及其祖先菜单汇总为去重的 ID 列表。
func (s *UserPermissionSyncService) expandMenuIDsWithParents(menuIDs []uint, tx ...*gorm.DB) ([]uint, error) {
	if len(menuIDs) == 0 {
		return nil, nil
	}

	menuModel := model.NewMenu()
	if t := FirstTx(tx); t != nil {
		menuModel.SetDB(t)
	}

	menus, err := menuModel.FindPidsByIds(menuIDs)
	if err != nil {
		return nil, err
	}

	idSet := make(map[uint]struct{}, len(menuIDs))
	for _, menuID := range menuIDs {
		idSet[menuID] = struct{}{}
	}
	for _, menu := range menus {
		for pid := range strings.SplitSeq(menu.Pids, ",") {
			pid = strings.TrimSpace(pid)
			if pid == "" || pid == "0" {
				continue
			}
			if parsed, err := strconv.ParseUint(pid, 10, 64); err == nil {
				idSet[uint(parsed)] = struct{}{}
			}
		}
	}

	expandedMenuIDs := make([]uint, 0, len(idSet))
	for menuID := range idSet {
		expandedMenuIDs = append(expandedMenuIDs, menuID)
	}
	return menuModel.EnabledIdsByIds(expandedMenuIDs)
}

// UserKey 生成管理员用户对应的 Casbin subject。
func (s *UserPermissionSyncService) UserKey(userID uint) string {
	return fmt.Sprintf("%s%s%d", global.CasbinAdminUserPrefix, global.CasbinSeparator, userID)
}

// -------------------- 角色 / 菜单聚合上下文 --------------------

// roleMenuIDMap 按角色 ID 索引直接分配的菜单 ID，用于批量生成权限。
type roleMenuIDMap map[uint][]uint

// expandUserRoles 分别去重每个用户的角色，并汇总后续批量查询所需的角色 ID。
func expandUserRoles(userRoleMap map[uint][]uint) (map[uint][]uint, []uint) {
	userExpandedRoles := make(map[uint][]uint, len(userRoleMap))
	allRoleIDs := make([]uint, 0, len(userRoleMap)*2)
	for userID, roleIDs := range userRoleMap {
		expanded := UniqueUintSlice(roleIDs)
		userExpandedRoles[userID] = expanded
		allRoleIDs = append(allRoleIDs, expanded...)
	}
	return userExpandedRoles, UniqueUintSlice(allRoleIDs)
}

// filterUserRolesByEnabledSet 仅保留各用户处于启用状态的角色，同时汇总保留下来的角色 ID。
func filterUserRolesByEnabledSet(userRoles map[uint][]uint, enabled map[uint]struct{}) (map[uint][]uint, []uint) {
	filtered := make(map[uint][]uint, len(userRoles))
	allRoleIDs := make([]uint, 0, len(userRoles))
	for userID, roleIDs := range userRoles {
		for _, roleID := range roleIDs {
			if _, ok := enabled[roleID]; !ok {
				continue
			}
			filtered[userID] = append(filtered[userID], roleID)
			allRoleIDs = append(allRoleIDs, roleID)
		}
	}
	return filtered, UniqueUintSlice(allRoleIDs)
}

// buildUserPolicies 将角色可访问的已启用菜单转换为用户的接口策略并去重。
func buildUserPolicies(roleIDs []uint, roleMenuMap roleMenuIDMap, enabledMenus map[uint]struct{}, menuPolicies map[uint][][]string) [][]string {
	menuSet := make(map[uint]struct{})
	for _, roleID := range roleIDs {
		for _, menuID := range roleMenuMap[roleID] {
			if _, ok := enabledMenus[menuID]; ok {
				menuSet[menuID] = struct{}{}
			}
		}
	}
	policies := make([][]string, 0, len(menuSet)*5)
	seenPolicy := make(map[string]struct{})
	for menuID := range menuSet {
		for _, policy := range menuPolicies[menuID] {
			if len(policy) < 2 {
				continue
			}
			key := policy[0] + "::" + policy[1]
			if _, exists := seenPolicy[key]; exists {
				continue
			}
			seenPolicy[key] = struct{}{}
			policies = append(policies, policy)
		}
	}
	return policies
}
