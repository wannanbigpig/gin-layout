package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/wannanbigpig/gin-layout/cmd/cron"
	"github.com/wannanbigpig/gin-layout/cmd/service"
	"github.com/wannanbigpig/gin-layout/cmd/worker"
	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/data"
)

func TestRuntimeCommandsRejectUnavailableBusinessCache(t *testing.T) {
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Cache.Driver = autoload.CacheDriverRedis
		cfg.AllowDegradedStartup = true
		cfg.Redis.Enable = true
		cfg.Redis.Host, cfg.Redis.Port = "127.0.0.1", "0"
		cfg.Queue.Enable, cfg.Queue.UseDefaultRedis = true, false
	}))
	if err := data.CloseRedis(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.CloseRedis() })
	for _, command := range []*cobra.Command{service.Cmd, worker.Cmd, cron.Cmd} {
		t.Run(command.Name(), func(t *testing.T) {
			err := command.PreRunE(command, nil)
			if err == nil || !strings.Contains(err.Error(), "cache.driver=redis") {
				t.Fatalf("startup returned %v", err)
			}
		})
	}
}
