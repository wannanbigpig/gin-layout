package sys_config

import (
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// sysConfigDiffRules 指定系统参数变更审计的字段，敏感值只记录是否变更。
var sysConfigDiffRules = []auditdiff.FieldRule{
	{Field: "config_key", Label: "参数键名"},
	{Field: "config_name_i18n", Label: "参数名称"},
	{Field: "config_value", Label: "参数值"},
	{
		Field: "sensitive_value_changed",
		Label: "敏感参数值变更",
		ValueLabels: map[string]string{
			"false": "否",
			"true":  "是",
		},
	},
	{
		Field: "value_type",
		Label: "值类型",
		ValueLabels: map[string]string{
			"1": "字符串",
			"2": "数字",
			"3": "布尔",
			"4": "JSON",
		},
	},
	{Field: "group_code", Label: "参数分组"},
	{
		Field: "is_sensitive",
		Label: "敏感参数",
		ValueLabels: map[string]string{
			"0": "否",
			"1": "是",
		},
	},
	{
		Field: "is_visible",
		Label: "系统参数页展示",
		ValueLabels: map[string]string{
			"0": "否",
			"1": "是",
		},
	},
	{Field: "manage_tab", Label: "专属配置Tab"},
	{
		Field: "status",
		Label: "状态",
		ValueLabels: map[string]string{
			"0": "禁用",
			"1": "启用",
		},
	},
	{Field: "sort", Label: "排序"},
	{Field: "remark", Label: "备注"},
}

// CreateWithAuditDiff 创建系统参数并返回字段级 change_diff JSON。
func (s *SysConfigService) CreateWithAuditDiff(params *form.CreateSysConfig) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	_, after, err := s.applyMutation(0, &params.SysConfigPayload)
	if err != nil {
		return "", err
	}
	return buildSysConfigDiffJSON(nil, after), nil
}

// UpdateWithAuditDiff 更新系统参数并返回字段级 change_diff JSON。
func (s *SysConfigService) UpdateWithAuditDiff(params *form.UpdateSysConfig) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	if params.Id == 0 {
		return "", e.NewBusinessError(e.NotFound)
	}
	before, after, err := s.applyMutation(params.Id, &params.SysConfigPayload)
	if err != nil {
		return "", err
	}
	return buildSysConfigDiffJSON(before, after), nil
}

// DeleteWithAuditDiff 删除系统参数并返回字段级 change_diff JSON。
func (s *SysConfigService) DeleteWithAuditDiff(id uint) (string, error) {
	if id == 0 {
		return "", e.NewBusinessError(e.NotFound)
	}
	before, err := s.deleteConfig(id)
	if err != nil {
		return "", err
	}
	return buildSysConfigDiffJSON(before, nil), nil
}

// deleteConfig 在同一事务内锁定、审计并删除允许通过通用入口管理的配置及译文。
func (s *SysConfigService) deleteConfig(id uint) (map[string]any, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	var before map[string]any
	if err := access.RunInTransaction(db, func(tx *gorm.DB) error {
		config, err := loadConfigForUpdate(tx, id)
		if err != nil {
			return err
		}
		if isDedicatedManagedConfig(config) || isDedicatedManagedConfigKey(config.ConfigKey) {
			return e.NewBusinessError(e.AuthorizationErr)
		}
		if config.IsProtected() {
			return e.NewBusinessError(e.InvalidParameter)
		}
		before, err = snapshotConfig(tx, config)
		if err != nil {
			return err
		}
		if err := tx.Delete(config).Error; err != nil {
			return err
		}
		return model.NewSysConfigI18n().DeleteByConfigIDs([]uint{id}, tx)
	}); err != nil {
		return nil, err
	}
	if err := s.RefreshCache(); err != nil {
		log.Logger.Warn("系统参数已删除，运行时缓存刷新失败", zap.Error(err), zap.Uint("id", id))
	}
	return before, nil
}

// snapshotConfig 在写入事务内读取当前译文，用配置与译文构造脱敏的审计快照。
func snapshotConfig(tx *gorm.DB, config *model.SysConfig) (map[string]any, error) {
	nameModel := model.NewSysConfigI18n()
	nameModel.SetDB(tx)
	nameI18n, err := nameModel.LocaleNameMapByConfigID(config.ID)
	if err != nil {
		return nil, err
	}
	configValue := config.ConfigValue
	if config.IsSensitive == 1 {
		configValue = maskedConfigValue
	}
	return map[string]any{
		"config_key":       config.ConfigKey,
		"config_name_i18n": nameI18n,
		"config_value":     configValue,
		"value_type":       model.NormalizeValueType(config.ValueType),
		"group_code":       config.GroupCode,
		"is_sensitive":     config.IsSensitive,
		"is_visible":       config.IsVisible,
		"manage_tab":       config.ManageTab,
		"status":           config.Status,
		"sort":             config.Sort,
		"remark":           config.Remark,
	}, nil
}

// buildSysConfigDiffJSON 按系统配置审计规则比较前后快照并输出差异 JSON。
func buildSysConfigDiffJSON(before, after map[string]any) string {
	return auditdiff.Marshal(auditdiff.BuildFieldDiff(before, after, sysConfigDiffRules))
}
