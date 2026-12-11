package middleware

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/jobs"
	"github.com/wannanbigpig/gin-layout/internal/model"
	perrors "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	audit "github.com/wannanbigpig/gin-layout/internal/service/audit"
)

const (
	// auditEnqueueTimeout 审计日志入队操作的等待上限。
	auditEnqueueTimeout = 2 * time.Second
	// auditSyncPersistTimeout 同步兜底写入审计日志的等待上限。
	auditSyncPersistTimeout = 2 * time.Second
	// auditStatsPersistTimeout 审计统计写入的等待上限。
	auditStatsPersistTimeout = 250 * time.Millisecond
	// defaultAuditSampleGetKeepEvery 普通 GET 审计默认每多少次请求保留一条样本。
	defaultAuditSampleGetKeepEvery = 10
	// defaultAuditSampleSlowKeepThresholdMs 达到此耗时的慢请求保留审计记录，单位为毫秒。
	defaultAuditSampleSlowKeepThresholdMs = 1000
	// auditStorageRetryCooldown 是存储不可用后的熔断冷却期：冷却期内短路，过后放行一次探测，
	// 避免 DB 短暂故障被永久判定为不可用（探测成功即复位，失败则重新计时）。
	auditStorageRetryCooldown = 30 * time.Second
)

var (
	// queueUnavailableLogged 标记本轮发布器不可用的告警是否已发出，成功入队后复位。
	queueUnavailableLogged atomic.Bool
	// auditOverflowLogged 限制审计缓冲溢出且无法同步落库时的重复告警。
	auditOverflowLogged atomic.Bool
	// auditOverflowDropped 累计因缓冲已满且无法同步落库而丢弃的快照数，存储恢复后汇报并清零。
	auditOverflowDropped atomic.Uint64
	// storageUnavailable 标记审计日志落库故障，冷却期间暂停写入尝试。
	storageUnavailable atomic.Bool
	// storageRecoveryProbe 确保冷却期结束后只有一个调用探测审计日志能否恢复写入。
	storageRecoveryProbe atomic.Bool
	// storageUnavailableSince 记录最近一次判定存储不可用的时刻（UnixNano），用于冷却期半开探测。
	storageUnavailableSince atomic.Int64
	// statsUnavailable 标记请求统计写入故障，单独控制统计写入的冷却期。
	statsUnavailable atomic.Bool
	// statsRecoveryProbe 确保冷却期结束后只有一个调用探测请求统计能否恢复写入。
	statsRecoveryProbe atomic.Bool
	// statsUnavailableSince 记录最近一次请求统计写入故障的 Unix 纳秒时间，用于计算下次探测时间。
	statsUnavailableSince atomic.Int64

	// auditSampleCounter 用于低风险只读请求的 1/N 采样。
	auditSampleCounter atomic.Uint64
)

// auditQueueDeps 注入审计日志入队、持久化及统计所需的操作。
type auditQueueDeps struct {
	Enqueue      func(ctx context.Context, kind string, snapshot *audit.AuditLogSnapshot) error // 将审计快照投递给后台任务
	Persist      func(ctx context.Context, snapshot *audit.AuditLogSnapshot) error              // 同步写入一条快照
	PersistBatch func(ctx context.Context, snapshots []*audit.AuditLogSnapshot) error           // 批量补写暂存在内存中的快照
	RecordStat   func(ctx context.Context, snapshot *audit.AuditLogSnapshot) error              // 将请求快照计入审计统计
}

// activeDeps 原子持有审计落库依赖。后台 worker goroutine 会并发读取，测试会在还原时写入，
// 用原子指针替换裸函数变量，消除「worker 读 / 测试写」之间的数据竞争。
var activeDeps atomic.Pointer[auditQueueDeps]

// init 装配审计日志的入队、持久化及请求统计依赖。
func init() {
	activeDeps.Store(&auditQueueDeps{
		Enqueue:      jobs.EnqueueAuditLog,
		Persist:      audit.PersistAuditLogContext,
		PersistBatch: audit.PersistAuditLogsBatch,
		RecordStat:   audit.RecordDailyRequestStatContext,
	})
}

// currentDeps 原子读取当前生效的依赖集合。
func currentDeps() auditQueueDeps {
	return *activeDeps.Load()
}

