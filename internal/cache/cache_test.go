package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/wannanbigpig/gin-layout/internal/testutil/redistest"
)

func TestStoreContract(t *testing.T) {
	client := redistest.Start(t)
	for _, test := range []struct {
		name  string
		store *Cache
	}{
		{"memory", NewMemory(10)},
		{"redis", NewRedis(func() *redis.Client { return client })},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			const prefix = "test:[group]*?:"
			key := prefix + "zero"
			raw := []byte("0")
			if err := test.store.Set(ctx, key, raw, 0); err != nil {
				t.Fatal(err)
			}
			raw[0] = '1'
			hit, ok, err := test.store.Get(ctx, key)
			if err != nil || !ok || string(hit) != "0" {
				t.Fatalf("get = %q, %v, %v", hit, ok, err)
			}
			hit[0] = '2'
			if again, _, _ := test.store.Get(ctx, key); string(again) != "0" {
				t.Fatal("caller mutated stored value")
			}
			if err := test.store.Set(ctx, "test:gXXX:keep", nil, 0); err != nil {
				t.Fatal(err)
			}
			if err := test.store.DeletePrefix(ctx, prefix); err != nil {
				t.Fatal(err)
			}
			if _, ok, err := test.store.Get(ctx, key); err != nil || ok {
				t.Fatalf("delete prefix = %v, %v", ok, err)
			}
			if _, ok, err := test.store.Get(ctx, "test:gXXX:keep"); err != nil || !ok {
				t.Fatalf("literal prefix deleted neighbor: %v", err)
			}
			if err := test.store.Set(ctx, key, []byte("expires"), 20*time.Millisecond); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(time.Second)
			for {
				_, ok, err := test.store.Get(ctx, key)
				if err != nil {
					t.Fatal(err)
				}
				if !ok {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("expired value still present")
				}
				time.Sleep(5 * time.Millisecond)
			}
			if err := test.store.Set(ctx, key, nil, -time.Second); err == nil {
				t.Fatal("accepted negative TTL")
			}
		})
	}
}

func TestGetOrLoadTwoRedisInstances(t *testing.T) {
	a := redistest.Start(t)
	b := redis.NewClient(a.Options())
	t.Cleanup(func() { _ = b.Close() })
	writer := NewRedis(func() *redis.Client { return a })
	reader := NewRedis(func() *redis.Client { return b })
	key := Key("test", "business", "count")
	ctx := t.Context()
	var loads int
	count := 0
	load := func(context.Context) (int, error) { loads++; return count, nil }
	for _, store := range []*Cache{writer, reader} {
		got, err := GetOrLoad(ctx, store, key, time.Minute, load)
		if got != 0 || err != nil {
			t.Fatalf("initial: %d, %v", got, err)
		}
	}
	if loads != 1 {
		t.Fatalf("shared zero was not cached, loads=%d", loads)
	}
	count = 4
	if err := writer.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if got, err := GetOrLoad(ctx, reader, key, time.Minute, load); got != 4 || err != nil || loads != 2 {
		t.Fatalf("second instance after invalidation: %d, %v; loads=%d", got, err, loads)
	}
}

func TestGetOrLoadConcurrentAndFallback(t *testing.T) {
	store := NewMemory(2)
	ctx := t.Context()
	var calls atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			value, err := GetOrLoad(ctx, store, "number", time.Minute, func(context.Context) (int, error) {
				calls.Add(1)
				time.Sleep(10 * time.Millisecond)
				return 2, nil
			})
			if value != 2 || err != nil {
				t.Errorf("concurrent load = %d, %v", value, err)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("loads=%d", calls.Load())
	}
	offline := NewRedis(func() *redis.Client { return nil })
	for i := 1; i <= 2; i++ {
		got, err := GetOrLoad(ctx, offline, "number", time.Minute, func(context.Context) (int, error) { return i, nil })
		if got != i || err != nil {
			t.Fatalf("offline query = %d, %v", got, err)
		}
	}
	want := errors.New("database failed")
	_, err := GetOrLoad(ctx, store, "missing", time.Minute, func(context.Context) (int, error) { return 0, want })
	if !errors.Is(err, want) {
		t.Fatal(err)
	}
	if _, hit, err := store.Get(ctx, "missing"); hit || err != nil {
		t.Fatalf("cached a failed query: %v, %v", hit, err)
	}
}

func TestMemoryCapacityAndKeyComponents(t *testing.T) {
	ctx := t.Context()
	store := NewMemory(2)
	for _, key := range []string{"a", "b", "c"} {
		if err := store.Set(ctx, key, nil, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, hit, _ := store.Get(ctx, "a"); hit {
		t.Fatal("oldest entry survived eviction")
	}
	if Key("a:b", "c") == Key("a", "b:c") {
		t.Fatal("key components collided")
	}
}
