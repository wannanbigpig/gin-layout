package access

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/data"
	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/cache"
	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/redisutil"
)

const (
	// DataScopeAll 全部数据
	DataScopeAll uint8 = 1
	// DataScopeDeptAndChildren 本部门及子级
	DataScopeDeptAndChildren uint8 = 2
	// DataScopeDept 本部门
	DataScopeDept uint8 = 3
	// DataScopeSelf 仅本人
	DataScopeSelf uint8 = 4
	// DataScopeCustom 自定义部门
	DataScopeCustom uint8 = 5

	// dataScopeCachePrefix 是按管理员 ID 存储数据范围缓存时使用的键前缀。
	dataScopeCachePrefix = "data_scope:"
	// dataScopeCacheTTL 限定已计算的数据范围在缓存中的保留时长。
	dataScopeCacheTTL = 10 * time.Minute
)

// DataScopeInput 数据权限过滤输入。
// 不依赖 *gin.Context，controller 从 AuthPrincipal 转换，worker/cron 从 payload 传入。
type DataScopeInput struct {
	UID          uint // 当前登录管理员 ID
	IsSuperAdmin bool // 超级管理员可访问全部数据
}

// DataScopeSnapshot 数据权限快照，用于异步导出等脱离 HTTP 上下文的场景。
type DataScopeSnapshot struct {
	ScopeAll bool   `json:"scope_all"` // true 表示可访问全部数据
	DeptIDs  []uint `json:"dept_ids"`  // 各有效角色授予的部门 ID 并集
	OwnerUID uint   `json:"owner_uid"` // 按本人授权时允许访问的记录所有者 ID
	DeptCol  string `json:"dept_col"`  // 业务表中表示所属部门的列名
	OwnerCol string `json:"owner_col"` // 业务表中表示记录所有者的列名
}

// DataScopeFilter 负责构建行级数据权限过滤条件。
// 当前数据权限由业务 service 显式接入；系统管理、日志、文件、任务等治理模块不默认套用。
type DataScopeFilter struct {
	store *cache.Cache // 该过滤器读取和失效数据范围时使用的缓存
}

var (
	// dataScopeSingleflightGroup 按用户 ID 和权限版本合并缓存未命中时的数据权限计算。
	dataScopeSingleflightGroup singleflight.Group
	// computeScopeForSingleflight 在合并同一用户的并发回源请求时计算其数据范围。
	computeScopeForSingleflight = func(f *DataScopeFilter, ctx context.Context, uid uint) (*scopeResult, error) {
		return f.computeScope(ctx, uid)
	}
	// currentDataScopeCacheVersion 读取数据权限缓存使用的权限版本，回源后再次核对以识别并发授权变更。
	currentDataScopeCacheVersion = casbinx.CurrentPermissionVersion
	// currentDataScopeMysqlRevision 读取 MySQL 连接代际，避免切换数据库后命中旧库的数据范围。
	currentDataScopeMysqlRevision = data.MysqlConnectionRevision
	// dataScopeStore 为各入口提供同一份业务缓存。
	dataScopeStore = cache.Default
)

// NewDataScopeFilter 创建数据权限过滤器。
func NewDataScopeFilter() *DataScopeFilter {
	return &DataScopeFilter{}
}

// cacheStore 返回数据范围使用的缓存实例，未注入时使用进程默认缓存。
func (f *DataScopeFilter) cacheStore() *cache.Cache {
	if f.store != nil {
		return f.store
	}
	return dataScopeStore()
}

// Build 构建行级过滤条件。
// 返回的 cond 可直接拼入 QueryBuilder 或 GORM Where。
// deptCol/ownerCol 为业务表的部门列名和创建者列名。
// 超管短路：返回空条件（不加行级限制）。
// 拿不到 scope 时返回恒假条件 1=0。
func (f *DataScopeFilter) Build(ctx context.Context, input DataScopeInput, deptCol, ownerCol string) (string, []any) {
	if input.IsSuperAdmin {
		return "", nil
	}

	result, err := f.resolveScope(ctx, input.UID)
	if err != nil {
		log.Error("DataScopeFilter: resolve scope failed, denying access",
			zap.Uint("uid", input.UID),
			zap.Error(err))
		return "1=0", nil
	}
	return result.forOperation(ctx, input.UID).condition(deptCol, ownerCol)
}

