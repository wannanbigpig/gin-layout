package resources

import (
	"github.com/samber/lo"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// RoleResources 表示角色详情和树节点的响应结构。
type RoleResources struct {
	ID          uint             `json:"id"`          // 角色 ID
	Code        string           `json:"code"`        // 角色编码
	IsSystem    uint8            `json:"is_system"`   // 系统内置标记，0=自定义，1=系统内置
	Name        string           `json:"name"`        // 角色名称
	Description string           `json:"description"` // 角色描述
	Sort        uint16           `json:"sort"`        // 角色列表的默认展示权重，数值越大越靠前
	Status      uint8            `json:"status"`      // 状态，0=禁用，1=启用
	StatusName  string           `json:"status_name"` // 状态名称
	DataScope   uint8            `json:"data_scope"`  // 数据范围，1=全部，2=本部门及子部门，3=本部门，4=仅本人，5=自定义部门
	DeptIds     []uint           `json:"dept_ids"`    // 自定义数据范围内的部门 ID，仅 data_scope=5 时使用
	MenuList    []uint           `json:"menu_list"`   // 角色直接授权的菜单节点 ID
	CreatedAt   utils.FormatDate `json:"created_at"`  // 记录创建时间
	UpdatedAt   utils.FormatDate `json:"updated_at"`  // 记录最近更新时间
}

// GetID 返回当前角色节点 ID。
func (r *RoleResources) GetID() uint {
	return r.ID
}

// SetCustomFields 填充角色资源的扩展字段。
func (r *RoleResources) SetCustomFields(data *model.Role) {
	r.MenuList = []uint{}
	r.DeptIds = []uint{}
	if data == nil {
		return
	}
	r.Code = data.Code
	r.IsSystem = data.IsSystem
	r.DataScope = data.DataScope
	// 设置映射字段
	r.StatusName = data.StatusMap()
	r.MenuList = lo.Map(data.MenuList, func(m model.RoleMenuMap, _ int) uint {
		return m.MenuId
	})
	r.DeptIds = lo.Map(data.DeptList, func(d model.RoleDataScopeDept, _ int) uint {
		return d.DeptId
	})
}

// RoleTransformer 负责角色资源转换。
type RoleTransformer struct {
	BaseResources[*model.Role, *RoleResources] // 提供单条记录转换和分页集合转换
}

// NewRoleTransformer 创建角色资源转换器。
func NewRoleTransformer() RoleTransformer {
	return RoleTransformer{
		BaseResources: BaseResources[*model.Role, *RoleResources]{
			NewResource: func() *RoleResources {
				return &RoleResources{}
			},
		},
	}
}

// RoleOptionResources 角色选择器选项，仅暴露下拉所需的最小字段。
type RoleOptionResources struct {
	ID   uint   `json:"id"`   // 角色 ID
	Name string `json:"name"` // 角色名称
	Code string `json:"code"` // 角色编码
}

// ToRoleOptions 将角色模型集合转换为选择器选项列表。
func ToRoleOptions(roles []*model.Role) []RoleOptionResources {
	options := make([]RoleOptionResources, 0, len(roles))
	for _, r := range roles {
		if r == nil {
			continue
		}
		options = append(options, RoleOptionResources{
			ID:   r.ID,
			Name: r.Name,
			Code: r.Code,
		})
	}
	return options
}
