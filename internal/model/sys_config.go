package model

import (
	"gorm.io/gorm"
)

const (
	SysConfigValueTypeString uint8 = 1 // 字符串
	SysConfigValueTypeNumber uint8 = 2 // 数字
	SysConfigValueTypeBool   uint8 = 3 // 布尔值
	SysConfigValueTypeJSON   uint8 = 4 // JSON 数据
)

// SysConfig 系统参数表。
type SysConfig struct {
	ContainsDeleteBaseModel                   // 记录主键、时间戳和软删除标记
	ConfigKey               string            `json:"config_key" gorm:"column:config_key;type:varchar(100);not null;default:'';comment:参数键名"`          // 参数键名
	ConfigName              string            `json:"config_name" gorm:"-:all"`                                                                        // 按语言优先级选取的参数名称
	ConfigNameI18n          map[string]string `json:"config_name_i18n" gorm:"-:all"`                                                                   // 按语言编码索引的完整参数名称
	ConfigValue             string            `json:"config_value" gorm:"column:config_value;type:text;comment:参数值"`                                   // 序列化后的参数值，读取时按 ValueType 解释
	ValueType               uint8             `json:"value_type" gorm:"column:value_type;type:tinyint unsigned;not null;default:1;comment:值类型"`        // 参数值类型，1=字符串，2=数字，3=布尔值，4=JSON 数据
	GroupCode               string            `json:"group_code" gorm:"column:group_code;type:varchar(60);not null;default:'default';comment:参数分组"`    // 参数分组
	IsSystem                uint8             `json:"is_system" gorm:"column:is_system;type:tinyint unsigned;not null;default:0;comment:是否系统内置"`       // 来源，0=自定义，1=系统内置
	IsSensitive             uint8             `json:"is_sensitive" gorm:"column:is_sensitive;type:tinyint unsigned;not null;default:0;comment:是否敏感配置"` // 敏感配置标志，0=否，1=是
	IsVisible               uint8             `json:"is_visible" gorm:"column:is_visible;type:tinyint unsigned;not null;default:1;comment:是否在系统参数页展示"` // 是否在系统参数页展示，0=否，1=是
	ManageTab               string            `json:"manage_tab" gorm:"column:manage_tab;type:varchar(60);not null;default:'';comment:专属配置Tab"`        // 独立配置页的页签标识，内置参数有此值时由专属页面管理
	Status                  uint8             `json:"status" gorm:"column:status;type:tinyint unsigned;not null;default:1;comment:状态"`                 // 状态，0=禁用，1=启用
	Sort                    uint              `json:"sort" gorm:"column:sort;type:int unsigned;not null;default:0;comment:排序"`                         // 系统参数列表的默认展示权重，数值越大越靠前
	Remark                  string            `json:"remark" gorm:"column:remark;type:varchar(255);not null;default:'';comment:备注"`                    // 管理员填写的参数备注
}

// NewSysConfig 创建系统配置模型，并将通用模型方法绑定到该实例。
func NewSysConfig() *SysConfig {
	return BindModel(&SysConfig{})
}

// TableName 指定系统配置对应的数据库表名。
func (m *SysConfig) TableName() string {
	return "sys_config"
}

// IsProtected 判断参数是否为系统内置保护项。
func (m *SysConfig) IsProtected() bool {
	return m != nil && m.IsSystem == 1
}

// NormalizeValueType 归一化参数值类型。
func NormalizeValueType(valueType uint8) uint8 {
	if valueType == 0 {
		return SysConfigValueTypeString
	}
	return valueType
}

// FindByKey 根据参数键查询未删除参数。
func (m *SysConfig) FindByKey(key string) error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Where("config_key = ? AND deleted_at = 0", key).First(m).Error
}

// ExistsByKeyExcludeID 检查参数键是否已被其他记录占用。
func (m *SysConfig) ExistsByKeyExcludeID(key string, excludeID uint) (bool, error) {
	db, err := m.GetDB()
	if err != nil {
		return false, err
	}
	var count int64
	query := db.Model(m).Where("config_key = ? AND deleted_at = 0", key)
	if excludeID > 0 {
		query = query.Where("id <> ?", excludeID)
	}
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// EnabledConfigs 查询所有启用参数，用于刷新缓存。
func (m *SysConfig) EnabledConfigs(tx ...*gorm.DB) ([]SysConfig, error) {
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	if len(tx) > 0 && tx[0] != nil {
		db = tx[0]
	}
	var configs []SysConfig
	err = db.Where("status = 1 AND deleted_at = 0").Order("sort desc, id desc").Find(&configs).Error
	return configs, err
}