// condition 将可访问的部门和属主范围转换为查询条件和绑定参数。
func (result *scopeResult) condition(deptCol, ownerCol string) (string, []any) {
	cond, args := buildScopeCondition(scopeConditionInput{
		ScopeAll:    result.ScopeAll,
		DeptIDs:     result.DeptIDs,
		OwnerUID:    result.OwnerUID,
		HasDeptIDs:  result.HasDeptIDs,
		HasOwnerUID: result.HasOwnerUID,
		DeptCol:     deptCol,
		OwnerCol:    ownerCol,
	})
	if result.ScopeAll || result.HasOwnerUID || len(result.OwnDeptIDs) == 0 {
		return cond, args
	}
	owned := fmt.Sprintf("(%s IN (?) AND %s = ?)", deptCol, ownerCol)
	if !result.HasDeptIDs {
		return owned, []any{result.OwnDeptIDs, result.OwnerUID}
	}
	return "(" + cond + " OR " + owned + ")", append(args, result.OwnDeptIDs, result.OwnerUID)
}

// ResolveDepartmentScope 返回用户合并后的部门数据范围。
// ScopeAll 为 true 时 DeptIDs 无需参与判断；解析失败时由调用方按 fail-closed 处理。
func (f *DataScopeFilter) ResolveDepartmentScope(ctx context.Context, input DataScopeInput) (bool, []uint, error) {
	if input.IsSuperAdmin {
		return true, nil, nil
	}

	result, err := f.resolveScope(ctx, input.UID)
	if err != nil {
		return false, nil, err
	}
	result = result.forOperation(ctx, input.UID)
	return result.ScopeAll, append([]uint(nil), result.DeptIDs...), nil
}

// resolveScope 按权限版本读取或计算用户的数据范围，遇到并发版本变更时重新取值。
func (f *DataScopeFilter) resolveScope(ctx context.Context, uid uint) (*scopeResult, error) {
	// 权限变更可能与当前回源并发；版本变化时最多重试一次，
	// 避免把变更前的计算结果写回并继续用于当前请求。
	store := f.cacheStore()
	for attempt := 0; attempt < 2; attempt++ {
		key := dataScopeCacheKey(store, uid)
		version, err := currentDataScopeCacheVersion(ctx)
		if err != nil {
			return nil, fmt.Errorf("read data scope version: %w", err)
		}
		if err := checkRequestPermissionVersion(ctx, version); err != nil {
			return nil, err
		}
		result, cacheErr := getScopeFromCache(ctx, store, key, version)
		if cacheErr != nil {
			cacheKey := fmt.Sprintf("%s:%d", key, version)
			v, sfErr, _ := dataScopeSingleflightGroup.Do(cacheKey, func() (interface{}, error) {
				return computeScopeForSingleflight(f, ctx, uid)
			})
			if sfErr != nil {
				return nil, fmt.Errorf("compute data scope for uid %d: %w", uid, sfErr)
			}
			computed, ok := v.(*scopeResult)
			if !ok || computed == nil {
				return nil, fmt.Errorf("invalid data scope result for uid %d", uid)
			}
			result = computed
		}
		if result == nil {
			return nil, fmt.Errorf("empty data scope result for uid %d", uid)
		}
		currentVersion, err := currentDataScopeCacheVersion(ctx)
		if err != nil {
			return nil, fmt.Errorf("recheck data scope version: %w", err)
		}
		if currentVersion != version || dataScopeCacheKey(store, uid) != key {
			continue
		}
		if cacheErr != nil {
			setScopeToCache(ctx, store, key, result, version)
			// 写入期间可能提交撤权；旧版本缓存即使晚到也不能用于本次请求。
			currentVersion, err = currentDataScopeCacheVersion(ctx)
			if err != nil {
				return nil, fmt.Errorf("recheck data scope version after cache write: %w", err)
			}
			if currentVersion != version || dataScopeCacheKey(store, uid) != key {
				continue
			}
		}
		return result, nil
	}

	return nil, fmt.Errorf("data scope changed repeatedly for uid %d", uid)
}

