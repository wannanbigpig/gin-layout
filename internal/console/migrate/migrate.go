package migrate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/spf13/cobra"

	consolex "github.com/wannanbigpig/gin-layout/internal/console"
	"github.com/wannanbigpig/gin-layout/internal/service/system"
)

const (
	// 默认存放迁移脚本的目录。
	defaultMigrationDir = "data/migrations"
	// 新建迁移文件默认使用的扩展名。
	defaultMigrationExt = "sql"
	// 用于生成时间戳迁移版本号的 Go 时间布局。
	defaultTimeFormat = "20060102150405"
	// 顺序编号模式下版本号默认补齐的位数。
	defaultMigrationDigits = 6
)

// migrationFilePattern 从迁移文件名中依次取出版本号、描述、执行方向和扩展名。
var migrationFilePattern = regexp.MustCompile(`^(\d+)_(.+)\.(up|down)\.([^.]+)$`)

var (
	// migratePath 覆盖迁移 SQL 所在目录，留空时由各子命令定位默认目录。
	migratePath string
	// migrateAssumeYes 控制回退全部迁移时是否跳过交互确认。
	migrateAssumeYes bool
	// createUseSeq 控制新迁移的版本号是否采用递增序号，默认使用时间戳。
	createUseSeq bool
	// createDigits 指定顺序版本号用前导零补齐的最小位数。
	createDigits int
	// createFormat 指定按时间生成迁移版本号时使用的 Go 时间布局。
	createFormat string
	// createTZ 指定生成时间戳版本号时使用的时区。
	createTZ string
	// createExt 指定新建的 up 和 down 文件使用的扩展名。
	createExt string
	// downAll 表示回退所有已应用的迁移，不能与回退步数同时指定。
	downAll bool
	// migrateCheckStrict 控制迁移文件扫描是否把命名不合法的 SQL 文件视为错误。
	migrateCheckStrict bool
	// migrationNameCleaner 匹配迁移描述中需要替换为下划线的非字母数字字符，下划线本身保留。
	migrationNameCleaner = regexp.MustCompile(`[^a-z0-9_]+`)

	// Cmd 迁移命令入口。
	Cmd = &cobra.Command{
		Use:   "migrate",
		Short: "Database migration management commands (defaults to up)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runUp(nil)
		},
	}

	// createCmd 为同一个新版本创建配对的 up 和 down 迁移文件。
	createCmd = &cobra.Command{
		Use:   "create NAME",
		Short: "Create a migration pair (up/down)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCreate(args[0])
		},
	}

	// checkCmd 校验迁移文件的命名和每个版本的 up、down 配对情况。
	checkCmd = &cobra.Command{
		Use:   "check",
		Short: "Validate migration filename format and version pairing",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCheck()
		},
	}

	// upCmd 按指定步数应用迁移，省略步数时升级到最新版本。
	upCmd = &cobra.Command{
		Use:   "up [N]",
		Short: "Apply all or N up migrations",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runUp(args)
		},
	}

	// downCmd 回退指定步数的迁移，默认回退一步，--all 回退全部。
	downCmd = &cobra.Command{
		Use:   "down [N]",
		Short: "Apply 1, N, or all down migrations",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDown(args)
		},
	}

	// gotoCmd 运行所需的升级或回退脚本，使数据库达到指定版本。
	gotoCmd = &cobra.Command{
		Use:   "goto VERSION",
		Short: "Migrate to a specific version",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			version, err := parseUint64Arg(args[0], "VERSION")
			if err != nil {
				return err
			}
			return runWithMigrator(func(m *migrate.Migrate) error {
				if err := m.Migrate(version); err != nil && !errors.Is(err, migrate.ErrNoChange) {
					return err
				}
				fmt.Printf("migrate goto %d complete\n", version)
				return nil
			})
		},
	}

	// forceCmd 直接设置迁移版本并清除 dirty 标记，跳过迁移脚本。
	forceCmd = &cobra.Command{
		Use:   "force VERSION",
		Short: "Set migration version without running migrations",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			version, err := parseIntArg(args[0], "VERSION")
			if err != nil {
				return err
			}
			return runWithMigrator(func(m *migrate.Migrate) error {
				if err := m.Force(version); err != nil {
					return err
				}
				fmt.Printf("migrate force %d complete\n", version)
				return nil
			})
		},
	}

	// versionCmd 显示数据库当前的迁移版本及 dirty 标记。
	versionCmd = &cobra.Command{
		Use:   "version",
		Short: "Print current migration version",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runWithMigrator(func(m *migrate.Migrate) error {
				version, dirty, err := m.Version()
				if errors.Is(err, migrate.ErrNilVersion) {
					fmt.Println("version: none, dirty: false")
					return nil
				}
				if err != nil {
					return err
				}
				fmt.Printf("version: %d, dirty: %v\n", version, dirty)
				return nil
			})
		},
	}
)