// setAuditQueueDepsForTesting 临时替换审计队列依赖并返回恢复函数。
func setAuditQueueDepsForTesting(deps auditQueueDeps) func() {
	previous := *activeDeps.Load()
	previousQueueUnavailable := queueUnavailableLogged.Load()
	previousStorageUnavailable := storageUnavailable.Load()
	previousStorageUnavailableSince := storageUnavailableSince.Load()
	previousStorageRecoveryProbe := storageRecoveryProbe.Load()
	previousStatsUnavailable := statsUnavailable.Load()
	previousStatsUnavailableSince := statsUnavailableSince.Load()
	previousStatsRecoveryProbe := statsRecoveryProbe.Load()
	previousOverflowLogged := auditOverflowLogged.Load()
	previousOverflowDropped := auditOverflowDropped.Load()

	next := auditQueueDeps{
		Enqueue:      deps.Enqueue,
		Persist:      deps.Persist,
		PersistBatch: deps.PersistBatch,
		RecordStat:   deps.RecordStat,
	}
	if next.Enqueue == nil {
		next.Enqueue = jobs.EnqueueAuditLog
	}
	if next.Persist == nil {
		next.Persist = audit.PersistAuditLogContext
	}
	if next.PersistBatch == nil {
		next.PersistBatch = audit.PersistAuditLogsBatch
	}
	if next.RecordStat == nil {
		next.RecordStat = audit.RecordDailyRequestStatContext
	}
	activeDeps.Store(&next)

	queueUnavailableLogged.Store(false)
	storageUnavailable.Store(false)
	storageUnavailableSince.Store(0)
	storageRecoveryProbe.Store(false)
	statsUnavailable.Store(false)
	statsUnavailableSince.Store(0)
	statsRecoveryProbe.Store(false)
	auditOverflowLogged.Store(false)
	auditOverflowDropped.Store(0)
	auditSampleCounter.Store(0)

	return func() {
		activeDeps.Store(&previous)
		queueUnavailableLogged.Store(previousQueueUnavailable)
		storageUnavailable.Store(previousStorageUnavailable)
		storageUnavailableSince.Store(previousStorageUnavailableSince)
		storageRecoveryProbe.Store(previousStorageRecoveryProbe)
		statsUnavailable.Store(previousStatsUnavailable)
		statsUnavailableSince.Store(previousStatsUnavailableSince)
		statsRecoveryProbe.Store(previousStatsRecoveryProbe)
		auditOverflowLogged.Store(previousOverflowLogged)
		auditOverflowDropped.Store(previousOverflowDropped)
	}
}

// enqueueAuditLog 是审计日志的统一投递入口。
//
// 流程：
// 1. 已认证业务请求不参与采样；只有无法关联用户的低风险只读流量可按配置采样；
// 2. 队列启用且可用时走 asynq 投递；
// 3. 队列禁用 / 投递失败时进入内存缓冲 + 批量异步落库，缓冲满时同步 INSERT 兜底。
func enqueueAuditLog(_ *gin.Context, kind string, snapshot *audit.AuditLogSnapshot) {
	if snapshot == nil {
		return
	}

	if shouldDropBySampling(snapshot) {
		audit.RecordSampledOut()
		return
	}
	audit.RecordAccepted()

	cfg := config.GetConfig()
	if cfg == nil || !cfg.Queue.Enable {
		enqueueIntoFallbackBuffer(kind, snapshot)
		return
	}

	// 审计入队不能跟随请求 ctx，否则客户端断开 / handler 返回后 ctx 立刻被取消，
	// 入队会失败并降级到同步落库，背离“异步审计”的目的。
	ctx, cancel := context.WithTimeout(context.Background(), auditEnqueueTimeout)
	defer cancel()

	if err := currentDeps().Enqueue(ctx, kind, snapshot); err != nil {
		audit.RecordQueueFallback()
		if errors.Is(err, queue.ErrPublisherUnavailable) {
			if queueUnavailableLogged.CompareAndSwap(false, true) {
				log.Warn("Audit queue publisher unavailable, fallback to buffered persist",
					zap.String("operation", "enqueue_audit_log"),
					zap.String("kind", kind),
					zap.String("request_id", snapshot.RequestID))
			}
		} else {
			log.Warn("Enqueue audit log failed, fallback to buffered persist",
				zap.String("operation", "enqueue_audit_log"),
				zap.String("kind", kind),
				zap.String("request_id", snapshot.RequestID),
				zap.Error(err))
		}
		enqueueIntoFallbackBuffer(kind, snapshot)
		return
	}

	// 队列恢复后复位告警开关，保证下次不可用时仍能打首条告警。
	queueUnavailableLogged.Store(false)
	audit.RecordQueueEnqueued()
}

// recordRequestStat 为普通请求和异常请求快照写入每日访问统计。
func recordRequestStat(kind string, snapshot *audit.AuditLogSnapshot) {
	if kind != jobs.AuditLogKindRequest && kind != jobs.AuditLogKindPanic {
		return
	}
	if !tryAcquireRequestStatsAttempt() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), auditStatsPersistTimeout)
	defer cancel()
	if err := currentDeps().RecordStat(ctx, snapshot); err != nil {
		if markRequestStatsUnavailable() {
			log.Warn("Record request stats failed; statistics storage entered cooldown",
				zap.String("kind", kind),
				zap.String("request_id", snapshot.RequestID),
				zap.Error(err))
		}
		audit.RecordStatsFailure()
		return
	}
	markRequestStatsAvailable()
}

