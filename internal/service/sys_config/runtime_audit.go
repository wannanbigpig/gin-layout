package sys_config

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/sensitive"
)

// AuditSensitiveFieldsConfigKey 是系统配置中保存审计脱敏规则的键。
const AuditSensitiveFieldsConfigKey = "audit.sensitive_fields"

// loadSensitiveFieldsConfigFn 将已解析的审计脱敏字段配置应用到当前进程。
var loadSensitiveFieldsConfigFn = sensitive.LoadSensitiveFieldsConfig

// WarmupRuntimeConfigIfAvailable 在表存在时预热系统参数缓存和运行时配置。
func (s *SysConfigService) WarmupRuntimeConfigIfAvailable() error {
	db, err := model.GetDB()
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable("sys_config") {
		return nil
	}
	if err := s.refreshCache(false); err != nil {
		return err
	}
	ensureSysConfigCacheSyncSubscriber()
	return nil
}

// applyRuntimeConfig 根据当前启用的系统配置更新进程内审计脱敏规则。
func applyRuntimeConfig(configs []model.SysConfig) error {
	config, err := resolveAuditSensitiveFieldsConfig(configs)
	if err != nil {
		return err
	}
	loadSensitiveFieldsConfigFn(config)
	return nil
}

// resolveAuditSensitiveFieldsConfig 从系统配置中读取审计敏感字段规则，缺少相应配置时使用默认规则。
func resolveAuditSensitiveFieldsConfig(configs []model.SysConfig) (sensitive.SensitiveFieldsConfig, error) {
	defaultConfig := sensitive.DefaultSensitiveFieldsConfig()
	for _, item := range configs {
		if item.ConfigKey != AuditSensitiveFieldsConfigKey {
			continue
		}
		if model.NormalizeValueType(item.ValueType) != model.SysConfigValueTypeJSON {
			return defaultConfig, fmt.Errorf("%s value_type must be json", AuditSensitiveFieldsConfigKey)
		}
		raw := strings.TrimSpace(item.ConfigValue)
		if raw == "" {
			return defaultConfig, nil
		}

		var runtimeConfig sensitive.SensitiveFieldsConfig
		if err := json.Unmarshal([]byte(raw), &runtimeConfig); err != nil {
			return defaultConfig, fmt.Errorf("decode %s failed: %w", AuditSensitiveFieldsConfigKey, err)
		}
		return normalizeSensitiveFieldsConfig(runtimeConfig), nil
	}
	return defaultConfig, nil
}

// normalizeSensitiveFieldsConfig 清理各类审计敏感字段列表并生成运行时脱敏配置。
func normalizeSensitiveFieldsConfig(config sensitive.SensitiveFieldsConfig) sensitive.SensitiveFieldsConfig {
	return sensitive.NormalizeSensitiveFieldsConfig(sensitive.SensitiveFieldsConfig{
		Common:         normalizeStringList(config.Common),
		RequestHeader:  normalizeStringList(config.RequestHeader),
		RequestBody:    normalizeStringList(config.RequestBody),
		ResponseHeader: normalizeStringList(config.ResponseHeader),
		ResponseBody:   normalizeStringList(config.ResponseBody),
	})
}

// normalizeStringList 去除空白和重复项，并将敏感字段名统一为小写。
func normalizeStringList(input []string) []string {
	if len(input) == 0 {
		return []string{}
	}
	result := make([]string, 0, len(input))
	seen := make(map[string]struct{}, len(input))
	for _, item := range input {
		trimmed := strings.ToLower(strings.TrimSpace(item))
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		result = append(result, trimmed)
	}
	return result
}
