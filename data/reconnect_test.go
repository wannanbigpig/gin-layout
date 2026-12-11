package data

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/wannanbigpig/gin-layout/config"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestMysqlConcurrentReconnect(t *testing.T) {
	t.Cleanup(backupMysqlState())
	mysqlConnection.value.Store(nil)
	mysqlConnection.health = newRuntimeHealthCache(defaultRuntimeHealthTTL)
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) { cfg.Mysql.Enable = true }))
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	testConcurrentReconnect(t, db, &openMysqlFunc, MysqlDB, MysqlInitError, MysqlRuntimeStatus, ReloadMysql, backupMysqlState)
}

func TestRedisConcurrentReconnect(t *testing.T) {
	t.Cleanup(backupRedisState())
	redisConnection.value.Store(nil)
	redisConnection.health = newRuntimeHealthCache(defaultRuntimeHealthTTL)
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) { cfg.Redis.Enable = true }))
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:0"})
	t.Cleanup(func() { _ = client.Close() })
	previousProbe := redisRuntimeProbe
	redisRuntimeProbe = func(*redis.Client) error { return nil }
	t.Cleanup(func() { redisRuntimeProbe = previousProbe })
	testConcurrentReconnect(t, client, &openRedisFunc, RedisClient, GetRedisInitError, RedisRuntimeStatus, ReloadRedis, backupRedisState)
}

func testConcurrentReconnect[T any](t *testing.T, connected *T, opener *func(*config.Conf) (*T, error),
	current func() *T, initError func() error, status func() RuntimeHealthStatus,
	reload func(*config.Conf) error, backup func() func()) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		var available atomic.Bool
		var attempts atomic.Int32
		dialErr := errors.New("connection unavailable")
		*opener = func(*config.Conf) (*T, error) {
			attempts.Add(1)
			if !available.Load() {
				return nil, dialErr
			}
			return connected, nil
		}

		checkReaders := func(want *T, wantErr error, wantAttempts int32) {
			t.Helper()
			start := make(chan struct{})
			var readers sync.WaitGroup
			for range 32 {
				readers.Go(func() {
					<-start
					if before := initError(); before != nil && before != dialErr {
						t.Errorf("unexpected previously published error: %v", before)
					}
					if got := current(); got != want {
						t.Errorf("unexpected connection: got %p, want %p", got, want)
					}
					if got := initError(); got != wantErr {
						t.Errorf("initialization error: got %v, want %v", got, wantErr)
					}
					if got := status(); got.Ready != (want != nil) || got.Error != wantErr {
						t.Errorf("unexpected runtime status: %+v", got)
					}
				})
			}
			close(start)
			readers.Wait()
			if got := attempts.Load(); got != wantAttempts {
				t.Fatalf("dial attempts: got %d, want %d", got, wantAttempts)
			}
		}

		// 保存尚未建连的现场，复用同一份故障场景验证两种恢复入口。
		reset := backup()
		checkReaders(nil, dialErr, 1)
		available.Store(true)
		time.Sleep(time.Second - time.Nanosecond)
		checkReaders(nil, dialErr, 1)
		time.Sleep(time.Nanosecond)
		checkReaders(connected, nil, 2)
		checkReaders(connected, nil, 2)

		reset()
		available.Store(false)
		checkReaders(nil, dialErr, 3)
		available.Store(true)
		if err := reload(config.GetConfig()); err != nil {
			t.Fatalf("explicit reload during backoff: %v", err)
		}
		checkReaders(connected, nil, 4)

		reset()
		checkReaders(connected, nil, 5)
	})
}
