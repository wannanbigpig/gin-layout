package access

import (
	"context"
	"gorm.io/gorm"

	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/model"
)

// UserPermissionSyncService 负责把数据库关系展开为用户最终接口权限。
type UserPermissionSyncService struct {
	// reloadPolicyFn 刷新 Casbin 内存策略缓存。
	reloadPolicyFn func() error
}

// UserPermissionSyncServiceDeps 描述 UserPermissionSyncService 可注入依赖。
type UserPermissionSyncServiceDeps struct {
	// ReloadPolicy 自定义策略刷新实现（测试场景常用）。
	ReloadPolicy func() error
}

// NewUserPermissionSyncService 创建用户权限同步服务实例。
func NewUserPermissionSyncService() *UserPermissionSyncService {
	return NewUserPermissionSyncServiceWithDeps(UserPermissionSyncServiceDeps{})
}

// NewUserPermissionSyncServiceWithDeps 创建带依赖注入的用户权限同步服务实例。
func NewUserPermissionSyncServiceWithDeps(deps UserPermissionSyncServiceDeps) *UserPermissionSyncService {
	s := &UserPermissionSyncService{
		reloadPolicyFn: deps.ReloadPolicy,
	}
	if s.reloadPolicyFn == nil {
		s.reloadPolicyFn = casbinx.ReloadPolicy
	}
	return s
}

// ReloadPolicyCache 刷新共享 Casbin Enforcer 策略缓存。
func (s *UserPermissionSyncService) ReloadPolicyCache() error {
	return s.reloadPolicyFn()
}

// assignmentReconciler 在同步受影响账号时释放已失去办理资格的工单。
var assignmentReconciler func(context.Context, *gorm.DB, []uint) error

// RegisterAssignmentReconciler 由工单模块在包初始化时注册，保持权限服务独立于业务包。
func RegisterAssignmentReconciler(reconcile func(context.Context, *gorm.DB, []uint) error) {
	assignmentReconciler = reconcile
}

// SyncUser 重建单个用户的最终接口权限并同步到 Casbin。
func (s *UserPermissionSyncService) SyncUser(userID uint, tx ...*gorm.DB) error {
	return s.withSyncTransaction([]uint{userID}, tx, func(execTx *gorm.DB) error { return s.syncUserWithTx(userID, execTx) })
}

// SyncUsers 重建多个用户的最终接口权限并同步到 Casbin。
func (s *UserPermissionSyncService) SyncUsers(userIDs []uint, tx ...*gorm.DB) error {
	if len(UniqueUintSlice(userIDs)) == 0 {
		return nil
	}
	return s.withSyncTransaction(userIDs, tx, func(execTx *gorm.DB) error {
		enforcer, err := getPolicyEnforcer()
		if err != nil {
			return err
		}
		return s.batchSyncUsersWithEnforcer(userIDs, enforcer, execTx)
	})
}

// SyncAllUsers 重建全部用户的最终接口权限并同步到 Casbin。
func (s *UserPermissionSyncService) SyncAllUsers(tx ...*gorm.DB) error {
	return s.withSyncTransaction(nil, tx, func(execTx *gorm.DB) error {
		userModel := model.NewAdminUsers()
		userModel.SetDB(execTx)
		userIDs, err := userModel.AllIds()
		if err != nil {
			return err
		}
		enforcer, err := getPolicyEnforcer()
		if err != nil {
			return err
		}
		return s.batchSyncUsersWithEnforcer(userIDs, enforcer, execTx)
	})
}

// ClearUser 清理单个用户在 Casbin 中的最终接口权限。
func (s *UserPermissionSyncService) ClearUser(userID uint, tx ...*gorm.DB) error {
	return s.withSyncTransaction([]uint{userID}, tx, func(execTx *gorm.DB) error {
		enforcer, err := getPolicyEnforcer()
		if err != nil {
			return err
		}
		return enforcer.SetDB(execTx).EditPolicyPermissions(s.UserKey(userID), nil)
	})
}