// init 为数据库迁移命令注册参数和操作子命令。
func init() {
	registerFlags()
	registerSubCommands()
}

// registerFlags 配置迁移目录、版本号生成方式及回退等操作选项。
func registerFlags() {
	Cmd.PersistentFlags().StringVarP(&migratePath, "path", "p", "", "Migration directory path (default auto detect)")
	Cmd.PersistentFlags().BoolVarP(&migrateAssumeYes, "yes", "y", false, "Skip confirmation prompt")

	createCmd.Flags().BoolVar(&createUseSeq, "seq", false, "Generate sequential migration versions")
	createCmd.Flags().IntVar(&createDigits, "digits", defaultMigrationDigits, "Number of digits for sequential versions")
	createCmd.Flags().StringVar(&createFormat, "format", defaultTimeFormat, "Go time format for timestamp version")
	createCmd.Flags().StringVar(&createTZ, "tz", "UTC", "Timezone used for timestamp version")
	createCmd.Flags().StringVar(&createExt, "ext", defaultMigrationExt, "Migration file extension")

	downCmd.Flags().BoolVar(&downAll, "all", false, "Apply all down migrations")

	checkCmd.Flags().BoolVar(&migrateCheckStrict, "strict", true, "Fail if filename does not match migration pattern")
}

// registerSubCommands 将创建、校验、升降级及版本管理操作挂载到迁移命令。
func registerSubCommands() {
	Cmd.AddCommand(createCmd)
	Cmd.AddCommand(checkCmd)
	Cmd.AddCommand(upCmd)
	Cmd.AddCommand(downCmd)
	Cmd.AddCommand(gotoCmd)
	Cmd.AddCommand(forceCmd)
	Cmd.AddCommand(versionCmd)
}

// runCreate 分配迁移版本号，并创建配对的 up 和 down SQL 文件。
func runCreate(rawName string) error {
	dir, err := resolveMigrationDirForCreate()
	if err != nil {
		return err
	}

	name := normalizeMigrationName(rawName)
	if name == "" {
		return fmt.Errorf("migration name is empty after normalization")
	}

	ext := strings.TrimPrefix(strings.TrimSpace(createExt), ".")
	if ext == "" {
		ext = defaultMigrationExt
	}

	files, err := loadMigrationFiles(dir, migrateCheckStrict)
	if err != nil {
		return err
	}

	version, err := nextMigrationVersion(files)
	if err != nil {
		return err
	}

	upFile := filepath.Join(dir, fmt.Sprintf("%s_%s.up.%s", version, name, ext))
	downFile := filepath.Join(dir, fmt.Sprintf("%s_%s.down.%s", version, name, ext))
	if _, err := os.Stat(upFile); err == nil {
		return fmt.Errorf("target file already exists: %s", upFile)
	}
	if _, err := os.Stat(downFile); err == nil {
		return fmt.Errorf("target file already exists: %s", downFile)
	}

	if err := os.WriteFile(upFile, []byte("BEGIN;\n\n-- TODO: write migration up SQL.\n\nCOMMIT;\n"), 0o644); err != nil {
		return fmt.Errorf("write up migration failed: %w", err)
	}
	if err := os.WriteFile(downFile, []byte("BEGIN;\n\n-- TODO: write migration down SQL.\n\nCOMMIT;\n"), 0o644); err != nil {
		return fmt.Errorf("write down migration failed: %w", err)
	}

	fmt.Println(upFile)
	fmt.Println(downFile)
	return nil
}

