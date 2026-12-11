package resources

// Position 返回岗位的基本档案。
type Position struct {
	ID     uint   `json:"id"`     // 岗位 ID
	Code   string `json:"code"`   // 岗位编码
	Name   string `json:"name"`   // 岗位名称
	Status uint8  `json:"status"` // 启用状态，0=停用，1=启用
	Sort   uint   `json:"sort"`   // 岗位的展示顺序，数值越大越靠前
	Remark string `json:"remark"` // 管理备注
}

// PositionRole 展示岗位相关角色的标识和状态。
type PositionRole struct {
	RoleOptionResources       // 角色选择器所需的 ID、名称及编码
	Status              uint8 `json:"status"` // 角色状态，0=停用，1=启用
}

// PositionMenu 展示角色权限预览中的菜单节点。
type PositionMenu struct {
	ID     uint   `json:"id"`     // 菜单 ID
	Code   string `json:"code"`   // 菜单编码
	Title  string `json:"title"`  // 权限菜单的显示标题
	Type   uint8  `json:"type"`   // 菜单节点类型，1=目录，2=菜单，3=按钮
	Status uint8  `json:"status"` // 菜单状态，0=停用，1=启用
}

// PositionScopeDepartment 展示角色自定义数据范围包含的部门。
type PositionScopeDepartment struct {
	ID   uint   `json:"id"`   // 自定义数据范围的部门 ID
	Name string `json:"name"` // 自定义数据范围的部门名称
}

// PositionRolePreview 返回角色能访问的菜单及其数据范围。
type PositionRolePreview struct {
	PositionRole                           // 预览角色的基本信息及启停状态
	DataScope    uint8                     `json:"data_scope"`           // 角色数据范围，1=全部，2=本部门及子部门，3=本部门，4=仅本人，5=自定义部门
	Menus        []PositionMenu            `json:"menus" gorm:"-"`       // 角色授权的菜单节点
	Departments  []PositionScopeDepartment `json:"departments" gorm:"-"` // 自定义数据范围所选的部门
}

// PositionDetail 在岗位档案中附上现有角色、任岗人数及可选的角色预览。
type PositionDetail struct {
	Position                                 // 岗位的编码、名称及启停状态
	RoleIDs           []uint                 `json:"role_ids"`                // 直接绑定角色的 ID 列表
	Roles             []PositionRolePreview  `json:"roles"`                   // 当前已绑定角色的权限预览
	PreviewRoles      *[]PositionRolePreview `json:"preview_roles,omitempty"` // 候选角色的权限预览，仅在请求预览时返回
	AssignedUserCount int64                  `json:"assigned_user_count"`     // 担任此岗位的管理员人数
}

// PositionOption 为选择或回显任岗提供岗位及其角色信息。
type PositionOption struct {
	ID       uint           `json:"id"`             // 岗位 ID
	Code     string         `json:"code"`           // 岗位编码
	Name     string         `json:"name"`           // 岗位名称
	Status   uint8          `json:"status"`         // 启用状态，0=停用，1=启用
	HasRoles bool           `json:"has_roles"`      // 岗位是否直接关联角色
	Roles    []PositionRole `json:"roles" gorm:"-"` // 岗位直接关联的角色
}

// DepartmentPositions 展示一个所属部门的岗位及操作者的分配权限。
type DepartmentPositions struct {
	CanAssignPositions     bool             `json:"can_assign_positions" gorm:"-"`      // 当前操作者是否可以调整该部门的普通岗位任职
	DepartmentRoles        []PositionRole   `json:"department_roles" gorm:"-"`          // 部门直接绑定的角色
	CanAssignRolePositions bool             `json:"can_assign_role_positions" gorm:"-"` // 当前操作者是否可以分配关联角色的岗位
	DeptID                 uint             `json:"dept_id"`                            // 此次任岗所属部门 ID
	DeptName               string           `json:"dept_name"`                          // 部门名称
	Positions              []PositionOption `json:"positions" gorm:"-"`                 // 管理员在该部门已有的岗位
}

// UserPositions 按部门返回管理员的岗位，同时列出管理员直接绑定的角色。
type UserPositions struct {
	DirectRoles            []PositionRole        `json:"direct_roles" gorm:"-"`     // 直接绑定到管理员的角色
	Departments            []DepartmentPositions `json:"departments"`               // 管理员各所属部门的岗位和分配权限
	CanAssignRolePositions bool                  `json:"can_assign_role_positions"` // 当前操作者是否可以分配关联角色的岗位
}
