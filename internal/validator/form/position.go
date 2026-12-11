package form

// PositionList 按关键词和启停状态分页查询岗位。
type PositionList struct {
	Paginate        // 查询页码和每页条数
	Keyword  string `form:"keyword" json:"keyword" binding:"omitempty,max=64"`  // 匹配岗位名称或编码的关键词
	Status   *uint8 `form:"status" json:"status" binding:"omitempty,oneof=0 1"` // 岗位启停筛选，0=停用，1=启用，省略则不限
}

// PositionOptions 按岗位名称或编码搜索可选岗位。
type PositionOptions struct {
	Keyword string `form:"keyword" json:"keyword" binding:"omitempty,max=64"` // 匹配可选岗位名称或编码的关键词
}

// CreatePosition 定义创建岗位需要的基本档案。
type CreatePosition struct {
	Code   string `form:"code" json:"code" binding:"required,max=60"`         // 岗位编码
	Name   string `form:"name" json:"name" binding:"required,max=60"`         // 岗位名称
	Status *uint8 `form:"status" json:"status" binding:"omitempty,oneof=0 1"` // 岗位启停状态，0=停用，1=启用。创建时省略则启用，更新时省略则保留
	Sort   uint   `form:"sort" json:"sort" binding:"max=16777215"`            // 岗位的展示顺序，数值越大越靠前
	Remark string `form:"remark" json:"remark" binding:"max=255"`             // 管理备注
}

// UpdatePosition 指定岗位并更新其档案。
type UpdatePosition struct {
	ID             uint `form:"id" json:"id" binding:"required"` // 岗位 ID
	CreatePosition      // 要更新的岗位编码、名称与启停状态
}

// PositionBindRole 使用提交的角色列表替换岗位的直接授权。
type PositionBindRole struct {
	PositionID uint   `form:"position_id" json:"position_id" binding:"required"`     // 岗位 ID
	RoleIDs    []uint `form:"role_ids" json:"role_ids" binding:"required,dive,gt=0"` // 岗位直接绑定的角色 ID，空列表清空绑定
}

// UserPositions 指定要查询任岗情况的管理员。
type UserPositions struct {
	UserID uint `form:"user_id" json:"user_id" binding:"required"` // 目标管理员 ID
}

// UserBindPosition 替换管理员在一个部门的任岗列表。
type UserBindPosition struct {
	UserPositions        // 指定被调整任岗的管理员
	DeptID        uint   `form:"dept_id" json:"dept_id" binding:"required"`                     // 所属部门 ID
	PositionIDs   []uint `form:"position_ids" json:"position_ids" binding:"required,dive,gt=0"` // 该部门的新岗位 ID 列表，空列表清空该部门任岗
}

// PositionDetail 查询岗位详情，可附带角色 ID 预览调整后的权限。
type PositionDetail struct {
	ID             uint   `form:"id" json:"id" binding:"required"`                                // 岗位 ID
	PreviewRoles   uint8  `form:"preview_roles" json:"preview_roles" binding:"omitempty,oneof=1"` // 权限预览开关，0=只查现有角色，1=额外预览指定角色（需超级管理员）
	RoleIDs        []uint `form:"role_ids" json:"role_ids" binding:"omitempty,dive,gt=0"`         // 待预览的角色 ID
	BracketRoleIDs []uint `form:"role_ids[]" json:"-" binding:"omitempty,dive,gt=0"`              // 通过 role_ids[] 提交的待预览角色 ID，与 role_ids 合并
}
