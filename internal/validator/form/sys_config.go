package form

// SysConfigList 按配置键、分组、类型和可见性等条件分页查询配置。
type SysConfigList struct {
	Paginate             // 查询页码和每页条数
	ListSort             // 列表排序字段与方向
	ConfigKey     string `form:"config_key" json:"config_key" binding:"omitempty,max=100"`           // 系统配置键
	ConfigName    string `form:"config_name" json:"config_name" binding:"omitempty,max=100"`         // 配置的展示名称
	GroupCode     string `form:"group_code" json:"group_code" binding:"omitempty,max=60"`            // 所属配置组的编码
	ValueType     uint8  `form:"value_type" json:"value_type" binding:"omitempty,oneof=1 2 3 4"`     // 配置值类型，1=字符串，2=数字，3=布尔值，4=JSON 数据
	Status        *uint8 `form:"status" json:"status" binding:"omitempty,oneof=0 1"`                 // 状态，0=禁用，1=启用
	IsVisible     *uint8 `form:"is_visible" json:"is_visible" binding:"omitempty,oneof=0 1"`         // 展示标记，0=隐藏，1=显示
	ManageTab     string `form:"manage_tab" json:"manage_tab" binding:"omitempty,max=60"`            // 管理端专属配置页签标识
	IncludeHidden *uint8 `form:"include_hidden" json:"include_hidden" binding:"omitempty,oneof=0 1"` // 配置查询范围，0=排除隐藏项，1=包含隐藏项
}

// SysConfigPayload 系统配置的键值、类型、多语言名称和展示属性。
type SysConfigPayload struct {
	ConfigKey      string            `form:"config_key" json:"config_key" label:"参数键名" binding:"required,max=100"`        // 系统配置键
	ConfigNameI18n map[string]string `form:"config_name_i18n" json:"config_name_i18n" label:"参数名称多语言" binding:"required"` // 以语言标签为键的配置名称译文，更新时只写入提交的语言
	ConfigValue    string            `form:"config_value" json:"config_value" label:"参数值" binding:"omitempty"`            // 按 value_type 解释的配置值文本
	ValueType      uint8             `form:"value_type" json:"value_type" label:"值类型" binding:"required,oneof=1 2 3 4"`   // 配置值类型，1=字符串，2=数字，3=布尔值，4=JSON 数据
	GroupCode      string            `form:"group_code" json:"group_code" label:"参数分组" binding:"omitempty,max=60"`        // 所属配置组的编码
	IsSensitive    *uint8            `form:"is_sensitive" json:"is_sensitive" label:"是否敏感" binding:"omitempty,oneof=0 1"` // 敏感值，0=普通，1=敏感
	IsVisible      *uint8            `form:"is_visible" json:"is_visible" label:"是否展示" binding:"omitempty,oneof=0 1"`     // 展示标记，0=隐藏，1=显示
	ManageTab      string            `form:"manage_tab" json:"manage_tab" label:"专属配置Tab" binding:"omitempty,max=60"`     // 管理端专属配置页签标识
	Status         *uint8            `form:"status" json:"status" label:"状态" binding:"omitempty,oneof=0 1"`               // 状态，0=禁用，1=启用
	Sort           uint              `form:"sort" json:"sort" label:"排序" binding:"omitempty,max=4294967295"`              // 系统参数列表的默认展示权重，数值越大越靠前
	Remark         string            `form:"remark" json:"remark" label:"备注" binding:"omitempty,max=255"`                 // 管理备注
}

// CreateSysConfig 创建系统配置项的请求。
type CreateSysConfig struct {
	SysConfigPayload // 系统参数的配置键、类型及多语言内容
}

// UpdateSysConfig 按配置 ID 编辑配置项的请求。
type UpdateSysConfig struct {
	Id               uint `form:"id" json:"id" label:"参数ID" binding:"required"` // 系统配置 ID
	SysConfigPayload      // 系统参数的配置键、类型及多语言内容
}

// SysConfigKeyQuery 使用配置键读取单个系统配置值的请求。
type SysConfigKeyQuery struct {
	ConfigKey string `form:"config_key" json:"config_key" label:"参数键名" binding:"required,max=100"` // 系统配置键
}

// NewSysConfigListQuery 创建系统配置列表的筛选参数。
func NewSysConfigListQuery() *SysConfigList {
	return &SysConfigList{}
}

// NewCreateSysConfigForm 创建新增系统配置项的请求表单。
func NewCreateSysConfigForm() *CreateSysConfig {
	return &CreateSysConfig{}
}

// NewUpdateSysConfigForm 创建更新系统配置项的请求表单。
func NewUpdateSysConfigForm() *UpdateSysConfig {
	return &UpdateSysConfig{}
}

// NewSysConfigKeyQuery 创建按配置键读取系统配置值的参数。
func NewSysConfigKeyQuery() *SysConfigKeyQuery {
	return &SysConfigKeyQuery{}
}
