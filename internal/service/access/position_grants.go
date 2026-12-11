package access

import (
	"context"
	"net/http"
	"slices"

	"gorm.io/gorm"

	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// positionRoleQuery 筛选有效任岗角色，要求账号仍属任职部门、部门存在且岗位和角色均已启用。
func positionRoleQuery(db *gorm.DB) *gorm.DB {
	return db.Table("admin_user_position_map AS assignment").
		Joins("JOIN admin_user_department_map AS membership ON membership.uid = assignment.uid AND membership.dept_id = assignment.dept_id").
		Joins("JOIN department AS dept ON dept.id = assignment.dept_id AND dept.deleted_at = 0").
		Joins("JOIN `position` AS pos ON pos.id = assignment.position_id AND pos.status = 1 AND pos.deleted_at = 0").
		Joins("JOIN position_role_map AS pr ON pr.position_id = pos.id").
		Joins("JOIN role AS r ON r.id = pr.role_id AND r.status = 1 AND r.deleted_at = 0")
}

// positionRolesByUser 按管理员汇总通过有效任岗关系获得的角色 ID。
func positionRolesByUser(db *gorm.DB, uids []uint) (map[uint][]uint, error) {
	var rows []struct {
		UID, RoleID uint // 获得岗位角色的管理员 ID 及其角色 ID
	}
	err := positionRoleQuery(db).Distinct("assignment.uid, pr.role_id").Where("assignment.uid IN ?", uids).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	result := make(map[uint][]uint)
	for _, row := range rows {
		result[row.UID] = append(result[row.UID], row.RoleID)
	}
	return result, nil
}

// permissionOperationKey 用于在请求上下文中保存方法与路由模板。
type permissionOperationKey struct{}

// permissionVersionKey 用于在请求上下文中保存通过鉴权时的策略版本。
type permissionVersionKey struct{}

// WithVerifiedPermission 将路由与产生允许判定的实际版本一起传给下游。
func WithVerifiedPermission(ctx context.Context, method, route string, version uint64) context.Context {
	return context.WithValue(WithPermissionOperation(ctx, method, route), permissionVersionKey{}, version)
}

// checkRequestPermissionVersion 在请求携带的鉴权版本与当前版本不符时拒绝继续使用旧授权。
func checkRequestPermissionVersion(ctx context.Context, version uint64) error {
	if expected, _ := ctx.Value(permissionVersionKey{}).(uint64); expected != 0 && expected != version {
		return e.NewBusinessError(e.AuthorizationErr)
	}
	return nil
}

// WithPermissionOperation 把通过 Casbin 的服务端路由模板与方法传递给行级数据过滤器。
func WithPermissionOperation(ctx context.Context, method, route string) context.Context {
	return context.WithValue(ctx, permissionOperationKey{}, method+" "+route)
}

// 岗位只扩大实际授予的接口范围。每个接口保留其任职部门，以及还须匹配属主的部门。
type positionOperationScope struct {
	DeptIDs     []uint `json:"dept_ids,omitempty"`     // 当前动作可访问该部门所有记录的任职部门 ID
	OwnDeptIDs  []uint `json:"own_dept_ids,omitempty"` // 当前动作仅可访问本人记录的任职部门 ID
	LegacyGrant bool   `json:"legacy_grant,omitempty"` // 直接角色或部门角色是否也授予此接口
}

// positionOperationScopes 按接口汇总岗位授予的部门范围，并标记是否另有直接角色或部门角色授予同一接口。
func positionOperationScopes(db *gorm.DB, uid uint, legacyRoleIDs []uint) (map[string]*positionOperationScope, error) {
	var rows []struct {
		DeptID        uint   // 授予该接口的任职部门 ID
		DataScope     uint8  // 岗位角色的数据范围，0=自定义范围未包含任职部门，1=全部，2=本部门及子部门，3=本部门，4=仅本人，5=自定义部门
		Route, Method string // 用于区分接口操作的路由模板和 HTTP 方法
	}
	err := positionRoleQuery(db).
		Joins("JOIN role_menu_map AS rm ON rm.role_id = r.id").
		Joins("JOIN menu AS m ON m.id = rm.menu_id AND m.status = 1 AND m.deleted_at = 0").
		Joins("JOIN menu_api_map AS ma ON ma.menu_id = m.id").
		Joins("JOIN api AS a ON a.id = ma.api_id AND a.is_auth = ? AND a.is_effective = 1 AND a.deleted_at = 0", global.ApiAuthModeAuth).
		Where("assignment.uid = ?", uid).
		Select("DISTINCT assignment.dept_id, CASE WHEN r.data_scope = ? AND NOT EXISTS (SELECT 1 FROM role_data_scope_dept AS rd WHERE rd.role_id = r.id AND rd.dept_id = assignment.dept_id) THEN 0 ELSE r.data_scope END AS data_scope, a.route, a.method", DataScopeCustom).
		Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	result := make(map[string]*positionOperationScope)
	for _, row := range rows {
		key := row.Method + " " + row.Route
		scope := result[key]
		if scope == nil {
			scope = &positionOperationScope{}
			result[key] = scope
		}
		switch row.DataScope {
		case DataScopeAll, DataScopeDeptAndChildren, DataScopeDept, DataScopeCustom:
			scope.DeptIDs = append(scope.DeptIDs, row.DeptID)
		case DataScopeSelf:
			scope.OwnDeptIDs = append(scope.OwnDeptIDs, row.DeptID)
		}
	}
	for _, scope := range result {
		scope.DeptIDs = UniqueUintSlice(scope.DeptIDs)
		scope.OwnDeptIDs = UniqueUintSlice(scope.OwnDeptIDs)
	}
	menuIDs, err := NewUserPermissionSyncService().RoleMenuIDs(legacyRoleIDs, db)
	if err != nil {
		return nil, err
	}
	apiMap := model.NewMenuApiMap()
	apiMap.SetDB(db)
	permissions, err := apiMap.ApiPermissionsByMenuIds(menuIDs)
	if err != nil {
		return nil, err
	}
	for _, p := range permissions {
		if scope := result[p.Method+" "+p.Route]; scope != nil {
			scope.LegacyGrant = true
		}
	}
	return result, nil
}

// positionOperation 取出当前请求对应接口的岗位授权范围。
func (r *scopeResult) positionOperation(ctx context.Context) *positionOperationScope {
	operation, _ := ctx.Value(permissionOperationKey{}).(string)
	return r.Positions[operation]
}

// forOperation 合并当前接口的有效授权来源，岗位独立授权时仅保留对应任职部门的范围。
func (r *scopeResult) forOperation(ctx context.Context, uid uint) *scopeResult {
	position := r.positionOperation(ctx)
	if position == nil {
		return r
	}
	// 同一接口只由岗位授予时，账号从其他角色取得的部门范围不能叠加到这次操作。
	result := scopeResult{OwnerUID: uid}
	if position.LegacyGrant {
		result = *r
	}
	depts := append([]uint(nil), result.DeptIDs...)
	result.DeptIDs = UniqueUintSlice(append(depts, position.DeptIDs...))
	result.HasDeptIDs = len(result.DeptIDs) > 0
	result.OwnDeptIDs = position.OwnDeptIDs
	return &result
}

// PositionOnlyCondition 为原先不套用数据范围的人员选择器限制岗位来源的可见账号。
// 通过直接或部门角色获得此接口时继续保持原有选择范围。
func (f *DataScopeFilter) PositionOnlyCondition(ctx context.Context, input DataScopeInput, deptCol, ownerCol string) (string, []any, error) {
	if input.IsSuperAdmin || ctx.Value(permissionOperationKey{}) == nil {
		return "", nil, nil
	}
	result, err := f.resolveScope(ctx, input.UID)
	if err != nil {
		return "", nil, err
	}
	scope := result.positionOperation(ctx)
	if scope == nil || scope.LegacyGrant {
		return "", nil, nil
	}
	cond, args := result.forOperation(ctx, input.UID).condition(deptCol, ownerCol)
	return cond, args, nil
}

// lockedRequestScope 使用权限变更事务持有的版本复核中间件判定，缓存未命中时也在同一事务回源。
func (f *DataScopeFilter) lockedRequestScope(ctx context.Context, tx *gorm.DB, uid uint) (*scopeResult, error) {
	version, err := casbinx.PermissionVersionInTx(tx)
	if err != nil {
		return nil, err
	}
	if err := checkRequestPermissionVersion(ctx, version); err != nil {
		return nil, err
	}
	store := f.cacheStore()
	if scope, err := getScopeFromCache(ctx, store, dataScopeCacheKey(store, uid), version); err == nil {
		return scope, nil
	}
	return computeUserScope(tx, uid)
}

// AuthorizeDepartmentRoleWrite 部门角色授予所有部门成员，要求直接或部门角色独立授予该接口。
func (f *DataScopeFilter) AuthorizeDepartmentRoleWrite(ctx context.Context, tx *gorm.DB, uid uint) error {
	if ctx.Value(permissionOperationKey{}) == nil {
		return nil
	}
	scope, err := f.lockedRequestScope(ctx, tx, uid)
	if err != nil {
		return err
	}
	if p := scope.positionOperation(ctx); p != nil && !p.LegacyGrant {
		return e.NewBusinessError(e.AuthorizationErr)
	}
	return nil
}

// AuthorizePositionAccountWrite 保护会改变整个账号的写入，调用方已在权限变更事务中锁定版本。
// 以岗位权限写入须覆盖账号的全部已有部门和写入后的部门，跨部门账号不会因部分匹配被修改。
func (f *DataScopeFilter) AuthorizePositionAccountWrite(ctx context.Context, db *gorm.DB, input DataScopeInput, target uint, replacement *[]uint) error {
	if input.IsSuperAdmin || ctx.Value(permissionOperationKey{}) == nil {
		return nil
	}
	legacy, err := f.lockedRequestScope(ctx, db, input.UID)
	if err != nil {
		return err
	}
	position := legacy.positionOperation(ctx)
	operation, _ := ctx.Value(permissionOperationKey{}).(string)
	if position == nil || position.LegacyGrant && legacy.ScopeAll {
		return nil
	}

	var current []uint
	if target != 0 {
		depts := model.NewAdminUserDeptMap()
		depts.SetDB(db)
		current, err = depts.DeptIdsByUid(target)
		if err != nil {
			return err
		}
	}
	if position.LegacyGrant {
		// 旧入口允许管理任一部门匹配或属于本人的账号，并单独校验新部门。
		oldTargetAllowed := target == 0 || legacy.HasOwnerUID && target == input.UID || slices.ContainsFunc(current, func(id uint) bool { return slices.Contains(legacy.DeptIDs, id) })
		if oldTargetAllowed && (replacement == nil || allDepartmentsIn(*replacement, legacy.DeptIDs)) {
			return nil
		}
	}
	// 将角色直接授予账号会脱离岗位生命周期，仅保留上面已经独立满足旧授权的情形。
	if operation == http.MethodPost+" "+bindDirectRoleRoute {
		return e.NewBusinessError(e.AuthorizationErr)
	}
	allowed := position.DeptIDs
	if target == input.UID {
		allowed = append(append([]uint(nil), allowed...), position.OwnDeptIDs...)
	}
	if target != 0 && (len(current) == 0 || !allDepartmentsIn(current, allowed)) {
		return e.NewBusinessError(e.AuthorizationErr)
	}
	if (target == 0 || replacement != nil) && (replacement == nil || len(*replacement) == 0 || !allDepartmentsIn(*replacement, allowed)) {
		return e.NewBusinessError(e.AuthorizationErr)
	}
	if replacement != nil {
		// 岗位只委派部门内操作，不能通过新增成员关系转授部门的账号级角色。
		var added []uint
		for _, id := range *replacement {
			if !slices.Contains(current, id) {
				added = append(added, id)
			}
		}
		if len(added) > 0 {
			var count int64
			err := db.Model(&model.DeptRoleMap{}).Where("dept_id IN ?", added).Count(&count).Error
			if err != nil {
				return err
			}
			if count > 0 {
				return e.NewBusinessError(e.AuthorizationErr)
			}
		}
	}
	return nil
}

// allDepartmentsIn 检查指定部门是否全部落在允许范围内，空集合满足条件。
func allDepartmentsIn(ids, allowed []uint) bool {
	for _, id := range ids {
		if !slices.Contains(allowed, id) {
			return false
		}
	}
	return true
}

const (
	// bindDirectRoleRoute 标识可授予管理员账号直接角色的写接口。
	bindDirectRoleRoute = "/admin/v1/admin-user/bind-role"
	// bindDepartmentRoleRoute 标识可授予部门成员共同角色的写接口。
	bindDepartmentRoleRoute = "/admin/v1/department/bind-role"
)

// CurrentRoles 保存管理员的有效角色及对账号、部门直接授予角色的能力。
type CurrentRoles struct {
	IDs                    []uint // 通过直接、部门及有效岗位授权获得的角色 ID
	CanBindDirectRoles     bool   // 是否可独立向账号授予直接角色
	CanBindDepartmentRoles bool   // 是否可向部门授予全体成员共享的角色
}

// CurrentRoleInfo 同时返回当前用户有效角色及其个人、部门持久赋权能力，供登录资料展示。
func (s *UserPermissionSyncService) CurrentRoleInfo(uid uint, superAdmin bool) (*CurrentRoles, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	roles, _, err := legacyRolesAndDepartments(db, uid)
	if err != nil {
		return nil, err
	}
	all, err := effectiveRoleIDs(db, uid, roles)
	if err != nil {
		return nil, err
	}
	info := &CurrentRoles{IDs: all, CanBindDirectRoles: superAdmin, CanBindDepartmentRoles: superAdmin}
	if superAdmin {
		return info, nil
	}
	menus, err := s.RoleMenuIDs(roles, db)
	if err != nil || len(menus) == 0 {
		return info, err
	}
	var routes []string
	err = db.Table("menu_api_map AS ma").Joins("JOIN api AS a ON a.id = ma.api_id AND a.is_auth = ? AND a.is_effective = 1 AND a.deleted_at = 0", global.ApiAuthModeAuth).
		Where("ma.menu_id IN ? AND a.route IN ? AND a.method = ?", menus, []string{bindDirectRoleRoute, bindDepartmentRoleRoute}, http.MethodPost).
		Distinct().Pluck("a.route", &routes).Error
	if err != nil {
		return nil, err
	}
	info.CanBindDirectRoles = slices.Contains(routes, bindDirectRoleRoute)
	info.CanBindDepartmentRoles = slices.Contains(routes, bindDepartmentRoleRoute)
	return info, nil
}
