package model

// Position 是可在多个部门使用的岗位档案。
type Position struct {
	ContainsDeleteBaseModel        // 记录主键、时间戳和软删除标记
	Code                    string `json:"code" gorm:"type:varchar(60);not null"` // 岗位编码
	Name                    string `json:"name" gorm:"type:varchar(60);not null"` // 岗位名称
	Status                  uint8  `json:"status" gorm:"not null"`                // 0=停用，1=启用
	Sort                    uint   `json:"sort"`                                  // 岗位的展示顺序，数值越大越靠前
	Remark                  string `json:"remark" gorm:"type:varchar(255)"`       // 管理备注
}

// NewPosition 创建并绑定岗位模型。
func NewPosition() *Position { return BindModel(&Position{}) }

// TableName 返回岗位的数据库表名。
func (*Position) TableName() string { return "position" }

// PositionRoleMap 保存岗位直接关联的角色。
type PositionRoleMap struct {
	BaseModel       // 记录主键、创建及更新时间
	PositionID uint `gorm:"column:position_id"` // 直接关联此角色的岗位 ID
	RoleID     uint `gorm:"column:role_id"`     // 直接绑定的角色 ID
}

// NewPositionRoleMap 创建并绑定岗位角色关系模型。
func NewPositionRoleMap() *PositionRoleMap { return BindModel(&PositionRoleMap{}) }

// TableName 返回岗位角色关系的数据库表名。
func (*PositionRoleMap) TableName() string { return "position_role_map" }

// AdminUserPositionMap 将任岗限定在用户实际所属的部门。
type AdminUserPositionMap struct {
	BaseModel       // 记录主键、创建及更新时间
	UID        uint `gorm:"column:uid"`         // 管理员 ID
	DeptID     uint `gorm:"column:dept_id"`     // 所属部门 ID
	PositionID uint `gorm:"column:position_id"` // 岗位 ID
}

// NewAdminUserPositionMap 创建并绑定管理员部门任岗关系模型。
func NewAdminUserPositionMap() *AdminUserPositionMap { return BindModel(&AdminUserPositionMap{}) }

// TableName 返回管理员部门任岗关系的数据库表名。
func (*AdminUserPositionMap) TableName() string { return "admin_user_position_map" }
