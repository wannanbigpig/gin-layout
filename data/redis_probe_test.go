package data

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type probeReadObserver struct {
	net.Conn
	finished chan error
}

func (c probeReadObserver) Read(buf []byte) (int, error) {
	n, err := c.Conn.Read(buf)
	if err != nil {
		c.finished <- err
	}
	return n, err
}

func TestRedisProbeBoundsHandshakeAfterSlowDial(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	go io.Copy(io.Discard, serverConn) // Accept the handshake without replying.
	readFinished := make(chan error, 1)
	const budget = 400 * time.Millisecond
	client := redis.NewClient(&redis.Options{
		Dialer: func(ctx context.Context, _, _ string) (net.Conn, error) {
			select {
			case <-time.After(300 * time.Millisecond):
				return probeReadObserver{clientConn, readFinished}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		ReadTimeout:  -1,
		WriteTimeout: -1,
		MaxRetries:   -1,
	})
	defer client.Close()

	start := time.Now()
	if err := pingRedis(client, budget); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("probe error = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > budget+150*time.Millisecond {
		t.Fatalf("probe took %s with a %s budget", elapsed, budget)
	}
	// The read left behind by the total deadline must also have a finite lifetime.
	select {
	case err := <-readFinished:
		var netErr net.Error
		if !errors.As(err, &netErr) || !netErr.Timeout() {
			t.Fatalf("handshake read returned %v, want an I/O timeout", err)
		}
	case <-time.After(time.Second):
		t.Fatal("handshake read continued after its socket timeout")
	}
	require.Eventually(t, func() bool {
		stats := client.PoolStats()
		return stats.StaleConns > 0 && stats.TotalConns == 0
	}, time.Second, 5*time.Millisecond, "probe kept its shared pool slot")
	if opts := client.Options(); opts.ReadTimeout != 0 || opts.WriteTimeout != 0 || opts.ContextTimeoutEnabled {
		t.Fatalf("probe changed shared client timeouts")
	}
}

func TestRedisProbeKeepsShortConfiguredReadTimeout(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	peerDone := make(chan error, 1)
	go func() {
		var buf [512]byte
		for {
			if _, err := serverConn.Read(buf[:]); err != nil {
				peerDone <- err
				return
			}
		}
	}()
	client := redis.NewClient(&redis.Options{
		Dialer:       func(context.Context, string, string) (net.Conn, error) { return clientConn, nil },
		ReadTimeout:  30 * time.Millisecond,
		WriteTimeout: 5 * time.Second,
		MaxRetries:   -1,
	})
	defer client.Close()

	start := time.Now()
	if err := pingRedis(client, time.Second); err == nil {
		t.Fatal("probe succeeded without a handshake response")
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("probe extended the configured read timeout: %s", elapsed)
	}

	t.Run("failed handshake closes transport", func(t *testing.T) {
		select {
		case err := <-peerDone:
			require.ErrorIs(t, err, io.EOF)
		case <-time.After(time.Second):
			t.Fatal("Redis handshake failed, but the peer did not receive EOF while the client remained open")
		}
	})
}

func TestRedisProbeKeepsIndependentReadAndWriteTimeouts(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	const ping = "*1\r\n$4\r\nping\r\n"
	go func() {
		defer serverConn.Close()
		for _, step := range []struct {
			request string
			reply   string
			delay   time.Duration
		}{
			{"*2\r\n$5\r\nhello\r\n$1\r\n2\r\n", "-ERR unknown command 'hello'\r\n", 0},
			{ping, "+PONG\r\n", 0},
			{ping, "+PONG\r\n", 100 * time.Millisecond},
		} {
			request := make([]byte, len(step.request))
			if _, err := io.ReadFull(serverConn, request); err != nil || string(request) != step.request {
				return
			}
			time.Sleep(step.delay)
			if _, err := io.WriteString(serverConn, step.reply); err != nil {
				return
			}
		}
	}()
	client := redis.NewClient(&redis.Options{
		Dialer:          func(context.Context, string, string) (net.Conn, error) { return clientConn, nil },
		ReadTimeout:     3 * time.Second,
		WriteTimeout:    20 * time.Millisecond,
		MaxRetries:      -1,
		Protocol:        2,
		DisableIdentity: true,
	})
	defer client.Close()

	require.NoError(t, client.Ping(context.Background()).Err(), "warm up the shared connection")
	require.NoError(t, pingRedis(client, 500*time.Millisecond), "write timeout must not shorten the PONG read")
}
