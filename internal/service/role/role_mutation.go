package role

import (
	"context"
	"errors"
	"strings"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/samber/lo"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

// roleMutation 角色变更参数，用于封装新增/更新角色的请求数据。
type roleMutation struct {
	Id          uint   // 角色 ID，0 表示新增
	Code        string // 角色编码，新增时为空则自动生成
	Name        string // 角色名称
	Description string // 角色描述
	Status      uint8  // 角色状态，0=禁用，1=启用
	Sort        uint   // 排序权重
	MenuList    []uint // 关联的菜单 ID 列表
	DataScope   uint8  // 数据权限范围，1=全部，2=本部门及子部门，3=本部门，4=仅本人，5=自定义部门
	DeptIds     []uint // 自定义部门 ID 列表（仅 DataScope=5 时有效）
}

// applyRoleMutation 执行角色变更操作（新增/更新）。
// 处理逻辑：
// 1. 验证角色是否存在（更新时）
// 2. 填充角色基础字段
// 3. 验证菜单列表
// 4. 事务保存：角色数据、菜单关联、同步受影响用户权限
// 5. 同步受影响角色的用户权限缓存
func (s *RoleService) applyRoleMutation(params *roleMutation) error {
	role := model.NewRole()
	trimmedCode := strings.TrimSpace(params.Code)
	if params.Id == 0 && trimmedCode != "" {
		existing := model.NewRole()
		if err := existing.FindByCode(trimmedCode); err == nil && existing.ID > 0 {
			return e.NewBusinessError(e.RoleExists)
		}
	}

	// 新增角色时生成 code
	if params.Id == 0 {
		if trimmedCode != "" {
			role.Code = trimmedCode
		} else if role.Code == "" {
			role.Code = s.generateRoleCode()
		}
	}
	// 填充可变更字段
	role.Name = params.Name
	role.Description = params.Description
	role.Status = params.Status
	role.Sort = params.Sort
	role.DataScope = params.DataScope
	if role.DataScope == 0 {
		role.DataScope = access.DataScopeDept
	}

	// 验证所有菜单 ID 是否存在，再按真实授权节点规则过滤。
	menuList, err := model.VerifyExistingIDs(model.NewMenu(), params.MenuList)
	if err != nil {
		return err
	}
	menuList, err = access.NewRoleMenuAssignmentService().NormalizeMenuIDs(menuList)
	if err != nil {
		return err
	}

	db, err := role.GetDB()
	if err != nil {
		return err
	}
	// 事务执行：保存角色、级联更新、菜单同步、受影响用户权限同步；
	// 提交后的共享策略缓存刷新失败仅告警，不再向调用方回传“失败但数据已落库”的假象。
	coordinator := access.NewPermissionSyncCoordinator()
	var affectedUserIDs []uint
	if err := coordinator.RunAfterCommitWithCode(db, e.FAILURE, func(tx *gorm.DB) error {
		menuModel := model.NewMenu()
		menuModel.SetDB(tx)
		currentMenus, menuErr := model.VerifyExistingIDs(menuModel, menuList)
		if menuErr != nil {
			return menuErr
		}
		menuList = currentMenus
		var err error
		var effectiveDataScope uint8
		if params.Id == 0 {
			role.SetDB(tx)
			err = service.CreateWithExplicitFields(tx, role, map[string]any{"status": role.Status})
			effectiveDataScope = role.DataScope
		} else {
			// 角色变更共用权限版本行锁，在锁内读取当前的数据范围。
			var currentRole model.Role
			err = tx.Where("id = ? AND deleted_at = 0", params.Id).First(&currentRole).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.RoleNotFound)
			}
			if err != nil {
				return err
			}
			if currentRole.ID == 0 {
				return e.NewBusinessError(e.RoleNotFound)
			}
			role = &currentRole
			effectiveDataScope = resolveRoleDataScope(params.DataScope, role.DataScope)
			err = tx.Model(&model.Role{}).
				Where("id = ? AND deleted_at = 0", role.ID).
				Updates(roleMutationUpdateFields(params, effectiveDataScope)).Error
		}
		if err != nil {
			if isRoleCodeDuplicateErr(err) {
				return e.NewBusinessError(e.RoleExists)
			}
			return err
		}

		if err := s.updateRoleMenu(role.ID, menuList, tx); err != nil {
			return err
		}
		// 更新角色自定义数据权限部门关联
		if err := s.updateRoleDataScopeDeptForMutation(role.ID, params, effectiveDataScope, tx); err != nil {
			return err
		}
		// 同步受影响角色的用户权限（纳入事务，与提交一致）
		affected, err := access.NewAffectedUsersResolver().Resolve(access.PermissionChangeScope{RoleIDs: []uint{role.ID}}, tx)
		if err != nil {
			return err
		}
		affectedUserIDs = affected
		return coordinator.SyncUsers(affectedUserIDs, tx)
	}); err != nil {
		return err
	}
	access.NewDataScopeFilter().InvalidateCache(context.Background(), affectedUserIDs...)
	return nil
}

