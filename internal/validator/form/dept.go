package form

// deptPayload 创建和更新部门共用的名称、父节点和展示顺序。
type deptPayload struct {
	Name        string `form:"name" json:"name" label:"部门名称" binding:"required,max=60"`               // 部门名称
	Pid         uint   `form:"pid" json:"pid" label:"上级部门" binding:"omitempty"`                       // 上级部门 ID，0 表示顶级部门
	Description string `form:"description" json:"description" label:"描述" binding:"omitempty,max=255"` // 部门描述
	Sort        uint   `form:"sort" json:"sort" label:"排序" binding:"omitempty,max=2147483647"`        // 同级部门的展示顺序，数值越大越靠前
}

// CreateDept 新建部门时提交的组织属性。
type CreateDept struct {
	deptPayload // 要保存的部门名称、父级与展示属性
}

// NewCreateDeptForm 创建新增部门的请求表单。
func NewCreateDeptForm() *CreateDept {
	return &CreateDept{}
}

// UpdateDept 按部门 ID 更新组织属性的请求。
type UpdateDept struct {
	Id          uint `form:"id" json:"id" binding:"required"` // 部门 ID
	deptPayload      // 要保存的部门名称、父级与展示属性
}

// NewUpdateDeptForm 创建更新部门信息的请求表单。
func NewUpdateDeptForm() *UpdateDept {
	return &UpdateDept{}
}

// GetIDPointer 返回更新表单中部门 ID 的地址。
func (f *UpdateDept) GetIDPointer() *uint {
	return &f.Id
}

// ListDept 按名称或父部门筛选部门的请求。
type ListDept struct {
	Paginate        // 查询页码和每页条数
	Name     string `form:"name" json:"name" label:"部门名称" binding:"omitempty"` // 关键字
	Pid      *uint  `form:"pid" json:"pid" label:"上级部门" binding:"omitempty"`   // 按上级部门筛选，0 表示顶级部门，省略则不限
}

// NewDeptListQuery 创建部门列表查询表单。
func NewDeptListQuery() *ListDept {
	return &ListDept{}
}

// DeptBindRole 部门绑定角色表单
type DeptBindRole struct {
	DeptId  uint   `form:"dept_id" json:"dept_id" label:"部门 ID" binding:"required"`             // 调整直接角色绑定的目标部门 ID
	RoleIds []uint `form:"role_ids" json:"role_ids" label:"角色 ID" binding:"required,dive,gt=0"` // 必须提供直接绑定的角色 ID 列表，传 [] 可清空此部门的直接绑定
}

// NewDeptBindRole 部门绑定角色
func NewDeptBindRole() *DeptBindRole {
	return &DeptBindRole{}
}