// BuildFromSnapshot 从快照构建过滤条件，用于异步导出等脱离 HTTP 上下文的场景。
func (f *DataScopeFilter) BuildFromSnapshot(snapshot DataScopeSnapshot) (string, []any) {
	return buildScopeCondition(scopeConditionInput{
		ScopeAll:    snapshot.ScopeAll,
		DeptIDs:     snapshot.DeptIDs,
		OwnerUID:    snapshot.OwnerUID,
		HasDeptIDs:  len(snapshot.DeptIDs) > 0,
		HasOwnerUID: snapshot.OwnerUID > 0,
		DeptCol:     snapshot.DeptCol,
		OwnerCol:    snapshot.OwnerCol,
	})
}

// scopeConditionInput 描述数据范围及其使用的列，用于拼装部门和所有者查询条件。
type scopeConditionInput struct {
	ScopeAll    bool   // true 表示可访问全部数据
	DeptIDs     []uint // 各有效角色授予的部门 ID 并集
	OwnerUID    uint   // 按本人授权时允许访问的记录所有者 ID
	HasDeptIDs  bool   // 是否启用部门范围条件
	HasOwnerUID bool   // 是否启用本人数据条件
	DeptCol     string // 业务表中表示所属部门的列名
	OwnerCol    string // 业务表中表示记录所有者的列名
}

// buildScopeCondition 将部门和所有者范围组合为 SQL 条件及参数，无可见范围时拒绝匹配。
func buildScopeCondition(input scopeConditionInput) (string, []any) {
	if input.ScopeAll {
		return "", nil
	}

	if !input.HasDeptIDs && !input.HasOwnerUID {
		return "1=0", nil
	}

	if input.HasOwnerUID && !input.HasDeptIDs {
		return fmt.Sprintf("%s = ?", input.OwnerCol), []any{input.OwnerUID}
	}

	if input.HasDeptIDs && !input.HasOwnerUID {
		return fmt.Sprintf("%s IN (?)", input.DeptCol), []any{input.DeptIDs}
	}

	return fmt.Sprintf("(%s IN (?) OR %s = ?)", input.DeptCol, input.OwnerCol), []any{input.DeptIDs, input.OwnerUID}
}

// scopeResult 内部计算结果。
type scopeResult struct {
	Positions   map[string]*positionOperationScope `json:"position_operations,omitempty"` // 按 HTTP 方法和路由区分的岗位授权范围
	OwnDeptIDs  []uint                             `json:"own_dept_ids,omitempty"`        // 仅可访问本人记录的任职部门 ID
	ScopeAll    bool                               `json:"scope_all"`                     // true 表示可访问全部数据
	DeptIDs     []uint                             `json:"dept_ids"`                      // 各有效角色授予的部门 ID 并集
	OwnerUID    uint                               `json:"owner_uid"`                     // 按本人授权时允许访问的记录所有者 ID
	HasDeptIDs  bool                               `json:"has_dept_ids"`                  // 是否启用部门范围条件
	HasOwnerUID bool                               `json:"has_owner_uid"`                 // 是否启用本人数据条件
}

// computeScope 从数据库计算用户的数据权限范围。
func (f *DataScopeFilter) computeScope(ctx context.Context, uid uint) (*scopeResult, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	return computeUserScope(db.WithContext(ctx), uid)
}

// computeUserScope 用调用方的连接读取全部授权关系。权限写事务持有版本锁时，另开连接重取该锁会阻塞当前事务。
func computeUserScope(db *gorm.DB, uid uint) (*scopeResult, error) {
	enabledRoleIDs, deptIDs, err := legacyRolesAndDepartments(db, uid)
	if err != nil {
		return nil, err
	}
	legacy := &scopeResult{}
	if len(enabledRoleIDs) > 0 {
		var roles []*model.Role
		if err := db.Where("id IN ?", enabledRoleIDs).Select("id", "data_scope").Find(&roles).Error; err != nil {
			return nil, err
		}
		legacy, err = legacyScope(db, uid, roles, deptIDs)
		if err != nil {
			return nil, err
		}
	}
	legacy.Positions, err = positionOperationScopes(db, uid, enabledRoleIDs)
	return legacy, err
}

