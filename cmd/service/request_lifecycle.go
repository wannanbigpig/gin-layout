package service

import (
	"net/http"
	"sync"
	"time"
)

// httpRequestLifecycle 跟踪已经进入业务 handler 的请求，确保停服时业务和审计收尾
// 先于队列与数据库关闭。它使用显式计数，避免 WaitGroup 在 Wait 期间 Add 的竞态。
type httpRequestLifecycle struct {
	// 保护在途请求计数、排空标记和等待通道。
	mu sync.Mutex
	// 当前还未退出处理器的请求数。
	active int
	// 启动排空后拒绝新请求。
	draining bool
	// 当前一批在途请求全部退出时关闭的通道。
	zero chan struct{}
}

// newHTTPRequestLifecycle 创建请求计数器，初始状态表示没有正在处理的请求。
func newHTTPRequestLifecycle() *httpRequestLifecycle {
	zero := make(chan struct{})
	close(zero)
	return &httpRequestLifecycle{zero: zero}
}

// wrap 将请求纳入停机计数，并在服务进入排空阶段后对新请求返回 503。
func (l *httpRequestLifecycle) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.begin() {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		defer l.done()
		next.ServeHTTP(w, r)
	})
}

// begin 接受请求时递增在途计数，已开始停机时返回 false。
func (l *httpRequestLifecycle) begin() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.draining {
		return false
	}
	if l.active == 0 {
		l.zero = make(chan struct{})
	}
	l.active++
	return true
}

// done 结束一次请求计数，并在最后一个请求完成时通知等待方。
func (l *httpRequestLifecycle) done() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active == 0 {
		return
	}
	l.active--
	if l.active == 0 {
		close(l.zero)
	}
}

// drainAndWait 禁止新请求进入，并在 timeout 内等待现有 handler 完成。
func (l *httpRequestLifecycle) drainAndWait(timeout time.Duration) (bool, int) {
	if l == nil {
		return true, 0
	}
	l.mu.Lock()
	l.draining = true
	active, zero := l.active, l.zero
	l.mu.Unlock()
	if active == 0 {
		return true, 0
	}

	if timeout <= 0 {
		<-zero
		return true, 0
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-zero:
		return true, 0
	case <-timer.C:
		l.mu.Lock()
		remaining := l.active
		l.mu.Unlock()
		return false, remaining
	}
}
