package access

import (
	"fmt"

	"go.uber.org/zap"
	"gorm.io/gorm"

	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
)

// PermissionSyncCoordinator 统一协调权限重建触发逻辑。
type PermissionSyncCoordinator struct {
	// syncer 执行用户权限重建与清理。
	syncer *UserPermissionSyncService
	// resolver 解析资源变更对应的受影响用户集合。
	resolver *AffectedUsersResolver
}

// PermissionSyncCoordinatorDeps 描述 PermissionSyncCoordinator 可注入依赖。
type PermissionSyncCoordinatorDeps struct {
	// Syncer 自定义权限同步服务实现。
	Syncer *UserPermissionSyncService
	// Resolver 自定义受影响用户解析实现。
	Resolver *AffectedUsersResolver
}

// NewPermissionSyncCoordinator 创建权限同步协调器。
func NewPermissionSyncCoordinator() *PermissionSyncCoordinator {
	return NewPermissionSyncCoordinatorWithDeps(PermissionSyncCoordinatorDeps{})
}

// NewPermissionSyncCoordinatorWithDeps 创建带依赖注入的权限同步协调器。
func NewPermissionSyncCoordinatorWithDeps(deps PermissionSyncCoordinatorDeps) *PermissionSyncCoordinator {
	coordinator := &PermissionSyncCoordinator{
		syncer:   deps.Syncer,
		resolver: deps.Resolver,
	}
	if coordinator.syncer == nil {
		coordinator.syncer = NewUserPermissionSyncService()
	}
	if coordinator.resolver == nil {
		coordinator.resolver = NewAffectedUsersResolver()
	}
	return coordinator
}

// SyncAll 重建全部用户最终 API 权限。
func (c *PermissionSyncCoordinator) SyncAll() error {
	if err := NewMenuAPIDefaultsService().Sync(); err != nil {
		return fmt.Errorf("sync default menu api mappings: %w", err)
	}
	if err := NewSystemDefaultsService().Ensure(); err != nil {
		return fmt.Errorf("ensure system defaults: %w", err)
	}
	if err := c.syncer.SyncAllUsers(); err != nil {
		return fmt.Errorf("sync all user permissions: %w", err)
	}
	return nil
}

// SyncAllInTx 在事务内重建全部用户最终 API 权限。
func (c *PermissionSyncCoordinator) SyncAllInTx(tx *gorm.DB) error {
	if err := NewMenuAPIDefaultsService().Sync(tx); err != nil {
		return fmt.Errorf("sync default menu api mappings: %w", err)
	}
	if err := NewSystemDefaultsService().Ensure(tx); err != nil {
		return fmt.Errorf("ensure system defaults: %w", err)
	}
	if err := c.syncer.SyncAllUsers(tx); err != nil {
		return fmt.Errorf("sync all user permissions: %w", err)
	}
	return nil
}

// SyncUser 重建单个用户最终 API 权限。
func (c *PermissionSyncCoordinator) SyncUser(userID uint, tx ...*gorm.DB) error {
	return c.syncer.SyncUser(userID, tx...)
}

// SyncUsers 重建多个用户最终 API 权限。
func (c *PermissionSyncCoordinator) SyncUsers(userIDs []uint, tx ...*gorm.DB) error {
	return c.syncer.SyncUsers(userIDs, tx...)
}

// SyncUsersAffectedByScope 根据资源变更范围重建受影响用户权限。
func (c *PermissionSyncCoordinator) SyncUsersAffectedByScope(scope PermissionChangeScope, tx ...*gorm.DB) error {
	userIDs, err := c.resolver.Resolve(scope, tx...)
	if err != nil {
		return err
	}
	return c.syncer.SyncUsers(userIDs, tx...)
}

// SyncUsersAffectedByAPIs 重建受指定 API 变更影响的用户权限。
func (c *PermissionSyncCoordinator) SyncUsersAffectedByAPIs(apiIDs []uint, tx ...*gorm.DB) error {
	return c.SyncUsersAffectedByScope(PermissionChangeScope{APIIDs: apiIDs}, tx...)
}

// SyncUsersAffectedByMenus 重建受指定菜单变更影响的用户权限。
func (c *PermissionSyncCoordinator) SyncUsersAffectedByMenus(menuIDs []uint, tx ...*gorm.DB) error {
	return c.SyncUsersAffectedByScope(PermissionChangeScope{MenuIDs: menuIDs}, tx...)
}

// SyncUsersAffectedByRoles 重建受指定角色变更影响的用户权限。
func (c *PermissionSyncCoordinator) SyncUsersAffectedByRoles(roleIDs []uint, tx ...*gorm.DB) error {
	return c.SyncUsersAffectedByScope(PermissionChangeScope{RoleIDs: roleIDs}, tx...)
}

// SyncUsersAffectedByDepartments 重建受指定部门变更影响的用户权限。
func (c *PermissionSyncCoordinator) SyncUsersAffectedByDepartments(deptIDs []uint, tx ...*gorm.DB) error {
	return c.SyncUsersAffectedByScope(PermissionChangeScope{DepartmentIDs: deptIDs}, tx...)
}

// ClearUser 清理单个用户最终 API 权限。
func (c *PermissionSyncCoordinator) ClearUser(userID uint, tx ...*gorm.DB) error {
	return c.syncer.ClearUser(userID, tx...)
}

// AccessibleMenuIDs 返回用户可访问菜单 ID。
func (c *PermissionSyncCoordinator) AccessibleMenuIDs(userID uint, includeParents bool, tx ...*gorm.DB) ([]uint, error) {
	return c.syncer.AccessibleMenuIDs(userID, includeParents, tx...)
}

// ReloadPolicyCache 在事务提交后刷新共享 Casbin Enforcer 的内存策略。
func (c *PermissionSyncCoordinator) ReloadPolicyCache() error {
	return c.syncer.ReloadPolicyCache()
}

// ReloadPolicyCacheWithMessage 在事务提交后刷新共享策略。
// 事务已经成功提交，刷新失败只记录告警，避免向调用方回传“操作失败但数据已落库”的假象。
func (c *PermissionSyncCoordinator) ReloadPolicyCacheWithMessage(_ string) error {
	return c.ReloadPolicyCacheWithCode(e.FAILURE)
}

// ReloadPolicyCacheWithCode 在事务提交后刷新共享策略。
// 事务已经成功提交时，刷新共享 Casbin 缓存失败只能影响后续内存态一致性，不能再让当前写请求返回失败。
func (c *PermissionSyncCoordinator) ReloadPolicyCacheWithCode(_ int) error {
	if err := c.ReloadPolicyCache(); err != nil {
		log.Logger.Warn("权限策略缓存刷新失败，已忽略以避免误报写操作失败", zap.Error(err))
	}
	return nil
}

// RunAfterCommit 执行事务逻辑并在成功提交后刷新共享策略缓存。
func (c *PermissionSyncCoordinator) RunAfterCommit(db *gorm.DB, _ string, fn func(tx *gorm.DB) error) error {
	return c.RunAfterCommitWithCode(db, e.FAILURE, fn)
}

// RunAfterCommitWithCode 执行事务逻辑并在成功提交后刷新共享策略缓存。
// 事务函数失败仍原样返回；提交后的缓存刷新失败仅告警，不再覆盖已成功提交的业务结果。
func (c *PermissionSyncCoordinator) RunAfterCommitWithCode(db *gorm.DB, code int, fn func(tx *gorm.DB) error) error {
	if err := RunPermissionTransaction(db, fn); err != nil {
		return err
	}
	return c.ReloadPolicyCacheWithCode(code)
}
