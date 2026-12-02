package sys_config

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"gorm.io/gorm"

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
	service.Base
	parameters *parameterCache // 该服务读取和刷新系统参数时使用的缓存
}

const maskedConfigValue = "******"

var dedicatedManagedConfigKeys = map[string]struct{}{
	AuditSensitiveFieldsConfigKey: {},
	"storage.active_driver":       {},
	"storage.config":              {},
	"sms.config":                  {},
}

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

func (s *SysConfigService) List(params *form.SysConfigList, locale string) (*resources.Collection, error) {
	query := query_builder.New().
		AddLike("config_key", params.ConfigKey).
		AddEq("group_code", params.GroupCode).
		AddEq("value_type", params.ValueType).
		AddEq("manage_tab", params.ManageTab).
		AddEq("status", params.Status)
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

func (s *SysConfigService) Detail(id uint, locale string) (any, error) {
	config := model.NewSysConfig()
	if err := config.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	if config.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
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

func (s *SysConfigService) Create(params *form.CreateSysConfig) error {
	_, err := s.CreateWithAuditDiff(params)
	return err
}

func (s *SysConfigService) Update(params *form.UpdateSysConfig) error {
	_, err := s.UpdateWithAuditDiff(params)
	return err
}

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

func (s *SysConfigService) applyMutation(id uint, params *form.SysConfigPayload) error {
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
		return e.NewBusinessError(e.InvalidParameter)
	}
	if isDedicatedManagedConfigKey(params.ConfigKey) {
		return e.NewBusinessError(e.AuthorizationErr)
	}

	config := model.NewSysConfig()
	if id > 0 {
		if err := config.GetById(id); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.NotFound)
			}
			return err
		}
		if config.ID == 0 {
			return e.NewBusinessError(e.NotFound)
		}
		// 专属配置由各自的受权接口维护，禁止通过通用系统参数写接口绕过权限。
		if isDedicatedManagedConfig(config) {
			return e.NewBusinessError(e.AuthorizationErr)
		}
		// 系统内置参数禁止修改稳定字段。
		if config.IsProtected() {
			if params.ConfigKey != config.ConfigKey {
				return e.NewBusinessError(e.InvalidParameter)
			}
			if model.NormalizeValueType(params.ValueType) != config.ValueType {
				return e.NewBusinessError(e.InvalidParameter)
			}
			if strings.TrimSpace(params.GroupCode) != config.GroupCode {
				return e.NewBusinessError(e.InvalidParameter)
			}
			// 敏感标记禁止降级。
			if params.IsSensitive != nil && *params.IsSensitive == 0 && config.IsSensitive == 1 {
				return e.NewBusinessError(e.InvalidParameter)
			}
		}
	}
	configValue := resolveMutationConfigValue(config, params.ConfigValue)
	if err := validateConfigValue(params.ValueType, configValue); err != nil {
		return err
	}
	if err := validateKnownConfigValue(params.ConfigKey, configValue); err != nil {
		return err
	}
	if exists, err := model.NewSysConfig().ExistsByKeyExcludeID(params.ConfigKey, id); err != nil {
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
	if id == 0 && defaultIsVisible == 0 {
		defaultIsVisible = 1
	}
	config.IsVisible = valueOrDefault(params.IsVisible, defaultIsVisible)
	config.ManageTab = params.ManageTab
	defaultConfigStatus := config.Status
	if id == 0 && defaultConfigStatus == 0 {
		defaultConfigStatus = 1
	}
	config.Status = valueOrDefault(params.Status, defaultConfigStatus)
	config.Sort = params.Sort
	config.Remark = params.Remark

	db, err := config.GetDB()
	if err != nil {
		return err
	}
	if err := access.RunInTransaction(db, func(tx *gorm.DB) error {
		config.SetDB(tx)
		var saveErr error
		if id == 0 {
			saveErr = service.CreateWithExplicitFields(tx, config, map[string]any{"status": config.Status, "is_visible": config.IsVisible})
		} else {
			saveErr = config.Save()
		}
		if saveErr != nil {
			return saveErr
		}
		return model.NewSysConfigI18n().UpsertConfigNames(config.ID, params.ConfigNameI18n, tx)
	}); err != nil {
		return err
	}
	return s.RefreshCache()
}

func resolveMutationConfigValue(existing *model.SysConfig, incoming string) string {
	if existing != nil && existing.ID > 0 && existing.IsSensitive == 1 && strings.TrimSpace(incoming) == maskedConfigValue {
		return existing.ConfigValue
	}
	return incoming
}

func isDedicatedManagedConfig(config *model.SysConfig) bool {
	return config != nil && config.IsProtected() && strings.TrimSpace(config.ManageTab) != ""
}

func isDedicatedManagedConfigKey(key string) bool {
	_, ok := dedicatedManagedConfigKeys[strings.TrimSpace(key)]
	return ok
}

func (s *SysConfigService) fillLocalizedNames(configs []*model.SysConfig, locale string) {
	ids := make([]uint, 0, len(configs))
	for _, config := range configs {
		if config == nil {
			continue
		}
		ids = append(ids, config.ID)
	}
	if len(ids) == 0 {
		return
	}
	nameMap, err := model.NewSysConfigI18n().LocalizedNameMapByConfigIDs(ids, service.LocalePriority(locale))
	if err != nil {
		return
	}
	for _, config := range configs {
		if config == nil {
			continue
		}
		config.ConfigName = nameMap[config.ID]
	}
}

func (s *SysConfigService) maskSensitiveValues(configs []*model.SysConfig) {
	for _, config := range configs {
		if config == nil {
			continue
		}
		if config.IsSensitive == 1 {
			config.ConfigValue = maskedConfigValue
		}
	}
}

func validateConfigValue(valueType, value string) error {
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

func validateKnownConfigValue(key, value string) error {
	switch strings.TrimSpace(key) {
	case TodoReminderLeadMinutesKey, TodoReminderCatchupMinutesKey:
		minutes, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || minutes < 0 || minutes > TodoReminderMaxMinutes {
			return e.NewBusinessError(e.InvalidParameter)
		}
	}
	return nil
}

func valueOrDefault(value *uint8, fallback uint8) uint8 {
	if value == nil {
		return fallback
	}
	return *value
}
