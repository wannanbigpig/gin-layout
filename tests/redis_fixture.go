package tests

import (
	"fmt"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/testutil/redistest"
)

// prepareTestRedis 将已启用的 Redis 和独立队列连接改为当前测试进程的临时实例。
func prepareTestRedis(cfg *config.Conf) (cleanup func(), err error) {
	closeRedis := func() {}
	if cfg.Redis.Enable {
		server, closeServer, err := redistest.StartMiniredis()
		if err != nil {
			return nil, fmt.Errorf("启动测试 Redis: %w", err)
		}
		cfg.Redis.Host, cfg.Redis.Port, cfg.Redis.Password = server.Host(), server.Port(), ""
		closeRedis = closeServer
	}
	if !cfg.Queue.Enable || cfg.Queue.UseDefaultRedis {
		return closeRedis, nil
	}

	server, closeQueue, err := redistest.StartMiniredis()
	if err != nil {
		closeRedis()
		return nil, fmt.Errorf("启动测试队列 Redis: %w", err)
	}
	cfg.Queue.Redis.Host, cfg.Queue.Redis.Port, cfg.Queue.Redis.Password = server.Host(), server.Port(), ""
	return func() {
		closeQueue()
		closeRedis()
	}, nil
}
