package casbinx

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/casbin/casbin/v3"
	casbinmodel "github.com/casbin/casbin/v3/model"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/pkg/redisutil"
)

const (
	// policyVersionRowID 固定指向存放全局权限版本号的单例记录。
	policyVersionRowID = 1
	// policyVersionCacheTTL 限制 Redis 中权限版本缓存的有效时长。
	policyVersionCacheTTL = 30 * time.Second
	// policyVersionDirtyTTL 限制策略正在变更的 Redis 标记的存活时间。
	policyVersionDirtyTTL = 5 * time.Minute
	// policyVersionRedisTimeout 限制权限版本单次 Redis 操作的耗时。
	policyVersionRedisTimeout = 100 * time.Millisecond
	// policyVersionRedisCooldown 是 Redis 操作失败后再次尝试前的冷却时长。
	policyVersionRedisCooldown = time.Second
)

// permissionPolicyVersion 保存数据库中的全局权限版本，供各进程判断本地策略是否过期。
type permissionPolicyVersion struct {
	ID        uint8     `gorm:"column:id;primaryKey"` // 版本记录的固定主键 1，所有实例共享同一行
	Version   uint64    `gorm:"column:version"`       // 已提交的权限策略版本
	UpdatedAt time.Time `gorm:"column:updated_at"`    // 数据库最近一次更新全局策略版本的时间。
}

// TableName 指定权限策略版本记录使用的数据库表名。
func (permissionPolicyVersion) TableName() string { return "permission_policy_versions" }

// policyVersionAccess 抽象权限判定和事务同步所需的策略版本读写操作。
type policyVersionAccess interface {
	// Current 读取当前已提交的策略版本，供执行器判断是否需要重载。
	Current(context.Context) (uint64, error)
	// LoadSnapshot 加载同一版本的权限规则，返回可用于判定的执行器及其版本号。
	LoadSnapshot(context.Context, casbinmodel.Model) (*casbin.Enforcer, uint64, error)
	// RecordLoaded 将已加载的快照版本写入共享版本缓存。
	RecordLoaded(context.Context, uint64) error
	// CacheVersion 在请求回源后回填版本，Redis 冷却期间跳过。
	CacheVersion(context.Context, uint64) error
}

// policyVersionStore 通过数据库维护权限版本，并借助 Redis 传播和缓存版本状态。
type policyVersionStore struct {
	dbProvider    func() *gorm.DB      // 取得读取已提交版本和策略快照的数据库连接。
	redisProvider func() *redis.Client // 取得用于缓存版本和待提交标记的 Redis 连接。
	cacheTTL      time.Duration        // Redis 中已提交版本的缓存时间
	dirtyTTL      time.Duration        // 写事务进行中时 Redis 变更标记的有效期
	dbReads       singleflight.Group   // 合并同一变更标记下的数据库版本查询
	redisRetryAt  atomic.Int64         // Redis 失败后允许再次尝试的时间
}

// defaultPolicyVersionStore 通过 MySQL 维护已提交的权限版本，并用 Redis 缓存版本和标记未确认的变更。
var defaultPolicyVersionStore = &policyVersionStore{
	dbProvider:    data.MysqlDB,
	redisProvider: data.RedisClient,
	cacheTTL:      policyVersionCacheTTL,
	dirtyTTL:      policyVersionDirtyTTL,
}

// CurrentPermissionVersion 返回跨实例共享的权限版本；Redis 不可用时回源数据库。
// 行级数据范围与接口权限使用同一事务版本，避免各进程缓存独立失效。
func CurrentPermissionVersion(ctx context.Context) (uint64, error) {
	return defaultPolicyVersionStore.Current(ctx)
}

// LockPermissionMutation 在关系读取前持有已有权限版本行锁，避免授权和删除使用不同的关系快照。
func LockPermissionMutation(tx *gorm.DB) error {
	var row permissionPolicyVersion
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&row, policyVersionRowID).Error
}

// AdvancePermissionVersion 在调用方事务内推进权限版本，用于不重建 Casbin 策略的部门树变更。
func AdvancePermissionVersion(tx *gorm.DB) error {
	target, err := defaultPolicyVersionStore.beginMutation(tx)
	if err != nil {
		return err
	}
	return defaultPolicyVersionStore.finishMutation(tx, target)
}

// readPolicyVersionScript 原子读取权限版本状态，存在待确认变更时优先返回其标记。
var readPolicyVersionScript = redis.NewScript(`
local dirty = redis.call('GET', KEYS[1])
if dirty then
  return {dirty, ''}
end
local version = redis.call('GET', KEYS[2])
if version then
  return {'', version}
end
return {'', ''}
`)

