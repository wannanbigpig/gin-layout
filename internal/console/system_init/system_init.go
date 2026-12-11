package system_init

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/config"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/service/system"
)

const (
	// 终端危险操作提示的红色转义序列。
	ansiRed = "\033[31m"
	// 终端危险操作标题的加粗红色转义序列。
	ansiBoldRed = "\033[1;31m"
	// 结束终端高亮，恢复默认文字样式。
	ansiReset = "\033[0m"
	// 交互式数据库重建要求输入的备份确认文本。
	backupConfirmationText = "已备份"
)

var (
	// initSystemAssumeYes 表示已通过 --yes 确认重建操作，仍须确认备份和目标库名。
	initSystemAssumeYes bool
	// initSystemDatabase 保存操作者确认的数据库名，重建前必须与 mysql.database 一致。
	initSystemDatabase string
	// initSystemBackupOK 记录操作者通过 --backup-confirmed 声明目标数据库已有备份。
	initSystemBackupOK bool

	// errInitSystemCancelled 标识操作者放弃备份确认，命令据此正常退出。
	errInitSystemCancelled = errors.New("init-system cancelled")

	// InitSystemCmd 手动执行初始化系统命令
	InitSystemCmd = &cobra.Command{
		Use:   "init-system",
		Short: "Initialize system data manually",
		Long: `This command manually initializes the system data, which includes:
1. Rollback all database migrations
2. Re-execute all migrations
3. Re-initialize API routes
4. Rebuild final user API permissions

This is the same task that runs automatically at 2:00 AM daily.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runInitSystem(os.Stdin, os.Stdout)
		},
	}
)

// init 为系统重建命令注册确认、备份声明和目标库名参数。
func init() {
	InitSystemCmd.Flags().BoolVarP(&initSystemAssumeYes, "yes", "y", false, "Skip ordinary confirmation prompt; destructive database confirmation is still required")
	InitSystemCmd.Flags().StringVar(&initSystemDatabase, "confirm-database", "", "Database name that must match mysql.database to confirm destructive reset")
	InitSystemCmd.Flags().BoolVar(&initSystemBackupOK, "backup-confirmed", false, "Confirm that the target database has been backed up before destructive reset")
}

// runInitSystem 执行初始化系统
func runInitSystem(in io.Reader, out io.Writer) error {
	cfg := config.GetConfig()
	reader := bufio.NewReader(in)
	printDangerousResetWarning(out, cfg)

	if !initSystemAssumeYes {
		ok, err := readYesNo(reader, out, "此命令将清空当前数据库对象并重建系统数据。是否继续？ [Y/N]: ")
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintln(out, "操作已取消。")
			return nil
		}
	}

	if err := confirmDangerousReset(reader, out, cfg); err != nil {
		if errors.Is(err, errInitSystemCancelled) {
			fmt.Fprintln(out, "操作已取消。")
			return nil
		}
		return err
	}

	fmt.Fprintln(out, "开始执行初始化系统任务...")
	log.Logger.Info("手动执行初始化系统任务")

	if err := system.ReinitializeSystemData(); err != nil {
		log.Logger.Error("初始化系统任务执行失败", zap.Error(err))
		fmt.Fprintf(out, "初始化系统失败: %v\n", err)
		return err
	}

	fmt.Fprintln(out, "初始化系统任务执行完成！")
	log.Logger.Info("手动执行初始化系统任务完成")
	return nil
}

// printDangerousResetWarning 显示即将重建的目标数据库和环境，提醒操作者核对。
func printDangerousResetWarning(out io.Writer, cfg *config.Conf) {
	appEnvValue, baseURLValue, mysqlHostValue, mysqlUsernameValue, mysqlTablePrefixValue := "", "", "", "", ""
	var mysqlPortValue uint16
	if cfg != nil {
		appEnvValue = cfg.AppEnv
		baseURLValue = cfg.BaseURL
		mysqlHostValue = cfg.Mysql.Host
		mysqlPortValue = cfg.Mysql.Port
		mysqlUsernameValue = cfg.Mysql.Username
		mysqlTablePrefixValue = cfg.Mysql.TablePrefix
	}
	mysqlTablePrefixDisplay := mysqlTablePrefixValue
	if strings.TrimSpace(mysqlTablePrefixDisplay) == "" {
		mysqlTablePrefixDisplay = "(empty)"
	}

	fmt.Fprintln(out, colorRed("============================================================", true))
	fmt.Fprintln(out, colorRed("危险操作：init-system 会删除当前配置数据库中的所有对象和数据，然后重新执行 migrations。", true))
	fmt.Fprintln(out, colorRed("请确认目标库无误，并且已经完成可恢复的数据备份。", true))
	fmt.Fprintln(out, colorRed("============================================================", true))
	fmt.Fprintln(out, "当前配置：")
	fmt.Fprintf(out, "  app_env: %s\n", valueOrUnknown(appEnvValue))
	fmt.Fprintf(out, "  debug: %v\n", cfg != nil && cfg.Debug)
	fmt.Fprintf(out, "  base_url: %s\n", valueOrUnknown(baseURLValue))
	fmt.Fprintln(out, "当前 MySQL：")
	fmt.Fprintf(out, "  enable: %v\n", cfg != nil && cfg.Mysql.Enable)
	fmt.Fprintf(out, "  host: %s\n", valueOrUnknown(mysqlHostValue))
	fmt.Fprintf(out, "  port: %d\n", mysqlPortValue)
	fmt.Fprintf(out, "  database: %s\n", valueOrUnknown(mysqlDatabase(cfg)))
	fmt.Fprintf(out, "  username: %s\n", valueOrUnknown(mysqlUsernameValue))
	fmt.Fprintf(out, "  password: (hidden)\n")
	fmt.Fprintf(out, "  table_prefix: %s\n", mysqlTablePrefixDisplay)
	fmt.Fprintln(out)
}

// confirmDangerousReset 在重建前核对备份确认和目标库名，防止清空错误的库。
func confirmDangerousReset(reader *bufio.Reader, out io.Writer, cfg *config.Conf) error {
	expectedDatabase := strings.TrimSpace(mysqlDatabase(cfg))
	if expectedDatabase == "" {
		return fmt.Errorf("mysql.database 为空，拒绝执行 init-system")
	}

	if !initSystemBackupOK {
		backupText, err := readLine(reader, out, fmt.Sprintf("请确认已经备份目标库。请输入 %q 继续: ", backupConfirmationText))
		if err != nil {
			return err
		}
		if backupText != backupConfirmationText {
			return errInitSystemCancelled
		}
	} else {
		fmt.Fprintln(out, "已通过 --backup-confirmed 确认备份。")
	}

	inputDatabase := strings.TrimSpace(initSystemDatabase)
	if inputDatabase == "" {
		var err error
		inputDatabase, err = readLine(reader, out, fmt.Sprintf("请再次输入当前数据库名 %q 继续清空并重建: ", expectedDatabase))
		if err != nil {
			return err
		}
	}
	if inputDatabase != expectedDatabase {
		return fmt.Errorf("数据库确认失败：输入 %q 与当前配置 mysql.database=%q 不一致", inputDatabase, expectedDatabase)
	}

	return nil
}

// readYesNo 显示确认提示，将 y 或 yes 识别为同意。
func readYesNo(reader *bufio.Reader, out io.Writer, prompt string) (bool, error) {
	input, err := readLine(reader, out, prompt)
	if err != nil {
		return false, err
	}
	switch strings.ToLower(input) {
	case "y", "yes":
		return true, nil
	default:
		return false, nil
	}
}

// readLine 输出交互提示，并读取一行去掉首尾空白后的输入。
func readLine(reader *bufio.Reader, out io.Writer, prompt string) (string, error) {
	fmt.Fprint(out, prompt)
	input, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		log.Logger.Error("Failed to read user input", zap.Error(err))
		_, _ = fmt.Fprintln(os.Stderr, "reading standard input:", err)
		return "", err
	}
	return strings.TrimSpace(input), nil
}

// colorRed 为终端警告添加红色或加粗红色显示样式。
func colorRed(message string, bold bool) string {
	if bold {
		return ansiBoldRed + message + ansiReset
	}
	return ansiRed + message + ansiReset
}

// mysqlDatabase 读取配置中的目标数据库名，缺少配置时返回空串。
func mysqlDatabase(cfg *config.Conf) string {
	if cfg == nil {
		return ""
	}
	return cfg.Mysql.Database
}

// valueOrUnknown 为警告信息中缺失的配置值提供可辨认的占位文本。
func valueOrUnknown(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(unknown)"
	}
	return value
}
