package data

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/wannanbigpig/gin-layout/config"
)

// connectionRetryInterval 从建连失败时开始计时，在此期间复用原错误。
const connectionRetryInterval = time.Second

// connectionSnapshot 保存一次发布的连接及其版本、停用状态或建连失败信息。
type connectionSnapshot[T any] struct {
	conn     *T        // 已发布的连接，尚未建立或关闭后为 nil。
	revision uint64    // 当前进程内连接替换的序号，随连接指针一起发布。
	disabled bool      // 显式停用时为 true，后续读取跳过懒加载。
	initErr  error     // 最近一次建连失败的错误，在重试窗口内复用。
	retryAt  time.Time // 建连失败后允许下一次尝试的最早时间。
}

// connectionState 串行化建连、热更新提交和关闭，读方只访问不可变快照。
type connectionState[T any] struct {
	mu     sync.Mutex                            // 串行化建连、替换连接和关闭，避免多个调用发布相互覆盖的结果。
	value  atomic.Pointer[connectionSnapshot[T]] // 读方一次加载的不可变连接快照。
	health *runtimeHealthCache                   // 当前连接的就绪探测缓存，发布连接时同步更新。
}

// current 返回最近发布的快照，首次建连前返回零值。
func (s *connectionState[T]) current() connectionSnapshot[T] {
	if slot := s.value.Load(); slot != nil {
		return *slot
	}
	return connectionSnapshot[T]{}
}

// getOrOpen 复用已发布的连接或冷却期内的错误，需要建连时合并并发尝试。
func (s *connectionState[T]) getOrOpen(cfg *config.Conf, open func(*config.Conf) (*T, error)) (*T, error) {
	seen := s.value.Load()
	if seen != nil {
		if seen.conn != nil || seen.disabled {
			return seen.conn, nil
		}
		if seen.initErr != nil && time.Now().Before(seen.retryAt) {
			return nil, seen.initErr
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// 等锁期间其他调用已完成建连、重载或关闭，直接使用它发布的结果。
	if latest := s.value.Load(); latest != nil && latest != seen {
		return latest.conn, latest.initErr
	}
	conn, err := open(cfg)
	if err != nil {
		s.health.Reset()
		s.value.Store(&connectionSnapshot[T]{revision: s.current().revision, initErr: err, retryAt: time.Now().Add(connectionRetryInterval)})
		return nil, err
	}
	s.publishLocked(conn, false)
	return conn, nil
}

// publishLocked 在持锁期间发布新的连接状态，仅在连接指针变化时推进版本号。
func (s *connectionState[T]) publishLocked(conn *T, disabled bool) {
	if conn != nil {
		s.health.SeedReady()
	} else {
		s.health.Reset()
	}
	previous := s.current()
	revision := previous.revision
	if previous.conn != conn {
		revision++
	}
	s.value.Store(&connectionSnapshot[T]{conn: conn, revision: revision, disabled: disabled})
}
