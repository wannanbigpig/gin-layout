package position

import (
	"context"
	"errors"
	"slices"
	"strings"

	mysql "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// Service 负责岗位资料、角色绑定及受影响的用户授权同步。
type Service struct {
	ctx     context.Context // 本次岗位管理请求的上下文
	actorID uint            // 发起岗位管理操作的管理员 ID
}

// NewService 以请求上下文和操作人 ID 创建岗位服务。
func NewService(ctx context.Context, actorID uint) *Service {
	return &Service{ctx: ctx, actorID: actorID}
}

// positionResource 将岗位模型转换为管理端的岗位资料。
func positionResource(p *model.Position) resources.Position {
	return resources.Position{ID: p.ID, Code: p.Code, Name: p.Name, Status: p.Status, Sort: p.Sort, Remark: p.Remark}
}

// List 按关键词和状态分页读取岗位，优先展示排序权重高的记录。
func (s *Service) List(params *form.PositionList) (*resources.Collection, error) {
	condition, args := query_builder.New().AddKeywordLike(strings.TrimSpace(params.Keyword), "name", "code").AddEq("status", params.Status).Build()
	total, rows, err := model.ListPageE(model.NewPosition(), params.Page, params.PerPage, condition, args, model.ListOptionalParams{OrderBy: "sort desc, id desc"})
	if err != nil {
		return nil, err
	}
	items := make([]resources.Position, 0, len(rows))
	for _, p := range rows {
		items = append(items, positionResource(p))
	}
	return resources.ToRawCollection(params.Page, params.PerPage, total, items), nil
}

// findPosition 查找岗位，将不存在的记录转换为岗位未找到错误。
func findPosition(db *gorm.DB, id uint) (*model.Position, error) {
	var p model.Position
	err := db.First(&p, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, e.NewBusinessError(e.PositionNotFound)
	}
	return &p, err
}

// OptionColumns 定义岗位选择器所需的岗位信息和角色绑定标志。
const OptionColumns = "position.id, position.name, position.code, position.status, EXISTS (SELECT 1 FROM position_role_map r WHERE r.position_id = position.id) AS has_roles"

// OptionQuery 同时用于候选岗位及已有任岗回填，停用过滤由调用场景决定。
func OptionQuery(db *gorm.DB) *gorm.DB {
	return db.Model(&model.Position{}).Select(OptionColumns)
}

// Options 查询启用岗位和绑定角色，供任岗选择器使用。
func (s *Service) Options(keyword string) ([]resources.PositionOption, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	query := OptionQuery(db.WithContext(s.ctx)).Where("position.status = ?", global.Yes)
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		query = query.Where("(position.name LIKE ? OR position.code LIKE ?)", "%"+keyword+"%", "%"+keyword+"%")
	}
	rows := []resources.PositionOption{}
	if err := query.Order("position.sort DESC, position.id DESC").Scan(&rows).Error; err != nil {
		return nil, err
	}
	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	roles, err := RolesByPosition(db.WithContext(s.ctx), ids)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].Roles = roles[rows[i].ID]
		rows[i].HasRoles = len(rows[i].Roles) > 0
	}
	return rows, nil
}

// diffRules 规定岗位审计差异记录的字段及状态文案。
var diffRules = []auditdiff.FieldRule{
	{Field: "id", Label: "岗位ID"}, {Field: "code", Label: "岗位编码"}, {Field: "name", Label: "岗位名称"},
	{Field: "status", Label: "岗位状态", ValueLabels: map[string]string{"0": "停用", "1": "启用"}},
	{Field: "sort", Label: "排序"}, {Field: "remark", Label: "备注"}, {Field: "role_ids", Label: "角色ID列表"},
}

// snapshot 提取岗位当前值，用于生成操作前后的审计差异。
func snapshot(p *model.Position) map[string]any {
	return map[string]any{"id": p.ID, "code": p.Code, "name": p.Name, "status": p.Status, "sort": p.Sort, "remark": p.Remark}
}

// applyPayload 清理并校验岗位编码与名称，未提供状态时保留原值。
func applyPayload(p *model.Position, params *form.CreatePosition) error {
	p.Code, p.Name = strings.TrimSpace(params.Code), strings.TrimSpace(params.Name)
	if p.Code == "" || p.Name == "" {
		return e.NewBusinessError(e.InvalidParameter)
	}
	p.Remark, p.Sort = params.Remark, params.Sort
	if params.Status != nil {
		p.Status = *params.Status
	}
	return nil
}

// codeConflict 将唯一键冲突转换为岗位编码已存在错误。
func codeConflict(err error) error {
	var dbErr *mysql.MySQLError
	if errors.Is(err, gorm.ErrDuplicatedKey) || errors.As(err, &dbErr) && dbErr.Number == 1062 {
		return e.NewBusinessError(e.PositionCodeExists)
	}
	return err
}

// Create 保存岗位并返回审计差异，未指定状态时默认启用。
func (s *Service) Create(params *form.CreatePosition) (string, error) {
	p := model.NewPosition()
	p.Status = global.Yes
	if err := applyPayload(p, params); err != nil {
		return "", err
	}
	db, err := model.GetDB()
	if err != nil {
		return "", err
	}
	if err := db.WithContext(s.ctx).Create(p).Error; err != nil {
		return "", codeConflict(err)
	}
	return auditdiff.Marshal(auditdiff.BuildFieldDiff(nil, snapshot(p), diffRules)), nil
}

