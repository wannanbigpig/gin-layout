package workflow

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/plugin/soft_delete"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// Service 提供模板编辑、发布、停用、删除和版本查询。
type Service struct{}

// NewService 创建流程模板服务。
func NewService() *Service { return &Service{} }

// isPreset 依据初始化数据中的不可变流程编码识别默认模板，修改名称不影响保护。
func isPreset(code string) bool {
	switch code {
	case "leave", "expense", "purchase", "collaboration":
		return true
	}
	return false
}

// view 仅返回模板配置页需要的字段。
func view(w *model.Workflow) *resources.Workflow {
	return &resources.Workflow{ID: w.ID, Code: w.Code, IsPreset: isPreset(w.Code), Name: w.Name, Version: w.Version, Enabled: w.Enabled, PublishedVersionID: w.PublishedVersionID, Draft: w.Draft}
}

// found 将不存在的流程或版本统一映射到资源不存在。
func found(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return e.NewBusinessError(e.NotFound)
	}
	return err
}

// List 分页返回工作流编辑稿，支持按名称或编码检索。
func (*Service) List(ctx context.Context, p *form.WorkflowList) (*resources.Collection, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	q := db.WithContext(ctx).Model(&model.Workflow{})
	if s := strings.TrimSpace(p.Keyword); s != "" {
		q = q.Where("name LIKE ? OR code LIKE ?", "%"+s+"%", "%"+s+"%")
	}
	var total int64
	if err = q.Count(&total).Error; err != nil {
		return nil, err
	}
	var list []model.Workflow
	if err = q.Scopes((&model.BaseModel{}).Paginate(p.Page, p.PerPage)).Order("id").Find(&list).Error; err != nil {
		return nil, err
	}
	items := make([]resources.Workflow, len(list))
	for i := range list {
		items[i] = *view(&list[i])
	}
	return resources.ToRawCollection(p.Page, p.PerPage, total, items), nil
}

// Detail 返回已保存的编辑稿及当前乐观锁版本。
func (*Service) Detail(ctx context.Context, id uint) (*resources.Workflow, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	var w model.Workflow
	if err = db.WithContext(ctx).First(&w, id).Error; err != nil {
		return nil, found(err)
	}
	return view(&w), nil
}

// Versions 返回已发布过的版本；首次启用前为空。
func (*Service) Versions(ctx context.Context, id uint) (*resources.WorkflowVersions, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	db = db.WithContext(ctx)
	var w model.Workflow
	if err = db.Select("id").First(&w, id).Error; err != nil {
		return nil, found(err)
	}
	var list []model.WorkflowVersion
	if err = db.Where("workflow_id=?", id).Order("number DESC").Find(&list).Error; err != nil {
		return nil, err
	}
	items := make([]resources.WorkflowVersion, len(list))
	for i, v := range list {
		items[i] = resources.WorkflowVersion{ID: v.ID, Number: v.Number, Name: v.Name, Definition: v.Definition, CreatedAt: v.CreatedAt}
	}
	return &resources.WorkflowVersions{Versions: items}, nil
}

// LoadVersion 返回工单引用的历史版本，停用模板后仍可用于处理在途申请。
func LoadVersion(tx *gorm.DB, id uint) (*model.WorkflowVersion, error) {
	var version model.WorkflowVersion
	if err := tx.First(&version, id).Error; err != nil {
		return nil, found(err)
	}
	return &version, nil
}

// LoadPublished 以共享锁稳定发起时的启用状态，返回该申请部门可用的正式版本。
func LoadPublished(tx *gorm.DB, id, deptID uint) (*model.WorkflowVersion, error) {
	var w model.Workflow
	err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id, enabled, published_version_id").First(&w, id).Error
	if err != nil {
		return nil, found(err)
	}
	if !w.Enabled || w.PublishedVersionID == 0 {
		return nil, invalid("此流程尚未启用或已停用")
	}
	// 指针来自当前读；申请资格查询可能已固定旧快照，版本也必须按当前状态读取。
	v, err := LoadVersion(tx.Clauses(clause.Locking{Strength: "SHARE"}), w.PublishedVersionID)
	if err != nil {
		return nil, err
	}
	if v.WorkflowID != w.ID {
		return nil, invalid("流程版本不属于此模板")
	}
	if len(v.Definition.DepartmentIDs) > 0 && !slices.Contains(v.Definition.DepartmentIDs, deptID) {
		return nil, e.NewBusinessError(e.AuthorizationErr)
	}
	return v, nil
}

