// Package redistest starts an isolated Redis for each test. It never uses application credentials or databases.
package redistest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// Start uses a real Redis on a private Unix socket when installed. The in-process
// server keeps the same contract tests runnable on development and CI machines without redis-server.
func Start(t testing.TB) *redis.Client {
	t.Helper()
	options := &redis.Options{MaxRetries: -1}
	if executable, err := exec.LookPath("redis-server"); err == nil {
		// t.TempDir includes the test name, which can exceed the Unix socket path limit.
		dir, err := os.MkdirTemp("", "rc-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		socket := filepath.Join(dir, "s")
		ctx, cancel := context.WithCancel(context.Background())
		cmd := exec.CommandContext(ctx, executable, "--port", "0", "--unixsocket", socket,
			"--unixsocketperm", "700", "--save", "", "--appendonly", "no", "--dir", dir)
		if err := cmd.Start(); err != nil {
			cancel()
			t.Fatal(err)
		}
		t.Cleanup(func() { cancel(); _ = cmd.Wait() })
		options.Network, options.Addr = "unix", socket
	} else {
		server, closeServer, err := StartMiniredis()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(closeServer)
		options.Addr = server.Addr()
	}
	client := redis.NewClient(options)
	t.Cleanup(func() { _ = client.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for client.Ping(ctx).Err() != nil {
		if ctx.Err() != nil {
			t.Fatalf("isolated Redis did not start: %v", ctx.Err())
		}
		time.Sleep(10 * time.Millisecond)
	}
	return client
}

// StartMiniredis 启动独立的 TCP Redis 测试实例，并让键的 TTL 按实际经过的时间递减。
func StartMiniredis() (*miniredis.Miniredis, func(), error) {
	server, err := miniredis.Run()
	if err != nil {
		return nil, nil, err
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		last := time.Now()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case now := <-ticker.C:
				server.FastForward(now.Sub(last))
				last = now
			case <-stop:
				return
			}
		}
	}()
	shutdown := sync.OnceFunc(func() {
		close(stop)
		<-done
		server.Close()
	})
	return server, shutdown, nil
}
