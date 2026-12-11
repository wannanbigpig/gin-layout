package model

import (
	"sort"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SysConfigI18n 保存系统参数在指定语言下的名称。
type SysConfigI18n struct {
	BaseModel         // 记录主键、创建及更新时间
	ConfigID   uint   `json:"config_id" gorm:"column:config_id;type:int unsigned;not null;default:0;index:uniq_config_id_locale,unique"`                        // 系统参数ID
	Locale     string `json:"locale" gorm:"column:locale;type:varchar(20);not null;default:'';index:uniq_config_id_locale,unique;index:idx_locale_config_name"` // 语言编码
	ConfigName string `json:"config_name" gorm:"column:config_name;type:varchar(100);not null;default:''"`                                                      // 参数名称
}

// SysDictTypeI18n 保存字典类型在指定语言下的名称。
type SysDictTypeI18n struct {
	BaseModel         // 记录主键、创建及更新时间
	DictTypeID uint   `json:"dict_type_id" gorm:"column:dict_type_id;type:int unsigned;not null;default:0;index:uniq_dict_type_id_locale,unique"`                // 字典类型ID
	Locale     string `json:"locale" gorm:"column:locale;type:varchar(20);not null;default:'';index:uniq_dict_type_id_locale,unique;index:idx_locale_type_name"` // 语言编码
	TypeName   string `json:"type_name" gorm:"column:type_name;type:varchar(100);not null;default:''"`                                                           // 字典类型名称
}

// SysDictItemI18n 保存字典项在指定语言下的标签。
type SysDictItemI18n struct {
	BaseModel         // 记录主键、创建及更新时间
	DictItemID uint   `json:"dict_item_id" gorm:"column:dict_item_id;type:int unsigned;not null;default:0;index:uniq_dict_item_id_locale,unique"`            // 字典项ID
	Locale     string `json:"locale" gorm:"column:locale;type:varchar(20);not null;default:'';index:uniq_dict_item_id_locale,unique;index:idx_locale_label"` // 语言编码
	Label      string `json:"label" gorm:"column:label;type:varchar(100);not null;default:''"`                                                               // 字典标签
}

// NewSysConfigI18n 创建系统配置多语言名称模型，并将通用模型方法绑定到该实例。
func NewSysConfigI18n() *SysConfigI18n {
	return BindModel(&SysConfigI18n{})
}

// NewSysDictTypeI18n 创建字典类型多语言名称模型，并将通用模型方法绑定到该实例。
func NewSysDictTypeI18n() *SysDictTypeI18n {
	return BindModel(&SysDictTypeI18n{})
}

// NewSysDictItemI18n 创建字典项多语言标签模型，并将通用模型方法绑定到该实例。
func NewSysDictItemI18n() *SysDictItemI18n {
	return BindModel(&SysDictItemI18n{})
}

// TableName 指定系统配置多语言名称对应的数据库表名。
func (m *SysConfigI18n) TableName() string {
	return "sys_config_i18n"
}

// TableName 指定字典类型多语言名称对应的数据库表名。
func (m *SysDictTypeI18n) TableName() string {
	return "sys_dict_type_i18n"
}

// TableName 指定字典项多语言标签对应的数据库表名。
func (m *SysDictItemI18n) TableName() string {
	return "sys_dict_item_i18n"
}

// UpsertConfigNames 按配置和语言新增或更新系统配置名称。
func (m *SysConfigI18n) UpsertConfigNames(configID uint, localeNames map[string]string, tx ...*gorm.DB) error {
	if configID == 0 || len(localeNames) == 0 {
		return nil
	}
	if len(tx) > 0 && tx[0] != nil {
		m.SetDB(tx[0])
	}
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	// 配置名称按语言增量更新，本次缺省或空白的翻译保留原值。
	rows := make([]SysConfigI18n, 0, len(localeNames))
	for locale, name := range localeNames {
		trimmedLocale := strings.TrimSpace(locale)
		trimmedName := strings.TrimSpace(name)
		if trimmedLocale == "" || trimmedName == "" {
			continue
		}
		rows = append(rows, SysConfigI18n{
			ConfigID:   configID,
			Locale:     trimmedLocale,
			ConfigName: trimmedName,
		})
	}
	if len(rows) == 0 {
		return nil
	}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "config_id"}, {Name: "locale"}},
		DoUpdates: clause.AssignmentColumns([]string{"config_name", "updated_at"}),
	}).Create(&rows).Error
}

