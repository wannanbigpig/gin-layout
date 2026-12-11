package admin

import (
	"errors"
	"net/http"
	"slices"

	"gorm.io/gorm"

	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/position"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// departmentGrant 表示某项任岗操作可以覆盖的全部或指定部门。
type departmentGrant struct {
	all bool   // 是否涵盖全部部门
	ids []uint // 未取得全部部门权限时可操作的部门 ID
}

// contains 判断指定部门是否落在该项授权内。
func (grant departmentGrant) contains(id uint) bool {
	return grant.all || slices.Contains(grant.ids, id)
}

// assignmentScope 保存同一权限版本下读取任岗信息、分配岗位及委派角色的部门范围。
type assignmentScope struct {
	version    uint64          // 计算部门范围时的权限版本，根管理员跳过版本校验
	superAdmin bool            // 操作者是否具备超级管理员的任岗管理权限
	read       departmentGrant // 能查看任岗详情的部门
	assign     departmentGrant // 可分配岗位的部门
	delegate   departmentGrant // 可同时委派岗位附带角色的部门候选范围
}

const (
	// bindPositionPath 是分配岗位时计算可写部门范围的接口路由。
	bindPositionPath = "/admin/v1/admin-user/bind-position"
	// bindRolePath 是为带角色岗位核对额外授予权限的接口路由。
	bindRolePath = "/admin/v1/admin-user/bind-role"
)

// assignmentScope 分别按读取、任岗写入和角色授予的真实路由取得部门范围。写事务再核对版本，避免锁内重载 Casbin。
func (s *AdminUserService) assignmentScope(includeRead bool) (assignmentScope, error) {
	var scope assignmentScope
	actor := s.GetAdminUserId()
	if actor != global.SuperAdminId {
		version, err := casbinx.CurrentPermissionVersion(s.context())
		if err != nil {
			return scope, err
		}
		scope.version = version
	}
	scope.superAdmin = s.actorCanManageSuperAdmin()
	if scope.superAdmin {
		scope.read.all = true
		scope.assign.all = true
		scope.delegate.all = true
		return scope, nil
	}
	ctx := s.context()
	input := access.DataScopeInput{UID: actor}
	filter := newAdminDataScopeFilter()
	if includeRead {
		var err error
		scope.read.all, scope.read.ids, err = filter.ResolveDepartmentScope(ctx, input)
		if err != nil {
			return scope, err
		}
	}
	enforcer, err := casbinx.GetEnforcer()
	if err != nil {
		return scope, err
	}
	subject := access.NewUserPermissionSyncService().UserKey(actor)
	grantForWrite := func(route string) (departmentGrant, error) {
		var grant departmentGrant
		allowed, version, err := enforcer.EnforceContextVersion(ctx, subject, route, http.MethodPost)
		if err != nil || !allowed {
			return grant, err
		}
		if version != scope.version {
			return grant, e.NewBusinessError(e.AuthorizationErr)
		}
		operation := access.WithVerifiedPermission(ctx, http.MethodPost, route, version)
		grant.all, grant.ids, err = filter.ResolveDepartmentScope(operation, input)
		return grant, err
	}
	scope.assign, err = grantForWrite(bindPositionPath)
	if err != nil || (!scope.assign.all && len(scope.assign.ids) == 0) {
		return scope, err
	}
	scope.delegate, err = grantForWrite(bindRolePath)
	return scope, err
}

// canGrantInDepartment 判断该部门是否同时允许分配岗位和授予角色。
func (scope assignmentScope) canGrantInDepartment(id uint) bool {
	return scope.assign.contains(id) && scope.delegate.contains(id)
}

// setDepartmentCapabilities 对可读部门逐一回填真实写能力，保留只读部门的角色和岗位列表。
func (scope assignmentScope) setDepartmentCapabilities(dept *resources.DepartmentPositions) {
	dept.CanAssignPositions = scope.assign.contains(dept.DeptID)
	dept.CanAssignRolePositions = scope.canGrantInDepartment(dept.DeptID)
}

// authorizeTarget 在事务内复核授权版本，并限制普通管理员修改超级管理员的任岗关系。
func (scope assignmentScope) authorizeTarget(tx *gorm.DB, id uint) error {
	if scope.version != 0 || !scope.superAdmin {
		version, err := casbinx.PermissionVersionInTx(tx)
		if err != nil {
			return err
		}
		if version != scope.version {
			return e.NewBusinessError(e.AuthorizationErr)
		}
	}
	var target model.AdminUser
	err := tx.Select("id, is_super_admin").First(&target, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return e.NewBusinessError(e.UserDoesNotExist)
	}
	if err != nil {
		return err
	}
	if !scope.superAdmin && (target.ID == global.SuperAdminId || target.IsSuperAdmin == global.Yes) {
		return e.NewBusinessError(e.AuthorizationErr)
	}
	return nil
}

// Positions 返回账号的直接角色、可见部门的任岗信息及各部门允许的分配操作。
func (s *AdminUserService) Positions(userID uint) (*resources.UserPositions, error) {
	scope, err := s.assignmentScope(true)
	if err != nil {
		return nil, err
	}
	if err := s.requireUserInDataScope(userID); err != nil {
		return nil, err
	}
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	result := resources.UserPositions{DirectRoles: []resources.PositionRole{}, Departments: []resources.DepartmentPositions{}}
	err = db.WithContext(s.context()).Transaction(func(tx *gorm.DB) error {
		if err := scope.authorizeTarget(tx, userID); err != nil {
			return err
		}
		if err := tx.Model(&model.Role{}).Select("role.id, role.code, role.name, role.status").
			Joins("JOIN admin_user_role_map m ON m.role_id = role.id").Where("m.uid = ?", userID).
			Order("role.id").Scan(&result.DirectRoles).Error; err != nil {
			return err
		}
		q := tx.Model(&model.Department{}).Select("department.id AS dept_id, department.name AS dept_name").
			Joins("JOIN admin_user_department_map m ON m.dept_id = department.id").Where("m.uid = ?", userID)
		if !scope.read.all {
			q = q.Where("department.id IN ?", scope.read.ids)
		}
		if err := q.Order("department.sort DESC, department.id").Scan(&result.Departments).Error; err != nil {
			return err
		}
		if len(result.Departments) == 0 {
			return nil
		}
		depts := make(map[uint]int, len(result.Departments))
		ids := make([]uint, 0, len(result.Departments))
		for i := range result.Departments {
			dept := &result.Departments[i]
			dept.Positions = []resources.PositionOption{}
			dept.DepartmentRoles = []resources.PositionRole{}
			scope.setDepartmentCapabilities(dept)
			result.CanAssignRolePositions = result.CanAssignRolePositions || dept.CanAssignRolePositions
			depts[dept.DeptID] = i
			ids = append(ids, dept.DeptID)
		}
		var deptRoles []struct {
			resources.PositionRole      // 部门成员继承的角色信息
			DeptID                 uint // 提供该角色的部门 ID
		}
		if err := tx.Model(&model.Role{}).Select("role.id, role.code, role.name, role.status, m.dept_id").
			Joins("JOIN department_role_map m ON m.role_id = role.id").Where("m.dept_id IN ?", ids).
			Order("role.id").Scan(&deptRoles).Error; err != nil {
			return err
		}
		for _, row := range deptRoles {
			dept := &result.Departments[depts[row.DeptID]]
			dept.DepartmentRoles = append(dept.DepartmentRoles, row.PositionRole)
		}
		var rows []struct {
			resources.PositionOption      // 用户在指定部门的任岗信息
			DeptID                   uint // 用户任该岗位的部门 ID
		}
		err := position.OptionQuery(tx).Select(position.OptionColumns+", a.dept_id").
			Joins("JOIN admin_user_position_map a ON a.position_id = position.id").
			Where("a.uid = ? AND a.dept_id IN ?", userID, ids).
			Order("position.sort DESC, position.id DESC").Scan(&rows).Error
		if err != nil {
			return err
		}
		positionIDs := make([]uint, 0, len(rows))
		for _, row := range rows {
			positionIDs = append(positionIDs, row.ID)
		}
		roles, err := position.RolesByPosition(tx, positionIDs)
		if err != nil {
			return err
		}
		for _, row := range rows {
			row.Roles = roles[row.ID]
			dept := &result.Departments[depts[row.DeptID]]
			dept.Positions = append(dept.Positions, row.PositionOption)
		}
		return nil
	})
	return &result, err
}

// BindPosition 替换用户在指定部门的岗位，更新受影响的权限并返回审计差异。
func (s *AdminUserService) BindPosition(params *form.UserBindPosition) (string, error) {
	scope, err := s.assignmentScope(false)
	if err != nil {
		return "", err
	}
	if !scope.assign.contains(params.DeptID) {
		return "", e.NewBusinessError(e.AuthorizationErr)
	}
	db, err := model.GetDB()
	if err != nil {
		return "", err
	}
	requested := access.UniqueUintSlice(params.PositionIDs)
	slices.Sort(requested)
	var original []uint
	var changed bool
	coordinator := access.NewPermissionSyncCoordinator()
	err = access.RunPermissionTransaction(db.WithContext(s.context()), func(tx *gorm.DB) error {
		if err := scope.authorizeTarget(tx, params.UserID); err != nil {
			return err
		}
		// 本部门在操作人范围内且为目标用户的真实所属部门，目标用户也必须落在数据范围内。
		var membership int64
		err := tx.Model(&model.Department{}).Joins("JOIN admin_user_department_map m ON m.dept_id = department.id").
			Where("m.uid = ? AND department.id = ?", params.UserID, params.DeptID).Count(&membership).Error
		if err != nil {
			return err
		}
		if membership == 0 {
			return e.NewBusinessError(e.AuthorizationErr)
		}
		if err := tx.Model(&model.AdminUserPositionMap{}).Where("uid = ? AND dept_id = ?", params.UserID, params.DeptID).
			Order("position_id").Pluck("position_id", &original).Error; err != nil {
			return err
		}
		drop, add, _ := utils.CalculateChanges(original, requested)
		changed = len(drop)+len(add) > 0
		if !changed {
			return nil
		}
		if len(add) > 0 {
			options := []resources.PositionOption{}
			if err := position.OptionQuery(tx).Where("position.id IN ?", add).Scan(&options).Error; err != nil {
				return err
			}
			if err := validateAddedPositions(add, options, scope.canGrantInDepartment(params.DeptID)); err != nil {
				return err
			}
			links := make([]model.AdminUserPositionMap, 0, len(add))
			for _, id := range add {
				links = append(links, model.AdminUserPositionMap{UID: params.UserID, DeptID: params.DeptID, PositionID: id})
			}
			if err := tx.Create(&links).Error; err != nil {
				return err
			}
		}
		if len(drop) > 0 {
			if err := tx.Where("uid = ? AND dept_id = ? AND position_id IN ?", params.UserID, params.DeptID, drop).Delete(&model.AdminUserPositionMap{}).Error; err != nil {
				return err
			}
		}
		return coordinator.SyncUser(params.UserID, tx)
	})
	if err != nil {
		return "", err
	}
	if !changed {
		return auditdiff.Marshal(nil), nil
	}
	// 任岗关系和策略已一起提交，此时再使缓存失效，其他请求回源时才能读到新的部门范围。
	access.NewDataScopeFilter().InvalidateCache(s.context(), params.UserID)
	if err := coordinator.ReloadPolicyCacheWithCode(e.FAILURE); err != nil {
		return "", err
	}
	diff := auditdiff.BuildFieldDiff(map[string]any{"position_ids": original}, map[string]any{
		"user_id": params.UserID, "dept_id": params.DeptID, "position_ids": requested,
	}, []auditdiff.FieldRule{{Field: "user_id", Label: "用户ID"}, {Field: "dept_id", Label: "部门ID"}, {Field: "position_ids", Label: "岗位ID列表"}})
	return auditdiff.Marshal(diff), nil
}

// validateAddedPositions 校验新增岗位均存在且已启用，带角色的岗位还需要该部门的角色授予权限。
func validateAddedPositions(ids []uint, options []resources.PositionOption, canGrantRoles bool) error {
	if len(options) != len(ids) {
		return e.NewBusinessError(e.PositionNotFound)
	}
	for _, p := range options {
		if p.Status != global.Yes {
			return e.NewBusinessError(e.PositionDisabled)
		}
		if p.HasRoles && !canGrantRoles {
			return e.NewBusinessError(e.AuthorizationErr)
		}
	}
	return nil
}
