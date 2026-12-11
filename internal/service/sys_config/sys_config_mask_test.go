package sys_config

import (
	"strings"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestMaskSensitiveValues 验证普通配置保留原值，敏感配置替换为掩码。
func TestMaskSensitiveValues(t *testing.T) {
	service := NewSysConfigService()
	configs := []*model.SysConfig{
		{
			ConfigKey:   AuthLoginLockEnabledConfigKey,
			ConfigValue: "true",
			IsSensitive: 0,
		},
		{
			ConfigKey:   "audit.sensitive_fields",
			ConfigValue: `{"common":["password"]}`,
			IsSensitive: 1,
		},
	}

	service.maskSensitiveValues(configs)

	if configs[0].ConfigValue != "true" {
		t.Fatalf("expected non-sensitive value unchanged, got %q", configs[0].ConfigValue)
	}
	if configs[1].ConfigValue != maskedConfigValue {
		t.Fatalf("expected sensitive value masked, got %q", configs[1].ConfigValue)
	}
}

// TestSysConfigDetailResourceMasksSensitiveConfigValue 验证敏感配置的详情响应只展示掩码。
func TestSysConfigDetailResourceMasksSensitiveConfigValue(t *testing.T) {
	config := &model.SysConfig{
		ConfigKey:   "audit.sensitive_fields",
		ConfigValue: `{"common":["password"]}`,
		IsSensitive: 1,
	}

	NewSysConfigService().maskSensitiveValues([]*model.SysConfig{config})
	detail := resources.NewSysConfigTransformer().ToStruct(config)

	if detail.ConfigValue != maskedConfigValue {
		t.Fatalf("expected detail value to be masked, got %q", detail.ConfigValue)
	}
}

// TestDedicatedManagedConfigCannotUseGenericMutation 验证专属管理页的配置禁止从通用入口修改，普通配置仍可编辑。
func TestDedicatedManagedConfigCannotUseGenericMutation(t *testing.T) {
	config := &model.SysConfig{
		IsSystem:  1,
		ManageTab: "storage",
	}

	if !isDedicatedManagedConfig(config) {
		t.Fatal("expected storage config to be protected by its dedicated management tab")
	}
	if isDedicatedManagedConfig(&model.SysConfig{IsSystem: 1}) {
		t.Fatal("expected generic protected config without dedicated tab to remain editable")
	}
	for _, key := range []string{AuditSensitiveFieldsConfigKey, "storage.active_driver", "storage.config", "sms.config"} {
		if !isDedicatedManagedConfigKey(key) {
			t.Fatalf("expected dedicated key %q to be reserved", key)
		}
	}
	if isDedicatedManagedConfigKey("feature.demo") {
		t.Fatal("expected ordinary config key to remain generically manageable")
	}
}

// TestMaskedAuditRequestBodyMasksSensitiveConfigValue 验证敏感配置的审计请求体遮盖真实值，并保留可见性和管理页字段。
func TestMaskedAuditRequestBodyMasksSensitiveConfigValue(t *testing.T) {
	isSensitive := uint8(1)
	isVisible := uint8(0)
	status := uint8(1)
	raw := NewSysConfigService().MaskedAuditRequestBody(0, &form.SysConfigPayload{
		ConfigKey:      "secret.demo",
		ConfigNameI18n: map[string]string{"zh-CN": "密钥"},
		ConfigValue:    "plain-secret",
		ValueType:      model.SysConfigValueTypeString,
		IsSensitive:    &isSensitive,
		IsVisible:      &isVisible,
		ManageTab:      "audit_mask",
		Status:         &status,
	})

	if raw == "" {
		t.Fatal("expected masked audit request body")
	}
	if strings.Contains(raw, "plain-secret") {
		t.Fatalf("expected raw secret to be masked, got %s", raw)
	}
	if !strings.Contains(raw, maskedConfigValue) {
		t.Fatalf("expected masked value in audit request body, got %s", raw)
	}
	if !strings.Contains(raw, `"is_visible":0`) {
		t.Fatalf("expected is_visible in audit request body, got %s", raw)
	}
	if !strings.Contains(raw, `"manage_tab":"audit_mask"`) {
		t.Fatalf("expected manage_tab in audit request body, got %s", raw)
	}
}

// TestMaskedAuditRequestBodySkipsNonSensitiveConfig 验证普通配置沿用原审计请求体。
func TestMaskedAuditRequestBodySkipsNonSensitiveConfig(t *testing.T) {
	isSensitive := uint8(0)
	raw := NewSysConfigService().MaskedAuditRequestBody(0, &form.SysConfigPayload{
		ConfigKey:   "feature.demo",
		ConfigValue: "visible",
		ValueType:   model.SysConfigValueTypeString,
		IsSensitive: &isSensitive,
	})
	if raw != "" {
		t.Fatalf("expected no override for non-sensitive config, got %s", raw)
	}
}

// TestResolveMutationConfigValueKeepsSensitiveValueForMaskedPlaceholder 验证编辑敏感配置时回传掩码会保留原有值。
func TestResolveMutationConfigValueKeepsSensitiveValueForMaskedPlaceholder(t *testing.T) {
	existing := &model.SysConfig{
		ConfigValue: "real-secret",
		IsSensitive: 1,
	}
	existing.ID = 1

	got := resolveMutationConfigValue(existing, maskedConfigValue)

	if got != "real-secret" {
		t.Fatalf("expected existing sensitive value to be kept, got %q", got)
	}
}

// TestResolveMutationConfigValueUsesIncomingValueWhenChanged 验证提交新的敏感配置值时采用新值。
func TestResolveMutationConfigValueUsesIncomingValueWhenChanged(t *testing.T) {
	existing := &model.SysConfig{
		ConfigValue: "real-secret",
		IsSensitive: 1,
	}
	existing.ID = 1

	got := resolveMutationConfigValue(existing, "new-secret")

	if got != "new-secret" {
		t.Fatalf("expected incoming value, got %q", got)
	}
}

// TestResolveMutationConfigValuePreservesStringWhitespace 验证字符串配置保存时保留首尾空格。
func TestResolveMutationConfigValuePreservesStringWhitespace(t *testing.T) {
	got := resolveMutationConfigValue(&model.SysConfig{}, "  display value  ")

	if got != "  display value  " {
		t.Fatalf("expected incoming whitespace to be preserved, got %q", got)
	}
}

// TestBuildSysConfigDiffIncludesVisibilityFields 验证配置审计差异包含可见性与所属管理页的变更。
func TestBuildSysConfigDiffIncludesVisibilityFields(t *testing.T) {
	before := map[string]any{
		"config_key":       "audit.sensitive_fields",
		"config_name_i18n": map[string]string{"zh-CN": "数据脱敏配置"},
		"config_value":     "before",
		"value_type":       model.SysConfigValueTypeJSON,
		"group_code":       "audit",
		"is_sensitive":     uint8(1),
		"is_visible":       uint8(1),
		"manage_tab":       "",
		"status":           uint8(1),
		"sort":             uint(95),
		"remark":           "before",
	}
	after := map[string]any{
		"config_key":       "audit.sensitive_fields",
		"config_name_i18n": map[string]string{"zh-CN": "数据脱敏配置"},
		"config_value":     maskedConfigValue,
		"value_type":       model.SysConfigValueTypeJSON,
		"group_code":       "audit",
		"is_sensitive":     uint8(1),
		"is_visible":       uint8(0),
		"manage_tab":       "audit_mask",
		"status":           uint8(1),
		"sort":             uint(95),
		"remark":           "before",
	}

	raw := buildSysConfigDiffJSON(before, after)
	if !strings.Contains(raw, `"field":"is_visible"`) {
		t.Fatalf("expected diff to include is_visible, got %s", raw)
	}
	if !strings.Contains(raw, `"field":"manage_tab"`) {
		t.Fatalf("expected diff to include manage_tab, got %s", raw)
	}
}

// TestBuildSysConfigDiffRecordsSensitiveChangeWithoutValue 验证敏感值变更留下审计标记，并隐藏值本身。
func TestBuildSysConfigDiffRecordsSensitiveChangeWithoutValue(t *testing.T) {
	before := map[string]any{
		"config_value":            maskedConfigValue,
		"sensitive_value_changed": false,
	}
	after := map[string]any{
		"config_value":            maskedConfigValue,
		"sensitive_value_changed": true,
	}

	raw := buildSysConfigDiffJSON(before, after)
	if !strings.Contains(raw, `"field":"sensitive_value_changed"`) {
		t.Fatalf("expected sensitive value change marker, got %s", raw)
	}
}
