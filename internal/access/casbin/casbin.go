package casbinx

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/casbin/casbin/v3"
	"github.com/casbin/casbin/v3/model"
	_ "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// CasbinEnforcer 封装共享 Enforcer 与事务态 Enforcer 的切换逻辑。
type CasbinEnforcer struct {
	*casbin.Enforcer                     // 用于当前策略判定或变更的 Casbin 执行器。
	errInit          error               // 最近一次初始化执行器返回的错误。
	model            model.Model         // 从 rbac_model.conf 加载的模型，构建策略快照和事务内执行器时复用
	tx               *gorm.DB            // 策略变更所用的事务连接；共享执行器上为 nil。
	policyState      *sharedPolicyState  // 本进程的策略读写锁、已加载版本和重载结果，事务包装器共享该状态
	versionStore     policyVersionAccess // 读取已提交的策略版本和对应快照，鉴权前据此判断是否需要重载
	// txEnforcerCache 缓存同一事务内构建的 Enforcer，避免重复创建。
	txEnforcerCache map[*gorm.DB]*casbin.Enforcer
}

// sharedPolicyState 在策略重新加载期间保护内存快照。
// 最新一次加载失败后拒绝继续使用旧快照，避免过期的允许规则继续授权。
type sharedPolicyState struct {
	mu                sync.RWMutex // 保护执行器策略的读写、已加载版本和最近一次重载结果。
	reloadErr         error        // 最近一次重载失败的原因；重载成功前拒绝继续使用旧策略
	lastReloadAttempt time.Time    // 最近一次尝试重载策略的时间，用于计算失败后的冷却期。
	loadedVersion     uint64       // 当前内存执行器已加载的数据库策略版本
}

var (
	// casbinManager 保存当前进程共享的 Casbin 执行器及其策略加载状态。
	casbinManager = &CasbinEnforcer{}
	// managerMu 保护共享执行器的初始化、替换和读取。
	managerMu sync.RWMutex
)

// InitEnforcer 初始化 Casbin Enforcer（仅执行一次）
func InitEnforcer() error {
	managerMu.Lock()
	defer managerMu.Unlock()
	if casbinManager.Enforcer != nil {
		return casbinManager.errInit
	}
	return initEnforcerLocked()
}

// GetEnforcer 返回已初始化的 Enforcer 实例
func GetEnforcer() (*CasbinEnforcer, error) {
	managerMu.RLock()
	initialized := casbinManager.Enforcer != nil
	managerMu.RUnlock()
	if !initialized {
		if err := InitEnforcer(); err != nil {
			return nil, err
		}
	}
	managerMu.RLock()
	defer managerMu.RUnlock()
	if casbinManager.Enforcer == nil {
		return nil, errors.New("casbin enforcer not initialized")
	}
	return casbinManager, nil
}

// ReloadPolicy 重新加载策略
func ReloadPolicy() error {
	// 调用方在权限事务提交后刷新；本机加载失败也必须通知其他副本。
	defer notifyPolicyChanged()
	enforcer, err := GetEnforcer()
	if err != nil {
		return err
	}
	return enforcer.reloadPolicy()
}

// reloadPolicy 串行重载本实例的权限策略并记录最近一次尝试的结果。
func (e *CasbinEnforcer) reloadPolicy() error {
	if e.policyState == nil {
		e.policyState = &sharedPolicyState{}
	}
	e.policyState.mu.Lock()
	defer e.policyState.mu.Unlock()

	err := e.reloadPolicyLocked()
	if err == nil && e.versionStore != nil {
		// 提交后和后台刷新都应尝试发布最新版本，即使本机读请求仍在冷却。
		_ = e.versionStore.RecordLoaded(context.Background(), e.policyState.loadedVersion)
	}
	e.policyState.reloadErr = err
	e.policyState.lastReloadAttempt = time.Now()
	return err
}

// reloadPolicyLocked 在持有策略状态锁时加载策略；启用版本存储时，一并替换执行器并记录快照版本。
func (e *CasbinEnforcer) reloadPolicyLocked() error {
	if e.versionStore == nil {
		return e.Enforcer.LoadPolicy()
	}
	snapshot, version, err := e.versionStore.LoadSnapshot(context.Background(), e.model)
	if err != nil {
		return err
	}
	managerMu.Lock()
	e.Enforcer = snapshot
	managerMu.Unlock()
	e.policyState.loadedVersion = version
	return nil
}