// write 将入场权限、乐观锁和模板修改一并置于同一事务，防止撤权或其他修改被覆盖。
func write(ctx context.Context, actor access.DataScopeInput, action string, id, expected uint, change func(*gorm.DB, *model.Workflow) error) (*resources.Workflow, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	if actor.UID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	if actor.UID != global.SuperAdminId && !actor.IsSuperAdmin && !access.HasVerifiedOperation(ctx, http.MethodPost, "/admin/v1/workflow/"+action) {
		return nil, e.NewBusinessError(e.AuthorizationErr)
	}
	var w model.Workflow
	err = access.RunInTransaction(db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := access.VerifyOperationForWrite(ctx, tx); err != nil {
			return err
		}
		// 非根超级管理员由中间件根据登录时的身份放行；此处锁定当前账号，防止旧身份越过已提交的降权。
		if actor.IsSuperAdmin && actor.UID != global.SuperAdminId {
			var account model.AdminUser
			err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").Where("id=? AND status=? AND is_super_admin=?", actor.UID, global.Yes, global.Yes).Take(&account).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.AuthorizationErr)
			}
			if err != nil {
				return err
			}
		}
		if id != 0 {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&w, id).Error; err != nil {
				return found(err)
			}
		}
		if w.Version != expected {
			return invalid("流程已被修改，请刷新后再操作")
		}
		w.Version++
		if err := change(tx, &w); err != nil {
			return err
		}
		if id == 0 {
			return tx.Create(&w).Error
		}
		return tx.Save(&w).Error
	})
	if err != nil {
		var duplicate *mysql.MySQLError
		if errors.Is(err, gorm.ErrDuplicatedKey) || errors.As(err, &duplicate) && duplicate.Number == 1062 {
			return nil, invalid("流程编码已存在")
		}
		return nil, err
	}
	return view(&w), nil
}

// Save 保存完整编辑稿；已发布模板继续对新工单提供上一次发布的内容。
func (*Service) Save(ctx context.Context, actor access.DataScopeInput, p *form.WorkflowSave) (*resources.Workflow, error) {
	name := strings.TrimSpace(p.Name)
	if !validKey(p.Code) || !validLabel(name, 100) {
		return nil, invalid("流程名称或编码无效，编码须使用小写字母、数字和下划线")
	}
	normalizeDefinition(&p.Draft)
	if err := validateDefinition(p.Draft); err != nil {
		return nil, err
	}
	if err := compileGraph(&p.Draft); err != nil {
		return nil, err
	}
	return write(ctx, actor, "save", p.ID, p.Version, func(_ *gorm.DB, w *model.Workflow) error {
		if w.ID != 0 && w.Code != p.Code {
			return invalid("已有流程的编码不可修改")
		}
		w.Code, w.Name, w.Draft = p.Code, name, p.Draft
		return nil
	})
}

// Publish 创建不可变快照，并原子地使新申请指向该版本。
func (*Service) Publish(ctx context.Context, actor access.DataScopeInput, p *form.WorkflowAction) (*resources.Workflow, error) {
	return write(ctx, actor, "publish", p.ID, p.Version, func(tx *gorm.DB, w *model.Workflow) error {
		if err := compileGraph(&w.Draft); err != nil {
			return err
		}
		if err := publishable(tx, w.Draft); err != nil {
			return err
		}
		var last uint
		if err := tx.Model(&model.WorkflowVersion{}).Where("workflow_id=?", w.ID).Select("COALESCE(MAX(number),0)").Scan(&last).Error; err != nil {
			return err
		}
		version := model.WorkflowVersion{WorkflowID: w.ID, Number: last + 1, Name: w.Name, Definition: w.Draft}
		if err := tx.Create(&version).Error; err != nil {
			return err
		}
		w.Enabled, w.PublishedVersionID = true, version.ID
		return nil
	})
}

// Disable 停止接受新申请，保留所有已发布版本与在途工单。
func (*Service) Disable(ctx context.Context, actor access.DataScopeInput, p *form.WorkflowAction) (*resources.Workflow, error) {
	return write(ctx, actor, "disable", p.ID, p.Version, func(_ *gorm.DB, w *model.Workflow) error {
		if !w.Enabled {
			return invalid("流程尚未启用或已停用")
		}
		w.Enabled = false
		return nil
	})
}

// Delete 软删除自建模板，保留已发布版本供历史工单查询。
func (*Service) Delete(ctx context.Context, actor access.DataScopeInput, p *form.WorkflowAction) error {
	_, err := write(ctx, actor, "delete", p.ID, p.Version, func(tx *gorm.DB, w *model.Workflow) error {
		if isPreset(w.Code) {
			return invalid("默认流程不可删除")
		}
		// write 已独占模板行，与发起申请时的共享锁互斥。使用当前读覆盖等待锁期间提交的新工单。
		var pending model.WorkOrder
		err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").
			Where("template_id = ? AND status IN (1, 2)", w.ID).Take(&pending).Error
		if err == nil {
			return invalid("该流程仍有流转中或退回补充的工单，暂不能删除")
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		w.Enabled = false
		w.DeletedAt = soft_delete.DeletedAt(tx.NowFunc().Unix())
		return nil
	})
	return err
}
