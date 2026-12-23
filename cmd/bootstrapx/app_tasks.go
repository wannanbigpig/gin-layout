package bootstrapx

import (
	"sync"

	taskcron "github.com/wannanbigpig/gin-layout/internal/cron"
)

// initializeApplicationTasks 在各进程和扫描命令启动时装配同一份业务声明。
var initializeApplicationTasks = sync.OnceValue(func() error {
	if err := registerApplicationTasks(); err != nil {
		return err
	}
	return taskcron.ValidateApplicationTasks()
})

// registerApplicationTasks 是业务模块调用 taskkit.RegisterAsync 和 RegisterDispatchCron 的集中入口。
func registerApplicationTasks() error {
	return nil
}