// roleMutationUpdateFields 根据角色编辑参数及原数据范围构造持久化更新字段。
func roleMutationUpdateFields(params *roleMutation, fallbackDataScope uint8) map[string]any {
	return map[string]any{
		"name":        params.Name,
		"description": params.Description,
		"status":      params.Status,
		"sort":        params.Sort,
		"data_scope":  resolveRoleDataScope(params.DataScope, fallbackDataScope),
	}
}

// resolveRoleDataScope 依次选取请求数据范围、原数据范围及默认的本部门范围。
func resolveRoleDataScope(requested, fallback uint8) uint8 {
	if requested != 0 {
		return requested
	}
	if fallback != 0 {
		return fallback
	}
	return access.DataScopeDept
}

// updateRoleDataScopeDeptForMutation 按本次角色变动更新数据范围的部门关联，编辑时省略范围则保留原关联。
func (s *RoleService) updateRoleDataScopeDeptForMutation(roleID uint, params *roleMutation, effectiveDataScope uint8, tx *gorm.DB) error {
	if params.Id > 0 && params.DataScope == 0 {
		return nil
	}
	return s.updateRoleDataScopeDept(roleID, effectiveDataScope, params.DeptIds, tx)
}

// isRoleCodeDuplicateErr 判断数据库错误是否为角色编码唯一约束冲突。
func isRoleCodeDuplicateErr(err error) bool {
	if err == nil {
		return false
	}

	var mysqlErr *mysqlDriver.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062 && strings.Contains(mysqlErr.Message, "role.uniq_code_active")
	}

	return strings.Contains(err.Error(), "Duplicate entry") && strings.Contains(err.Error(), "role.uniq_code_active")
}

// generateRoleCode 生成短随机角色编码，数据库唯一索引负责最终约束。
func (s *RoleService) generateRoleCode() string {
	return "role_" + utils.RandString(12)
}

// updateRoleMenu 更新角色的菜单关联关系。
// 使用差分算法：计算需要删除和新增的菜单 ID，只变更差异部分。
// 参数：
//   - roleId: 角色 ID
//   - menuList: 目标菜单 ID 列表
//   - tx: 可选的事务 DB 实例
func (s *RoleService) updateRoleMenu(roleId uint, menuList []uint, tx ...*gorm.DB) error {
	roleMenuMap := model.NewRoleMenuMap()
	if len(tx) > 0 {
		roleMenuMap.SetDB(tx[0])
	}

	db, err := roleMenuMap.GetDB(roleMenuMap)
	if err != nil {
		return err
	}
	// 查询角色当前已关联的菜单 ID 列表
	var existingIds []uint
	if err := db.Where("role_id = ?", roleId).Pluck("menu_id", &existingIds).Error; err != nil {
		return err
	}

	// 计算差异：toDelete 需删除，toAdd 需新增
	toDelete, toAdd, _ := utils.CalculateChanges(existingIds, menuList)
	// 批量删除差异菜单关联
	if len(toDelete) > 0 {
		if err := roleMenuMap.DeleteWhere("role_id = ? AND menu_id IN (?)", []any{roleId, toDelete}...); err != nil {
			return err
		}
	}

	// 批量新增菜单关联
	if len(toAdd) > 0 {
		newMappings := lo.Map(toAdd, func(menuId uint, _ int) *model.RoleMenuMap {
			return &model.RoleMenuMap{RoleId: roleId, MenuId: menuId}
		})
		if err := roleMenuMap.CreateBatch(newMappings); err != nil {
			return err
		}
	}
	return nil
}

