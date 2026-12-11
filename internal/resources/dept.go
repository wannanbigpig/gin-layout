package resources

import (
	"github.com/samber/lo"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// DeptResources 表示部门树节点的响应结构。
type DeptResources struct {
	ID          uint             `json:"id"`                 // 部门 ID
	Code        string           `json:"code"`               // 部门编码
	IsSystem    uint8            `json:"is_system"`          // 系统内置标记，0=自定义，1=系统内置
	Pid         uint             `json:"pid"`                // 上级部门 ID，0 表示顶级部门
	Name        string           `json:"name"`               // 部门名称
	Description string           `json:"description"`        // 部门描述
	Level       uint8            `json:"level"`              // 部门树层级，顶级为 1
	Sort        uint16           `json:"sort"`               // 同级部门的展示顺序，数值越大越靠前
	ChildrenNum uint             `json:"children_num"`       // 直接子节点数量
	Children    []*DeptResources `json:"children,omitempty"` // 当前部门的直接子部门
	RoleList    []uint           `json:"role_list"`          // 此部门直接绑定的角色 ID 列表
	UserNumber  uint             `json:"user_number"`        // 部门关联的管理员数量
	CreatedAt   utils.FormatDate `json:"created_at"`         // 记录创建时间
	UpdatedAt   utils.FormatDate `json:"updated_at"`         // 记录最近更新时间
}

// SetChildren 设置部门节点的子节点。
func (r *DeptResources) SetChildren(children []*DeptResources) {
	r.Children = children
}

// GetID 返回当前部门节点 ID。
func (r *DeptResources) GetID() uint {
	return r.ID
}

// GetPID 返回当前部门节点父级 ID。
func (r *DeptResources) GetPID() uint {
	return r.Pid
}

// DeptTreeTransformer 负责把部门模型转换为树形响应结构。
type DeptTreeTransformer struct {
	TreeResource[*model.Department, *DeptResources] // 按部门 ID 和父级 ID 组装部门树
}

// SetCustomFields 填充部门资源的扩展字段。
func (r *DeptResources) SetCustomFields(data *model.Department) {
	r.RoleList = []uint{}
	if data == nil {
		return
	}
	r.Code = data.Code
	r.IsSystem = data.IsSystem
	if len(data.RoleList) > 0 {
		r.RoleList = lo.Map(data.RoleList, func(m model.DeptRoleMap, _ int) uint {
			return m.RoleId
		})
	}
}

// NewDeptTreeTransformer 创建部门树资源转换器。
func NewDeptTreeTransformer() DeptTreeTransformer {
	return DeptTreeTransformer{
		TreeResource: TreeResource[*model.Department, *DeptResources]{
			NewResource: func() *DeptResources {
				return &DeptResources{}
			},
		},
	}
}
