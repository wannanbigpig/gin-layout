package dashboard

import (
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/mem"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

func TestLinuxMemoryUsagePreservesReportedCounters(t *testing.T) {
	vm := &mem.VirtualMemoryStat{Total: 100, Free: 10, Buffers: 5, Cached: 25, Available: 50}
	if used, percent := linuxMemoryUsage(vm); used != 60 || percent != 60 {
		t.Fatalf("expected used memory to exclude free, buffers and cache: %d %g", used, percent)
	}
	if used, _ := linuxMemoryUsage(&mem.VirtualMemoryStat{Total: 1, Free: 2}); used != math.MaxUint64 {
		t.Errorf("unexpected used memory for inconsistent counters: %d", used)
	}
	if _, percent := linuxMemoryUsage(&mem.VirtualMemoryStat{}); !math.IsNaN(percent) {
		t.Errorf("expected an undefined percentage for empty counters, got %g", percent)
	}
}

// TestCPUUsageCacheUsesNonblockingSharedSamples 验证 CPU 读取共享非阻塞采样，缓存到期后刷新，采样失败时保留上次有效值。
func TestCPUUsageCacheUsesNonblockingSharedSamples(t *testing.T) {
	var cache cpuUsageCache
	var calls int
	now := time.Now()
	sample := func(interval time.Duration, perCPU bool) ([]float64, error) {
		if interval != 0 || perCPU {
			t.Errorf("unexpected sample arguments: %s, %v", interval, perCPU)
		}
		calls++
		return []float64{float64(calls * 10)}, nil
	}
	var workers sync.WaitGroup
	for i := 0; i < 20; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if got := cache.read(now, sample); got != 10 {
				t.Errorf("unexpected shared sample: %v", got)
			}
		}()
	}
	workers.Wait()
	if calls != 1 {
		t.Fatalf("expected one sample, got %d", calls)
	}
	if got := cache.read(now.Add(cpuSampleTTL), sample); got != 20 || calls != 2 {
		t.Fatalf("expired sample was not refreshed: got=%v calls=%d", got, calls)
	}
	if got := cache.read(now.Add(2*cpuSampleTTL), func(time.Duration, bool) ([]float64, error) {
		return nil, errors.New("CPU counters temporarily unavailable")
	}); got != 20 {
		t.Fatalf("sampling failure discarded the last successful sample: %v", got)
	}
}

// TestOnlineSessionsExcludeDeletedRevokedExpiredAndFailed 验证在线会话统计只包含未删除、未撤销、未过期且登录成功的记录。
func TestOnlineSessionsExcludeDeletedRevokedExpiredAndFailed(t *testing.T) {
	db := newDashboardTestDB(t)
	for _, query := range []string{
		"ALTER TABLE admin_login_logs ADD COLUMN is_revoked integer default 0",
		"ALTER TABLE admin_login_logs ADD COLUMN token_expires datetime",
	} {
		if err := db.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	future := time.Now().Add(time.Hour)
	for _, row := range []map[string]any{
		{
			"login_status":  model.LoginStatusSuccess,
			"is_revoked":    model.IsRevokedNo,
			"token_expires": future,
			"deleted_at":    0,
		},
		{
			"login_status":  model.LoginStatusSuccess,
			"is_revoked":    model.IsRevokedNo,
			"token_expires": future,
			"deleted_at":    1,
		},
		{
			"login_status":  model.LoginStatusSuccess,
			"is_revoked":    model.IsRevokedYes,
			"token_expires": future,
			"deleted_at":    0,
		},
		{
			"login_status":  model.LoginStatusSuccess,
			"is_revoked":    model.IsRevokedNo,
			"token_expires": time.Now().Add(-time.Hour),
			"deleted_at":    0,
		},
		{
			"login_status":  model.LoginStatusFail,
			"is_revoked":    model.IsRevokedNo,
			"token_expires": future,
			"deleted_at":    0,
		},
	} {
		if err := db.Table("admin_login_logs").Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if got := countOnlineSessions(db); got != 1 {
		t.Fatalf("expected only the live session, got %d", got)
	}
}