// runCheck 校验目录中的迁移文件名、版本及升降级文件是否配对。
func runCheck() error {
	dir, err := resolveMigrationDirForCheck()
	if err != nil {
		return err
	}

	files, err := loadMigrationFiles(dir, migrateCheckStrict)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no migration files found in %s", dir)
	}

	grouped := make(map[string]map[string]int, len(files))
	for _, file := range files {
		if _, ok := grouped[file.Version]; !ok {
			grouped[file.Version] = map[string]int{"up": 0, "down": 0}
		}
		grouped[file.Version][file.Direction]++
	}

	versions := make([]string, 0, len(grouped))
	for version := range grouped {
		versions = append(versions, version)
	}
	sort.Slice(versions, func(i, j int) bool {
		left, _ := strconv.ParseUint(versions[i], 10, 64)
		right, _ := strconv.ParseUint(versions[j], 10, 64)
		return left < right
	})

	for _, version := range versions {
		entry := grouped[version]
		if entry["up"] != 1 || entry["down"] != 1 {
			return fmt.Errorf("invalid version %s: up=%d down=%d (expect up=1 down=1)", version, entry["up"], entry["down"])
		}
	}

	fmt.Printf("[OK] migration check passed: %d versions, %d files.\n", len(versions), len(files))
	fmt.Printf("     first version: %s\n", versions[0])
	fmt.Printf("     last version:  %s\n", versions[len(versions)-1])
	return nil
}

// runUp 按指定步数应用迁移，未指定时升级到最新版本。
func runUp(args []string) error {
	steps := 0
	if len(args) == 1 {
		n, err := parseIntArg(args[0], "N")
		if err != nil {
			return err
		}
		if n <= 0 {
			return fmt.Errorf("n must be greater than 0")
		}
		steps = n
	}

	return runWithMigrator(func(m *migrate.Migrate) error {
		var err error
		if steps > 0 {
			err = m.Steps(steps)
		} else {
			err = m.Up()
		}
		if err != nil && !errors.Is(err, migrate.ErrNoChange) {
			return err
		}
		if steps > 0 {
			fmt.Printf("migrate up %d complete\n", steps)
		} else {
			fmt.Println("migrate up complete")
		}
		return nil
	})
}

// runDown 根据步数或全量选项回退数据库迁移。
func runDown(args []string) error {
	if downAll && len(args) > 0 {
		return fmt.Errorf("cannot use n with --all")
	}

	steps := 1
	if len(args) == 1 {
		n, err := parseIntArg(args[0], "N")
		if err != nil {
			return err
		}
		if n <= 0 {
			return fmt.Errorf("n must be greater than 0")
		}
		steps = n
	}

	if downAll {
		if !consolex.ConfirmOperation("This will apply all down migrations. Continue? [Y/N]: ", migrateAssumeYes) {
			fmt.Println("Operation cancelled.")
			return nil
		}
	}

	return runWithMigrator(func(m *migrate.Migrate) error {
		var err error
		if downAll {
			err = m.Down()
		} else {
			err = m.Steps(-steps)
		}
		if err != nil && !errors.Is(err, migrate.ErrNoChange) {
			return err
		}
		if downAll {
			fmt.Println("migrate down --all complete")
		} else {
			fmt.Printf("migrate down %d complete\n", steps)
		}
		return nil
	})
}

// runWithMigrator 为一次迁移操作打开执行器，并在操作结束时关闭它。
func runWithMigrator(fn func(*migrate.Migrate) error) error {
	m, err := buildMigrator()
	if err != nil {
		return err
	}
	defer m.Close()

	return fn(m)
}

// buildMigrator 根据命令指定的目录或项目默认路径创建迁移执行器。
func buildMigrator() (*migrate.Migrate, error) {
	path := strings.TrimSpace(migratePath)
	if path == "" {
		return system.NewMigrator()
	}
	return system.NewMigratorWithPath(path)
}

// resolveMigrationDirForCreate 确定新迁移文件的目标目录，优先使用显式路径。
func resolveMigrationDirForCreate() (string, error) {
	if strings.TrimSpace(migratePath) != "" {
		return ensureDirExists(migratePath)
	}
	if _, err := os.Stat(defaultMigrationDir); err == nil {
		return ensureDirExists(defaultMigrationDir)
	}
	return resolveMigrationDirForCheck()
}

