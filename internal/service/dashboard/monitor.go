package dashboard

import (
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/service/audit"
	"github.com/wannanbigpig/gin-layout/internal/service/notification"
)

// MonitorSnapshot 服务器监控快照。
type MonitorSnapshot struct {
	Host    HostInfo    `json:"host"`    // 主机资源及系统信息
	Runtime RuntimeInfo `json:"runtime"` // 本实例的 Go 运行时指标
	App     AppInfo     `json:"app"`     // 在线会话、队列与审计指标
}

// HostInfo 主机资源信息。
type HostInfo struct {
	CPU       CPUInfo    `json:"cpu"`        // CPU 使用率与核心数量
	Memory    MemoryInfo `json:"memory"`     // 主机内存容量及用量
	Disk      DiskInfo   `json:"disk"`       // 根文件系统容量及用量
	Load      LoadInfo   `json:"load"`       // 最近各采样周期的系统负载
	Uptime    uint64     `json:"uptime"`     // 系统启动以来的秒数
	Hostname  string     `json:"hostname"`   // 操作系统报告的主机名
	OS        string     `json:"os"`         // 操作系统名称
	Platform  string     `json:"platform"`   // 主机平台或发行版
	UpdatedAt string     `json:"updated_at"` // 生成主机指标的时间
}

// CPUInfo CPU 信息。
type CPUInfo struct {
	UsagePercent float64 `json:"usage_percent"` // CPU 使用率，单位为百分比
	Cores        int     `json:"cores"`         // 监控统计的 CPU 核心数
}

// MemoryInfo 内存信息。
type MemoryInfo struct {
	Total        uint64  `json:"total"`         // 总容量，单位字节
	Used         uint64  `json:"used"`          // 已使用的容量，单位字节
	Available    uint64  `json:"available"`     // 系统估算的可用内存，单位字节
	UsagePercent float64 `json:"usage_percent"` // 已用容量占总容量的百分比
}

// DiskInfo 磁盘信息（根分区）。
type DiskInfo struct {
	Total        uint64  `json:"total"`         // 总容量，单位字节
	Used         uint64  `json:"used"`          // 已使用的容量，单位字节
	Free         uint64  `json:"free"`          // 磁盘剩余容量，单位字节
	UsagePercent float64 `json:"usage_percent"` // 已用容量占总容量的百分比
}

// LoadInfo 系统负载。
type LoadInfo struct {
	Load1  float64 `json:"load1"`  // 最近 1 分钟的平均负载
	Load5  float64 `json:"load5"`  // 最近 5 分钟的平均负载
	Load15 float64 `json:"load15"` // 最近 15 分钟的平均负载
}

// RuntimeInfo Go 运行时信息。
type RuntimeInfo struct {
	Goroutines   int    `json:"goroutines"`        // 当前活跃的 goroutine 数
	HeapAlloc    uint64 `json:"heap_alloc"`        // 当前已分配的堆对象字节数
	HeapInuse    uint64 `json:"heap_inuse"`        // 已使用的堆内存跨度总字节数
	HeapSys      uint64 `json:"heap_sys"`          // 运行时向操作系统申请的堆内存字节数
	HeapReleased uint64 `json:"heap_released"`     // 已归还操作系统的堆内存字节数
	GCCycles     uint32 `json:"gc_cycles"`         // 进程启动以来完成的 GC 次数
	GCPauseTotal uint64 `json:"gc_pause_total_ns"` // 进程启动以来 GC 的累计停顿纳秒数
	GoVersion    string `json:"go_version"`        // 运行当前进程的 Go 版本
}

