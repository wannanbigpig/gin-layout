package tests

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
	taskcron "github.com/wannanbigpig/gin-layout/internal/cron"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	"github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/routers"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
	"github.com/wannanbigpig/gin-layout/internal/service/system"
)

var (
	// prepareTestEnvironmentOnce 初始化本测试进程的依赖，供所有用例复用。
	prepareTestEnvironmentOnce = sync.OnceValue(prepareTestEnvironment)
	// closeTestEnvironment 在测试进程退出前关闭本进程创建的资源。
	closeTestEnvironment func() error
)

// RunWithTestEnvironment 执行测试入口，在 os.Exit 前清理已初始化的隔离环境。
func RunWithTestEnvironment(run func() int) (exitCode int) {
	defer func() {
		if closeTestEnvironment != nil {
			if err := closeTestEnvironment(); err != nil {
				_, _ = fmt.Fprintln(os.Stderr, "清理接口测试环境失败:", err)
				if exitCode == 0 {
					exitCode = 1
				}
			}
		}
	}()
	return run()
}

// SetupRouter 初始化测试用路由。
func SetupRouter() (*gin.Engine, error) {
	if err := prepareTestEnvironmentOnce(); err != nil {
		return nil, err
	}
	return routers.SetRouters()
}

// prepareTestEnvironment 在启动应用依赖前准备本进程独占的数据库、缓存和文件目录。
func prepareTestEnvironment() (err error) {
	rootPath, err := projectRootPath()
	if err != nil {
		return err
	}
	configPath, err := testConfigPath(rootPath)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "go-layout-interface-")
	if err != nil {
		return fmt.Errorf("创建接口测试目录: %w", err)
	}
	cleanups := []func() error{func() error { return os.RemoveAll(dir) }}
	closeFixtures := func() error {
		var cleanupErr error
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanupErr = errors.Join(cleanupErr, cleanups[i]())
		}
		return cleanupErr
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, closeFixtures())
		}
	}()

	// 配置快照仅供当前进程使用，原测试配置的热更新不能切换已隔离的连接。
	rawConfig, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("读取测试配置失败: %w", err)
	}
	snapshot := filepath.Join(dir, "config"+filepath.Ext(configPath))
	if err := os.WriteFile(snapshot, rawConfig, 0600); err != nil {
		return fmt.Errorf("保存测试配置快照失败: %w", err)
	}
	if err := config.InitConfig(snapshot); err != nil {
		return fmt.Errorf("加载测试配置失败: %w", err)
	}
	cfg := config.CloneConf(config.GetConfig())
	cfg.BasePath = dir
	cfg.Mysql.PrintSql = false

	ctx, cancel := context.WithTimeout(context.Background(), testMySQLTimeout)
	defer cancel()
	cleanupMySQL, err := prepareTestMySQL(ctx, cfg)
	if err != nil {
		return err
	}
	cleanups = append(cleanups, cleanupMySQL)
	cleanupRedis, err := prepareTestRedis(cfg)
	if err != nil {
		return err
	}
	cleanups = append(cleanups, func() error {
		cleanupRedis()
		return nil
	})

	// 测试进程结束前一直保留私有配置，避免异步清理回退到原连接。
	config.ReplaceConfigForTesting(cfg)
	if err := logger.InitLogger(); err != nil {
		return err
	}
	cleanups = append(cleanups, closeTestData)
	if err := data.InitData(); err != nil {
		return err
	}
	if status := data.MysqlRuntimeStatus(); !status.Ready {
		return fmt.Errorf("临时测试库 %s 不可用: %w", cfg.Mysql.Database, status.Error)
	}
	if err := taskcron.SyncBuiltinDefinitionsIfAvailable(config.GetConfig()); err != nil {
		return fmt.Errorf("同步测试库内置任务: %w", err)
	}
	if err := system.InitApiRoutes(); err != nil {
		return fmt.Errorf("初始化测试库路由与权限: %w", err)
	}
	closeTestEnvironment = closeFixtures
	return nil
}

// closeTestData 排空请求和登录日志后再关闭本进程的数据源。
func closeTestData() error {
	const drainTimeout = 3 * time.Second
	var drainErr error
	if !middleware.WaitWebSocketAudits(drainTimeout) {
		drainErr = errors.New("等待接口测试 WebSocket 审计超时")
	}
	if drained, pending := middleware.StopAuditLogQueueDrain(drainTimeout); !drained {
		drainErr = errors.Join(drainErr, fmt.Errorf("等待接口测试审计日志超时，剩余 %d 条", pending))
	}
	auth.StopLoginLogWorker(drainTimeout)
	// 关闭数据源后，迟到的后台回调也不能重新打开已结束的测试连接。
	config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Mysql.Enable = false
		cfg.Redis.Enable = false
		cfg.Queue.Enable = false
	})
	return errors.Join(drainErr, data.Shutdown())
}

// testConfigPath 解析接口测试专用配置路径，不与业务 config.yaml 混用。
//
// 解析顺序：
//  1. 环境变量 GOTEST_CONFIG（或 TEST_CONFIG）
//  2. 项目根目录 config.test.yaml
//
// 两者都不存在时失败，不回退业务配置。
func testConfigPath(projectRoot string) (string, error) {
	if v := strings.TrimSpace(os.Getenv("GOTEST_CONFIG")); v != "" {
		return resolveConfigFile(projectRoot, v, "GOTEST_CONFIG")
	}
	if v := strings.TrimSpace(os.Getenv("TEST_CONFIG")); v != "" {
		return resolveConfigFile(projectRoot, v, "TEST_CONFIG")
	}

	candidate := filepath.Join(projectRoot, "config.test.yaml")
	fileInfo, err := os.Stat(candidate)
	if err != nil {
		return "", fmt.Errorf("缺少测试配置 %s：请复制 config/config.test.yaml.example 为 config.test.yaml 并指向专用测试库，或设置 GOTEST_CONFIG 指向测试配置文件（不要使用业务 config.yaml）", candidate)
	}
	if fileInfo.IsDir() {
		return "", fmt.Errorf("测试配置路径是目录: %s", candidate)
	}
	return candidate, nil
}

// resolveConfigFile 解析环境变量指定的配置路径。
// 相对路径按项目根目录解析，避免 go test 以包目录为 cwd 时找不到文件。
func resolveConfigFile(projectRoot, path, source string) (string, error) {
	if !filepath.IsAbs(path) {
		// 先尝试相对项目根；再退回相对当前工作目录（兼容从仓库根设置绝对语义的相对路径）
		candidate := filepath.Join(projectRoot, path)
		if _, err := os.Stat(candidate); err == nil {
			path = candidate
		} else {
			path = filepath.Clean(path)
		}
	}
	fileInfo, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("%s 指向的配置不存在: %s（已按项目根与 cwd 解析）", source, path)
	}
	if fileInfo.IsDir() {
		return "", fmt.Errorf("%s 指向的配置是目录: %s", source, path)
	}
	return path, nil
}

// projectRootPath 返回项目根目录路径。
func projectRootPath() (string, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "", fmt.Errorf("failed to resolve project root path")
	}
	return filepath.Dir(filepath.Dir(file)), nil
}