// auditStorageInCooldown 判断当前是否处于"存储不可用且冷却期未到"的短路状态。
// 标记为不可用但冷却期已过时返回 false，放行一条快照去探测存储是否恢复。
func auditStorageInCooldown() bool {
	if !storageUnavailable.Load() {
		return false
	}
	since := storageUnavailableSince.Load()
	if since == 0 {
		// 未记录时刻（如测试直接 Store(true)）：保守按仍不可用处理。
		return true
	}
	return time.Since(time.Unix(0, since)) < auditStorageRetryCooldown
}

// tryAcquireAuditStorageAttempt 在存储健康时直接放行；进入冷却后，仅在冷却到期时允许一个半开探测。
func tryAcquireAuditStorageAttempt() bool {
	if !storageUnavailable.Load() {
		return true
	}
	if auditStorageInCooldown() {
		return false
	}
	return storageRecoveryProbe.CompareAndSwap(false, true)
}

// requestStatsInCooldown 判断请求统计写入失败后的冷却窗口是否仍有效。
func requestStatsInCooldown() bool {
	if !statsUnavailable.Load() {
		return false
	}
	since := statsUnavailableSince.Load()
	if since == 0 {
		return true
	}
	return time.Since(time.Unix(0, since)) < auditStorageRetryCooldown
}

// tryAcquireRequestStatsAttempt 判断能否写入请求统计，冷却结束后只允许一个恢复探测。
func tryAcquireRequestStatsAttempt() bool {
	if !statsUnavailable.Load() {
		return true
	}
	if requestStatsInCooldown() {
		return false
	}
	return statsRecoveryProbe.CompareAndSwap(false, true)
}

// markRequestStatsUnavailable 记录统计存储故障并返回是否首次转入不可用状态。
func markRequestStatsUnavailable() bool {
	firstTransition := statsUnavailable.CompareAndSwap(false, true)
	statsUnavailableSince.Store(time.Now().UnixNano())
	statsRecoveryProbe.Store(false)
	return firstTransition
}

// markRequestStatsAvailable 清除请求统计存储的故障标记和恢复探测状态。
func markRequestStatsAvailable() {
	statsUnavailable.Store(false)
	statsUnavailableSince.Store(0)
	statsRecoveryProbe.Store(false)
}

// markAuditStorageUnavailable 标记存储不可用并刷新计时；返回 true 表示首次从可用转入不可用，
// 供调用方仅在状态翻转时打印一条告警，避免持续故障期间日志风暴。
func markAuditStorageUnavailable() bool {
	firstTransition := storageUnavailable.CompareAndSwap(false, true)
	storageUnavailableSince.Store(time.Now().UnixNano())
	storageRecoveryProbe.Store(false)
	audit.SetStorageUnavailable(true)
	return firstTransition
}

// markAuditStorageAvailable 在一次成功落库后复位熔断状态。
func markAuditStorageAvailable() {
	storageUnavailable.Store(false)
	storageUnavailableSince.Store(0)
	storageRecoveryProbe.Store(false)
	audit.SetStorageUnavailable(false)
	if dropped := auditOverflowDropped.Swap(0); dropped > 0 {
		log.Warn("Audit log storage recovered after fallback overflow",
			zap.Uint64("dropped_count", dropped))
	}
	auditOverflowLogged.Store(false)
}

// shouldDropBySampling 判定是否需要按采样比例丢弃当前快照。
//
// 命中条件（全部满足才进入采样）：
//   - IsHighRisk == 0（低风险）
//   - 只读方法（GET/HEAD/OPTIONS）
//   - ResponseStatus < 400（HTTP 层成功）
//   - OperationStatus == 0（业务层成功）
//
// ResponseStatus 记录 HTTP 状态。统一响应的 OperationStatus 取业务码；
// 未使用统一响应且 HTTP 状态为 4xx/5xx 时，OperationStatus 保留 HTTP 错误码。
//
// 慢请求豁免：即便命中上述采样候选，若执行耗时 >= 阈值（默认 1s）也强制保留，避免慢请求被采样丢弃。
//
// 采样语义：保留 1/N，N<=1 表示不采样。
func shouldDropBySampling(snapshot *audit.AuditLogSnapshot) bool {
	if snapshot == nil {
		return false
	}
	// 个人请求记录以 operator_id 作为强制授权范围。已认证请求若参与采样，
	// 用户将看到随机缺失的历史，因此无论读写、快慢都始终保留。
	if snapshot.OperatorID > 0 {
		return false
	}
	// WebSocket 建连为低频且具运维价值的事件，不参与只读请求采样，始终保留。
	if snapshot.RequestKind == model.RequestKindWebSocket {
		return false
	}
	if snapshot.IsHighRisk != 0 {
		return false
	}
	if !isReadOnlyMethod(snapshot.Method) {
		return false
	}
	if snapshot.ResponseStatus >= http.StatusBadRequest {
		return false
	}
	if snapshot.OperationStatus != 0 {
		return false
	}
	// 慢请求即便是低风险只读成功，也具备性能排查价值，豁免采样始终保留。
	if thresholdUs := resolveAuditSampleSlowThresholdUs(); thresholdUs > 0 && snapshot.ExecutionTimeUs >= thresholdUs {
		return false
	}

	keepEvery := resolveAuditSampleKeepEvery()
	if keepEvery <= 1 {
		return false
	}
	// 用原子计数保证多协程下分布均匀；保留 N、2N、3N ... 计数对应的快照。
	n := auditSampleCounter.Add(1)
	return n%uint64(keepEvery) != 0
}

