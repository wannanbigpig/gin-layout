package limiter

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestRedisWindowOnlyCountsAllowedRequests(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	const key = "GET:/items:user:9"
	const window = 10*time.Millisecond + 7*time.Microsecond
	start := time.Unix(1780000000, 987654000)
	firstReset := start.Add(window)
	server.SetTime(start)
	require.NoError(t, client.HSet(ctx, "rate_limit:"+key, "tokens", "0").Err())

	check := func(remaining int, reset time.Time, retry time.Duration) {
		t.Helper()
		result, err := AllowRedisWindow(ctx, client, key, 2, window)
		require.NoError(t, err)
		require.Equal(t, remaining, result.Remaining)
		require.WithinDuration(t, reset, result.ResetAt, 0)
		require.Equal(t, retry, result.RetryAfter)
	}
	advance := func(delta time.Duration) {
		start = start.Add(delta)
		server.FastForward(delta)
		server.SetTime(start)
	}

	check(1, firstReset, 0)
	advance(4 * time.Millisecond)
	secondReset := start.Add(window)
	check(0, firstReset, 0)
	const storageKey = "rate_limit:window:" + key
	ttl := server.TTL(storageKey)
	require.Positive(t, ttl)
	advance(window - 4*time.Millisecond - time.Microsecond)
	check(0, firstReset, time.Microsecond)
	require.Equal(t, int64(2), client.ZCard(ctx, storageKey).Val())
	require.Equal(t, ttl-(window-4*time.Millisecond-time.Microsecond), server.TTL(storageKey))
	advance(time.Microsecond)
	check(0, secondReset, 0)
	check(0, secondReset, 4*time.Millisecond)
	advance(4 * time.Millisecond)
	check(0, firstReset.Add(window), 0)
	require.Equal(t, "0", client.HGet(ctx, "rate_limit:"+key, "tokens").Val())
	server.FastForward(window + 2*time.Millisecond)
	require.False(t, server.Exists(storageKey))
}

func TestRedisWindowConcurrentInstancesAtSameTime(t *testing.T) {
	server := miniredis.RunT(t)
	server.SetTime(time.Unix(1780000000, 123456000))
	clients := []*redis.Client{
		redis.NewClient(&redis.Options{Addr: server.Addr()}),
		redis.NewClient(&redis.Options{Addr: server.Addr()}),
	}
	for _, client := range clients {
		t.Cleanup(func() { _ = client.Close() })
	}
	const limit, requests = 7, 24
	var wg sync.WaitGroup
	results := make([]WindowResult, requests)
	errs := make([]error, requests)
	for i := range requests {
		wg.Go(func() {
			results[i], errs[i] = AllowRedisWindow(context.Background(), clients[i%len(clients)], "shared", limit, time.Minute)
		})
	}
	wg.Wait()
	allowed := 0
	for i, result := range results {
		require.NoError(t, errs[i])
		if result.RetryAfter == 0 {
			allowed++
		} else {
			require.Zero(t, result.Remaining)
			require.Equal(t, time.Minute, result.RetryAfter)
		}
	}
	require.Equal(t, limit, allowed)
}

func TestRedisWindowPropagatesStorageErrors(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, server.Set("rate_limit:window:broken", "wrong Redis type"))
	_, err := AllowRedisWindow(context.Background(), client, "broken", 1, time.Minute)
	require.Error(t, err)
}
