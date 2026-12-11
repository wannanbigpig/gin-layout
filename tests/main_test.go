package tests

import (
	"os"
	"testing"
)

// TestMain 在根路由测试进程退出前清理隔离环境。
func TestMain(m *testing.M) {
	os.Exit(RunWithTestEnvironment(m.Run))
}