// executeDeleteTransaction 执行角色删除事务。
// 处理逻辑：
// 1. 删除角色 - 菜单关联
// 2. 删除角色记录
// 3. 同步受影响用户的权限缓存
func (s *RoleService) executeDeleteTransaction(role *model.Role, id uint) error {
	db, err := role.GetDB()
	if err != nil {
		return err
	}
	var affectedUserIDs []uint
	coordinator := access.NewPermissionSyncCoordinator()
	err = access.RunPermissionTransaction(db, func(tx *gorm.DB) error {
		role.SetDB(tx)
		if err := tx.First(role, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.RoleNotFound)
			}
			return err
		}
		adminUserRoleMap := model.NewAdminUserRoleMap()
		adminUserRoleMap.SetDB(tx)
		rootBindings, err := adminUserRoleMap.CountByCondition("uid = ? AND role_id = ?", global.SuperAdminId, id)
		if err != nil {
			return err
		}
		if rootBindings > 0 {
			return e.NewBusinessError(e.SuperAdminMustKeepRole)
		}
		affectedUserIDs, err = access.NewAffectedUsersResolver().Resolve(access.PermissionChangeScope{RoleIDs: []uint{id}}, tx)
		if err != nil {
			return err
		}

		// 删除角色关联的所有菜单
		roleMenuMap := model.NewRoleMenuMap()
		roleMenuMap.SetDB(tx)
		if err := roleMenuMap.DeleteWhere("role_id = ?", id); err != nil {
			return err
		}
		if err := adminUserRoleMap.DeleteWhere("role_id = ?", id); err != nil {
			return err
		}
		deptRoleMap := model.NewDeptRoleMap()
		deptRoleMap.SetDB(tx)
		if err := deptRoleMap.DeleteWhere("role_id = ?", id); err != nil {
			return err
		}
		if err := tx.Where("role_id = ?", id).Delete(&model.PositionRoleMap{}).Error; err != nil {
			return err
		}
		// 删除角色自定义数据权限部门关联
		roleDataScopeDept := model.NewRoleDataScopeDept()
		roleDataScopeDept.SetDB(tx)
		if err := roleDataScopeDept.DeleteByRoleId(id); err != nil {
			return err
		}

		// 删除角色记录
		if _, err := role.DeleteByID(id); err != nil {
			return err
		}
		return coordinator.SyncUsers(affectedUserIDs, tx)
	})
	if err != nil {
		return err
	}
	// 同步受影响用户的权限缓存
	if err := coordinator.ReloadPolicyCacheWithCode(e.RoleCannotDelete); err != nil {
		return err
	}
	access.NewDataScopeFilter().InvalidateCache(context.Background(), affectedUserIDs...)
	return nil
}

// updateRoleDataScopeDept 更新角色的自定义数据权限部门关联。
// 使用差分算法：计算需要删除和新增的部门 ID，只变更差异部分。
// 仅当 dataScope=DataScopeCustom（自定义部门）时才保存关联。
func (s *RoleService) updateRoleDataScopeDept(roleId uint, dataScope uint8, deptIds []uint, tx ...*gorm.DB) error {
	roleDataScopeDept := model.NewRoleDataScopeDept()
	if len(tx) > 0 {
		roleDataScopeDept.SetDB(tx[0])
	}

	db, err := roleDataScopeDept.GetDB(roleDataScopeDept)
	if err != nil {
		return err
	}
	// 查询角色当前已关联的部门 ID 列表
	var existingIds []uint
	if err := db.Where("role_id = ?", roleId).Pluck("dept_id", &existingIds).Error; err != nil {
		return err
	}

	// 非自定义部门模式时，清空关联
	if dataScope != access.DataScopeCustom {
		deptIds = nil
	} else {
		deptIds = access.UniqueUintSlice(deptIds)
		if len(deptIds) == 0 {
			return e.NewBusinessError(e.InvalidParameter)
		}
		existingDeptIDs, lookupErr := existingDepartmentIDs(db, deptIds)
		if lookupErr != nil {
			return lookupErr
		}
		if len(existingDeptIDs) != len(deptIds) {
			return e.NewBusinessError(e.DepartmentNotFound)
		}
		deptIds = existingDeptIDs
	}

	// 计算差异：toDelete 需删除，toAdd 需新增
	toDelete, toAdd, _ := utils.CalculateChanges(existingIds, deptIds)
	// 批量删除差异部门关联
	if len(toDelete) > 0 {
		if err := roleDataScopeDept.DeleteWhere("role_id = ? AND dept_id IN (?)", []any{roleId, toDelete}...); err != nil {
			return err
		}
	}

	// 批量新增部门关联
	if len(toAdd) > 0 {
		newMappings := lo.Map(toAdd, func(deptId uint, _ int) *model.RoleDataScopeDept {
			return &model.RoleDataScopeDept{RoleId: roleId, DeptId: deptId}
		})
		if err := roleDataScopeDept.CreateBatch(newMappings); err != nil {
			return err
		}
	}
	return nil
}

// existingDepartmentIDs 从传入的部门 ID 中筛出数据库中存在的部门。
func existingDepartmentIDs(db *gorm.DB, deptIds []uint) ([]uint, error) {
	if len(deptIds) == 0 {
		return deptIds, nil
	}
	if db == nil {
		var err error
		db, err = model.GetDB(model.NewDepartment())
		if err != nil {
			return nil, err
		}
	}
	var existingIds []uint
	if err := db.Session(&gorm.Session{NewDB: true}).Model(&model.Department{}).Where("id IN ?", deptIds).Pluck("id", &existingIds).Error; err != nil {
		return nil, err
	}
	return existingIds, nil
}
