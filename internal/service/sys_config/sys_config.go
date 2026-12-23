package sys_config

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// SysConfigService 系统参数服务。
type SysConfigService struct {
	service.Base                 // 当前请求上下文及操作管理员身份
	parameters   *parameterCache // 该服务读取和刷新系统参数时使用的缓存
}

// maskedConfigValue 是敏感系统配置在普通读取接口中的脱敏占位值。
const maskedConfigValue = "******"

// dedicatedManagedConfigKeys 列出由审计脱敏、存储和短信专属管理入口维护的系统参数键。
var dedicatedManagedConfigKeys = map[string]struct{}{
	AuditSensitiveFieldsConfigKey: {},
	"storage.active_driver":       {},
	"storage.config":              {},
	"sms.config":                  {},
}

// NewSysConfigService 创建系统参数管理服务。
func NewSysConfigService() *SysConfigService {
	return &SysConfigService{}
}

// parameterCache 返回当前服务选用的系统参数缓存，未注入时使用进程共享实例。
func (s *SysConfigService) parameterCache() *parameterCache {
	if s.parameters != nil {
		return s.parameters
	}
	return processParameters
}

// List 按条件分页查询系统配置，并按请求语言填充名称、遮盖敏感值。
func (s *SysConfigService) List(params *form.SysConfigList, locale string) (*resources.Collection, error) {
	query := query_builder.New().
		AddLike("config_key", params.ConfigKey).
		AddEq("group_code", params.GroupCode).
		AddEq("manage_tab", params.ManageTab).
		AddEq("status", params.Status)
	if params.ValueType != 0 {
		query.AddEq("value_type", params.ValueType)
	}
	if params.IsVisible != nil {
		query.AddEq("is_visible", params.IsVisible)
	} else if params.IncludeHidden == nil || *params.IncludeHidden == 0 {
		query.AddEq("is_visible", uint8(1))
	}
	if keyword := strings.TrimSpace(params.ConfigName); keyword != "" {
		query.AddCondition("id IN (SELECT config_id FROM sys_config_i18n WHERE config_name like ?)", "%"+keyword+"%")
	}
	condition, args := query.Build()
	configModel := model.NewSysConfig()
	total, collection, err := model.ListPageE(configModel, params.Page, params.PerPage, condition, args, model.ListOptionalParams{
		OrderBy: query_builder.ResolveListOrder(params.SortBy, params.SortOrder, "sort desc, id desc", "id", "config_key", "group_code", "sort", "updated_at"),
	})
	if err != nil {
		return nil, err
	}
	s.maskSensitiveValues(collection)
	s.fillLocalizedNames(collection, locale)
	return resources.NewSysConfigTransformer().ToCollection(params.Page, params.PerPage, total, collection), nil
}

// Detail 读取配置详情及多语言名称，敏感值以掩码返回。
func (s *SysConfigService) Detail(id uint, locale string) (any, error) {
	config := model.NewSysConfig()
	if err := config.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	translations, err := model.NewSysConfigI18n().LocaleNameMapByConfigID(config.ID)
	if err != nil {
		return nil, err
	}
	config.ConfigNameI18n = translations
	config.ConfigName = service.ResolveLocaleText(translations, locale)
	// 详情接口也使用掩码回填；更新时传回掩码会保留数据库中的原值。
	s.maskSensitiveValues([]*model.SysConfig{config})
	return resources.NewSysConfigTransformer().ToStruct(config), nil
}

// Create 创建系统配置及其多语言名称。
func (s *SysConfigService) Create(params *form.CreateSysConfig) error {
	_, err := s.CreateWithAuditDiff(params)
	return err
}

// Update 保存系统配置及本次提交的多语言名称变更。
func (s *SysConfigService) Update(params *form.UpdateSysConfig) error {
	_, err := s.UpdateWithAuditDiff(params)
	return err
}

// Delete 按 ID 删除允许通过通用配置入口管理的系统配置。
func (s *SysConfigService) Delete(id uint) error {
	_, err := s.DeleteWithAuditDiff(id)
	return err
}

// Value 按键读取启用配置的当前值，并在缓存尚未就绪时回源。
func (s *SysConfigService) Value(key string) (ConfigCacheItem, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return ConfigCacheItem{}, e.NewBusinessError(e.InvalidParameter)
	}
	parameters := s.parameterCache()
	if !parameters.loaded.Load() {
		if err := s.refreshCache(false); err != nil {
			return ConfigCacheItem{}, err
		}
		ensureSysConfigCacheSyncSubscriber()
	}
	return parameters.value(key)
}

