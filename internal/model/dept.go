package model

import (
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
)

// Department 部门表
type Department struct {
	ContainsDeleteBaseModel               // 记录主键、时间戳和软删除标记
	Code                    string        `json:"code" gorm:"column:code;type:varchar(60);not null;default:'';comment:部门业务编码"`                 // 部门业务编码
	IsSystem                uint8         `json:"is_system" gorm:"column:is_system;type:tinyint unsigned;not null;default:0;comment:是否系统保留对象"` // 系统保留标志，0=普通记录，1=系统保留记录
	Pid                     uint          `json:"pid" gorm:"column:pid;type:int unsigned;not null;default:0;comment:上级id"`                     // 父部门 ID，0=顶级部门
	Pids                    string        `json:"pids" gorm:"column:pids;type:varchar(255);not null;default:'';comment:所有上级id"`                // 从顶级到上级部门的 ID 序列，以逗号分隔，顶级部门记为 0
	Name                    string        `json:"name" gorm:"column:name;type:varchar(60);not null;default:'';comment:部门名称"`                   // 部门名称
	Description             string        `json:"description" gorm:"column:description;type:varchar(255);not null;default:'';comment:描述"`      // 部门职能说明
	Level                   uint8         `json:"level" gorm:"column:level;type:tinyint unsigned;not null;default:1;comment:层级"`               // 部门在组织树中的层级，顶级部门为 1
	Sort                    uint          `json:"sort" gorm:"column:sort;type:int;size:32;not null;default:0;comment:排序"`                      // 同级部门的展示顺序，数值越大越靠前
	ChildrenNum             uint          `json:"children_num" gorm:"column:children_num;type:int unsigned;not null;default:0;comment:子集数量"`   // 直属子节点数量
	UserNumber              uint          `json:"user_number" gorm:"column:user_number;type:int unsigned;not null;default:0;comment:用户数量"`     // 直接归属该部门的管理员人数
	RoleList                []DeptRoleMap `json:"role_list" gorm:"foreignKey:dept_id;references:id"`                                           // 部门直接绑定的角色关系
}

// NewDepartment 创建部门模型，并将通用模型方法绑定到该实例。
func NewDepartment() *Department {
	return BindModel(&Department{})
}

// TableName 获取表名
func (m *Department) TableName() string {
	return "department"
}

// IsSystemDepartment 判断该部门是否标记为系统内置部门。
func (m *Department) IsSystemDepartment() bool {
	return m.IsSystem == global.Yes
}

// FindByCode 根据 code 查找未删除的部门，结果写入自身。
func (m *Department) FindByCode(code string) error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Where("code = ? AND deleted_at = 0", code).First(m).Error
}

// UpdateUserNumberByIds 批量更新指定部门的用户数量。
func (m *Department) UpdateUserNumberByIds(deptIds []uint, updateExpr string) error {
	if len(deptIds) == 0 {
		return nil
	}
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Model(m).
		Where("id IN (?)", deptIds).
		Update("user_number", gorm.Expr(updateExpr)).Error
}

// UpdateChildrenPidsByParent 批量更新指定父节点下所有子部门的 pids 和 level。
func (m *Department) UpdateChildrenPidsByParent(parentID uint, updateExpr string, levelDelta int) error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	// 移部门时按完整祖先 ID 匹配所有后代，同时调整整条分支的路径和层级。
	return db.Model(m).
		Where("FIND_IN_SET(?,pids)", parentID).
		Updates(map[string]interface{}{
			"pids":  gorm.Expr(updateExpr),
			"level": gorm.Expr("level + ?", levelDelta),
		}).Error
}
