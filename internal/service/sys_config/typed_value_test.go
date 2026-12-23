package sys_config

import (
	"errors"
	"testing"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// TestBoolValueFallbackWhenMissing 验证布尔配置缺失时沿用调用方提供的默认值。
func TestBoolValueFallbackWhenMissing(t *testing.T) {
	if got := BoolValue("missing.key", true); !got {
		t.Fatal("expected fallback true when config is missing")
	}
	if got := BoolValue("missing.key", false); got {
		t.Fatal("expected fallback false when config is missing")
	}
}

// TestBoolValueFromCache 验证已缓存的布尔配置按实际值读取。
func TestBoolValueFromCache(t *testing.T) {
	restore := setRuntimeCacheForTest([]model.SysConfig{
		{ConfigKey: AuthLoginLockEnabledConfigKey, ConfigValue: "true", Status: 1},
	})
	t.Cleanup(restore)

	if !BoolValue(AuthLoginLockEnabledConfigKey, false) {
		t.Fatal("expected bool value from cache")
	}
}

// TestBoolValueWithWhitespace 验证读取布尔值时与写入校验一样忽略首尾空白。
func TestBoolValueWithWhitespace(t *testing.T) {
	t.Cleanup(setRuntimeCacheForTest([]model.SysConfig{
		{ConfigKey: TodoReminderEnabledConfigKey, ConfigValue: " false\n", Status: 1},
	}))
	if BoolValue(TodoReminderEnabledConfigKey, true) {
		t.Fatal("disabled reminders must not fall back to enabled")
	}
}

// TestIntValueFromCache 验证从缓存读取的整数字符串会转换为整数。
func TestIntValueFromCache(t *testing.T) {
	restore := setRuntimeCacheForTest([]model.SysConfig{
		{ConfigKey: AuthLoginMaxFailuresConfigKey, ConfigValue: "7", Status: 1},
	})
	t.Cleanup(restore)

	if got := IntValue(AuthLoginMaxFailuresConfigKey, 5); got != 7 {
		t.Fatalf("expected int value 7, got %d", got)
	}
}

// TestIntValueFallbackWhenInvalid 验证非严格整数读取遇到无效值时使用默认值。
func TestIntValueFallbackWhenInvalid(t *testing.T) {
	restore := setRuntimeCacheForTest([]model.SysConfig{
		{ConfigKey: AuthLoginLockMinutesConfigKey, ConfigValue: "invalid", Status: 1},
	})
	t.Cleanup(restore)

	if got := IntValue(AuthLoginLockMinutesConfigKey, 15); got != 15 {
		t.Fatalf("expected fallback int value 15, got %d", got)
	}
}

// TestIntValueStrictRejectsInvalidConfiguredValue 验证严格读取提醒分钟数时拒绝小数。
func TestIntValueStrictRejectsInvalidConfiguredValue(t *testing.T) {
	restore := setRuntimeCacheForTest([]model.SysConfig{
		{ConfigKey: TodoReminderLeadMinutesKey, ConfigValue: "1.5", Status: 1},
	})
	t.Cleanup(restore)

	if _, err := IntValueStrict(TodoReminderLeadMinutesKey, 60); err == nil {
		t.Fatal("expected decimal reminder minutes to be rejected")
	}
}

// TestIntValueStrictFallsBackOnlyWhenConfigIsMissing 验证严格读取在两种记录缺失错误下都使用默认值。
func TestIntValueStrictFallsBackOnlyWhenConfigIsMissing(t *testing.T) {
	for _, missingErr := range []error{gorm.ErrRecordNotFound, e.NewBusinessError(e.NotFound)} {
		value, err := intValueStrict("missing.key", 60, func(string) (ConfigCacheItem, error) {
			return ConfigCacheItem{}, missingErr
		})
		if err != nil || value != 60 {
			t.Fatalf("expected missing config fallback, value=%d err=%v", value, err)
		}
	}
}

// TestIntValueStrictPreservesTechnicalFailure 验证严格读取遇到数据库故障时向上返回原始错误。
func TestIntValueStrictPreservesTechnicalFailure(t *testing.T) {
	technicalErr := errors.New("database unavailable")
	_, err := intValueStrict(TodoReminderLeadMinutesKey, 60, func(string) (ConfigCacheItem, error) {
		return ConfigCacheItem{}, technicalErr
	})
	if !errors.Is(err, technicalErr) {
		t.Fatalf("expected technical error to be preserved, got %v", err)
	}
}

// TestValidateKnownConfigValue 验证待办提前提醒分钟数接受 0 至 43200 的整数，拒绝越界值和非法格式。
func TestValidateKnownConfigValue(t *testing.T) {
	for _, value := range []string{"0", "1440", "43200"} {
		if err := validateKnownConfigValue(TodoReminderLeadMinutesKey, value); err != nil {
			t.Fatalf("expected %q to be valid: %v", value, err)
		}
	}
	for _, value := range []string{"1.5", "-1", "43201", "invalid"} {
		if err := validateKnownConfigValue(TodoReminderLeadMinutesKey, value); err == nil {
			t.Fatalf("expected %q to be rejected", value)
		}
	}
}

func setRuntimeCacheForTest(configs []model.SysConfig) func() {
	previous := processParameters
	processParameters = &parameterCache{newModel: model.NewSysConfig}
	processParameters.publishMemoryConfigs(configs)
	processParameters.loaded.Store(true)
	return func() { processParameters = previous }
}
