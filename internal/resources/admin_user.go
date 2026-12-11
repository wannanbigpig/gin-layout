package resources

import (
	"github.com/samber/lo"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// AdminUserResources 是后台管理员用户的响应资源结构体
// 用于对外暴露字段，避免直接返回数据库模型结构体
// 可配合脱敏规则处理敏感信息
type AdminUserResources struct {
	ID                     uint             `json:"id"`                                  // 管理员ID
	Nickname               string           `json:"nickname"`                            // 昵称
	Username               string           `json:"username"`                            // 用户名
	IsSuperAdmin           uint8            `json:"is_super_admin"`                      // 管理员身份，0=普通管理员，1=超级管理员
	IsSuperAdminName       string           `json:"is_super_admin_name"`                 // 是否为超级管理员名称
	PhoneNumber            string           `json:"phone_number"`                        // 手机号（可脱敏）
	CountryCode            string           `json:"country_code"`                        // 国家区号
	Email                  string           `json:"email"`                               // 邮箱（可脱敏）
	Avatar                 string           `json:"avatar"`                              // 头像链接
	CreatedAt              utils.FormatDate `json:"created_at"`                          // 创建时间
	UpdatedAt              utils.FormatDate `json:"updated_at"`                          // 更新时间
	Status                 uint8            `json:"status"`                              // 状态，0=禁用，1=启用
	StatusName             string           `json:"status_name"`                         // 状态名称
	LastIp                 string           `json:"last_ip"`                             // 上次登录 IP
	LastLogin              utils.FormatDate `json:"last_login"`                          // 上次登录时间
	DeptId                 uint             `json:"dept_id"`                             // 默认部门ID（第一个部门）
	Departments            []department     `json:"departments"`                         // 部门信息
	RoleList               []uint           `json:"role_list"`                           // 直接角色，供授权表单回填
	EffectiveRoleIDs       []uint           `json:"effective_role_ids,omitempty"`        // 当前登录用户的启用角色，含部门与岗位来源
	CanBindDepartmentRoles *bool            `json:"can_bind_department_roles,omitempty"` // 当前用户是否可为部门绑定角色
	CanBindDirectRoles     *bool            `json:"can_bind_direct_roles,omitempty"`     // 当前用户是否可直接为管理员绑定角色
}

// AdminUserListItem 附加当前操作者可查看的部门任岗。
type AdminUserListItem struct {
	*AdminUserResources                        // 管理员身份、联系方式及直接角色
	Positions           []AdminPositionSummary `json:"positions"` // 当前操作者可见的管理员任岗
}

// AdminPositionSummary 展示管理员在指定部门担任的岗位及其启用状态。
type AdminPositionSummary struct {
	DeptID       uint   `json:"dept_id"`       // 所属部门 ID
	DeptName     string `json:"dept_name"`     // 部门名称
	PositionID   uint   `json:"position_id"`   // 岗位 ID
	PositionName string `json:"position_name"` // 岗位名称
	Status       uint8  `json:"status"`        // 所任岗位的状态，0=停用，1=启用
}

// AdminUserTransformer 是 AdminUser 的资源转换器，实现 Resources 接口
// 内部嵌入 BaseResources 实现结构复用
type AdminUserTransformer struct {
	BaseResources[*model.AdminUser, *AdminUserResources] // 提供单条记录转换和分页集合转换
}

// SetCustomFields 填充管理员资源的映射字段和关联字段。
func (r *AdminUserResources) SetCustomFields(data *model.AdminUser) {
	// 初始化 RoleList 和 Departments 为空切片，确保字段总是存在
	r.RoleList = []uint{}
	r.Departments = []department{}
	if data == nil {
		return
	}
	// 设置映射字段
	r.IsSuperAdminName = data.IsSuperAdminMap()
	r.StatusName = data.StatusMap()
	// 头像URL原样返回
	r.Avatar = data.Avatar
	// 如果 RoleList 有数据，则提取 RoleId
	if len(data.RoleList) > 0 {
		r.RoleList = lo.Map(data.RoleList, func(m model.AdminUserRoleMap, _ int) uint {
			return m.RoleId
		})
	}
	// 如果 Department 有数据，则转换为 department 结构，并设置默认部门 ID
	if len(data.Department) > 0 {
		r.Departments = lo.Map(data.Department, func(d model.Department, _ int) department {
			return department{
				ID:   d.ID,
				Name: d.Name,
				Pid:  d.Pid,
			}
		})
		// 默认部门取第一个部门
		r.DeptId = data.Department[0].ID
	}
}

// NewAdminUserTransformer 返回 AdminUserTransformer 实例，绑定资源创建函数
func NewAdminUserTransformer() AdminUserTransformer {
	return AdminUserTransformer{
		BaseResources: BaseResources[*model.AdminUser, *AdminUserResources]{
			NewResource: func() *AdminUserResources {
				return &AdminUserResources{}
			},
		},
	}
}

// ToCollection 覆盖默认实现，支持手机号、邮箱等字段的自定义脱敏逻辑
// 若无特殊处理需求，可不实现该方法，默认继承 BaseResources 的逻辑
func (tr AdminUserTransformer) ToCollection(page, perPage int, total int64, data []*model.AdminUser) *Collection {
	return tr.ToCollectionWithPositions(page, perPage, total, data, nil)
}

// ToCollectionWithPositions 保留管理员列表的脱敏和部门字段约定，按需附加可见任岗。
func (AdminUserTransformer) ToCollectionWithPositions(page, perPage int, total int64, data []*model.AdminUser, positions map[uint][]AdminPositionSummary) *Collection {
	response := make([]any, 0, len(data))
	phoneRule := utils.NewPhoneRule() // 手机号脱敏规则
	emailRule := utils.NewEmailRule() // 邮箱脱敏规则

	for _, v := range data {
		deptSlice := make([]department, 0, len(v.Department))
		for _, d := range v.Department {
			deptSlice = append(deptSlice, department{
				ID:   d.ID,
				Name: d.Name,
				Pid:  d.Pid,
			})
		}

		row := &AdminUserResources{
			ID:               v.ID,
			Nickname:         v.Nickname,
			Username:         v.Username,
			IsSuperAdmin:     v.IsSuperAdmin,
			IsSuperAdminName: v.IsSuperAdminMap(),
			PhoneNumber:      phoneRule.Apply(v.PhoneNumber),
			CountryCode:      v.CountryCode,
			Email:            emailRule.Apply(v.Email),
			Avatar:           v.Avatar,
			Status:           v.Status,
			StatusName:       v.StatusMap(),
			LastIp:           v.LastIp,
			LastLogin:        v.LastLogin,
			CreatedAt:        v.CreatedAt,
			UpdatedAt:        v.UpdatedAt,
			Departments:      deptSlice,
			RoleList:         []uint{},
		}
		if positions == nil {
			response = append(response, row)
		} else {
			response = append(response, AdminUserListItem{AdminUserResources: row, Positions: positions[v.ID]})
		}
	}

	return NewCollection().SetPaginate(page, perPage, total).ToCollection(response)
}

// AdminUserOptionResources 管理员选择器选项，仅暴露下拉所需的最小字段。
type AdminUserOptionResources struct {
	ID       uint   `json:"id"`       // 管理员 ID
	Username string `json:"username"` // 管理员登录账号
	Nickname string `json:"nickname"` // 管理员昵称
}

// ToAdminUserOptions 将管理员模型集合转换为选择器选项列表。
func ToAdminUserOptions(users []*model.AdminUser) []AdminUserOptionResources {
	options := make([]AdminUserOptionResources, 0, len(users))
	for _, u := range users {
		if u == nil {
			continue
		}
		options = append(options, AdminUserOptionResources{
			ID:       u.ID,
			Username: u.Username,
			Nickname: u.Nickname,
		})
	}
	return options
}