// UpsertTypeNames 增量更新字典类型的各语言名称，保留本次缺省的翻译。
func (m *SysDictTypeI18n) UpsertTypeNames(dictTypeID uint, localeNames map[string]string, tx ...*gorm.DB) error {
	if dictTypeID == 0 || len(localeNames) == 0 {
		return nil
	}
	if len(tx) > 0 && tx[0] != nil {
		m.SetDB(tx[0])
	}
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	rows := make([]SysDictTypeI18n, 0, len(localeNames))
	for locale, name := range localeNames {
		trimmedLocale := strings.TrimSpace(locale)
		trimmedName := strings.TrimSpace(name)
		if trimmedLocale == "" || trimmedName == "" {
			continue
		}
		rows = append(rows, SysDictTypeI18n{
			DictTypeID: dictTypeID,
			Locale:     trimmedLocale,
			TypeName:   trimmedName,
		})
	}
	if len(rows) == 0 {
		return nil
	}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "dict_type_id"}, {Name: "locale"}},
		DoUpdates: clause.AssignmentColumns([]string{"type_name", "updated_at"}),
	}).Create(&rows).Error
}

// UpsertLabels 按字典项和语言新增或更新标签。
func (m *SysDictItemI18n) UpsertLabels(dictItemID uint, localeLabels map[string]string, tx ...*gorm.DB) error {
	if dictItemID == 0 || len(localeLabels) == 0 {
		return nil
	}
	if len(tx) > 0 && tx[0] != nil {
		m.SetDB(tx[0])
	}
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	rows := make([]SysDictItemI18n, 0, len(localeLabels))
	for locale, label := range localeLabels {
		trimmedLocale := strings.TrimSpace(locale)
		trimmedLabel := strings.TrimSpace(label)
		if trimmedLocale == "" || trimmedLabel == "" {
			continue
		}
		rows = append(rows, SysDictItemI18n{
			DictItemID: dictItemID,
			Locale:     trimmedLocale,
			Label:      trimmedLabel,
		})
	}
	if len(rows) == 0 {
		return nil
	}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "dict_item_id"}, {Name: "locale"}},
		DoUpdates: clause.AssignmentColumns([]string{"label", "updated_at"}),
	}).Create(&rows).Error
}

// LocalizedNameMapByConfigIDs 按语言优先级为每个系统配置选择显示名称。
func (m *SysConfigI18n) LocalizedNameMapByConfigIDs(configIDs []uint, localePriority []string) (map[uint]string, error) {
	result := make(map[uint]string, len(configIDs))
	rows, priorities, err := m.listRowsByConfigIDs(configIDs, localePriority)
	if err != nil || len(rows) == 0 {
		return result, err
	}

	grouped := make(map[uint]map[string]string, len(configIDs))
	for _, row := range rows {
		if _, ok := grouped[row.ConfigID]; !ok {
			grouped[row.ConfigID] = make(map[string]string)
		}
		grouped[row.ConfigID][strings.TrimSpace(row.Locale)] = strings.TrimSpace(row.ConfigName)
	}
	for _, id := range configIDs {
		result[id] = pickLocalizedText(grouped[id], priorities)
	}
	return result, nil
}

// LocaleNameMapByConfigID 按语言标识列出单条系统配置的全部名称。
func (m *SysConfigI18n) LocaleNameMapByConfigID(configID uint) (map[string]string, error) {
	result := make(map[string]string)
	if configID == 0 {
		return result, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var rows []SysConfigI18n
	if err := db.Where("config_id = ?", configID).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		locale := strings.TrimSpace(row.Locale)
		name := strings.TrimSpace(row.ConfigName)
		if locale == "" || name == "" {
			continue
		}
		result[locale] = name
	}
	return result, nil
}