// Enforce 串行化策略读取与重载；最新一次重载失败时按 fail-closed 拒绝请求。
func (e *CasbinEnforcer) Enforce(rvals ...interface{}) (bool, error) {
	return e.EnforceContext(context.Background(), rvals...)
}

// EnforceContext 在请求上下文内校验版本并执行权限判断。
func (e *CasbinEnforcer) EnforceContext(ctx context.Context, rvals ...interface{}) (bool, error) {
	allowed, _, err := e.EnforceContextVersion(ctx, rvals...)
	return allowed, err
}

// EnforceContextVersion 返回判定所用快照的版本，业务数据范围可据此防止撤权后沿用旧操作许可。
func (e *CasbinEnforcer) EnforceContextVersion(ctx context.Context, rvals ...interface{}) (bool, uint64, error) {
	if e.policyState == nil {
		allowed, err := e.Enforcer.Enforce(rvals...)
		return allowed, 0, err
	}
	// 即使错过订阅通知，也要在鉴权前追上已提交的版本，避免撤销的授权继续生效。
	if e.versionStore != nil {
		requiredVersion, err := e.versionStore.Current(ctx)
		if err != nil {
			return false, 0, fmt.Errorf("load permission policy version: %w", err)
		}
		if err := e.ensurePolicyVersion(requiredVersion); err != nil {
			return false, 0, err
		}
	} else if err := e.retryFailedReload(); err != nil {
		return false, 0, err
	}
	e.policyState.mu.RLock()
	defer e.policyState.mu.RUnlock()
	if e.policyState.reloadErr != nil {
		return false, 0, fmt.Errorf("casbin policy unavailable after reload failure: %w", e.policyState.reloadErr)
	}
	allowed, err := e.Enforcer.Enforce(rvals...)
	return allowed, e.policyState.loadedVersion, err
}

// ensurePolicyVersion 确保本实例的策略版本至少达到指定版本，重载失败后的冷却期间直接返回错误。
func (e *CasbinEnforcer) ensurePolicyVersion(requiredVersion uint64) error {
	e.policyState.mu.Lock()
	defer e.policyState.mu.Unlock()
	if e.policyState.reloadErr == nil && e.policyState.loadedVersion >= requiredVersion {
		return nil
	}
	if e.policyState.reloadErr != nil && time.Since(e.policyState.lastReloadAttempt) < time.Second {
		return fmt.Errorf("casbin policy unavailable after reload failure: %w", e.policyState.reloadErr)
	}
	err := e.reloadPolicyLocked()
	e.policyState.reloadErr = err
	e.policyState.lastReloadAttempt = time.Now()
	if err != nil {
		return fmt.Errorf("reload casbin policy version %d: %w", requiredVersion, err)
	}
	if e.policyState.loadedVersion < requiredVersion {
		err = fmt.Errorf("loaded permission policy version %d is behind required version %d", e.policyState.loadedVersion, requiredVersion)
		e.policyState.reloadErr = err
		return err
	}
	_ = e.versionStore.CacheVersion(context.Background(), e.policyState.loadedVersion)
	return nil
}

// retryFailedReload 在重载失败且冷却期结束后重试，并将结果保留在策略状态中。
func (e *CasbinEnforcer) retryFailedReload() error {
	e.policyState.mu.RLock()
	retry := e.policyState.reloadErr != nil && time.Since(e.policyState.lastReloadAttempt) >= time.Second
	e.policyState.mu.RUnlock()
	if !retry {
		return nil
	}
	e.policyState.mu.Lock()
	defer e.policyState.mu.Unlock()
	if e.policyState.reloadErr != nil && time.Since(e.policyState.lastReloadAttempt) >= time.Second {
		e.policyState.reloadErr = e.Enforcer.LoadPolicy()
		e.policyState.lastReloadAttempt = time.Now()
	}
	return nil
}

// SetDB 返回一个绑定到指定事务的新 CasbinEnforcer。
func (e *CasbinEnforcer) SetDB(tx *gorm.DB) *CasbinEnforcer {
	// 事务写入不能等待重载持有的 policyState 锁：重载可能正在等待该事务的版本行锁。
	managerMu.RLock()
	defer managerMu.RUnlock()
	return &CasbinEnforcer{
		Enforcer:     e.Enforcer,
		errInit:      e.errInit,
		model:        e.model,
		tx:           tx,
		policyState:  e.policyState,
		versionStore: e.versionStore,
	}
}
