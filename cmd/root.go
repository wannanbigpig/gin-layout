package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/cmd/bootstrapx"
	"github.com/wannanbigpig/gin-layout/cmd/command"
	"github.com/wannanbigpig/gin-layout/cmd/cron"
	"github.com/wannanbigpig/gin-layout/cmd/service"
	"github.com/wannanbigpig/gin-layout/cmd/version"
	"github.com/wannanbigpig/gin-layout/cmd/worker"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/runtime"
)

const (
	// 未指定子命令时显示的使用提示。
	welcomeMessage = "Welcome to go-layout. Use -h to see more commands"
)

var (
	// rootCmd 注册 go-layout 的子命令，并在需要时加载配置、设置时区和初始化日志。
	rootCmd = &cobra.Command{
		Use:           "go-layout",
		Short:         "go-layout",
		SilenceUsage:  true,
		SilenceErrors: true,
		Long: `Gin framework is used as the core of this project to build a scaffold,
based on the project can be quickly completed business development, out of the box 📦`,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if shouldSkipBootstrap(cmd) {
				return nil
			}
			if err := bootstrapx.InitializeConfig(configPath); err != nil {
				return err
			}
			bootstrapx.InitializeTimezone()
			if err := bootstrapx.InitializeLogger(); err != nil {
				return err
			}
			return nil
		},
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("%s\n", welcomeMessage)
		},
	}
	// configPath 保存 --config 指定的配置文件路径，留空时按默认路径查找。
	configPath string
)

// init 注册根命令的参数、子命令和运行时配置重载处理器。
func init() {
	runtime.RegisterConfigReloadHandlers()
	registerFlags()
	registerCommands()
}

// registerFlags 注册命令行标志
func registerFlags() {
	rootCmd.PersistentFlags().StringVarP(&configPath, "config", "c", "", "The absolute path of the configuration file")
}

// shouldSkipBootstrap 判断当前 CLI 操作是否可以跳过应用依赖初始化。
func shouldSkipBootstrap(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	if cmd.Name() == "help" {
		return true
	}
	commandPath := cmd.CommandPath()
	switch commandPath {
	case "go-layout", "go-layout version", "go-layout help", "go-layout command release-check":
		return true
	default:
		return strings.HasPrefix(commandPath, "go-layout completion") ||
			strings.HasPrefix(commandPath, "go-layout __complete")
	}
}

// registerCommands 注册子命令
func registerCommands() {
	rootCmd.AddCommand(version.Cmd) // 查看版本: go-layout version
	rootCmd.AddCommand(completionCmd)
	rootCmd.AddCommand(service.Cmd) // 启动服务: go-layout service
	rootCmd.AddCommand(command.Cmd) // 运行命令: go-layout command demo / go-layout command init api-route
	rootCmd.AddCommand(cron.Cmd)    // 启动计划任务: go-layout cron
	rootCmd.AddCommand(worker.Cmd)  // 启动异步任务 worker: go-layout worker
}

// Execute 执行命令
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		if log.Logger != nil {
			log.Logger.Error("Command execution failed", zap.Error(err))
		}
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
