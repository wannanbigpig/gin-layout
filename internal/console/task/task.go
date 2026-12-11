package task

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/wannanbigpig/gin-layout/config"
	taskcron "github.com/wannanbigpig/gin-layout/internal/cron"
	"github.com/wannanbigpig/gin-layout/internal/jobs"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/queue"
)

// asyncScanRow 表示一项任务在注册表、内置定义和数据库之间的核对结果。
type asyncScanRow struct {
	// 队列注册表中的任务类型标识。
	TaskType string
	// 代码是否随附该任务的内置定义。
	InBuiltin bool
	// 数据库中是否有对应任务定义，数据库可用时才核对。
	InDB bool
	// 任务所属的逻辑队列。
	Queue string
}

var (
	// Cmd 汇集任务注册扫描和内置任务定义同步命令。
	Cmd = &cobra.Command{
		Use:   "task",
		Short: "Task helper commands",
	}

	// scanAsyncCmd 对照队列处理器、内置异步定义和可用的数据库定义，列出缺失或多余的任务。
	scanAsyncCmd = &cobra.Command{
		Use:   "scan-async",
		Short: "Scan registered async queue tasks and compare definitions",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runScanAsync()
		},
	}

	// scanCronCmd 对照内置定时任务与可用的数据库定义，列出缺失或多余的任务。
	scanCronCmd = &cobra.Command{
		Use:   "scan-cron",
		Short: "Scan built-in cron tasks and compare definitions",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runScanCron()
		},
	}

	// syncDefinitionsCmd 将内置异步和定时任务同步到数据库，保留已有运行开关和记录策略。
	syncDefinitionsCmd = &cobra.Command{
		Use:   "sync-definitions",
		Short: "Sync built-in task definitions to database without resetting data",
		Long:  "Sync built-in task definitions to task_definitions. Existing operational settings such as status, allow_manual, allow_retry, and record policies are preserved.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSyncDefinitions()
		},
	}
)

// init 注册任务定义同步、异步任务扫描和定时任务扫描命令。
func init() {
	Cmd.AddCommand(scanAsyncCmd)
	Cmd.AddCommand(scanCronCmd)
	Cmd.AddCommand(syncDefinitionsCmd)
}

// runSyncDefinitions 同步代码内置任务定义，并输出同步结果。
func runSyncDefinitions() error {
	report, err := taskcron.SyncBuiltinDefinitionsWithReportIfAvailable(config.GetConfig())
	if err != nil {
		return err
	}
	if !report.TableAvailable {
		return fmt.Errorf("task_definitions table is not available; run migrations first")
	}

	fmt.Printf("任务定义同步完成：total=%d inserted=%d updated=%d unchanged=%d\n",
		report.Total, report.Inserted, report.Updated, report.Unchanged)
	fmt.Println("已保留线上运营配置：status、allow_manual、allow_retry、record_success_*、record_detail_*。")
	return nil
}

// runScanAsync 对照队列处理器、内置定义和可用的数据库定义，报告异步任务差异。
func runScanAsync() error {
	taskTypes := collectRegistryTaskTypes(jobs.NewRegistry())
	if len(taskTypes) == 0 {
		fmt.Println("未扫描到已注册的异步任务。")
		return nil
	}

	builtinMap := collectBuiltinDefinitionsByKind(model.TaskKindAsync)
	dbMap, dbReady, dbErr := loadDBDefinitionsByKind(model.TaskKindAsync)
	if dbErr != nil {
		return dbErr
	}

	rows := buildAsyncScanRows(taskTypes, builtinMap, dbMap, dbReady)
	printScanRows(rows, dbReady)
	printScanSummary("代码注册异步任务", taskTypes, rows, builtinMap, dbMap, dbReady)
	return nil
}

// runScanCron 对照内置定时任务和数据库定义，输出扫描结果。
func runScanCron() error {
	builtinMap := collectBuiltinDefinitionsByKind(model.TaskKindCron)
	taskTypes := sortedDefinitionCodes(builtinMap)
	if len(taskTypes) == 0 {
		fmt.Println("未扫描到内置定时任务。")
		return nil
	}

	dbMap, dbReady, dbErr := loadDBDefinitionsByKind(model.TaskKindCron)
	if dbErr != nil {
		return dbErr
	}

	rows := buildAsyncScanRows(taskTypes, builtinMap, dbMap, dbReady)
	printScanRows(rows, dbReady)
	printScanSummary("内置定时任务", taskTypes, rows, builtinMap, dbMap, dbReady)
	return nil
}

// collectRegistryTaskTypes 从队列注册表提取已注册的任务类型并排序。
func collectRegistryTaskTypes(registry queue.Registry) []string {
	if registry == nil {
		return nil
	}
	entries := registry.Entries()
	taskTypeSet := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		taskType := strings.TrimSpace(entry.TaskType)
		if taskType == "" {
			continue
		}
		taskTypeSet[taskType] = struct{}{}
	}
	taskTypes := make([]string, 0, len(taskTypeSet))
	for taskType := range taskTypeSet {
		taskTypes = append(taskTypes, taskType)
	}
	sort.Strings(taskTypes)
	return taskTypes
}

// collectBuiltinDefinitionsByKind 按任务种类筛选内置定义，并以任务编码建立索引。
func collectBuiltinDefinitionsByKind(kind uint8) map[string]model.TaskDefinition {
	definitions := taskcron.BuiltinTaskDefinitions(config.GetConfig())
	result := make(map[string]model.TaskDefinition, len(definitions))
	for _, definition := range definitions {
		if definition.Kind != kind {
			continue
		}
		code := strings.TrimSpace(definition.Code)
		if code == "" {
			continue
		}
		result[code] = definition
	}
	return result
}

