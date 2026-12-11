package form

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// SysDictTypeList 按字典类型编码、显示名及状态分页筛选。
type SysDictTypeList struct {
	Paginate        // 查询页码和每页条数
	ListSort        // 列表排序字段与方向
	TypeCode string `form:"type_code" json:"type_code" binding:"omitempty,max=100"` // 字典类型编码
	TypeName string `form:"type_name" json:"type_name" binding:"omitempty,max=100"` // 字典类型名称
	Status   *uint8 `form:"status" json:"status" binding:"omitempty,oneof=0 1"`     // 状态，0=禁用，1=启用
}

// SysDictTypePayload 创建和编辑字典类型时共用的名称、状态和排序。
type SysDictTypePayload struct {
	TypeNameI18n map[string]string `form:"type_name_i18n" json:"type_name_i18n" label:"字典类型名称多语言" binding:"required"` // 以语言标签为键的字典类型名称，更新时只写入提交的语言
	Status       *uint8            `form:"status" json:"status" label:"状态" binding:"omitempty,oneof=0 1"`             // 状态，0=禁用，1=启用
	Sort         uint              `form:"sort" json:"sort" label:"排序" binding:"omitempty"`                           // 字典列表的默认展示权重，数值越大越靠前
	Remark       string            `form:"remark" json:"remark" label:"备注" binding:"omitempty,max=255"`               // 管理备注
}

// CreateSysDictType 使用类型编码新建字典类型的请求。
type CreateSysDictType struct {
	TypeCode           string `form:"type_code" json:"type_code" label:"字典类型编码" binding:"required,max=100"` // 字典类型编码
	SysDictTypePayload        // 字典类型的译文、启停状态及顺序
}

// UpdateSysDictType 按 ID 修改字典类型的展示和状态属性。
type UpdateSysDictType struct {
	Id                  uint    `form:"id" json:"id" label:"字典类型ID" binding:"required"`                                                    // 字典类型 ID
	TypeCode            *string `form:"type_code" json:"type_code" label:"字典类型编码" binding:"excluded_unless=ImmutableFieldGuard __never__"` // 字典类型编码
	ImmutableFieldGuard string  `form:"-" json:"-" binding:"-"`                                                                            // 校验器内部占位，禁止客户端在更新时提交已有字典类型的编码
	SysDictTypePayload          // 字典类型的译文、启停状态及顺序
}

// SysDictItemList 按类型、标签、值及状态分页筛选字典项。
type SysDictItemList struct {
	Paginate        // 查询页码和每页条数
	ListSort        // 列表排序字段与方向
	TypeCode string `form:"type_code" json:"type_code" label:"字典类型编码" binding:"required,max=100"` // 字典类型编码
	Label    string `form:"label" json:"label" binding:"omitempty,max=100"`                       // 字典项的显示名称
	Value    string `form:"value" json:"value" binding:"omitempty,max=100"`                       // 按字典项的实际值筛选
	Status   *uint8 `form:"status" json:"status" binding:"omitempty,oneof=0 1"`                   // 状态，0=禁用，1=启用
}

// DictItemValue 保留 JSON 数字与字符串的区别；普通表单在确定字典类型后解析。
type DictItemValue struct {
	raw      json.RawMessage // JSON 请求中原样保留的字典值，供按字典类型解析
	formText *string         // 表单提交的字典值文本，nil 表示未从表单取值
}

// UnmarshalJSON 暂存字典项值，和同一请求中的 type_code 一起校验。
func (v *DictItemValue) UnmarshalJSON(data []byte) error {
	v.formText = nil
	return v.raw.UnmarshalJSON(data)
}

// UnmarshalParam 接收没有 JSON 类型信息的表单值。
func (v *DictItemValue) UnmarshalParam(value string) error {
	v.formText = &value
	return nil
}

