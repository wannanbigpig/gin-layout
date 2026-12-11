package limiter

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestMemoryWindowRollingLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		window := NewMemoryWindow(2, 10*time.Second)
		for _, step := range []struct {
			advance    time.Duration
			key        string
			remaining  int
			resetAfter time.Duration
			retry      time.Duration
		}{
			{0, "alice", 1, 10 * time.Second, 0},
			{2 * time.Second, "alice", 0, 8 * time.Second, 0},
			{6 * time.Second, "alice", 0, 2 * time.Second, 2 * time.Second},
			{0, "bob", 1, 10 * time.Second, 0},
			{2*time.Second - time.Nanosecond, "alice", 0, time.Nanosecond, time.Nanosecond},
			{time.Nanosecond, "alice", 0, 2 * time.Second, 0},
			{0, "alice", 0, 2 * time.Second, 2 * time.Second},
			{2 * time.Second, "alice", 0, 8 * time.Second, 0},
		} {
			time.Sleep(step.advance)
			want := WindowResult{Remaining: step.remaining, ResetAt: time.Now().Add(step.resetAfter), RetryAfter: step.retry}
			if got := window.Allow(step.key); got != want {
				t.Fatalf("Allow(%q) after advancing %v = %+v, want %+v", step.key, step.advance, got, want)
			}
		}
	})
}

func TestMemoryWindowConcurrentRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const limit = 7
		window := NewMemoryWindow(limit, time.Minute)
		const requests = 100
		results := make(chan time.Duration, requests)
		for range requests {
			go func() {
				results <- window.Allow("alice").RetryAfter
			}()
		}
		allowed := 0
		for range requests {
			switch retry := <-results; retry {
			case 0:
				allowed++
			case time.Minute:
			default:
				t.Fatalf("unexpected retry duration %v", retry)
			}
		}
		if allowed != limit {
			t.Fatalf("allowed %d requests, want %d", allowed, limit)
		}
	})
}

func TestMemoryWindowReclaimsIdleKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		window := NewMemoryWindow(1, time.Minute)
		window.Allow("idle")
		time.Sleep(50 * time.Second)
		window.Allow("active")
		time.Sleep(10 * time.Second)
		window.Allow("new")
		if _, exists := window.requests["idle"]; exists {
			t.Fatal("expired identity still occupies the window")
		}
		if retry := window.Allow("active").RetryAfter; retry != 50*time.Second {
			t.Fatalf("active identity retry = %v, want 50s", retry)
		}
	})
}