// resolveMigrationDirForCheck 定位要校验的迁移目录并确认其可用。
func resolveMigrationDirForCheck() (string, error) {
	if strings.TrimSpace(migratePath) != "" {
		return ensureDirExists(migratePath)
	}
	path, err := system.ResolveMigrationsPath()
	if err != nil {
		return "", err
	}
	return ensureDirExists(path)
}

// ensureDirExists 将迁移路径解析为绝对路径，并检查它是否为已有目录。
func ensureDirExists(path string) (string, error) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(path, "file://"))
	if trimmed == "" {
		return "", fmt.Errorf("migration path is empty")
	}
	absPath, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve migration path failed: %w", err)
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return "", fmt.Errorf("migration path not found: %s", absPath)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("migration path is not a directory: %s", absPath)
	}
	return absPath, nil
}

// normalizeMigrationName 将迁移描述规范化为适合组成文件名的小写下划线形式。
func normalizeMigrationName(raw string) string {
	name := strings.ToLower(strings.TrimSpace(raw))
	name = strings.ReplaceAll(name, "-", "_")
	name = strings.ReplaceAll(name, " ", "_")
	name = migrationNameCleaner.ReplaceAllString(name, "_")
	name = strings.Trim(name, "_")
	name = strings.ReplaceAll(name, "__", "_")
	return name
}

// nextMigrationVersion 按所选策略生成递增序号或时间戳版本，并检查可用性。
func nextMigrationVersion(files []migrationFile) (string, error) {
	if createUseSeq {
		if createDigits <= 0 {
			return "", fmt.Errorf("digits must be greater than 0")
		}
		maxVersion := 0
		for _, file := range files {
			v, err := strconv.Atoi(file.Version)
			if err != nil {
				continue
			}
			if v > maxVersion {
				maxVersion = v
			}
		}
		return fmt.Sprintf("%0*d", createDigits, maxVersion+1), nil
	}

	loc, err := time.LoadLocation(strings.TrimSpace(createTZ))
	if err != nil {
		return "", fmt.Errorf("invalid timezone: %w", err)
	}
	version := time.Now().In(loc).Format(createFormat)
	if _, err := strconv.ParseUint(version, 10, 64); err != nil {
		return "", fmt.Errorf("invalid time format result: %s (must be uint64)", version)
	}
	for _, file := range files {
		if file.Version == version {
			return "", fmt.Errorf("duplicate migration version %s, please retry", version)
		}
	}
	return version, nil
}

// migrationFile 保存从迁移文件名解析出的版本号、名称和执行方向。
type migrationFile struct {
	// 从文件名前缀解析的迁移版本。
	Version string
	// 脚本方向，up=应用迁移，down=回退迁移。
	Direction string
	// 版本号之后描述本次变更的名称部分。
	Name string
}

// loadMigrationFiles 从目录读取迁移文件，解析版本、方向和迁移名称。
func loadMigrationFiles(dir string, strict bool) ([]migrationFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	result := make([]migrationFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		match := migrationFilePattern.FindStringSubmatch(name)
		if len(match) != 5 {
			if strict {
				return nil, fmt.Errorf("invalid migration filename format: %s", name)
			}
			continue
		}
		result = append(result, migrationFile{
			Version:   match[1],
			Direction: match[3],
			Name:      name,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Version == result[j].Version {
			return result[i].Name < result[j].Name
		}
		return result[i].Version < result[j].Version
	})
	return result, nil
}

// parseIntArg 解析整型命令行参数，解析失败时指出出错的参数名。
func parseIntArg(value string, argName string) (int, error) {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("invalid %s: %s", argName, value)
	}
	return parsed, nil
}

// parseUint64Arg 解析无符号迁移版本号，并检查其是否超出当前平台的 uint 范围。
func parseUint64Arg(value string, argName string) (uint, error) {
	parsed, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid %s: %s", argName, value)
	}
	if parsed > uint64(^uint(0)) {
		return 0, fmt.Errorf("%s out of range: %s", argName, value)
	}
	return uint(parsed), nil
}
