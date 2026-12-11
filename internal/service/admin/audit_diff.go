package admin

import (
	"errors"
	"sort"
	"strings"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// adminUserDiffRules 指定管理员变更审计比较的账号、部门和角色字段，密码仅记录是否变更。
var adminUserDiffRules = []auditdiff.FieldRule{
	{Field: "id", Label: "用户ID"},
	{Field: "username", Label: "用户名"},
	{Field: "nickname", Label: "昵称"},
	{Field: "phone_number", Label: "手机号"},
	{Field: "country_code", Label: "国家区号"},
	{Field: "email", Label: "邮箱"},
	{Field: "avatar", Label: "头像"},
	{
		Field: "password_changed",
		Label: "密码变更",
		ValueLabels: map[string]string{
			"false": "否",
			"true":  "是",
		},
	},
	{
		Field: "status",
		Label: "状态",
		ValueLabels: map[string]string{
			"0": "禁用",
			"1": "启用",
		},
	},
	{
		Field: "is_super_admin",
		Label: "超级管理员",
		ValueLabels: map[string]string{
			"0": "否",
			"1": "是",
		},
	},
	{Field: "dept_ids", Label: "部门ID列表"},
	{Field: "role_ids", Label: "角色ID列表"},
}

// adminUserRoleBindingDiffRules 指定直接绑定角色的审计字段，以管理员 ID 和角色 ID 列表记录授权变更。
var adminUserRoleBindingDiffRules = []auditdiff.FieldRule{
	{Field: "user_id", Label: "用户ID"},
	{Field: "role_ids", Label: "角色ID列表"},
}

// CreateWithAuditDiff 新增管理员并返回精确 change_diff。
func (s *AdminUserService) CreateWithAuditDiff(params *form.CreateAdminUser) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	if err := s.Create(params); err != nil {
		return "", err
	}
	username := ""
	if params.Username != nil {
		username = strings.TrimSpace(*params.Username)
	}
	if username == "" {
		return auditdiff.Marshal(nil), nil
	}
	after, err := s.snapshotAdminUserByUsername(username)
	if err != nil {
		return auditdiff.Marshal(nil), nil
	}
	after["password_changed"] = true
	return buildAdminUserDiff(nil, after), nil
}

// UpdateWithAuditDiff 更新管理员并返回精确 change_diff。
func (s *AdminUserService) UpdateWithAuditDiff(params *form.UpdateAdminUser) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	before, err := s.snapshotAdminUserByID(params.Id)
	if err != nil {
		return "", err
	}
	if err := s.Update(params); err != nil {
		return "", err
	}
	after, err := s.snapshotAdminUserByID(params.Id)
	if err != nil {
		return auditdiff.Marshal(nil), nil
	}
	markAdminPasswordChange(before, after, params.Password)
	return buildAdminUserDiff(before, after), nil
}

// DeleteWithAuditDiff 删除管理员并返回精确 change_diff。
func (s *AdminUserService) DeleteWithAuditDiff(id uint) (string, error) {
	before, err := s.snapshotAdminUserByID(id)
	if err != nil {
		return "", err
	}
	if err := s.Delete(id); err != nil {
		return "", err
	}
	return buildAdminUserDiff(before, nil), nil
}

// UpdateProfileWithAuditDiff 更新个人资料并返回精确 change_diff。
func (s *AdminUserService) UpdateProfileWithAuditDiff(uid uint, params *form.UpdateProfile) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	before, err := s.snapshotAdminUserByID(uid)
	if err != nil {
		return "", err
	}
	if err := s.UpdateProfile(uid, params); err != nil {
		return "", err
	}
	after, err := s.snapshotAdminUserByID(uid)
	if err != nil {
		return auditdiff.Marshal(nil), nil
	}
	markAdminPasswordChange(before, after, params.Password)
	return buildAdminUserDiff(before, after), nil
}

// ChangePhoneWithAuditDiff 为独立换绑手机号操作记录字段差异。
func (s *AdminUserService) ChangePhoneWithAuditDiff(uid uint, params *form.ChangeProfilePhone) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	before, err := s.snapshotAdminUserByID(uid)
	if err != nil {
		return "", err
	}
	if err := s.ChangePhone(uid, params); err != nil {
		return "", err
	}
	after, err := s.snapshotAdminUserByID(uid)
	if err != nil {
		return auditdiff.Marshal(nil), nil
	}
	return buildAdminUserDiff(before, after), nil
}