// recordPolicyVersionScript 缓存已提交的版本，避免旧版本覆盖新值，并清除该版本已涵盖的变更标记。
var recordPolicyVersionScript = redis.NewScript(`
local incoming = tonumber(ARGV[1])
local current = tonumber(redis.call('GET', KEYS[2]) or '0')
if incoming >= current then
  redis.call('SET', KEYS[2], ARGV[1], 'PX', ARGV[2])
end
local dirty = tonumber(redis.call('GET', KEYS[1]) or '0')
if dirty > 0 and dirty <= incoming then
  redis.call('DEL', KEYS[1])
end
return 1
`)

// reconcileDirtyPolicyVersionScript 仅在变更标记与回源前一致时写入数据库版本，避免误清并发变更。
var reconcileDirtyPolicyVersionScript = redis.NewScript(`
local dirty = redis.call('GET', KEYS[1])
if dirty == ARGV[1] then
  redis.call('SET', KEYS[2], ARGV[2], 'PX', ARGV[3])
  redis.call('DEL', KEYS[1])
  return 1
end
return 0
`)

// policyVersionKeys 返回限定在当前 MySQL 数据源的策略写入标记键和已提交版本键。
func policyVersionKeys() (dirty, version string) {
	version = redisutil.MySQLPermissionKey("casbin:policy:version")
	return version + ":dirty", version
}

// Current 读取已提交的策略版本，缓存不可用或存在待确认写入时回源数据库。
func (s *policyVersionStore) Current(ctx context.Context) (uint64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if client := s.redisProvider(); client != nil && s.shouldTryRedis() {
		redisCtx, cancel := context.WithTimeout(ctx, policyVersionRedisTimeout)
		dirtyKey, versionKey := policyVersionKeys()
		result, err := readPolicyVersionScript.Run(redisCtx, client, []string{dirtyKey, versionKey}).Slice()
		cancel()
		if err == nil && len(result) == 2 {
			s.markRedisHealthy()
			dirty, dirtyErr := parsePolicyVersion(result[0])
			version, versionErr := parsePolicyVersion(result[1])
			if dirtyErr == nil && versionErr == nil && dirty == 0 && version > 0 {
				return version, nil
			}
			if dirtyErr == nil && dirty > 0 {
				return s.currentFromDB(ctx, dirty)
			}
		} else if err != nil {
			s.markRedisFailure()
		}
	}
	return s.currentFromDB(ctx, 0)
}

// currentFromDB 合并同一待确认版本的并发回源请求，从数据库读取已提交的版本。
func (s *policyVersionStore) currentFromDB(ctx context.Context, observedDirty uint64) (uint64, error) {
	groupKey := "permission-policy-version"
	if observedDirty > 0 {
		groupKey += ":dirty:" + strconv.FormatUint(observedDirty, 10)
	}
	value, err, _ := s.dbReads.Do(groupKey, func() (any, error) {
		db := s.dbProvider()
		if db == nil {
			return uint64(0), errors.New("mysql not initialized")
		}
		row, err := s.readDBVersion(ctx, db, observedDirty)
		if err != nil {
			return uint64(0), err
		}
		if row.Version == 0 {
			return uint64(0), errors.New("permission policy version is invalid")
		}
		_ = s.CacheVersion(ctx, row.Version)
		return row.Version, nil
	})
	if err != nil {
		return 0, err
	}
	return value.(uint64), nil
}

// readDBVersion 读取数据库版本；发现待提交标记时，用共享锁等写事务完成后核对缓存。
func (s *policyVersionStore) readDBVersion(ctx context.Context, db *gorm.DB, observedDirty uint64) (permissionPolicyVersion, error) {
	var row permissionPolicyVersion
	if observedDirty == 0 {
		err := db.WithContext(ctx).First(&row, policyVersionRowID).Error
		return row, err
	}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&row, policyVersionRowID).Error; err != nil {
			return err
		}
		// SHARE 锁会等待持 UPDATE 锁的写事务提交或回滚；锁内条件清理不会误删后续写事务的 dirty。
		if client := s.redisProvider(); client != nil {
			redisCtx, cancel := context.WithTimeout(ctx, policyVersionRedisTimeout)
			dirtyKey, versionKey := policyVersionKeys()
			reconcileErr := reconcileDirtyPolicyVersionScript.Run(redisCtx, client, []string{dirtyKey, versionKey},
				strconv.FormatUint(observedDirty, 10), strconv.FormatUint(row.Version, 10), s.cacheTTL.Milliseconds()).Err()
			cancel()
			if reconcileErr != nil {
				s.markRedisFailure()
			} else {
				s.markRedisHealthy()
			}
		}
		return nil
	})
	return row, err
}

