package demo

import (
	"fmt"

	"github.com/spf13/cobra"
)

var (
	// Cmd 演示如何读取命令行选项并将其输出到控制台。
	Cmd = &cobra.Command{
		Use:     "demo",
		Short:   "这是一个demo",
		Example: "go-layout command demo",
		RunE: func(cmd *cobra.Command, args []string) error {
			demo()
			return nil
		},
	}
	// test 保存 demo 命令 --test 传入的示例文本。
	test string
)

// init 为示例命令注册测试参数。
func init() {
	Cmd.Flags().StringVarP(&test, "test", "t", "test", "测试接收参数")
}

// demo 输出示例问候语和命令行传入的测试值。
func demo() {
	fmt.Println("hello console!", test)
}
