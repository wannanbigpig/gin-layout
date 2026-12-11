package access

import (
	"context"
	"slices"

	"gorm.io/gorm"

	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
)

// RecordScopes 复用同一请求加载的权限范围，供列表批量计算每行实际可执行的动作。
type RecordScopes struct {
	actor DataScopeInput // 本次请求的管理员身份
	scope *scopeResult   // 该管理员解析后的各来源数据范围
}

// ResolveRecordScopes 为本次请求加载可按接口复用的数据范围，超级管理员可访问全部记录。
func (f *DataScopeFilter) ResolveRecordScopes(ctx context.Context, actor DataScopeInput) (RecordScopes, error) {
	scopes := RecordScopes{actor: actor, scope: &scopeResult{ScopeAll: actor.IsSuperAdmin}}
	if actor.IsSuperAdmin {
		return scopes, nil
	}
	var err error
	scopes.scope, err = f.resolveScope(ctx, actor.UID)
	return scopes, err
}

// Rows 返回已通过接口鉴权的动作对应的数据范围，兼容个人、部门和岗位三个授权来源。
func (s RecordScopes) Rows(ctx context.Context) RecordRows {
	return RecordRows{scope: s.scope.forOperation(ctx, s.actor.UID)}
}

// RecordRows 表示一个具体接口可读取或修改的记录范围，零值拒绝访问。
type RecordRows struct {
	scope *scopeResult // 当前接口的记录范围，nil 表示无可访问记录
}

// Allows 检查已有记录的所属部门和属主是否满足当前接口的数据范围。
func (r RecordRows) Allows(deptID, ownerUID uint) bool {
	return r.allows(deptID, ownerUID, true)
}

// AllowsCreate 避免仅本人可写的用户借用新记录的属主身份，自行指定任意第三方部门。
func (r RecordRows) AllowsCreate(deptID, ownerUID uint, member bool) bool {
	return r.allows(deptID, ownerUID, member)
}

// allows 按部门和属主匹配记录，allowSelf 控制是否采用不限部门的本人规则。
func (r RecordRows) allows(deptID, ownerUID uint, allowSelf bool) bool {
	s := r.scope
	return s != nil && (s.ScopeAll || slices.Contains(s.DeptIDs, deptID) ||
		s.OwnerUID == ownerUID && (s.HasOwnerUID && allowSelf || slices.Contains(s.OwnDeptIDs, deptID)))
}

// Condition 生成可直接用于筛选记录的 SQL 条件和参数，缺少范围时拒绝所有行。
func (r RecordRows) Condition(deptCol, ownerCol string) (string, []any) {
	if r.scope == nil {
		return "1=0", nil
	}
	return r.scope.condition(deptCol, ownerCol)
}

// VerifyOperationForWrite 将鉴权结果和行更新固定在同一个权限版本；共享读锁允许不同文章并发写入。
func VerifyOperationForWrite(ctx context.Context, tx *gorm.DB) error {
	version, err := casbinx.LockPermissionSnapshot(tx)
	if err != nil {
		return err
	}
	return checkRequestPermissionVersion(ctx, version)
}

// CheckOperationVersion 验证同一请求批量计算的按钮权限与路由准入用到同一版本。
func CheckOperationVersion(ctx context.Context, version uint64) error {
	return checkRequestPermissionVersion(ctx, version)
}

// HasVerifiedOperation 验证调用携带的 Casbin 授权确实属于当前业务动作。
func HasVerifiedOperation(ctx context.Context, method, route string) bool {
	version, _ := ctx.Value(permissionVersionKey{}).(uint64)
	return version != 0 && ctx.Value(permissionOperationKey{}) == method+" "+route
}
