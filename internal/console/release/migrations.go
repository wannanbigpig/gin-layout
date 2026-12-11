package release

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// v0.11.0 的一次性基准切换逐份校验两对初始化 SQL。
var migrationsV0110 = map[string]string{
	"20260425000001_init_table.down.sql": "bc738f4143454be0faee919f47466c5bcea72ff9fad0d53a199dd7ab474133af",
	"20260425000001_init_table.up.sql":   "2b46d5f55ccbadb534f925ac567ce791d6269ade7e1f788350e2e2ebdd50654c",
	"20260425000002_init_data.down.sql":  "ba0e6ad6feba94440bdd0c113d530f6b764f982c53fb5c3cb99795cddf3edb50",
	"20260425000002_init_data.up.sql":    "30d468d823a2e2703f1c85a9a994243d84d40f8ece97de705c1912398d0de786",
}

// migrationName 匹配发布检查要求的迁移文件名，提取 14 位版本号与脚本方向。
var migrationName = regexp.MustCompile(`^([0-9]{14})_.+\.(up|down)\.sql$`)

// checkReleaseMigrations 校验发布基线切换或增量迁移，已发布的 SQL 必须保持原样。
func checkReleaseMigrations(root, previousTag, version, changeType string, before semVersion) error {
	reset := previousTag == "v0.10.3" && version == "0.11.0" && changeType == "breaking"
	afterReset := compareVersions(before, semVersion{core: [3]int{0, 11, 0}}) >= 0
	dir := filepath.Join(root, "data", "migrations")
	var entries []os.DirEntry
	if reset || afterReset {
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("expected migration directory at %s", dir)
		}
		entries, err = os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() {
				return fmt.Errorf("expected regular migration file: %s", entry.Name())
			}
		}
	}

	files, err := git(root, "ls-tree", "-r", "-z", "--name-only", previousTag, "--", "data/migrations")
	if err != nil {
		return err
	}
	published := make(map[string]bool)
	var latestVersion string
	for _, path := range strings.Split(strings.TrimSuffix(string(files), "\x00"), "\x00") {
		if path == "" {
			continue
		}
		name := strings.TrimPrefix(path, "data/migrations/")
		if match := migrationName.FindStringSubmatch(name); match != nil && match[1] > latestVersion {
			latestVersion = match[1]
		}
		if reset {
			// 一次性切换允许移除被基准覆盖的旧迁移，但新增版本不能复用已发布的编号。
			continue
		}
		old, err := git(root, "show", previousTag+":"+path)
		if err != nil {
			return err
		}
		current, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || !bytes.Equal(old, current) {
			return fmt.Errorf("published migration is immutable: %s", path)
		}
		published[name] = true
	}

	if reset {
		if err := checkV0110MigrationBaseline(dir); err != nil {
			return err
		}
		for name := range migrationsV0110 {
			published[name] = true
			if version := name[:14]; version > latestVersion {
				latestVersion = version
			}
		}
	}
	if !reset && !afterReset {
		return nil
	}
	return checkIncrementalMigrations(entries, published, latestVersion)
}

// checkIncrementalMigrations 校验未发布的新迁移使用更高的版本且 up/down 文件成对。
func checkIncrementalMigrations(entries []os.DirEntry, existing map[string]bool, latestVersion string) error {
	additions := make(map[string][]string)
	for _, entry := range entries {
		name := entry.Name()
		if existing[name] {
			continue
		}
		match := migrationName.FindStringSubmatch(name)
		if match == nil {
			return fmt.Errorf("invalid new migration filename: %s", name)
		}
		if match[1] <= latestVersion {
			return fmt.Errorf("new migration %s must have a version greater than %s", name, latestVersion)
		}
		additions[match[1]] = append(additions[match[1]], name)
	}
	for version, names := range additions {
		// ReadDir 按文件名排序，同名的一对文件中 down 排在 up 前。
		stem, down := strings.CutSuffix(names[0], ".down.sql")
		if len(names) != 2 || !down || stem+".up.sql" != names[1] {
			return fmt.Errorf("new migration %s requires one matching up/down pair: %v", version, names)
		}
	}
	return nil
}

// checkV0110MigrationBaseline 核对四份初始化 SQL 的原始文件名与内容摘要。
func checkV0110MigrationBaseline(dir string) error {
	for name, digest := range migrationsV0110 {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("read v0.11.0 migration baseline %s: %w", name, err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(content)) != digest {
			return fmt.Errorf("v0.11.0 migration baseline SHA-256 mismatch: %s", name)
		}
	}
	return nil
}