// AccessibleMenuIDs 返回用户可访问的菜单 ID 列表。
// 当 includeParents 为 true 时，会补齐菜单树展示所需的父级目录。
func (s *UserPermissionSyncService) AccessibleMenuIDs(userID uint, includeParents bool, tx ...*gorm.DB) ([]uint, error) {
	roleIDs, err := s.EffectiveRoleIDs(userID, tx...)
	if err != nil {
		return nil, err
	}

	menuIDs, err := s.RoleMenuIDs(roleIDs, tx...)
	if err != nil {
		return nil, err
	}

	if includeParents {
		return s.expandMenuIDsWithParents(menuIDs, tx...)
	}
	return menuIDs, nil
}

// withSyncTransaction 使用现有事务或新事务执行权限同步，确保写入原子性。
// 如果有现有事务则复用，否则创建新事务并在完成后刷新 Casbin 策略。
func (s *UserPermissionSyncService) withSyncTransaction(userIDs []uint, tx []*gorm.DB, fn func(execTx *gorm.DB) error) error {
	sync := func(db *gorm.DB) error {
		if err := fn(db); err != nil {
			return err
		}
		if assignmentReconciler != nil {
			return assignmentReconciler(db.Statement.Context, db, userIDs)
		}
		return nil
	}
	if existingTx := FirstTx(tx); existingTx != nil {
		return sync(existingTx)
	}
	db, err := model.NewAdminUsers().GetDB()
	if err != nil {
		return err
	}
	if err := runWithPermissionCallbacks(db, sync); err != nil {
		return err
	}
	return s.ReloadPolicyCache()
}

// forEachUser 遍历用户 ID 列表并执行回调函数，遇到错误立即返回。
func (s *UserPermissionSyncService) forEachUser(userIDs []uint, fn func(userID uint) error) error {
	uniqueIDs := UniqueUintSlice(userIDs)
	if len(uniqueIDs) == 0 {
		return nil
	}
	for _, userID := range uniqueIDs {
		if err := fn(userID); err != nil {
			return err
		}
	}
	return nil
}

// batchSyncUsersWithEnforcer 批量同步多个用户的权限，使用同一个enforcer减少重复获取
// batchSyncUsersWithEnforcer 批量同步多个用户的权限到 Casbin，使用同一个 enforcer 减少重复开销。
// 参数：
//   - userIDs: 用户 ID 列表
//   - enforcer: Casbin Enforcer 实例
//   - tx: 事务实例
func (s *UserPermissionSyncService) batchSyncUsersWithEnforcer(userIDs []uint, enforcer *casbinx.CasbinEnforcer, tx *gorm.DB) error {
	uniqueIDs := UniqueUintSlice(userIDs)
	if len(uniqueIDs) == 0 {
		return nil
	}

	// 收集所有用户的权限策略
	policiesByUser, err := s.collectPoliciesForUsers(uniqueIDs, tx)
	if err != nil {
		return err
	}

	// 构建 subject -> policies 映射
	subjectPolicies := make(map[string][][]string, len(uniqueIDs))
	for _, userID := range uniqueIDs {
		subjectPolicies[s.UserKey(userID)] = policiesByUser[userID]
	}

	// 经 SetDB(tx) 走一次性 wrapper，避免在全局单例 enforcer 上累积/并发写事务级缓存。
	return enforcer.SetDB(tx).EditPolicyPermissionsBatch(subjectPolicies)
}

// syncUserWithTx 在指定事务内同步单个用户的最终接口权限到 Casbin。
func (s *UserPermissionSyncService) syncUserWithTx(userID uint, tx *gorm.DB) error {
	enforcer, err := getPolicyEnforcer()
	if err != nil {
		return err
	}

	// 收集用户的所有权限策略
	policies, err := s.collectUserPolicies(userID, tx)
	if err != nil {
		return err
	}

	return enforcer.SetDB(tx).EditPolicyPermissions(s.UserKey(userID), policies)
}

// UniqueUintSlice 对 uint 切片去重并保留首次出现顺序。
func UniqueUintSlice(values []uint) []uint {
	if len(values) == 0 {
		return nil
	}
	set := make(map[uint]struct{}, len(values))
	result := make([]uint, 0, len(values))
	for _, value := range values {
		if _, ok := set[value]; ok {
			continue
		}
		set[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