// Columns 按所属字典的值类型生成互斥的文本列和数字列，保留数字零及文本前导零。
func (v *DictItemValue) Columns(numeric bool) (text *string, number *uint8) {
	if v == nil {
		return nil, nil
	}
	// 同一请求的 type_code 决定字典值的存储列。表单值只有文本，在此按目标类型转换。
	if numeric {
		raw := v.raw
		if v.formText != nil {
			raw = []byte(strings.TrimSpace(*v.formText))
		}
		if err := json.Unmarshal(raw, &number); err != nil {
			return nil, nil
		}
		return nil, number
	}
	text = v.formText
	if text == nil && json.Unmarshal(v.raw, &text) != nil {
		return nil, nil
	}
	if text == nil || utf8.RuneCountInString(*text) > 100 {
		return nil, nil
	}
	value := strings.TrimSpace(*text)
	if value == "" {
		return nil, nil
	}
	return &value, nil
}

// SysDictItemPayload 字典项的类型归属、实际值、多语言标签及展示属性。
type SysDictItemPayload struct {
	TypeCode  string            `form:"type_code" json:"type_code" label:"字典类型编码" binding:"required,max=100"`    // 字典类型编码
	LabelI18n map[string]string `form:"label_i18n" json:"label_i18n" label:"字典标签多语言" binding:"required"`         // 以语言标签为键的字典项译文，更新时只写入提交的语言
	Value     *DictItemValue    `form:"value" json:"value" label:"字典值" binding:"required"`                       // 内置枚举提交 JSON 整数，HTTP 方法及自定义字典提交文本
	Color     string            `form:"color" json:"color" label:"展示颜色" binding:"omitempty,max=30"`              // 字典项在管理端的展示颜色
	TagType   string            `form:"tag_type" json:"tag_type" label:"标签类型" binding:"omitempty,max=30"`        // 前端渲染字典项时使用的标签样式名
	IsDefault *uint8            `form:"is_default" json:"is_default" label:"是否默认" binding:"omitempty,oneof=0 1"` // 默认选项，0=否，1=是
	Status    *uint8            `form:"status" json:"status" label:"状态" binding:"omitempty,oneof=0 1"`           // 状态，0=禁用，1=启用
	Sort      uint              `form:"sort" json:"sort" label:"排序" binding:"omitempty"`                         // 字典列表的默认展示权重，数值越大越靠前
	Remark    string            `form:"remark" json:"remark" label:"备注" binding:"omitempty,max=255"`             // 管理备注
}

// CreateSysDictItem 向指定字典类型添加选项的请求。
type CreateSysDictItem struct {
	SysDictItemPayload // 字典项的值、译文和展示属性
}

// UpdateSysDictItem 按 ID 修改字典选项的请求。
type UpdateSysDictItem struct {
	Id                 uint `form:"id" json:"id" label:"字典项ID" binding:"required"` // 字典项 ID
	SysDictItemPayload      // 字典项的值、译文和展示属性
}

// SysDictOptionsQuery 使用字典类型编码获取可选项的请求。
type SysDictOptionsQuery struct {
	TypeCode string `form:"type_code" json:"type_code" label:"字典类型编码" binding:"required,max=100"` // 字典类型编码
}

// NewSysDictTypeListQuery 创建字典类型列表的筛选参数。
func NewSysDictTypeListQuery() *SysDictTypeList {
	return &SysDictTypeList{}
}

// NewCreateSysDictTypeForm 创建新增字典类型的表单。
func NewCreateSysDictTypeForm() *CreateSysDictType {
	return &CreateSysDictType{}
}

// NewUpdateSysDictTypeForm 创建更新字典类型的表单。
func NewUpdateSysDictTypeForm() *UpdateSysDictType {
	return &UpdateSysDictType{}
}

// NewSysDictItemListQuery 创建字典项列表的筛选参数。
func NewSysDictItemListQuery() *SysDictItemList {
	return &SysDictItemList{}
}

// NewCreateSysDictItemForm 创建新增字典项的表单。
func NewCreateSysDictItemForm() *CreateSysDictItem {
	return &CreateSysDictItem{}
}

// NewUpdateSysDictItemForm 创建更新字典项的表单。
func NewUpdateSysDictItemForm() *UpdateSysDictItem {
	return &UpdateSysDictItem{}
}

// NewSysDictOptionsQuery 创建按字典类型查询可选项的参数。
func NewSysDictOptionsQuery() *SysDictOptionsQuery {
	return &SysDictOptionsQuery{}
}
