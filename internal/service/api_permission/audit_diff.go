package api_permission

import (
	"errors"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// apiPermissionDiffRules 指定接口权限编辑时纳入审计的字段，包括接口 ID、名称、描述和排序。
var apiPermissionDiffRules = []auditdiff.FieldRule{
	{Field: "id", Label: "接口ID"},
	{Field: "name", Label: "接口名称"},
	{Field: "description", Label: "描述"},
	{Field: "sort", Label: "排序"},
}

// UpdateWithAuditDiff 更新 API 权限并返回精确 change_diff。
func (s *ApiService) UpdateWithAuditDiff(params *form.UpdatePermission) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	before, err := s.snapshotAPIPermissionByID(params.Id)
	if err != nil {
		return "", err
	}
	if err := s.Update(params); err != nil {
		return "", err
	}
	after, err := s.snapshotAPIPermissionByID(params.Id)
	if err != nil {
		return auditdiff.Marshal(nil), nil
	}
	items := auditdiff.BuildFieldDiff(before, after, apiPermissionDiffRules)
	return auditdiff.Marshal(items), nil
}

// snapshotAPIPermissionByID 按接口 ID 读取名称、描述和排序，供权限编辑审计使用。
func (s *ApiService) snapshotAPIPermissionByID(id uint) (map[string]any, error) {
	apiModel := model.NewApi()
	if err := apiModel.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	if apiModel.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	return map[string]any{
		"id":          apiModel.ID,
		"name":        apiModel.Name,
		"description": apiModel.Description,
		"sort":        apiModel.Sort,
	}, nil
}