// PublicValue 对外暴露的系统参数值接口，敏感参数自动脱敏。
func (s *SysConfigService) PublicValue(key string) (ConfigCacheItem, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return ConfigCacheItem{}, e.NewBusinessError(e.InvalidParameter)
	}
	// 写端与 Redis 失联时旧缓存中的公开标记仍可能有效。用同一条数据库记录决定值和脱敏状态。
	item, err := s.parameterCache().databaseValue(key)
	if err != nil {
		return item, err
	}
	if item.IsSensitive == 1 {
		item.ConfigValue = maskedConfigValue
	}
	return item, nil
}

// RefreshCache 刷新本进程参数缓存；加载失败时保留旧缓存。
func (s *SysConfigService) RefreshCache() error {
	return s.refreshCache(true)
}

// refreshCache 从数据库重载启用配置，应用运行时规则并按需通知其他实例。
func (s *SysConfigService) refreshCache(notify bool) error {
	if err := s.parameterCache().refresh(notify); err != nil {
		return err
	}
	if notify {
		notifySysConfigCacheRefreshed()
	}
	return nil
}

// applyMutation 在同一事务内校验和保存配置、更新多语言名称并生成前后审计快照。
func (s *SysConfigService) applyMutation(id uint, params *form.SysConfigPayload) (map[string]any, map[string]any, error) {
	params.ConfigKey = strings.TrimSpace(params.ConfigKey)
	params.ConfigNameI18n = service.NormalizeLocaleTextMap(params.ConfigNameI18n)
	params.GroupCode = strings.TrimSpace(params.GroupCode)
	params.ValueType = model.NormalizeValueType(params.ValueType)
	params.ManageTab = strings.TrimSpace(params.ManageTab)
	params.Remark = strings.TrimSpace(params.Remark)
	if params.GroupCode == "" {
		params.GroupCode = "default"
	}
	if len(params.ConfigNameI18n) == 0 {
		return nil, nil, e.NewBusinessError(e.InvalidParameter)
	}
	if isDedicatedManagedConfigKey(params.ConfigKey) {
		return nil, nil, e.NewBusinessError(e.AuthorizationErr)
	}

	db, err := model.GetDB()
	if err != nil {
		return nil, nil, err
	}
	var before, after map[string]any
	if err := access.RunInTransaction(db, func(tx *gorm.DB) error {
		config := model.NewSysConfig()
		if id > 0 {
			config, err = loadConfigForUpdate(tx, id)
			if err != nil {
				return err
			}
			before, err = snapshotConfig(tx, config)
			if err != nil {
				return err
			}
		}
		oldValue, wasSensitive := config.ConfigValue, config.IsSensitive == 1
		if err := prepareConfigMutation(tx, config, params); err != nil {
			return err
		}
		if id == 0 {
			if err := service.CreateWithExplicitFields(tx, config, map[string]any{"status": config.Status, "is_visible": config.IsVisible}); err != nil {
				return err
			}
		} else {
			// 显式更新既有记录，保留软删除与系统内置标记由各自的入口维护。
			if err := tx.Model(config).Select("config_key", "config_value", "value_type", "group_code", "is_sensitive", "is_visible",
				"manage_tab", "status", "sort", "remark").Updates(config).Error; err != nil {
				return err
			}
		}
		if err := model.NewSysConfigI18n().UpsertConfigNames(config.ID, params.ConfigNameI18n, tx); err != nil {
			return err
		}
		after, err = snapshotConfig(tx, config)
		if err != nil {
			return err
		}
		if id == 0 && config.IsSensitive == 1 {
			after["sensitive_value_changed"] = true
		} else if id > 0 && (wasSensitive || config.IsSensitive == 1) && oldValue != config.ConfigValue {
			before["sensitive_value_changed"] = false
			after["sensitive_value_changed"] = true
		}
		return nil
	}); err != nil {
		return nil, nil, err
	}
	return before, after, s.RefreshCache()
}

