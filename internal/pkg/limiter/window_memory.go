package limiter

import (
	"sync"
	"time"
)

// WindowResult 是当前请求扣减额度后的滑动窗口状态。
type WindowResult struct {
	Remaining  int           // 当前还可放行的请求数
	ResetAt    time.Time     // 至少恢复一个额度的最早时间
	RetryAfter time.Duration // 拒绝时还需等待的时长，放行时为零
}

// MemoryWindow 按身份记录当前进程在滑动窗口内放行的请求。
type MemoryWindow struct {
	mu        sync.Mutex             // 保护所有身份的请求记录和清理时间
	limit     int                    // 每个身份在窗口内允许通过的请求数
	window    time.Duration          // 每条放行记录的有效时长
	requests  map[string][]time.Time // 按身份保存从早到晚的放行时间
	nextSweep time.Time              // 下次请求可以清理空闲身份的最早时间
}

// NewMemoryWindow 创建内存滑动窗口，次数和窗口时长必须为正。
func NewMemoryWindow(limit int, window time.Duration) *MemoryWindow {
	if limit <= 0 || window <= 0 {
		panic("limiter: limit and window must be positive")
	}
	return &MemoryWindow{
		limit:    limit,
		window:   window,
		requests: make(map[string][]time.Time),
	}
}

// Allow 检查该身份的额度并返回同一次检查得到的窗口状态。
func (w *MemoryWindow) Allow(key string) WindowResult {
	w.mu.Lock()
	defer w.mu.Unlock()

	// 锁内取时间，保证并发请求的记录顺序与它们占用额度的顺序一致。
	now := time.Now()
	cutoff := now.Add(-w.window)
	if !now.Before(w.nextSweep) {
		// 请求触发清理，最后一次放行也已到期的身份可以整体删除。
		for identity, times := range w.requests {
			if !times[len(times)-1].After(cutoff) {
				delete(w.requests, identity)
			}
		}
		w.nextSweep = now.Add(w.window)
	}

	times := w.requests[key]
	for len(times) > 0 && !times[0].After(cutoff) {
		times = times[1:]
	}
	if len(times) >= w.limit {
		resetAt := times[0].Add(w.window)
		return WindowResult{ResetAt: resetAt, RetryAfter: resetAt.Sub(now)}
	}
	times = append(times, now)
	w.requests[key] = times
	return WindowResult{Remaining: w.limit - len(times), ResetAt: times[0].Add(w.window)}
}