// legacyScope 合并管理员的直接角色和部门角色对应的数据范围。
func legacyScope(db *gorm.DB, uid uint, roles []*model.Role, deptIDs []uint) (*scopeResult, error) {
	// 按原有角色的数据范围分组计算
	result := &scopeResult{
		OwnerUID: uid, // 默认设置，仅在 scope=4 时使用
	}

	scopeDeptIDs := make(map[uint8][]uint)
	for _, role := range roles {
		scopeDeptIDs[role.DataScope] = append(scopeDeptIDs[role.DataScope], role.ID)
	}

	// 任一角色为全部数据，直接放行
	if _, ok := scopeDeptIDs[DataScopeAll]; ok {
		result.ScopeAll = true
		return result, nil
	}

	// 收集部门 ID
	var mergedDeptIDs []uint
	hasDeptScope := false
	hasSelfScope := false

	// 本部门及子级
	if roleIDs, ok := scopeDeptIDs[DataScopeDeptAndChildren]; ok && len(roleIDs) > 0 {
		hasDeptScope = true
		subDeptIDs, err := collectDeptAndChildrenFromDB(db, deptIDs)
		if err != nil {
			return nil, fmt.Errorf("collect dept children: %w", err)
		}
		mergedDeptIDs = append(mergedDeptIDs, subDeptIDs...)
	}

	// 本部门
	if roleIDs, ok := scopeDeptIDs[DataScopeDept]; ok && len(roleIDs) > 0 {
		hasDeptScope = true
		mergedDeptIDs = append(mergedDeptIDs, deptIDs...)
	}

	// 自定义部门
	if roleIDs, ok := scopeDeptIDs[DataScopeCustom]; ok && len(roleIDs) > 0 {
		hasDeptScope = true
		custom := model.NewRoleDataScopeDept()
		custom.SetDB(db)
		customDeptIDs, err := custom.DeptIdsByRoleIds(roleIDs)
		if err != nil {
			return nil, fmt.Errorf("query custom dept scope: %w", err)
		}
		mergedDeptIDs = append(mergedDeptIDs, customDeptIDs...)
	}

	// 仅本人
	if _, ok := scopeDeptIDs[DataScopeSelf]; ok {
		hasSelfScope = true
	}

	if hasDeptScope && len(mergedDeptIDs) > 0 {
		result.DeptIDs = UniqueUintSlice(mergedDeptIDs)
		result.HasDeptIDs = true
	}

	if hasSelfScope {
		result.HasOwnerUID = true
	}

	return result, nil
}

// collectDeptAndChildrenFromDB 从指定部门开始逐层查询子部门，返回包含起点的去重部门 ID。
func collectDeptAndChildrenFromDB(db *gorm.DB, deptIDs []uint) ([]uint, error) {
	roots := UniqueUintSlice(deptIDs)
	if len(roots) == 0 {
		return nil, nil
	}

	allIDs := make([]uint, 0, len(roots))
	seen := make(map[uint]struct{}, len(roots))
	frontier := make([]uint, 0, len(roots))
	for _, id := range roots {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		allIDs = append(allIDs, id)
		frontier = append(frontier, id)
	}

	for len(frontier) > 0 {
		var children []uint
		if err := db.Model(&model.Department{}).Where("pid IN ?", frontier).Pluck("id", &children).Error; err != nil {
			return nil, err
		}

		next := make([]uint, 0, len(children))
		for _, childID := range UniqueUintSlice(children) {
			if childID == 0 {
				continue
			}
			if _, ok := seen[childID]; ok {
				continue
			}
			seen[childID] = struct{}{}
			allIDs = append(allIDs, childID)
			next = append(next, childID)
		}
		frontier = next
	}

	return allIDs, nil
}