// DeleteByConfigIDs 删除指定系统配置的所有语言名称。
func (m *SysConfigI18n) DeleteByConfigIDs(configIDs []uint, tx ...*gorm.DB) error {
	if len(configIDs) == 0 {
		return nil
	}
	if len(tx) > 0 && tx[0] != nil {
		m.SetDB(tx[0])
	}
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Where("config_id IN ?", configIDs).Delete(&SysConfigI18n{}).Error
}

// LocalizedNameMapByTypeIDs 按语言优先级为每个字典类型选择显示名称。
func (m *SysDictTypeI18n) LocalizedNameMapByTypeIDs(typeIDs []uint, localePriority []string) (map[uint]string, error) {
	result := make(map[uint]string, len(typeIDs))
	rows, priorities, err := m.listRowsByTypeIDs(typeIDs, localePriority)
	if err != nil || len(rows) == 0 {
		return result, err
	}

	grouped := make(map[uint]map[string]string, len(typeIDs))
	for _, row := range rows {
		if _, ok := grouped[row.DictTypeID]; !ok {
			grouped[row.DictTypeID] = make(map[string]string)
		}
		grouped[row.DictTypeID][strings.TrimSpace(row.Locale)] = strings.TrimSpace(row.TypeName)
	}
	for _, id := range typeIDs {
		result[id] = pickLocalizedText(grouped[id], priorities)
	}
	return result, nil
}

// LocaleNameMapByTypeID 按语言标识列出单个字典类型的全部名称。
func (m *SysDictTypeI18n) LocaleNameMapByTypeID(dictTypeID uint) (map[string]string, error) {
	result := make(map[string]string)
	if dictTypeID == 0 {
		return result, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var rows []SysDictTypeI18n
	if err := db.Where("dict_type_id = ?", dictTypeID).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		locale := strings.TrimSpace(row.Locale)
		name := strings.TrimSpace(row.TypeName)
		if locale == "" || name == "" {
			continue
		}
		result[locale] = name
	}
	return result, nil
}

// DeleteByTypeIDs 删除指定字典类型的所有语言名称。
func (m *SysDictTypeI18n) DeleteByTypeIDs(dictTypeIDs []uint, tx ...*gorm.DB) error {
	if len(dictTypeIDs) == 0 {
		return nil
	}
	if len(tx) > 0 && tx[0] != nil {
		m.SetDB(tx[0])
	}
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Where("dict_type_id IN ?", dictTypeIDs).Delete(&SysDictTypeI18n{}).Error
}

// LocalizedLabelMapByItemIDs 按语言优先级为每个字典项选择显示标签。
func (m *SysDictItemI18n) LocalizedLabelMapByItemIDs(itemIDs []uint, localePriority []string) (map[uint]string, error) {
	result := make(map[uint]string, len(itemIDs))
	rows, priorities, err := m.listRowsByItemIDs(itemIDs, localePriority)
	if err != nil || len(rows) == 0 {
		return result, err
	}

	grouped := make(map[uint]map[string]string, len(itemIDs))
	for _, row := range rows {
		if _, ok := grouped[row.DictItemID]; !ok {
			grouped[row.DictItemID] = make(map[string]string)
		}
		grouped[row.DictItemID][strings.TrimSpace(row.Locale)] = strings.TrimSpace(row.Label)
	}
	for _, id := range itemIDs {
		result[id] = pickLocalizedText(grouped[id], priorities)
	}
	return result, nil
}