// loadConfigForUpdate 在事务内锁定活动配置，使编辑、软删除和译文修改使用同一条记录。
func loadConfigForUpdate(tx *gorm.DB, id uint) (*model.SysConfig, error) {
	config := model.NewSysConfig()
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(config, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	return config, nil
}

// prepareConfigMutation 校验专属配置和稳定字段，读取锁定记录的当前值并填充可编辑字段。
func prepareConfigMutation(tx *gorm.DB, config *model.SysConfig, params *form.SysConfigPayload) error {
	if params.ConfigKey == SessionLimitsKey && (config.ConfigKey != SessionLimitsKey || params.ManageTab != "" ||
		params.Status != nil && *params.Status != 1 || params.IsSensitive != nil && *params.IsSensitive != 0 ||
		params.IsVisible != nil && *params.IsVisible != 0) {
		return e.NewBusinessError(e.InvalidParameter)
	}
	if isDedicatedManagedConfig(config) {
		return e.NewBusinessError(e.AuthorizationErr)
	}
	if config.IsProtected() && (params.ConfigKey != config.ConfigKey || params.ValueType != config.ValueType || params.GroupCode != config.GroupCode ||
		params.IsSensitive != nil && *params.IsSensitive == 0 && config.IsSensitive == 1) {
		return e.NewBusinessError(e.InvalidParameter)
	}
	configValue := resolveMutationConfigValue(config, params.ConfigValue)
	if err := validateConfigValue(params.ValueType, configValue); err != nil {
		return err
	}
	if err := validateKnownConfigValue(params.ConfigKey, configValue); err != nil {
		return err
	}
	keyCheck := model.NewSysConfig()
	keyCheck.SetDB(tx)
	if exists, err := keyCheck.ExistsByKeyExcludeID(params.ConfigKey, config.ID); err != nil {
		return err
	} else if exists {
		return e.NewBusinessError(e.InvalidParameter)
	}

	config.ConfigKey = params.ConfigKey
	config.ConfigValue = configValue
	config.ValueType = params.ValueType
	config.GroupCode = params.GroupCode
	config.IsSensitive = valueOrDefault(params.IsSensitive, config.IsSensitive)
	defaultIsVisible := config.IsVisible
	if config.ID == 0 && defaultIsVisible == 0 {
		defaultIsVisible = 1
	}
	config.IsVisible = valueOrDefault(params.IsVisible, defaultIsVisible)
	config.ManageTab = params.ManageTab
	defaultConfigStatus := config.Status
	if config.ID == 0 && defaultConfigStatus == 0 {
		defaultConfigStatus = 1
	}
	config.Status = valueOrDefault(params.Status, defaultConfigStatus)
	config.Sort = params.Sort
	config.Remark = params.Remark
	return nil
}

// resolveMutationConfigValue 编辑敏感配置时识别掩码占位符，保留原有真实值。
func resolveMutationConfigValue(existing *model.SysConfig, incoming string) string {
	if existing != nil && existing.ID > 0 && existing.IsSensitive == 1 && strings.TrimSpace(incoming) == maskedConfigValue {
		return existing.ConfigValue
	}
	return incoming
}

// isDedicatedManagedConfig 判断一项受保护配置是否由专门的管理页维护。
func isDedicatedManagedConfig(config *model.SysConfig) bool {
	return config != nil && config.IsProtected() && strings.TrimSpace(config.ManageTab) != ""
}

// isDedicatedManagedConfigKey 判断配置键是否保留给专门的管理入口。
func isDedicatedManagedConfigKey(key string) bool {
	_, ok := dedicatedManagedConfigKeys[strings.TrimSpace(key)]
	return ok
}

// fillLocalizedNames 按请求语言批量填充配置列表中的展示名称。
func (s *SysConfigService) fillLocalizedNames(configs []*model.SysConfig, locale string) {
	ids := make([]uint, 0, len(configs))
	for _, config := range configs {
		ids = append(ids, config.ID)
	}
	nameMap, err := model.NewSysConfigI18n().LocalizedNameMapByConfigIDs(ids, service.LocalePriority(locale))
	if err != nil {
		return
	}
	for _, config := range configs {
		config.ConfigName = nameMap[config.ID]
	}
}

// maskSensitiveValues 将返回给调用方的敏感配置值替换为掩码。
func (s *SysConfigService) maskSensitiveValues(configs []*model.SysConfig) {
	for _, config := range configs {
		if config.IsSensitive == 1 {
			config.ConfigValue = maskedConfigValue
		}
	}
}

// validateConfigValue 校验配置值能否按声明的值类型解析。
func validateConfigValue(valueType uint8, value string) error {
	value = strings.TrimSpace(value)
	switch valueType {
	case model.SysConfigValueTypeString:
		return nil
	case model.SysConfigValueTypeNumber:
		if _, err := strconv.ParseFloat(value, 64); err != nil {
			return e.NewBusinessError(e.InvalidParameter)
		}
	case model.SysConfigValueTypeBool:
		if _, err := strconv.ParseBool(value); err != nil {
			return e.NewBusinessError(e.InvalidParameter)
		}
	case model.SysConfigValueTypeJSON:
		if !json.Valid([]byte(value)) {
			return e.NewBusinessError(e.InvalidParameter)
		}
	default:
		return e.NewBusinessError(e.InvalidParameter)
	}
	return nil
}

// validateKnownConfigValue 校验具有专门取值约束的内置配置。
func validateKnownConfigValue(key, value string) error {
	switch strings.TrimSpace(key) {
	case SessionLimitsKey:
		_, err := parseSessionLimits(value)
		return err
	case TodoReminderLeadMinutesKey, TodoReminderCatchupMinutesKey:
		minutes, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || minutes < 0 || minutes > TodoReminderMaxMinutes {
			return e.NewBusinessError(e.InvalidParameter)
		}
	}
	return nil
}

// valueOrDefault 优先使用提交的数值，省略字段时沿用给定的回退值。
func valueOrDefault(value *uint8, fallback uint8) uint8 {
	if value == nil {
		return fallback
	}
	return *value
}
