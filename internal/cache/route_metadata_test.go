package cache

import (
	"context"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/wannanbigpig/gin-layout/internal/testutil/redistest"
)

// TestApiRouteCacheServiceRefreshTempKeyUsesShadowKey 验证刷新使用与正式键隔离的临时键。
func TestApiRouteCacheServiceRefreshTempKeyUsesShadowKey(t *testing.T) {
	if key := routeRefreshKey("generation"); !strings.HasPrefix(key, RouteMetadataHash+":refresh:") || key == RouteMetadataHash {
		t.Fatalf("invalid shadow key: %q", key)
	}
}

// 不同进程并发刷新时，先查到的旧数据库快照不能覆盖已经发布的新值。
func TestCompetingRouteRefreshReadsSourceAgain(t *testing.T) {
	first := redistest.Start(t)
	second := redis.NewClient(first.Options())
	t.Cleanup(func() { _ = second.Close() })
	ctx := context.Background()
	paused, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	readCount := 0
	go func() {
		_, _, err := NewRedisRouteMetadata(first).Refresh(ctx, func() (map[string][]byte, error) {
			readCount++
			if readCount == 1 {
				close(paused)
				<-release
				return map[string][]byte{"GET:/r": []byte("old")}, nil
			}
			return map[string][]byte{"GET:/r": []byte("new")}, nil
		})
		done <- err
	}()
	<-paused
	_, _, err := NewRedisRouteMetadata(second).Refresh(ctx, func() (map[string][]byte, error) {
		return map[string][]byte{"GET:/r": []byte("new")}, nil
	})
	close(release)
	firstErr := <-done
	if err != nil || firstErr != nil {
		t.Fatalf("refresh errors: %v, %v", err, firstErr)
	}
	if raw := first.HGet(ctx, RouteMetadataHash, "GET:/r").Val(); raw != "new" || readCount != 2 {
		t.Fatalf("stale refresh survived: %q, source reads=%d", raw, readCount)
	}
}
