package resources

import (
	"fmt"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// SysDictTypeResources 系统字典类型响应结构。
type SysDictTypeResources struct {
	ID           uint              `json:"id"`                       // 字典类型 ID
	TypeCode     string            `json:"type_code"`                // 字典类型编码
	TypeName     string            `json:"type_name"`                // 字典类型名称
	TypeNameI18n map[string]string `json:"type_name_i18n,omitempty"` // 以语言标签为键的字典类型名称
	IsSystem     uint8             `json:"is_system"`                // 系统内置标记，0=自定义，1=系统内置
	Status       uint8             `json:"status"`                   // 状态，0=禁用，1=启用
	Sort         uint              `json:"sort"`                     // 字典列表的默认展示权重，数值越大越靠前
	Remark       string            `json:"remark"`                   // 管理备注
	CreatedAt    utils.FormatDate  `json:"created_at"`               // 记录创建时间
	UpdatedAt    utils.FormatDate  `json:"updated_at"`               // 记录最近更新时间
}

// SysDictItemResources 系统字典项响应结构。
type SysDictItemResources struct {
	ID        uint              `json:"id"`                   // 字典项 ID
	TypeCode  string            `json:"type_code"`            // 字典类型编码
	Label     string            `json:"label"`                // 字典项的显示名称
	LabelI18n map[string]string `json:"label_i18n,omitempty"` // 以语言标签为键的字典项译文
	Value     any               `json:"value"`                // 内置枚举为数字，HTTP 方法及自定义字典为文本
	Color     string            `json:"color"`                // 字典项在管理端的展示颜色
	TagType   string            `json:"tag_type"`             // 前端渲染字典项时使用的标签样式名
	IsDefault uint8             `json:"is_default"`           // 默认选项，0=否，1=是
	IsSystem  uint8             `json:"is_system"`            // 系统内置标记，0=自定义，1=系统内置
	Status    uint8             `json:"status"`               // 状态，0=禁用，1=启用
	Sort      uint              `json:"sort"`                 // 字典列表的默认展示权重，数值越大越靠前
	Remark    string            `json:"remark"`               // 管理备注
	CreatedAt utils.FormatDate  `json:"created_at"`           // 记录创建时间
	UpdatedAt utils.FormatDate  `json:"updated_at"`           // 记录最近更新时间
}

// SysDictOptionResources 前端下拉选项响应结构。
type SysDictOptionResources struct {
	Label     string `json:"label"`      // 字典项的显示名称
	Value     any    `json:"value"`      // 固定数字字典输出数字，自定义字典及 HTTP 方法输出字符串。
	Color     string `json:"color"`      // 字典项在管理端的展示颜色
	TagType   string `json:"tag_type"`   // 前端渲染字典项时使用的标签样式名
	IsDefault uint8  `json:"is_default"` // 默认选项，0=否，1=是
}

// SysDictTypeTransformer 将字典类型转换为带请求语言文案的响应。
type SysDictTypeTransformer struct {
	BaseResources[*model.SysDictType, *SysDictTypeResources] // 提供单条记录转换和分页集合转换
}

// SysDictItemTransformer 将字典项转换为带请求语言标签的响应。
type SysDictItemTransformer struct {
	BaseResources[*model.SysDictItem, *SysDictItemResources] // 提供单条记录转换和分页集合转换
}

// NewSysDictTypeTransformer 创建字典类型的资源转换器。
func NewSysDictTypeTransformer() SysDictTypeTransformer {
	return SysDictTypeTransformer{
		BaseResources: BaseResources[*model.SysDictType, *SysDictTypeResources]{
			NewResource: func() *SysDictTypeResources {
				return &SysDictTypeResources{}
			},
		},
	}
}

// NewSysDictItemTransformer 创建字典项的资源转换器。
func NewSysDictItemTransformer() SysDictItemTransformer {
	return SysDictItemTransformer{
		BaseResources: BaseResources[*model.SysDictItem, *SysDictItemResources]{
			NewResource: func() *SysDictItemResources {
				return &SysDictItemResources{}
			},
		},
	}
}

// SetCustomFields 将数据库两列互斥的字典值还原为接口的 value 字段。
func (r *SysDictItemResources) SetCustomFields(item *model.SysDictItem) {
	r.Value = item.ActualValue()
}

// ToSysDictOptions 将字典项转换为供选择器使用的选项列表。
func ToSysDictOptions(items []model.SysDictItem) ([]SysDictOptionResources, error) {
	options := make([]SysDictOptionResources, 0, len(items))
	for _, item := range items {
		value := item.ActualValue()
		if value == nil {
			return nil, fmt.Errorf("invalid value for dictionary %s item %d", item.TypeCode, item.ID)
		}
		options = append(options, SysDictOptionResources{
			Label:     item.Label,
			Value:     value,
			Color:     item.Color,
			TagType:   item.TagType,
			IsDefault: item.IsDefault,
		})
	}
	return options, nil
}
