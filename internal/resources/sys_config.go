package resources

import (
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// SysConfigResources 系统参数响应结构。
type SysConfigResources struct {
	ID             uint              `json:"id"`                         // 系统配置 ID
	ConfigKey      string            `json:"config_key"`                 // 系统配置键
	ConfigName     string            `json:"config_name"`                // 配置的展示名称
	ConfigNameI18n map[string]string `json:"config_name_i18n,omitempty"` // 以语言标签为键的配置名称译文
	ConfigValue    string            `json:"config_value"`               // 按 value_type 解释的配置值文本
	ValueType      uint8             `json:"value_type"`                 // 配置值类型，1=字符串，2=数字，3=布尔值，4=JSON 数据
	GroupCode      string            `json:"group_code"`                 // 所属配置组的编码
	IsSystem       uint8             `json:"is_system"`                  // 系统内置标记，0=自定义，1=系统内置
	IsSensitive    uint8             `json:"is_sensitive"`               // 敏感值，0=普通，1=敏感
	IsVisible      uint8             `json:"is_visible"`                 // 展示标记，0=隐藏，1=显示
	ManageTab      string            `json:"manage_tab"`                 // 管理端专属配置页签标识
	Status         uint8             `json:"status"`                     // 状态，0=禁用，1=启用
	Sort           uint              `json:"sort"`                       // 系统参数列表的默认展示权重，数值越大越靠前
	Remark         string            `json:"remark"`                     // 管理备注
	CreatedAt      utils.FormatDate  `json:"created_at"`                 // 记录创建时间
	UpdatedAt      utils.FormatDate  `json:"updated_at"`                 // 记录最近更新时间
}

// SysConfigTransformer 负责系统参数资源转换。
type SysConfigTransformer struct {
	BaseResources[*model.SysConfig, *SysConfigResources] // 提供单条记录转换和分页集合转换
}

// NewSysConfigTransformer 创建系统配置项的资源转换器。
func NewSysConfigTransformer() SysConfigTransformer {
	return SysConfigTransformer{
		BaseResources: BaseResources[*model.SysConfig, *SysConfigResources]{
			NewResource: func() *SysConfigResources {
				return &SysConfigResources{}
			},
		},
	}
}
