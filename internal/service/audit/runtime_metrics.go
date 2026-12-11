package audit

import "sync/atomic"

// RuntimeMetricsSnapshot 是当前 service 进程内审计链路的累计指标。
// 多实例部署时应由监控系统按实例采集并聚合，不能把单个进程值视为全局总量。
type RuntimeMetricsSnapshot struct {
	Accepted           uint64 `json:"accepted"`            // 审计链路收到的日志数
	SampledOut         uint64 `json:"sampled_out"`         // 按采样策略跳过的日志数
	QueueEnqueued      uint64 `json:"queue_enqueued"`      // 成功投递到队列的日志数
	QueueFallback      uint64 `json:"queue_fallback"`      // 进入队列投递失败兜底路径的次数
	FallbackBuffered   uint64 `json:"fallback_buffered"`   // 进入备用缓冲区的日志数
	Persisted          uint64 `json:"persisted"`           // 成功落库的审计日志条数
	PersistFailures    uint64 `json:"persist_failures"`    // 写入审计日志失败的次数
	PermanentDropped   uint64 `json:"permanent_dropped"`   // 遇到不可恢复错误而最终放弃的记录数
	OverflowDropped    uint64 `json:"overflow_dropped"`    // 兜底缓冲容量耗尽而丢弃的记录数
	StatsFailures      uint64 `json:"stats_failures"`      // 更新请求统计失败的次数
	FallbackPending    int64  `json:"fallback_pending"`    // 当前积压在兜底缓冲中的待写记录数
	StorageUnavailable bool   `json:"storage_unavailable"` // 审计存储当前是否不可用
}

// auditRuntimeMetrics 累计本进程审计日志的采样、排队、落库及丢弃情况，并记录当前存储可用性。
var auditRuntimeMetrics struct {
	accepted           atomic.Uint64 // 审计链路收到的日志数
	sampledOut         atomic.Uint64 // 按采样策略跳过的日志数
	queueEnqueued      atomic.Uint64 // 成功投递到队列的日志数
	queueFallback      atomic.Uint64 // 队列投递降级次数
	fallbackBuffered   atomic.Uint64 // 进入备用缓冲区的日志数
	persisted          atomic.Uint64 // 成功落库的审计日志条数
	persistFailures    atomic.Uint64 // 写入审计日志失败的次数
	permanentDropped   atomic.Uint64 // 因不可恢复的错误丢弃的日志数
	overflowDropped    atomic.Uint64 // 因缓冲区已满丢弃的日志数
	statsFailures      atomic.Uint64 // 更新请求统计失败的次数
	fallbackPending    atomic.Int64  // 备用缓冲区当前积压的记录数
	storageUnavailable atomic.Bool   // 最近观察到的审计存储不可用状态
}

// RecordAccepted 累计审计链路接收的日志数。
func RecordAccepted() { auditRuntimeMetrics.accepted.Add(1) }

// RecordSampledOut 累计因采样策略而跳过的审计日志数。
func RecordSampledOut() { auditRuntimeMetrics.sampledOut.Add(1) }

// RecordQueueEnqueued 累计成功交给队列的审计日志数。
func RecordQueueEnqueued() { auditRuntimeMetrics.queueEnqueued.Add(1) }

// RecordQueueFallback 累计进入队列降级流程的审计日志数。
func RecordQueueFallback() { auditRuntimeMetrics.queueFallback.Add(1) }

// RecordFallbackBuffered 累计写入备用缓冲区的审计日志数。
func RecordFallbackBuffered() { auditRuntimeMetrics.fallbackBuffered.Add(1) }

// RecordPersistFailure 累计审计日志持久化失败次数。
func RecordPersistFailure() { auditRuntimeMetrics.persistFailures.Add(1) }

// RecordPermanentDrop 累计已确定无法再持久化的审计日志数。
func RecordPermanentDrop() { auditRuntimeMetrics.permanentDropped.Add(1) }

// RecordOverflowDrop 累计因缓冲区溢出而丢弃的审计日志数。
func RecordOverflowDrop() { auditRuntimeMetrics.overflowDropped.Add(1) }

// RecordStatsFailure 累计更新请求统计失败的次数。
func RecordStatsFailure() { auditRuntimeMetrics.statsFailures.Add(1) }

// SetFallbackPending 更新备用缓冲区当前待处理的审计日志数量。
func SetFallbackPending(count int) { auditRuntimeMetrics.fallbackPending.Store(int64(count)) }

// SetStorageUnavailable 更新审计存储的不可用状态，供运行监控读取。
func SetStorageUnavailable(value bool) { auditRuntimeMetrics.storageUnavailable.Store(value) }

// RecordPersisted 按实际成功写入的条数累加审计日志持久化指标。
func RecordPersisted(count int) {
	if count > 0 {
		auditRuntimeMetrics.persisted.Add(uint64(count))
	}
}

// RuntimeMetrics 返回无副作用的进程内审计指标快照。
func RuntimeMetrics() RuntimeMetricsSnapshot {
	return RuntimeMetricsSnapshot{
		Accepted:           auditRuntimeMetrics.accepted.Load(),
		SampledOut:         auditRuntimeMetrics.sampledOut.Load(),
		QueueEnqueued:      auditRuntimeMetrics.queueEnqueued.Load(),
		QueueFallback:      auditRuntimeMetrics.queueFallback.Load(),
		FallbackBuffered:   auditRuntimeMetrics.fallbackBuffered.Load(),
		Persisted:          auditRuntimeMetrics.persisted.Load(),
		PersistFailures:    auditRuntimeMetrics.persistFailures.Load(),
		PermanentDropped:   auditRuntimeMetrics.permanentDropped.Load(),
		OverflowDropped:    auditRuntimeMetrics.overflowDropped.Load(),
		StatsFailures:      auditRuntimeMetrics.statsFailures.Load(),
		FallbackPending:    auditRuntimeMetrics.fallbackPending.Load(),
		StorageUnavailable: auditRuntimeMetrics.storageUnavailable.Load(),
	}
}