// isReadOnlyMethod 判断请求方法是否属于可采样的 GET、HEAD 或 OPTIONS。
func isReadOnlyMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

// resolveAuditSampleKeepEvery 读取只读请求审计日志的采样间隔。
func resolveAuditSampleKeepEvery() int {
	cfg := config.GetConfig()
	if cfg == nil {
		return defaultAuditSampleGetKeepEvery
	}
	if cfg.Queue.AuditSampleGetKeepEvery <= 0 {
		return defaultAuditSampleGetKeepEvery
	}
	return cfg.Queue.AuditSampleGetKeepEvery
}

// resolveAuditSampleSlowThresholdUs 返回慢请求豁免阈值（微秒），耗时 >= 该值的低风险只读请求豁免采样。
// 配置 >0 时按配置值，否则用默认 1000ms。
func resolveAuditSampleSlowThresholdUs() int64 {
	thresholdMs := defaultAuditSampleSlowKeepThresholdMs
	if cfg := config.GetConfig(); cfg != nil && cfg.Queue.AuditSampleSlowKeepThresholdMs > 0 {
		thresholdMs = cfg.Queue.AuditSampleSlowKeepThresholdMs
	}
	return int64(thresholdMs) * 1000
}

// enqueueIntoFallbackBuffer 将快照投递到降级缓冲，缓冲满时回退到同步 INSERT 兜底。
func enqueueIntoFallbackBuffer(kind string, snapshot *audit.AuditLogSnapshot) {
	if fallbackBuffer.Offer(kind, snapshot) {
		audit.RecordFallbackBuffered()
		audit.SetFallbackPending(fallbackBuffer.pendingCount())
		return
	}
	if !tryAcquireAuditStorageAttempt() {
		reportAuditOverflowDrop(kind, snapshot)
		return
	}
	reportAuditPersistenceResult(kind, snapshot, "sync_fallback_buffer_full")
}

// reportAuditOverflowDrop 统计因缓冲溢出而丢弃的审计记录，并限制重复告警。
func reportAuditOverflowDrop(kind string, snapshot *audit.AuditLogSnapshot) {
	audit.RecordOverflowDrop()
	count := auditOverflowDropped.Add(1)
	if !auditOverflowLogged.CompareAndSwap(false, true) {
		return
	}
	log.Error("Audit fallback buffer full and synchronous fallback unavailable; record not persisted",
		zap.String("kind", kind),
		zap.String("request_id", snapshot.RequestID),
		zap.Uint64("dropped_count", count))
}

// reportAuditPersistenceResult 同步尝试持久化单条审计快照并记录失败类型或恢复状态。
func reportAuditPersistenceResult(kind string, snapshot *audit.AuditLogSnapshot, mode string) {
	if snapshot == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), auditSyncPersistTimeout)
	defer cancel()
	if err := currentDeps().Persist(ctx, snapshot); err != nil {
		if isPermanentAuditPersistenceError(err) {
			audit.RecordPermanentDrop()
			log.Error("Drop permanently invalid audit log record",
				zap.String("kind", kind),
				zap.String("mode", mode),
				zap.String("request_id", snapshot.RequestID),
				zap.Error(err))
			return
		}
		audit.RecordPersistFailure()
		if markAuditStorageUnavailable() {
			log.Warn("Audit log storage unavailable, skip persistence",
				zap.String("kind", kind),
				zap.String("mode", mode),
				zap.String("request_id", snapshot.RequestID),
				zap.Bool("dependency_not_ready", perrors.IsDependencyNotReady(err)),
				zap.Error(err))
		}
		return
	}

	markAuditStorageAvailable()
	audit.RecordPersisted(1)
}

// resetSampleCounterForTesting 在单元测试间重置采样计数器，避免测试间的计数串扰。
func resetSampleCounterForTesting() {
	auditSampleCounter.Store(0)
}
