package sys_config

import (
	"strings"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/sensitive"
)

// TestResolveAuditSensitiveFieldsConfigReturnsDefaultWhenMissing 验证未配置审计脱敏字段时加载默认规则。
func TestResolveAuditSensitiveFieldsConfigReturnsDefaultWhenMissing(t *testing.T) {
	got, err := resolveAuditSensitiveFieldsConfig(nil)
	if err != nil {
		t.Fatalf("resolveAuditSensitiveFieldsConfig returned error: %v", err)
	}
	defaultConfig := sensitive.DefaultSensitiveFieldsConfig()
	if len(got.Common) != len(defaultConfig.Common) {
		t.Fatalf("expected default common fields, got %#v", got.Common)
	}
}

// TestResolveAuditSensitiveFieldsConfigNormalizesValues 验证自定义审计脱敏字段在加载时统一规范化。
func TestResolveAuditSensitiveFieldsConfigNormalizesValues(t *testing.T) {
	got, err := resolveAuditSensitiveFieldsConfig([]model.SysConfig{
		{
			ConfigKey:   AuditSensitiveFieldsConfigKey,
			ValueType:   model.SysConfigValueTypeJSON,
			ConfigValue: `{"common":[" Password ","token","password"],"request_body":[" Phone ","phone"],"response_header":[" Set-Cookie "]}`,
		},
	})
	if err != nil {
		t.Fatalf("resolveAuditSensitiveFieldsConfig returned error: %v", err)
	}

	assertStringSliceEqual(t, got.Common, []string{"password", "token"})
	assertStringSliceEqual(t, got.RequestBody, []string{"phone"})
	assertStringSliceEqual(t, got.ResponseHeader, []string{"set-cookie"})
}

// TestResolveAuditSensitiveFieldsConfigRejectsNonJSONValueType 验证审计脱敏规则拒绝非 JSON 类型的配置。
func TestResolveAuditSensitiveFieldsConfigRejectsNonJSONValueType(t *testing.T) {
	_, err := resolveAuditSensitiveFieldsConfig([]model.SysConfig{
		{
			ConfigKey:   AuditSensitiveFieldsConfigKey,
			ValueType:   model.SysConfigValueTypeString,
			ConfigValue: `{"common":["password"]}`,
		},
	})
	if err == nil {
		t.Fatal("expected non-json audit config to fail")
	}
}

// TestApplyRuntimeConfigLoadsSensitiveManager 验证应用运行时审计配置后，脱敏管理器使用更新后的字段规则。
func TestApplyRuntimeConfigLoadsSensitiveManager(t *testing.T) {
	previous := loadSensitiveFieldsConfigFn
	t.Cleanup(func() {
		loadSensitiveFieldsConfigFn = previous
	})

	var captured sensitive.SensitiveFieldsConfig
	loadSensitiveFieldsConfigFn = func(config sensitive.SensitiveFieldsConfig) {
		captured = config
	}

	err := applyRuntimeConfig([]model.SysConfig{
		{
			ConfigKey:   AuditSensitiveFieldsConfigKey,
			ValueType:   model.SysConfigValueTypeJSON,
			ConfigValue: `{"common":["password"],"request_header":["authorization"]}`,
		},
	})
	if err != nil {
		t.Fatalf("applyRuntimeConfig returned error: %v", err)
	}

	assertStringSliceEqual(t, captured.Common, []string{"password"})
	assertStringSliceEqual(t, captured.RequestHeader, []string{"authorization"})
}

// TestApplyEmptyAuditRuntimeConfigRetainsCredentialBaseline 验证刷新为空审计配置后，凭据仍按基础规则遮盖。
func TestApplyEmptyAuditRuntimeConfigRetainsCredentialBaseline(t *testing.T) {
	previous := sensitive.GetSensitiveFieldsConfig()
	t.Cleanup(func() { sensitive.LoadSensitiveFieldsConfig(previous) })
	err := applyRuntimeConfig([]model.SysConfig{{
		ConfigKey: AuditSensitiveFieldsConfigKey, ValueType: model.SysConfigValueTypeJSON,
		ConfigValue: `{"common":[],"request_header":[],"request_body":[],"response_header":[],"response_body":[]}`,
	}})
	if err != nil {
		t.Fatalf("applyRuntimeConfig returned error: %v", err)
	}
	for scope, result := range map[string]string{
		"request":  sensitive.GetMaskedRequestBody([]byte(`{"password":"CredentialFixtureOnly","name":"visible-name"}`), "application/json"),
		"response": sensitive.GetMaskedResponseBody([]byte(`{"access_token":"CredentialFixtureOnly","name":"visible-name"}`)),
	} {
		if strings.Contains(result, "CredentialFixtureOnly") || !strings.Contains(result, "visible-name") {
			t.Errorf("%s did not retain credential baseline after runtime config refresh: %s", scope, result)
		}
	}
}

func assertStringSliceEqual(t *testing.T, got []string, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("unexpected slice length: got=%#v want=%#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("unexpected slice content: got=%#v want=%#v", got, want)
		}
	}
}