// sortedDefinitionCodes 将任务定义的编码按字典序排列，供稳定输出。
func sortedDefinitionCodes(definitions map[string]model.TaskDefinition) []string {
	codes := make([]string, 0, len(definitions))
	for code := range definitions {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	return codes
}

// loadDBDefinitionsByKind 查询指定种类且未删除的任务定义，并单独标识数据库是否可核对。
func loadDBDefinitionsByKind(kind uint8) (map[string]model.TaskDefinition, bool, error) {
	db, err := model.GetDB()
	if err != nil {
		return map[string]model.TaskDefinition{}, false, nil
	}
	if !db.Migrator().HasTable(model.NewTaskDefinition().TableName()) {
		return map[string]model.TaskDefinition{}, false, nil
	}

	definitions := make([]model.TaskDefinition, 0)
	if err := db.Where("kind = ? AND deleted_at = 0", kind).Find(&definitions).Error; err != nil {
		return nil, true, err
	}

	result := make(map[string]model.TaskDefinition, len(definitions))
	for _, definition := range definitions {
		code := strings.TrimSpace(definition.Code)
		if code == "" {
			continue
		}
		result[code] = definition
	}
	return result, true, nil
}

// buildAsyncScanRows 为每个任务类型整理内置定义、数据库登记情况及所属队列。
func buildAsyncScanRows(taskTypes []string, builtinMap map[string]model.TaskDefinition, dbMap map[string]model.TaskDefinition, dbReady bool) []asyncScanRow {
	rows := make([]asyncScanRow, 0, len(taskTypes))
	for _, taskType := range taskTypes {
		row := asyncScanRow{
			TaskType:  taskType,
			InBuiltin: false,
			InDB:      false,
			Queue:     "-",
		}
		if definition, ok := builtinMap[taskType]; ok {
			row.InBuiltin = true
			if strings.TrimSpace(definition.Queue) != "" {
				row.Queue = definition.Queue
			}
		}
		if dbReady {
			if definition, ok := dbMap[taskType]; ok {
				row.InDB = true
				if row.Queue == "-" && strings.TrimSpace(definition.Queue) != "" {
					row.Queue = definition.Queue
				}
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// printScanRows 以表格展示任务扫描结果，数据库可用时一并显示登记情况。
func printScanRows(rows []asyncScanRow, dbReady bool) {
	writer := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	if dbReady {
		_, _ = fmt.Fprintln(writer, "TASK_TYPE\tIN_BUILTIN\tIN_DB\tQUEUE")
	} else {
		_, _ = fmt.Fprintln(writer, "TASK_TYPE\tIN_BUILTIN\tQUEUE")
	}
	for _, row := range rows {
		if dbReady {
			_, _ = fmt.Fprintf(writer, "%s\t%s\t%s\t%s\n",
				row.TaskType, yesNo(row.InBuiltin), yesNo(row.InDB), row.Queue)
		} else {
			_, _ = fmt.Fprintf(writer, "%s\t%s\t%s\n",
				row.TaskType, yesNo(row.InBuiltin), row.Queue)
		}
	}
	_ = writer.Flush()
}

// printScanSummary 汇总注册表、内置定义和数据库之间缺失或多余的任务。
func printScanSummary(sourceLabel string, taskTypes []string, rows []asyncScanRow, builtinMap map[string]model.TaskDefinition, dbMap map[string]model.TaskDefinition, dbReady bool) {
	missingBuiltin := make([]string, 0)
	missingDB := make([]string, 0)
	for _, row := range rows {
		if !row.InBuiltin {
			missingBuiltin = append(missingBuiltin, row.TaskType)
		}
		if dbReady && !row.InDB {
			missingDB = append(missingDB, row.TaskType)
		}
	}

	staleBuiltin := make([]string, 0)
	for code := range builtinMap {
		if !contains(taskTypes, code) {
			staleBuiltin = append(staleBuiltin, code)
		}
	}
	sort.Strings(staleBuiltin)

	staleDB := make([]string, 0)
	if dbReady {
		for code := range dbMap {
			if !contains(taskTypes, code) {
				staleDB = append(staleDB, code)
			}
		}
		sort.Strings(staleDB)
	}

	fmt.Printf("\n%s: %d\n", sourceLabel, len(taskTypes))
	fmt.Printf("缺失内置定义: %d\n", len(missingBuiltin))
	if dbReady {
		fmt.Printf("缺失数据库定义: %d\n", len(missingDB))
	} else {
		fmt.Println("数据库定义状态: 未连接或未初始化，已跳过 IN_DB 对比")
	}
	fmt.Printf("内置定义疑似冗余: %d\n", len(staleBuiltin))
	if dbReady {
		fmt.Printf("数据库定义疑似冗余: %d\n", len(staleDB))
	}

	if len(missingBuiltin) > 0 {
		fmt.Printf("缺失内置定义任务: %s\n", strings.Join(missingBuiltin, ", "))
	}
	if dbReady && len(missingDB) > 0 {
		fmt.Printf("缺失数据库定义任务: %s\n", strings.Join(missingDB, ", "))
	}
	if len(staleBuiltin) > 0 {
		fmt.Printf("内置定义冗余任务: %s\n", strings.Join(staleBuiltin, ", "))
	}
	if dbReady && len(staleDB) > 0 {
		fmt.Printf("数据库定义冗余任务: %s\n", strings.Join(staleDB, ", "))
	}
}

// contains 检查扫描得到的任务编码列表是否包含目标编码。
func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// yesNo 将任务扫描表中的布尔值转换为 Y 或 N。
func yesNo(value bool) string {
	if value {
		return "Y"
	}
	return "N"
}