// BindRoleWithAuditDiff 绑定角色并返回精确 change_diff。
func (s *AdminUserService) BindRoleWithAuditDiff(params *form.BindRole) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	before, err := s.snapshotAdminUserRoleBinding(params.UserId)
	if err != nil {
		return "", err
	}
	if err := s.BindRole(params); err != nil {
		return "", err
	}
	after, err := s.snapshotAdminUserRoleBinding(params.UserId)
	if err != nil {
		return auditdiff.Marshal(nil), nil
	}
	items := auditdiff.BuildFieldDiff(before, after, adminUserRoleBindingDiffRules)
	return auditdiff.Marshal(items), nil
}

// snapshotAdminUserByUsername 根据用户名取得管理员的审计快照。
func (s *AdminUserService) snapshotAdminUserByUsername(username string) (map[string]any, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, e.NewBusinessError(e.InvalidParameter)
	}
	user := model.NewAdminUsers()
	if err := user.GetDetail("username = ? AND deleted_at = 0", username); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.UserDoesNotExist)
		}
		return nil, err
	}
	if user.ID == 0 {
		return nil, e.NewBusinessError(e.UserDoesNotExist)
	}
	return s.snapshotAdminUserByID(user.ID)
}

// snapshotAdminUserByID 读取管理员及其部门、角色绑定，组成可用于审计对比的快照。
func (s *AdminUserService) snapshotAdminUserByID(id uint) (map[string]any, error) {
	user := model.NewAdminUsers()
	if err := user.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.UserDoesNotExist)
		}
		return nil, err
	}
	if user.ID == 0 {
		return nil, e.NewBusinessError(e.UserDoesNotExist)
	}
	deptIDs, err := model.NewAdminUserDeptMap().DeptIdsByUid(user.ID)
	if err != nil {
		return nil, err
	}
	roleIDs, err := model.NewAdminUserRoleMap().RoleIdsByUid(user.ID)
	if err != nil {
		return nil, err
	}
	sortUintSlice(deptIDs)
	sortUintSlice(roleIDs)
	return map[string]any{
		"id":             user.ID,
		"username":       user.Username,
		"nickname":       user.Nickname,
		"phone_number":   user.PhoneNumber,
		"country_code":   user.CountryCode,
		"email":          user.Email,
		"avatar":         user.Avatar,
		"status":         user.Status,
		"is_super_admin": user.IsSuperAdmin,
		"dept_ids":       deptIDs,
		"role_ids":       roleIDs,
	}, nil
}

// snapshotAdminUserRoleBinding 读取管理员的直接角色绑定，并按角色 ID 排序以便审计对比。
func (s *AdminUserService) snapshotAdminUserRoleBinding(userID uint) (map[string]any, error) {
	user := model.NewAdminUsers()
	if err := user.GetById(userID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.UserDoesNotExist)
		}
		return nil, err
	}
	if user.ID == 0 {
		return nil, e.NewBusinessError(e.UserDoesNotExist)
	}
	roleIDs, err := model.NewAdminUserRoleMap().RoleIdsByUid(userID)
	if err != nil {
		return nil, err
	}
	sortUintSlice(roleIDs)
	return map[string]any{
		"user_id":  userID,
		"role_ids": roleIDs,
	}, nil
}

// buildAdminUserDiff 按管理员审计规则比较前后快照，并将字段差异编码为 JSON。
func buildAdminUserDiff(before, after map[string]any) string {
	items := auditdiff.BuildFieldDiff(before, after, adminUserDiffRules)
	return auditdiff.Marshal(items)
}

// markAdminPasswordChange 在审计快照中标记密码已变更，避免记录密码内容。
func markAdminPasswordChange(before, after map[string]any, password *string) {
	if password == nil || strings.TrimSpace(*password) == "" {
		return
	}
	if before != nil {
		before["password_changed"] = false
	}
	if after != nil {
		after["password_changed"] = true
	}
}

// sortUintSlice 将 ID 列表原地升序排列，便于稳定比较审计快照。
func sortUintSlice(values []uint) {
	if len(values) == 0 {
		return
	}
	sort.Slice(values, func(i, j int) bool {
		return values[i] < values[j]
	})
}
