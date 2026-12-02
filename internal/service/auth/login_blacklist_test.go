package auth

import (
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestBlacklistRedisCooldownAndSingleProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var reader blacklistRedisReader
		client := new(redis.Client)
		current := func() *redis.Client { return client }
		disconnected := func(*redis.Client) (bool, error) { return false, io.EOF }
		skipped := func(*redis.Client) (bool, error) {
			t.Fatal("another request attempted Redis during cooldown or recovery probe")
			return false, nil
		}
		expectCooldown := func() {
			t.Helper()
			if _, err := reader.lookup(current, skipped); !errors.Is(err, errBlacklistCoolingDown) {
				t.Fatalf("expected database fallback, got %v", err)
			}
		}
		if _, err := reader.lookup(current, disconnected); !errors.Is(err, io.EOF) {
			t.Fatalf("first Redis failure: %v", err)
		}
		time.Sleep(3*time.Second - time.Nanosecond)
		expectCooldown()
		time.Sleep(time.Nanosecond)

		const concurrency = 8
		release := make(chan struct{})
		results := make(chan error, concurrency)
		for range concurrency {
			go func() {
				_, err := reader.lookup(current, func(*redis.Client) (bool, error) {
					<-release
					return false, io.EOF
				})
				results <- err
			}()
		}
		synctest.Wait()
		close(release)
		probes := 0
		for range concurrency {
			err := <-results
			if errors.Is(err, io.EOF) {
				probes++
			} else if !errors.Is(err, errBlacklistCoolingDown) {
				t.Fatalf("unexpected recovery result: %v", err)
			}
		}
		if probes != 1 {
			t.Fatalf("%d concurrent requests issued %d Redis probes", concurrency, probes)
		}
		expectCooldown()

		time.Sleep(3 * time.Second)
		for range 2 {
			hit, err := reader.lookup(current, func(*redis.Client) (bool, error) { return true, nil })
			if !hit || err != nil {
				t.Fatalf("recovered Redis must return blacklist hit: hit=%v err=%v", hit, err)
			}
		}
	})
}

func TestBlacklistRedisIgnoresStaleFailureAfterRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var reader blacklistRedisReader
		client := new(redis.Client)
		current := func() *redis.Client { return client }
		failed := func(*redis.Client) (bool, error) { return false, io.EOF }
		healthy := func(*redis.Client) (bool, error) { return true, nil }
		release := make(chan struct{})
		go func() {
			_, _ = reader.lookup(current, func(c *redis.Client) (bool, error) {
				<-release
				return failed(c)
			})
		}()
		synctest.Wait()
		_, _ = reader.lookup(current, failed)
		time.Sleep(3 * time.Second)
		if hit, err := reader.lookup(current, healthy); !hit || err != nil {
			t.Fatalf("recovery probe: hit=%v err=%v", hit, err)
		}
		close(release)
		synctest.Wait()
		if hit, err := reader.lookup(current, healthy); !hit || err != nil {
			t.Fatalf("old result reopened cooldown: hit=%v err=%v", hit, err)
		}
	})
}

func TestBlacklistRedisNewPoolAndCommandError(t *testing.T) {
	var reader blacklistRedisReader
	client := new(redis.Client)
	current := func() *redis.Client { return client }
	_, _ = reader.lookup(current, func(*redis.Client) (bool, error) { return false, io.EOF })
	client = new(redis.Client)
	_, err := reader.lookup(current, func(*redis.Client) (bool, error) { return false, redis.ErrCrossSlot })
	if !errors.Is(err, redis.ErrCrossSlot) {
		t.Fatalf("new pool inherited the old pool's cooldown: %v", err)
	}
	hit, err := reader.lookup(current, func(*redis.Client) (bool, error) { return true, nil })
	if !hit || err != nil {
		t.Fatalf("command error suppressed the next blacklist check: hit=%v err=%v", hit, err)
	}
}
