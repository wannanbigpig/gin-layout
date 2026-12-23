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
	"20260425000001_init_table.down.sql": "93cd7916b4d0e59112ddf53a8f75ed79076509ea616d041e23d34c5ed3b730f3",
	"20260425000001_init_table.up.sql":   "b9f02a9cd33d6a88abb26144c2c97ccc4e16eb1b09194bfe8cb8219c953c7d61",
	"20260425000002_init_data.down.sql":  "626544e6219811a62d854b020f9ed3a712a69d785be3f044af830f97b51ad74d",
	"20260425000002_init_data.up.sql":    "0426bdd5630b9cf066645de3d4277275d80b5e23f391c4d783798bd64590c2e9",
}

// v0.12.0 的流程软删除基准切换逐份校验两对初始化 SQL。
var migrationsV0120 = map[string]string{
	"20260425000001_init_table.down.sql": "93cd7916b4d0e59112ddf53a8f75ed79076509ea616d041e23d34c5ed3b730f3",
	"20260425000001_init_table.up.sql":   "569a45df5711cca2bec0688cdeeaf9111a521f59ab0444ba8d6403fc9a52cbd1",
	"20260425000002_init_data.down.sql":  "9c740a351de006403654bd375c13751afbabf44b50e85af2b52c6ca29064290f",
	"20260425000002_init_data.up.sql":    "b5959558cff6e40adfd855339c7893db57633032a4c18b1d819236e5437fe593",
}

// migrationName 匹配发布检查要求的迁移文件名，提取 14 位版本号与脚本方向。
var migrationName = regexp.MustCompile(`^([0-9]{14})_.+\.(up|down)\.sql$`)

// checkReleaseMigrations 校验发布基线切换或增量迁移，已发布的 SQL 必须保持原样。
func checkReleaseMigrations(root, previousTag, version, changeType string, before semVersion) error {
	var baseline map[string]string
	if changeType == "breaking" {
		switch {
		case previousTag == "v0.10.3" && version == "0.11.0":
			baseline = migrationsV0110
		case previousTag == "v0.11.0" && version == "0.12.0":
			baseline = migrationsV0120
		}
	}
	reset := baseline != nil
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
		// 首次切换覆盖旧迁移，流程软删除切换仅允许四个指定文件变化。
		if reset && (version == "0.11.0" || baseline[name] != "") {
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
		if err := checkMigrationBaseline(dir, version, baseline); err != nil {
			return err
		}
		for name := range baseline {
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

// checkMigrationBaseline 核对四份初始化 SQL 的原始文件名与内容摘要。
func checkMigrationBaseline(dir, version string, baseline map[string]string) error {
	for name, digest := range baseline {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("read v%s migration baseline %s: %w", version, name, err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(content)) != digest {
			return fmt.Errorf("v%s migration baseline SHA-256 mismatch: %s", version, name)
		}
	}
	return nil
}