// AppInfo 应用态信息。
type AppInfo struct {
	OnlineSessions int64                        `json:"online_sessions"` // 仍在有效期内且未撤销的登录会话数
	WSOnline       int                          `json:"ws_online"`       // 当前实例保持的 WebSocket 连接数
	QueuePending   int64                        `json:"queue_pending"`   // 队列中等待消费的任务数
	QueueRetrying  int64                        `json:"queue_retrying"`  // 队列中等待再次执行的任务数
	QueueRunning   int64                        `json:"queue_running"`   // 正在消费的任务数
	QueueStats     []*queue.QueueStats          `json:"queue_stats"`     // 按队列归集的运行指标
	Audit          audit.RuntimeMetricsSnapshot `json:"audit"`           // 本进程的审计链路指标
}

// cpuSampleTTL 是两次 CPU 使用率采样之间可复用旧值的时长。
const cpuSampleTTL = 3 * time.Second

// cpuUsageCache 缓存最近一次 CPU 采样时间和使用率，避免每次读取都重新采样。
type cpuUsageCache struct {
	mu        sync.Mutex // 保护最近采样时间和 CPU 使用率
	sampledAt time.Time  // 最近取得有效 CPU 使用率的时间
	usage     float64    // 最近一次采到的 CPU 使用率，单位为百分比
}

// monitorCPUUsage 缓存本机最近一次 CPU 使用率采样，供短时间内的监控请求共用。
var monitorCPUUsage cpuUsageCache

// read 对短时间内的并发请求复用样本，避免相邻采样窗口过短。
func (cache *cpuUsageCache) read(now time.Time, sample func(time.Duration, bool) ([]float64, error)) float64 {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !cache.sampledAt.IsZero() && now.Sub(cache.sampledAt) < cpuSampleTTL {
		return cache.usage
	}
	if values, err := sample(0, false); err == nil && len(values) > 0 {
		cache.usage = values[0]
		cache.sampledAt = now
	}
	return cache.usage
}

// MonitorService 服务器监控服务。
type MonitorService struct{}

// NewMonitorService 创建工作台系统监控服务。
func NewMonitorService() *MonitorService {
	return &MonitorService{}
}

// GetSnapshot 获取服务器监控快照。
func (s *MonitorService) GetSnapshot() (*MonitorSnapshot, error) {
	hostInfo := s.collectHostInfo()
	runtimeInfo := s.collectRuntimeInfo()
	appInfo := s.collectAppInfo()

	return &MonitorSnapshot{
		Host:    hostInfo,
		Runtime: runtimeInfo,
		App:     appInfo,
	}, nil
}

// collectHostInfo 采集主机的 CPU、内存和磁盘等使用情况。
func (s *MonitorService) collectHostInfo() HostInfo {
	info := HostInfo{
		UpdatedAt: time.Now().Format(time.RFC3339),
	}

	// CPU
	info.CPU.UsagePercent = monitorCPUUsage.read(time.Now(), cpu.Percent)
	if cores, err := cpu.Counts(true); err == nil {
		info.CPU.Cores = cores
	}

	// Memory
	if vm, err := mem.VirtualMemory(); err == nil {
		info.Memory = MemoryInfo{
			Total:        vm.Total,
			Used:         vm.Used,
			Available:    vm.Available,
			UsagePercent: vm.UsedPercent,
		}
		if runtime.GOOS == "linux" {
			info.Memory.Used, info.Memory.UsagePercent = linuxMemoryUsage(vm)
		}
	}

	// Disk（根分区）
	if usage, err := rootDiskUsage(); err == nil {
		info.Disk = usage
	}

	// Load
	if avg, err := load.Avg(); err == nil {
		info.Load = LoadInfo{
			Load1:  avg.Load1,
			Load5:  avg.Load5,
			Load15: avg.Load15,
		}
	}

	// Host
	if uptime, err := host.Uptime(); err == nil {
		info.Uptime = uptime
	}
	if hostname, err := host.Info(); err == nil {
		info.Hostname = hostname.Hostname
		info.OS = hostname.OS
		info.Platform = hostname.Platform
	}

	return info
}

// linuxMemoryUsage 保留监控历史口径，扣除空闲内存、缓冲区和页缓存（含可回收 slab）。
func linuxMemoryUsage(vm *mem.VirtualMemoryStat) (uint64, float64) {
	used := vm.Total - vm.Free - vm.Buffers - vm.Cached
	return used, float64(used) / float64(vm.Total) * 100
}