// LocaleLabelMapsByItemIDs 批量返回每个字典项的全语言标签映射（不做语言优先级裁剪），用于编辑回填。
func (m *SysDictItemI18n) LocaleLabelMapsByItemIDs(itemIDs []uint) (map[uint]map[string]string, error) {
	result := make(map[uint]map[string]string, len(itemIDs))
	if len(itemIDs) == 0 {
		return result, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var rows []SysDictItemI18n
	if err := db.Where("dict_item_id IN ?", itemIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		locale := strings.TrimSpace(row.Locale)
		label := strings.TrimSpace(row.Label)
		if locale == "" || label == "" {
			continue
		}
		if _, ok := result[row.DictItemID]; !ok {
			result[row.DictItemID] = make(map[string]string)
		}
		result[row.DictItemID][locale] = label
	}
	return result, nil
}

// LocaleLabelMapByItemID 按语言标识列出单个字典项的全部标签。
func (m *SysDictItemI18n) LocaleLabelMapByItemID(dictItemID uint) (map[string]string, error) {
	result := make(map[string]string)
	if dictItemID == 0 {
		return result, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var rows []SysDictItemI18n
	if err := db.Where("dict_item_id = ?", dictItemID).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		locale := strings.TrimSpace(row.Locale)
		label := strings.TrimSpace(row.Label)
		if locale == "" || label == "" {
			continue
		}
		result[locale] = label
	}
	return result, nil
}

// DeleteByItemIDs 删除指定字典项的所有语言标签。
func (m *SysDictItemI18n) DeleteByItemIDs(dictItemIDs []uint, tx ...*gorm.DB) error {
	if len(dictItemIDs) == 0 {
		return nil
	}
	if len(tx) > 0 && tx[0] != nil {
		m.SetDB(tx[0])
	}
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Where("dict_item_id IN ?", dictItemIDs).Delete(&SysDictItemI18n{}).Error
}

// listRowsByConfigIDs 查询指定系统配置在候选语言下的名称，并返回整理后的语言优先级。
func (m *SysConfigI18n) listRowsByConfigIDs(configIDs []uint, localePriority []string) ([]SysConfigI18n, []string, error) {
	priorities := normalizeLocalePriority(localePriority)
	if len(configIDs) == 0 || len(priorities) == 0 {
		return nil, priorities, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, priorities, err
	}
	var rows []SysConfigI18n
	if err := db.Where("config_id IN ? AND locale IN ?", configIDs, priorities).Find(&rows).Error; err != nil {
		return nil, priorities, err
	}
	return rows, priorities, nil
}

// listRowsByTypeIDs 查询指定字典类型在候选语言下的名称及整理后的语言优先级。
func (m *SysDictTypeI18n) listRowsByTypeIDs(typeIDs []uint, localePriority []string) ([]SysDictTypeI18n, []string, error) {
	priorities := normalizeLocalePriority(localePriority)
	if len(typeIDs) == 0 || len(priorities) == 0 {
		return nil, priorities, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, priorities, err
	}
	var rows []SysDictTypeI18n
	if err := db.Where("dict_type_id IN ? AND locale IN ?", typeIDs, priorities).Find(&rows).Error; err != nil {
		return nil, priorities, err
	}
	return rows, priorities, nil
}

// listRowsByItemIDs 查询指定字典项在候选语言下的标签及整理后的语言优先级。
func (m *SysDictItemI18n) listRowsByItemIDs(itemIDs []uint, localePriority []string) ([]SysDictItemI18n, []string, error) {
	priorities := normalizeLocalePriority(localePriority)
	if len(itemIDs) == 0 || len(priorities) == 0 {
		return nil, priorities, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, priorities, err
	}
	var rows []SysDictItemI18n
	if err := db.Where("dict_item_id IN ? AND locale IN ?", itemIDs, priorities).Find(&rows).Error; err != nil {
		return nil, priorities, err
	}
	return rows, priorities, nil
}

// normalizeLocalePriority 整理语言标识并按首次出现的顺序去重。
func normalizeLocalePriority(localePriority []string) []string {
	priorities := make([]string, 0, len(localePriority))
	seen := make(map[string]struct{}, len(localePriority))
	for _, locale := range localePriority {
		trimmedLocale := strings.TrimSpace(locale)
		if trimmedLocale == "" {
			continue
		}
		if _, ok := seen[trimmedLocale]; ok {
			continue
		}
		seen[trimmedLocale] = struct{}{}
		priorities = append(priorities, trimmedLocale)
	}
	return priorities
}

// pickLocalizedText 按语言优先级选取首个非空文案，没有命中时按语言标识排序回退。
func pickLocalizedText(localeText map[string]string, priorities []string) string {
	if len(localeText) == 0 {
		return ""
	}
	for _, locale := range priorities {
		if text := strings.TrimSpace(localeText[locale]); text != "" {
			return text
		}
	}

	keys := make([]string, 0, len(localeText))
	for key := range localeText {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if text := strings.TrimSpace(localeText[key]); text != "" {
			return text
		}
	}
	return ""
}
