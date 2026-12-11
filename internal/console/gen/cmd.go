package gen

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/wannanbigpig/gin-layout/data"
)

var (
	// tableName 指定 --table 模式下用于反推 CRUD 结构的 MySQL 表。
	tableName string
	// yamlFile 指定 --from 模式下描述模块与字段的 YAML 文件。
	yamlFile string
	// moduleName 覆盖表结构或 YAML 定义中的模块名，用于命名生成的代码。
	moduleName string
	// menuPID 指定生成菜单的父节点 ID，大于零时覆盖模块定义中的值。
	menuPID uint
	// menuTitle 覆盖模块定义中的菜单标题。
	menuTitle string
	// menuTitleI18n 保存菜单多语言标题的 JSON 对象，键为语言标签。
	menuTitleI18n string
	// dryRun 控制生成器是否仅预览待生成文件。
	dryRun bool
	// withFrontend 控制是否同时生成管理前端的 CRUD 文件。
	withFrontend bool
	// frontendDir 指定前端代码的目标项目，留空时使用后端项目同级的 x-l-admin-vue3 目录。
	frontendDir string

	// Cmd gen 命令入口。
	Cmd = &cobra.Command{
		Use:   "gen",
		Short: "Generate CRUD code from table or YAML spec",
		Example: `go-layout command gen --table=product --menu-pid=10 --menu-title=商品管理
go-layout command gen --from=docs/examples/scaffold-product.yml --dry-run
go-layout command gen --table=product --dry-run`,
		RunE: runGen,
	}
)

// init 注册代码生成命令的数据来源、输出范围及预览选项。
func init() {
	Cmd.Flags().StringVar(&tableName, "table", "", "MySQL table name (reverse engineer from INFORMATION_SCHEMA)")
	Cmd.Flags().StringVar(&yamlFile, "from", "", "YAML spec file path")
	Cmd.Flags().StringVar(&moduleName, "module", "", "Module name (default: table name)")
	Cmd.Flags().UintVar(&menuPID, "menu-pid", 0, "Parent menu ID for menu insertion")
	Cmd.Flags().StringVar(&menuTitle, "menu-title", "", "Menu title")
	Cmd.Flags().StringVar(&menuTitleI18n, "menu-title-i18n", "", "Menu title i18n JSON, e.g. {\"zh-CN\":\"商品管理\",\"en-US\":\"Product\"}")
	Cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Only print generated files, do not write")
	Cmd.Flags().BoolVar(&withFrontend, "with-frontend", false, "Also generate frontend files")
	Cmd.Flags().StringVar(&frontendDir, "frontend-dir", "", "Frontend project directory (default: auto detect)")
}

// runGen 从表结构或 YAML 构建模块定义，并按命令选项生成或预览文件。
func runGen(cmd *cobra.Command, args []string) error {
	if tableName == "" && yamlFile == "" {
		return fmt.Errorf("either --table or --from is required")
	}

	// 获取项目根目录
	projectRoot, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}

	// 获取 Go 模块名
	goModule, err := GetGoModule(projectRoot)
	if err != nil {
		return fmt.Errorf("get go module: %w", err)
	}

	// 加载表结构
	var schema *TableSchema
	if yamlFile != "" {
		schema, err = LoadSchemaFromYAML(yamlFile)
		if err != nil {
			return fmt.Errorf("load yaml: %w", err)
		}
	} else {
		db := data.MysqlDB()
		if db == nil {
			if initErr := data.MysqlInitError(); initErr != nil {
				return fmt.Errorf("--table mode requires MySQL connection: %w", initErr)
			}
			return fmt.Errorf("--table mode requires MySQL connection: mysql is disabled or not configured")
		}
		schema, err = ReadTableSchemaFromDB(db, tableName)
		if err != nil {
			return fmt.Errorf("read table schema: %w", err)
		}
	}

	// 覆盖命令行参数
	if moduleName != "" {
		schema.Module = moduleName
	}
	if menuPID > 0 {
		schema.MenuPID = menuPID
	}
	if menuTitle != "" {
		schema.MenuTitle = menuTitle
	}
	if menuTitleI18n != "" {
		schema.MenuTitleI18n = menuTitleI18n
	}

	// 设置默认前端目录
	if frontendDir == "" {
		frontendDir = filepath.Join(filepath.Dir(projectRoot), "x-l-admin-vue3")
	}

	// 创建生成器
	gen := NewGenerator(schema, goModule, projectRoot, dryRun, withFrontend, frontendDir)

	gen.existingTable = yamlFile == ""

	// 执行生成
	fmt.Printf("Generating CRUD for module: %s (table: %s)\n", schema.Module, schema.TableName)
	fmt.Println("---")

	if err := gen.Generate(); err != nil {
		return fmt.Errorf("generate: %w", err)
	}

	fmt.Println("\nDone! Please:")
	fmt.Println("1. Add the controller to internal/routers/deps.go")
	fmt.Printf("2. Define %sGroup in internal/routers/admin_permission_router.go and register it in the Children of adminPermissionGroup in internal/routers/admin_router.go\n", schema.Module)
	fmt.Println("3. Run: go run main.go -c ./config.yaml command api-route -y")
	fmt.Println("4. Run: go run main.go -c ./config.yaml command rebuild-user-permissions -y")
	if !gen.existingTable {
		fmt.Println("5. Run the migration: go run main.go -c ./config.yaml command migrate up")
	}

	return nil
}