// collectRuntimeInfo 采集当前 Go 进程的协程和内存运行指标。
func (s *MonitorService) collectRuntimeInfo() RuntimeInfo {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	return RuntimeInfo{
		Goroutines:   runtime.NumGoroutine(),
		HeapAlloc:    m.HeapAlloc,
		HeapInuse:    m.HeapInuse,
		HeapSys:      m.HeapSys,
		HeapReleased: m.HeapReleased,
		GCCycles:     m.NumGC,
		GCPauseTotal: m.PauseTotalNs,
		GoVersion:    runtime.Version(),
	}
}

// collectAppInfo 汇总在线会话、实时连接、审计及队列等应用监控指标。
func (s *MonitorService) collectAppInfo() AppInfo {
	info := AppInfo{Audit: audit.RuntimeMetrics()}

	// 在线会话数（复用 session 统计）
	if db, err := model.GetDB(); err == nil {
		info.OnlineSessions = countOnlineSessions(db)
	}

	// WS 在线连接数
	info.WSOnline = notification.OnlineCount()

	// 队列积压（从 Asynq Inspector 读取原始 stats）
	collectQueueStats(&info)

	return info
}

// countOnlineSessions 统计已成功登录、未撤销且访问令牌仍有效的会话数。
func countOnlineSessions(db *gorm.DB) int64 {
	if db == nil {
		return 0
	}
	var count int64
	if err := db.Table("admin_login_logs").
		Where("deleted_at = 0 AND login_status = ? AND is_revoked = ? AND token_expires > ?", model.LoginStatusSuccess, model.IsRevokedNo, time.Now()).
		Count(&count).Error; err != nil {
		log.Warn("统计在线会话数失败", zap.Error(err))
		return 0
	}
	return count
}

// collectQueueStats 汇总队列状态，读取队列服务失败时从数据库估算积压数量。
func collectQueueStats(info *AppInfo) {
	ctx := context.Background()
	stats, err := queue.GetAllQueueStats(ctx)
	if err != nil {
		log.Warn("获取队列统计失败，降级为 DB 统计", zap.Error(err))
		countQueueBacklogFromDB(info)
		return
	}

	info.QueueStats = stats
	var pending, retry, running int64
	for _, s := range stats {
		pending += int64(s.Pending)
		retry += int64(s.Retry)
		running += int64(s.Active)
	}
	info.QueuePending = pending
	info.QueueRetrying = retry
	info.QueueRunning = running
}

// countQueueBacklogFromDB 降级方案：从 DB 的 task_run 表统计队列积压。
func countQueueBacklogFromDB(info *AppInfo) {
	db, err := model.GetDB()
	if err != nil {
		return
	}

	// 取消中的处理器仍可能运行，数据库估算把它计入执行中。
	type statusCount struct {
		Status uint8 // 参与队列计数的任务状态，1=待执行，2=执行中，6=等待重试，9=取消中
		Count  int64 // 该状态下的异步任务数
	}
	var rows []statusCount
	if err := db.Table("task_runs").
		Select("status, COUNT(*) AS count").
		Where("kind = ? AND status IN ?", model.TaskKindAsync, []any{
			model.TaskRunStatusPending, model.TaskRunStatusRetrying, model.TaskRunStatusRunning, model.TaskRunStatusCanceling,
		}).
		Group("status").
		Scan(&rows).Error; err != nil {
		log.Warn("统计队列积压失败", zap.Error(err))
		return
	}

	var running int64
	for _, row := range rows {
		switch row.Status {
		case model.TaskRunStatusPending:
			info.QueuePending = row.Count
		case model.TaskRunStatusRetrying:
			info.QueueRetrying = row.Count
		case model.TaskRunStatusRunning, model.TaskRunStatusCanceling:
			running += row.Count
		}
	}
	info.QueueRunning = running
}