// LoadSnapshot 在同一事务内读取版本和策略规则，构建与该版本一致的执行器快照。
func (s *policyVersionStore) LoadSnapshot(ctx context.Context, m casbinmodel.Model) (*casbin.Enforcer, uint64, error) {
	db := s.dbProvider()
	if db == nil {
		return nil, 0, errors.New("mysql not initialized")
	}
	var snapshot *casbin.Enforcer
	var version uint64
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row permissionPolicyVersion
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&row, policyVersionRowID).Error; err != nil {
			return err
		}
		loaded, err := newEnforcerFromDBFunc(m, tx)
		if err != nil {
			return err
		}
		snapshot, version = loaded, row.Version
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	adapter, err := newPolicyAdapter(db)
	if err != nil {
		return nil, 0, err
	}
	snapshot.SetAdapter(adapter)
	return snapshot, version, nil
}

// RecordLoaded 将执行器已加载的快照版本发布到共享版本缓存。
func (s *policyVersionStore) RecordLoaded(ctx context.Context, version uint64) error {
	return s.recordVersion(ctx, version)
}

// CacheVersion 在 Redis 冷却期结束后，将数据库读到的版本写入缓存。
func (s *policyVersionStore) CacheVersion(ctx context.Context, version uint64) error {
	if !s.shouldTryRedis() {
		return errors.New("redis retry is cooling down")
	}
	return s.recordVersion(ctx, version)
}

// recordVersion 通过 Redis 脚本更新共享策略版本，并根据写入结果更新重试状态。
func (s *policyVersionStore) recordVersion(ctx context.Context, version uint64) error {
	client := s.redisProvider()
	if client == nil {
		return errors.New("redis not initialized")
	}
	redisCtx, cancel := context.WithTimeout(ctx, policyVersionRedisTimeout)
	defer cancel()
	dirtyKey, versionKey := policyVersionKeys()
	err := recordPolicyVersionScript.Run(redisCtx, client, []string{dirtyKey, versionKey},
		strconv.FormatUint(version, 10), s.cacheTTL.Milliseconds()).Err()
	if err != nil {
		s.markRedisFailure()
	} else {
		s.markRedisHealthy()
	}
	return err
}

// beginMutation 锁定策略版本行，计算下一版本，并尽力在 Redis 标记待提交的变更。
func (s *policyVersionStore) beginMutation(tx *gorm.DB) (uint64, error) {
	var row permissionPolicyVersion
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&row, policyVersionRowID).Error; err != nil {
		return 0, err
	}
	target := row.Version + 1
	if client := s.redisProvider(); client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), policyVersionRedisTimeout)
		dirtyKey, _ := policyVersionKeys()
		err := client.Set(ctx, dirtyKey, target, s.dirtyTTL).Err()
		cancel()
		if err != nil {
			s.markRedisFailure()
			// Redis 失败时仍允许数据库事务推进；有限 TTL 版本缓存把旧值窗口限制在明确上限。
			return target, nil
		}
		s.markRedisHealthy()
	}
	return target, nil
}

// shouldTryRedis 判断策略版本缓存的 Redis 重试期限是否已到。
func (s *policyVersionStore) shouldTryRedis() bool {
	return time.Now().UnixNano() >= s.redisRetryAt.Load()
}

// markRedisFailure 设置版本缓存的 Redis 重试时间，使后续读取在冷却期内回源。
func (s *policyVersionStore) markRedisFailure() {
	s.redisRetryAt.Store(time.Now().Add(policyVersionRedisCooldown).UnixNano())
}

// markRedisHealthy 清除 Redis 失败后的重试期限，恢复版本缓存访问。
func (s *policyVersionStore) markRedisHealthy() {
	s.redisRetryAt.Store(0)
}

// finishMutation 在策略写事务中推进版本号，并检查是否更新了唯一的版本记录。
func (s *policyVersionStore) finishMutation(tx *gorm.DB, target uint64) error {
	result := tx.Model(&permissionPolicyVersion{}).
		Where("id = ? AND version < ?", policyVersionRowID, target).
		Update("version", target)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("permission policy version advance to %d affected %d rows", target, result.RowsAffected)
	}
	return nil
}

// parsePolicyVersion 将 Redis 返回的文本或字节解析为无符号版本号，空值视为零。
func parsePolicyVersion(value any) (uint64, error) {
	if value == nil || value == "" {
		return 0, nil
	}
	switch typed := value.(type) {
	case string:
		return strconv.ParseUint(typed, 10, 64)
	case []byte:
		return strconv.ParseUint(string(typed), 10, 64)
	default:
		return 0, fmt.Errorf("unexpected permission policy version type %T", value)
	}
}
