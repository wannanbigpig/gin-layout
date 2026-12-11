package data_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/sensitive"
)

func TestSeedStorageDefaultsMatchRuntimeDefaults(t *testing.T) {
	sql := readDefaultSeedSQL(t)
	// 只匹配这个单例种子的固定列顺序，同时读取会覆盖 JSON 的独立列。
	pattern := "(?s)INSERT INTO `sys_storage_config`\\s*\\(`id`,\\s*`active_driver`,\\s*`config`,\\s*" +
		"`signed_url_ttl_seconds`,\\s*`max_file_size_mb`,\\s*`allowed_mime_types`,[^;]*?" +
		"VALUES\\s*\\(1,\\s*'([^']*)',\\s*'([^']*)',\\s*([0-9]+),\\s*([0-9]+),\\s*'([^']*)'"
	matches := regexp.MustCompile(pattern).FindAllStringSubmatch(sql, -1)
	if len(matches) != 1 {
		t.Fatalf("expected one storage singleton seed with the declared columns, got %d", len(matches))
	}
	row := matches[0]
	if row[1] != filestorage.DriverLocal {
		t.Errorf("initial storage driver = %q, want %q", row[1], filestorage.DriverLocal)
	}

	var got filestorage.Config
	if err := json.Unmarshal([]byte(row[2]), &got); err != nil {
		t.Fatalf("decode storage seed config: %v", err)
	}
	var err error
	got.SignedURLTTLSeconds, err = strconv.Atoi(row[3])
	if err != nil {
		t.Fatalf("decode signed URL TTL column: %v", err)
	}
	got.MaxFileSizeMB, err = strconv.Atoi(row[4])
	if err != nil {
		t.Fatalf("decode max file size column: %v", err)
	}
	if err := json.Unmarshal([]byte(row[5]), &got.AllowedMimeTypes); err != nil {
		t.Fatalf("decode MIME column: %v", err)
	}

	want := filestorage.DefaultConfig()
	if got.SignedURLTTLSeconds != want.SignedURLTTLSeconds {
		t.Errorf("signed URL TTL = %d, want %d", got.SignedURLTTLSeconds, want.SignedURLTTLSeconds)
	}
	if got.MaxFileSizeMB != want.MaxFileSizeMB {
		t.Errorf("max file size = %d, want %d", got.MaxFileSizeMB, want.MaxFileSizeMB)
	}
	if !slices.Equal(got.AllowedExtensions, want.AllowedExtensions) {
		t.Errorf("allowed extensions = %v, want %v", got.AllowedExtensions, want.AllowedExtensions)
	}
	if !slices.Equal(got.AllowedMimeTypes, want.AllowedMimeTypes) {
		t.Errorf("allowed MIME types after column override = %v, want %v", got.AllowedMimeTypes, want.AllowedMimeTypes)
	}
	if got.ExportTempFileTTL != want.ExportTempFileTTL {
		t.Errorf("export temporary file TTL = %d, want %d", got.ExportTempFileTTL, want.ExportTempFileTTL)
	}
}

func TestSeedAuditSensitiveFieldsMatchRuntimeDefaults(t *testing.T) {
	matches := regexp.MustCompile(`\('audit\.sensitive_fields',\s*'([^']*)'`).FindAllStringSubmatch(readDefaultSeedSQL(t), -1)
	if len(matches) != 1 {
		t.Fatalf("expected one audit sensitive fields seed, got %d", len(matches))
	}
	var got sensitive.SensitiveFieldsConfig
	if err := json.Unmarshal([]byte(matches[0][1]), &got); err != nil {
		t.Fatalf("decode audit sensitive fields seed: %v", err)
	}
	normalized := sensitive.NormalizeSensitiveFieldsConfig(got)
	want := sensitive.DefaultSensitiveFieldsConfig()
	if !reflect.DeepEqual(normalized, want) {
		t.Errorf("audit seed differs from runtime defaults:\ngot  %+v\nwant %+v", normalized, want)
	}

	previous := sensitive.GetSensitiveFieldsConfig()
	t.Cleanup(func() { sensitive.LoadSensitiveFieldsConfig(previous) })
	sensitive.LoadSensitiveFieldsConfig(got)
	masked := sensitive.GetMaskedRequestBody([]byte(`{"name":"测试产品","real_name":"张三丰"}`), "application/json")
	var body map[string]string
	if err := json.Unmarshal([]byte(masked), &body); err != nil {
		t.Fatalf("decode request masked with seed config: %v", err)
	}
	if body["name"] != "测试产品" {
		t.Errorf("seed config masked ordinary business name: %q", body["name"])
	}
	if body["real_name"] == "张三丰" || body["real_name"] == "" {
		t.Errorf("seed config did not mask real_name: %q", body["real_name"])
	}
}

func readDefaultSeedSQL(t *testing.T) string {
	t.Helper()
	return readSeedMigration(t, "20260425000002_init_data.up.sql")
}

func readSeedMigration(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("migrations", name))
	if err != nil {
		t.Fatalf("read initial data migration: %v", err)
	}
	return string(content)
}
