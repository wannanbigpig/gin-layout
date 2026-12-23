package form

// RoleList 按角色编码、名称和启用状态分页筛选角色。
type RoleList struct {
	Paginate        // 查询页码和每页条数
	ListSort        // 列表排序字段与方向
	Status   *int8  `form:"status" json:"status"  binding:"omitempty,oneof=0 1"` // 状态，0=禁用，1=启用
	Name     string `form:"name" json:"name" binding:"omitempty"`                // 角色名称
	Code     string `form:"code" json:"code" binding:"omitempty,max=60"`         // 角色编码
}

// NewRoleListQuery 初始化查询参数
func NewRoleListQuery() *RoleList {
	return &RoleList{}
}

// RoleOptions 角色选择器查询：按名称/编码模糊搜索，供下拉选择器使用。
type RoleOptions struct {
	Keyword string `form:"keyword" json:"keyword" binding:"omitempty,max=64"` // 搜索角色名称或编码的关键词
}

// NewRoleOptionsQuery 创建按名称或编码检索角色选项的参数。
func NewRoleOptionsQuery() *RoleOptions {
	return &RoleOptions{}
}

// roleMutablePayload 角色基本资料、可访问菜单及可查看数据的范围。
type roleMutablePayload struct {
	Name        string `form:"name" json:"name" binding:"required,max=60"`                       // 角色名称
	Description string `form:"description" json:"description" binding:"omitempty,max=255"`       // 角色描述
	Status      uint8  `form:"status" json:"status"  binding:"omitempty,oneof=0 1"`              // 状态，0=禁用，1=启用
	Sort        uint   `form:"sort" json:"sort" binding:"omitempty,max=8388607"`                 // 角色列表的默认展示权重，数值越大越靠前
	MenuList    []uint `form:"menu_list" json:"menu_list" binding:"omitempty,dive,gt=0"`         // 角色直接授权的菜单节点 ID
	DataScope   uint8  `form:"data_scope" json:"data_scope" binding:"omitempty,oneof=1 2 3 4 5"` // 数据范围，1=全部，2=本部门及子部门，3=本部门，4=仅本人，5=自定义部门
	DeptIds     []uint `form:"dept_ids" json:"dept_ids" binding:"omitempty,dive,gt=0"`           // 自定义数据范围内的部门 ID，仅 data_scope=5 时使用
}

// CreateRole 使用指定角色编码创建角色的请求。
type CreateRole struct {
	Code               string `form:"code" json:"code" binding:"omitempty,max=60"` // 角色编码
	roleMutablePayload        // 要保存的角色名称、数据范围及展示属性
}

// NewCreateRoleForm 创建新增角色的请求表单。
func NewCreateRoleForm() *CreateRole {
	return &CreateRole{}
}

// UpdateRole 按 ID 修改角色资料与授权范围的请求。
type UpdateRole struct {
	Id                  uint    `form:"id" json:"id" binding:"required"`                                          // 角色 ID
	Code                *string `form:"code" json:"code" binding:"excluded_unless=ImmutableFieldGuard __never__"` // 角色编码
	ImmutableFieldGuard string  `form:"-" json:"-" binding:"-"`                                                   // 校验器内部占位，禁止客户端在更新时提交已有的角色编码
	roleMutablePayload          // 要保存的角色名称、数据范围及展示属性
}

// NewUpdateRoleForm 创建更新角色的请求表单。
func NewUpdateRoleForm() *UpdateRole {
	return &UpdateRole{}
}

// GetIDPointer 返回更新表单中角色 ID 的地址。
func (f *UpdateRole) GetIDPointer() *uint {
	return &f.Id
}
