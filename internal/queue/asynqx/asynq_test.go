package asynqx

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
)

func TestAsynqClientsCloseOwnedRedisPools(t *testing.T) {
	cfg := &config.Conf{Queue: autoload.QueueConfig{
		Enable: true,
		Redis:  autoload.QueueRedisConfig{Host: "127.0.0.1", Port: "6379"},
	}}
	p, err := NewPublisher(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.(io.Closer).Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.(*publisher).broker.Ping(t.Context()).Err(); !errors.Is(err, redis.ErrClosed) {
		t.Fatalf("expected the Redis pool shared with Asynq to be closed, got %v", err)
	}
	i, err := NewInspector(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := i.(io.Closer).Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := i.GetAllQueueStats(t.Context()); !errors.Is(err, redis.ErrClosed) {
		t.Fatalf("expected the inspector pool to be closed, got %v", err)
	}
}

func TestPrefixedQueueName(t *testing.T) {
	if got := prefixedQueueName("go_layout", "audit"); got != "go_layout:audit" {
		t.Fatalf("unexpected prefixed queue: %s", got)
	}
	if got := unprefixQueueName("go_layout", "go_layout:audit"); got != "audit" {
		t.Fatalf("unexpected unprefixed queue: %s", got)
	}
	if got := prefixedQueueName("", "audit"); got != "audit" {
		t.Fatalf("unexpected queue without namespace: %s", got)
	}
}

func TestMapOptions(t *testing.T) {
	options := mapOptions("go_layout", []queue.JobOption{
		queue.WithMaxRetry(3),
		queue.WithQueue("audit"),
		queue.WithTimeout(10 * time.Second),
		queue.WithTaskID("task-1"),
	})
	if len(options) != 4 {
		t.Fatalf("expected 4 options, got %d", len(options))
	}

	assertOption := func(index int, wantType asynq.OptionType, wantValue any) {
		if options[index].Type() != wantType {
			t.Fatalf("option %d type mismatch: got %v want %v", index, options[index].Type(), wantType)
		}
		if options[index].Value() != wantValue {
			t.Fatalf("option %d value mismatch: got %#v want %#v", index, options[index].Value(), wantValue)
		}
	}

	assertOption(0, asynq.MaxRetryOpt, 3)
	assertOption(1, asynq.QueueOpt, "go_layout:audit")
	assertOption(2, asynq.TimeoutOpt, 10*time.Second)
	assertOption(3, asynq.TaskIDOpt, "task-1")
}

func TestNewRedisConnOptUsesDefaultRedis(t *testing.T) {
	cfg := &config.Conf{
		Redis: autoload.RedisConfig{
			Enable:   true,
			Host:     "127.0.0.1",
			Port:     "6380",
			Password: "default-pass",
			Database: 3,
		},
		Queue: autoload.QueueConfig{
			Enable:          true,
			UseDefaultRedis: true,
		},
	}

	opt, err := newRedisConnOpt(cfg)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if opt.Addr != "127.0.0.1:6380" {
		t.Fatalf("unexpected addr: %s", opt.Addr)
	}
	if opt.Password != "default-pass" || opt.DB != 3 {
		t.Fatalf("unexpected redis option: %+v", opt)
	}
	assertQueueRedisTimeouts(t, opt)
}

func TestNewRedisConnOptUsesQueueRedis(t *testing.T) {
	cfg := &config.Conf{
		Redis: autoload.RedisConfig{
			Enable: false,
		},
		Queue: autoload.QueueConfig{
			Enable:          true,
			UseDefaultRedis: false,
			Redis: autoload.QueueRedisConfig{
				Host:     "10.0.0.8",
				Port:     "6381",
				Password: "queue-pass",
				Database: 6,
			},
		},
	}

	opt, err := newRedisConnOpt(cfg)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if opt.Addr != "10.0.0.8:6381" {
		t.Fatalf("unexpected addr: %s", opt.Addr)
	}
	if opt.Password != "queue-pass" || opt.DB != 6 {
		t.Fatalf("unexpected redis option: %+v", opt)
	}
	assertQueueRedisTimeouts(t, opt)
}

func assertQueueRedisTimeouts(t *testing.T, opt asynq.RedisClientOpt) {
	t.Helper()
	client := opt.MakeRedisClient().(*redis.Client)
	defer client.Close()
	options := client.Options()
	if options.ReadTimeout != 3*time.Second || options.WriteTimeout != 3*time.Second {
		t.Fatalf("unexpected queue Redis timeouts: read=%s write=%s", options.ReadTimeout, options.WriteTimeout)
	}
}

func TestNewRedisConnOptReturnsErrorWhenDefaultRedisDisabled(t *testing.T) {
	cfg := &config.Conf{
		Redis: autoload.RedisConfig{
			Enable: false,
			Host:   "127.0.0.1",
			Port:   "6379",
		},
		Queue: autoload.QueueConfig{
			Enable:          true,
			UseDefaultRedis: true,
		},
	}

	if _, err := newRedisConnOpt(cfg); err == nil {
		t.Fatal("expected error when default redis is disabled")
	}
}

// TestManagedRedeliveryConflict 区分受管任务重发和普通自定义任务 ID 冲突。
func TestManagedRedeliveryConflict(t *testing.T) {
	redisServer := miniredis.RunT(t)
	cfg := &config.Conf{Queue: autoload.QueueConfig{Enable: true, Namespace: "test", Redis: autoload.QueueRedisConfig{Host: redisServer.Host(), Port: redisServer.Port()}}}
	client, err := NewPublisher(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.(io.Closer).Close()
	for _, id := range []string{taskkit.NewTaskID(), "managed:old-manual"} {
		job := queue.NewJSONJob("report:generate", "default", map[string]int{"id": 1}, queue.WithTaskID(id))
		if _, err := client.Enqueue(t.Context(), job); err != nil {
			t.Fatal(err)
		}
		info, err := client.Enqueue(t.Context(), job)
		if taskkit.Managed(id) {
			if err != nil || info.ID != id || info.Queue != "default" {
				t.Fatalf("duplicate managed delivery = %+v, %v", info, err)
			}
		} else if !errors.Is(err, asynq.ErrTaskIDConflict) {
			t.Fatalf("expected original conflict, got %v", err)
		}
	}
}