// cacheEntry 缓存条目。
type cacheEntry struct {
	IncludesPositionScopes bool         `json:"includes_position_scopes,omitempty"` // 标记快照已纳入岗位授权，供读取时识别旧格式
	Result                 *scopeResult `json:"result"`                             // 与权限版本一同缓存的行级数据范围
	Version                uint64       `json:"version"`                            // 计算这份数据范围时读取的权限版本
	CachedAt               time.Time    `json:"cached_at"`                          // 缓存写入时间
}

// dataScopeCacheKey 按 MySQL 数据源区分数据范围。本机缓存还使用进程内连接代际，Redis 键供同库实例共享。
func dataScopeCacheKey(store *cache.Cache, uid uint) string {
	key := redisutil.MySQLPermissionKey(fmt.Sprintf("%s%d", dataScopeCachePrefix, uid))
	if store.IsMemory() {
		key += fmt.Sprintf(":mysql:%d", currentDataScopeMysqlRevision())
	}
	return key
}

// getScopeFromCache 读取此用户在指定权限版本的范围。
func getScopeFromCache(ctx context.Context, store *cache.Cache, key string, version uint64) (*scopeResult, error) {
	val, found, err := store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("cache miss")
	}

	var entry cacheEntry
	if err := json.Unmarshal(val, &entry); err != nil {
		return nil, err
	}
	if entry.Version == 0 || entry.Version != version || entry.Result == nil {
		return nil, fmt.Errorf("stale cache version")
	}
	// 滚动升级期间，旧实例即使使用同一策略版本，写入的并集也无法区分岗位操作。
	if ctx.Value(permissionOperationKey{}) != nil && !entry.IncludesPositionScopes {
		return nil, fmt.Errorf("data scope entry missing position grants")
	}
	return entry.Result, nil
}

// setScopeToCache 只回填查询开始时的键，切库时不能把旧快照写进新库的缓存。
func setScopeToCache(ctx context.Context, store *cache.Cache, key string, result *scopeResult, version uint64) {
	entry := cacheEntry{
		IncludesPositionScopes: true,
		Result:                 result,
		Version:                version,
		CachedAt:               time.Now(),
	}
	data, err := json.Marshal(entry)
	if err != nil {
		log.Error("DataScopeFilter: marshal cache entry failed", zap.String("cache_key", key), zap.Error(err))
		return
	}

	jitter := time.Duration(rand.Intn(30)) * time.Second
	ttl := dataScopeCacheTTL + jitter
	if err := store.Set(ctx, key, data, ttl); err != nil {
		log.Error("DataScopeFilter: set cache failed", zap.String("cache_key", key), zap.Error(err))
	}
}

// InvalidateCache 使指定用户的数据权限缓存失效。
// 应在以下场景调用：角色 data_scope/自定义部门、用户部门、用户角色、部门角色、任岗及岗位角色、部门树结构变化。
// 权限变更事务必须已推进共享版本；删除只是清理，版本复核才是并发失效边界。
func (f *DataScopeFilter) InvalidateCache(ctx context.Context, uids ...uint) {
	uids = UniqueUintSlice(uids)

	if len(uids) == 0 {
		return
	}

	store := f.cacheStore()
	keys := make([]string, 0, len(uids))
	for _, uid := range uids {
		keys = append(keys, dataScopeCacheKey(store, uid))
	}

	if err := store.Delete(ctx, keys...); err != nil {
		log.Error("DataScopeFilter: invalidate cache failed", zap.Uints("uids", uids), zap.Error(err))
	}
}

// InvalidateAllCache 使所有用户的数据权限缓存失效。
// 部门树结构变化会影响多个祖先部门的子级范围，该场景优先保证正确性。
func (f *DataScopeFilter) InvalidateAllCache(ctx context.Context) {
	if err := f.cacheStore().DeletePrefix(ctx, redisutil.MySQLPermissionKey(dataScopeCachePrefix)); err != nil {
		log.Error("DataScopeFilter: invalidate all cache entries failed", zap.Error(err))
	}
}
