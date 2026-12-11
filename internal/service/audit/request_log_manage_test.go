package audit

import (
	"encoding/json"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/sensitive"
)

// TestDecodeMaskConfigNormalizesFields 验证脱敏配置解析后去重，并从各请求范围移除已由公共规则覆盖的字段。
func TestDecodeMaskConfigNormalizesFields(t *testing.T) {
	config, err := decodeMaskConfig(`{
		"common": [" Password ", "password", "Token"],
		"request_header": ["authorization", "Authorization", "token", ""],
		"request_body": ["mobile", "MOBILE", "password"],
		"response_header": [],
		"response_body": ["IDCard", "idcard", "token"]
	}`)
	if err != nil {
		t.Fatalf("decodeMaskConfig returned error: %v", err)
	}

	if got, want := len(config.Common), 2; got != want {
		t.Fatalf("unexpected common length: got=%d want=%d", got, want)
	}
	if config.Common[0] != "password" || config.Common[1] != "token" {
		t.Fatalf("unexpected normalized common fields: %#v", config.Common)
	}
	if got, want := len(config.RequestHeader), 1; got != want {
		t.Fatalf("unexpected request_header length: got=%d want=%d", got, want)
	}
	if config.RequestHeader[0] != "authorization" {
		t.Fatalf("unexpected request_header fields: %#v", config.RequestHeader)
	}
	if got, want := len(config.RequestBody), 1; got != want {
		t.Fatalf("unexpected request_body length: got=%d want=%d", got, want)
	}
	if config.RequestBody[0] != "mobile" {
		t.Fatalf("unexpected request_body fields: %#v", config.RequestBody)
	}
	if got, want := len(config.ResponseBody), 1; got != want {
		t.Fatalf("unexpected response_body length: got=%d want=%d", got, want)
	}
	if config.ResponseBody[0] != "idcard" {
		t.Fatalf("unexpected response_body fields: %#v", config.ResponseBody)
	}
}

// TestDecodeMaskConfigEmptyUsesDefault 验证空配置加载默认脱敏规则并去掉与公共字段的重复项。
func TestDecodeMaskConfigEmptyUsesDefault(t *testing.T) {
	config, err := decodeMaskConfig("   ")
	if err != nil {
		t.Fatalf("decodeMaskConfig returned error: %v", err)
	}

	defaultConfig := sensitive.DefaultSensitiveFieldsConfig()
	if len(config.Common) != len(defaultConfig.Common) {
		t.Fatalf("unexpected default common length: got=%d want=%d", len(config.Common), len(defaultConfig.Common))
	}
	if len(config.RequestHeader) != len(defaultConfig.RequestHeader) {
		t.Fatalf("unexpected default request_header length: got=%d want=%d", len(config.RequestHeader), len(defaultConfig.RequestHeader))
	}
	if len(config.RequestBody) >= len(defaultConfig.Common)+len(defaultConfig.RequestBody) {
		t.Fatalf("expected default request_body to omit common duplicates, got request_body=%d common=%d", len(config.RequestBody), len(defaultConfig.Common))
	}
}

// TestBuildMaskConfigAuditDiff 验证修改公共脱敏字段时，审计差异只包含发生变化的配置项。
func TestBuildMaskConfigAuditDiff(t *testing.T) {
	before := map[string]any{
		"common":          []string{"password"},
		"request_header":  []string{"authorization"},
		"request_body":    []string{"mobile"},
		"response_header": []string{},
		"response_body":   []string{"idcard"},
	}
	after := map[string]any{
		"common":          []string{"password", "token"},
		"request_header":  []string{"authorization"},
		"request_body":    []string{"mobile"},
		"response_header": []string{},
		"response_body":   []string{"idcard"},
	}

	raw := buildMaskConfigAuditDiff(before, after)
	var items []map[string]any
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		t.Fatalf("expected valid json diff, got err=%v raw=%s", err, raw)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 diff item, got %d", len(items))
	}
	if items[0]["field"] != "common" {
		t.Fatalf("expected diff field common, got %#v", items[0]["field"])
	}
}
