package role

import (
	"errors"
	"sort"
	"strings"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// roleDiffRules 指定角色审计比较的基础信息、菜单授权和数据范围，并将范围编号转换为显示文案。
var roleDiffRules = []auditdiff.FieldRule{
	{Field: "id", Label: "角色ID"},
	{Field: "code", Label: "角色编码"},
	{Field: "name", Label: "角色名称"},
	{Field: "description", Label: "描述"},
	{
		Field: "status",
		Label: "状态",
		ValueLabels: map[string]string{
			"0": "禁用",
			"1": "启用",
		},
	},
	{Field: "sort", Label: "排序"},
	{Field: "menu_list", Label: "菜单ID列表"},
	{
		Field: "data_scope",
		Label: "数据范围",
		ValueLabels: map[string]string{
			"1": "全部数据",
			"2": "本部门及子级",
			"3": "本部门",
			"4": "仅本人",
			"5": "自定义部门",
		},
	},
	{Field: "dept_ids", Label: "自定义部门ID列表"},
}

// CreateWithAuditDiff 新增角色并返回精确 change_diff。
func (s *RoleService) CreateWithAuditDiff(params *form.CreateRole) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	payload := *params
	payload.Code = strings.TrimSpace(payload.Code)
	if payload.Code == "" {
		payload.Code = s.generateRoleCode()
	}
	if err := s.Create(&payload); err != nil {
		return "", err
	}
	after, err := s.snapshotRoleByCode(payload.Code)
	if err != nil {
		return auditdiff.Marshal(nil), nil
	}
	return buildRoleDiff(nil, after), nil
}

// UpdateWithAuditDiff 更新角色并返回精确 change_diff。
func (s *RoleService) UpdateWithAuditDiff(params *form.UpdateRole) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	if params.Code != nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	before, err := s.snapshotRoleByID(params.Id)
	if err != nil {
		return "", err
	}
	if err := s.Update(params); err != nil {
		return "", err
	}
	after, err := s.snapshotRoleByID(params.Id)
	if err != nil {
		return auditdiff.Marshal(nil), nil
	}
	return buildRoleDiff(before, after), nil
}

// DeleteWithAuditDiff 删除角色并返回精确 change_diff。
func (s *RoleService) DeleteWithAuditDiff(id uint) (string, error) {
	before, err := s.snapshotRoleByID(id)
	if err != nil {
		return "", err
	}
	if err := s.Delete(id); err != nil {
		return "", err
	}
	return buildRoleDiff(before, nil), nil
}

// snapshotRoleByCode 根据角色编码查找角色并取得审计快照。
func (s *RoleService) snapshotRoleByCode(code string) (map[string]any, error) {
	role := model.NewRole()
	if err := role.FindByCode(strings.TrimSpace(code)); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.RoleNotFound)
		}
		return nil, err
	}
	if role.ID == 0 {
		return nil, e.NewBusinessError(e.RoleNotFound)
	}
	return s.snapshotRoleByID(role.ID)
}

// snapshotRoleByID 按角色 ID 读取角色及其权限配置，构造审计快照。
func (s *RoleService) snapshotRoleByID(id uint) (map[string]any, error) {
	role := model.NewRole()
	if err := role.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.RoleNotFound)
		}
		return nil, err
	}
	if role.ID == 0 {
		return nil, e.NewBusinessError(e.RoleNotFound)
	}
	menuIDs, err := model.NewRoleMenuMap().MenuIdsByRoleIds([]uint{id})
	if err != nil {
		return nil, err
	}
	menuIDs, err = access.NewRoleMenuAssignmentService().NormalizeMenuIDs(menuIDs)
	if err != nil {
		return nil, err
	}
	sort.Slice(menuIDs, func(i, j int) bool {
		return menuIDs[i] < menuIDs[j]
	})
	deptIDs, err := model.NewRoleDataScopeDept().DeptIdsByRoleId(id)
	if err != nil {
		return nil, err
	}
	sort.Slice(deptIDs, func(i, j int) bool { return deptIDs[i] < deptIDs[j] })
	return map[string]any{
		"id":          role.ID,
		"code":        role.Code,
		"name":        role.Name,
		"description": role.Description,
		"status":      role.Status,
		"sort":        role.Sort,
		"menu_list":   menuIDs,
		"data_scope":  role.DataScope,
		"dept_ids":    deptIDs,
	}, nil
}

// buildRoleDiff 按角色审计规则比较前后快照并返回差异 JSON。
func buildRoleDiff(before, after map[string]any) string {
	items := auditdiff.BuildFieldDiff(before, after, roleDiffRules)
	return auditdiff.Marshal(items)
}