// requireSuperAdmin 在事务内核实操作者为根管理员或当前启用的超级管理员。
func (s *Service) requireSuperAdmin(tx *gorm.DB) error {
	if s.actorID == global.SuperAdminId {
		return nil
	}
	var actor model.AdminUser
	err := tx.Select("id, is_super_admin, status").First(&actor, s.actorID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return e.NewBusinessError(e.AuthorizationErr)
	}
	if err != nil {
		return err
	}
	if actor.ID != s.actorID || actor.Status != global.Yes || actor.IsSuperAdmin != global.Yes {
		return e.NewBusinessError(e.AuthorizationErr)
	}
	return nil
}

// positionChange 返回岗位变更前后的快照，并指示是否需要同步已任岗用户的权限。
type positionChange func(tx *gorm.DB, p *model.Position) (before, after map[string]any, syncUsers bool, err error)

// mutate 序列化岗位授权和其他权限关系变更，在同一事务重建所有受影响用户的策略。
func (s *Service) mutate(id uint, change positionChange) (string, error) {
	db, err := model.GetDB()
	if err != nil {
		return "", err
	}
	var before, after map[string]any
	var affected []uint
	coordinator := access.NewPermissionSyncCoordinator()
	err = access.RunPermissionTransaction(db.WithContext(s.ctx), func(tx *gorm.DB) error {
		p, err := findPosition(tx, id)
		if err != nil {
			return err
		}
		var syncUsers bool
		before, after, syncUsers, err = change(tx, p)
		if err != nil || !syncUsers {
			return err
		}
		if err := tx.Model(&model.AdminUserPositionMap{}).Distinct("uid").Where("position_id = ?", id).Pluck("uid", &affected).Error; err != nil {
			return err
		}
		return coordinator.SyncUsers(affected, tx)
	})
	if err != nil {
		return "", err
	}
	if len(affected) > 0 {
		access.NewDataScopeFilter().InvalidateCache(s.ctx, affected...)
		if err := coordinator.ReloadPolicyCacheWithCode(e.FAILURE); err != nil {
			return "", err
		}
	}
	return auditdiff.Marshal(auditdiff.BuildFieldDiff(before, after, diffRules)), nil
}

// Update 修改岗位资料，启用带角色的岗位时还需验证超级管理员身份。
func (s *Service) Update(id uint, params *form.CreatePosition) (string, error) {
	return s.mutate(id, func(tx *gorm.DB, p *model.Position) (map[string]any, map[string]any, bool, error) {
		before, oldStatus := snapshot(p), p.Status
		if err := applyPayload(p, params); err != nil {
			return nil, nil, false, err
		}
		// 重新启用岗位会让既有任岗用户立即恢复关联角色，因此按授予角色的权限复核。
		if oldStatus != p.Status && p.Status == global.Yes {
			var count int64
			if err := tx.Model(&model.PositionRoleMap{}).Where("position_id = ?", id).Count(&count).Error; err != nil {
				return nil, nil, false, err
			}
			if count > 0 {
				if err := s.requireSuperAdmin(tx); err != nil {
					return nil, nil, false, err
				}
			}
		}
		err := tx.Model(p).Select("code", "name", "remark", "sort", "status").Updates(p).Error
		return before, snapshot(p), oldStatus != p.Status, codeConflict(err)
	})
}

// Delete 在没有用户任岗时清理角色绑定并删除岗位。
func (s *Service) Delete(id uint) (string, error) {
	return s.mutate(id, func(tx *gorm.DB, p *model.Position) (map[string]any, map[string]any, bool, error) {
		var count int64
		if err := tx.Model(&model.AdminUserPositionMap{}).Where("position_id = ?", id).Count(&count).Error; err != nil {
			return nil, nil, false, err
		}
		if count > 0 {
			return nil, nil, false, e.NewBusinessError(e.PositionInUse)
		}
		if err := tx.Where("position_id = ?", id).Delete(&model.PositionRoleMap{}).Error; err != nil {
			return nil, nil, false, err
		}
		return snapshot(p), nil, false, tx.Delete(p).Error
	})
}

// BindRole 由超级管理员替换岗位绑定的角色，并同步受影响用户的权限。
func (s *Service) BindRole(params *form.PositionBindRole) (string, error) {
	return s.mutate(params.PositionID, func(tx *gorm.DB, p *model.Position) (map[string]any, map[string]any, bool, error) {
		if err := s.requireSuperAdmin(tx); err != nil {
			return nil, nil, false, err
		}
		requested := access.UniqueUintSlice(params.RoleIDs)
		slices.Sort(requested)
		role := model.NewRole()
		role.SetDB(tx)
		valid, err := model.VerifyExistingIDs(role, requested)
		if err != nil {
			return nil, nil, false, err
		}
		if len(valid) != len(requested) {
			return nil, nil, false, e.NewBusinessError(e.RoleNotFound)
		}
		original := []uint{}
		if err := tx.Model(&model.PositionRoleMap{}).Where("position_id = ?", p.ID).Order("role_id").Pluck("role_id", &original).Error; err != nil {
			return nil, nil, false, err
		}
		drop, add, _ := utils.CalculateChanges(original, requested)
		if len(drop) > 0 {
			if err := tx.Where("position_id = ? AND role_id IN ?", p.ID, drop).Delete(&model.PositionRoleMap{}).Error; err != nil {
				return nil, nil, false, err
			}
		}
		if len(add) > 0 {
			links := make([]model.PositionRoleMap, 0, len(add))
			for _, id := range add {
				links = append(links, model.PositionRoleMap{PositionID: p.ID, RoleID: id})
			}
			if err := tx.Create(&links).Error; err != nil {
				return nil, nil, false, err
			}
		}
		return map[string]any{"role_ids": original}, map[string]any{"role_ids": requested}, len(drop)+len(add) > 0, nil
	})
}
