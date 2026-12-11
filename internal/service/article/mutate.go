package article

import (
	"context"
	"net/http"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/taxonomy"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// change 承载一次文章操作的目标、预期版本及要保存的修订内容。
type change struct {
	id         uint                // 目标文章 ID，创建时为零
	version    uint                // 客户端读取的文章版本，用于拒绝过期写入
	deptID     uint                // 文章归属部门 ID
	editorType *uint8              // 编辑器类型，1=Markdown，2=富文本，nil 表示省略
	action     model.ArticleAction // 此次编辑或发布流程动作，1=创建，2=编辑，3=提交，4=通过，5=退回，6=部门发布，7=公开发布，8=下架，9=立即发布
	reason     string              // 操作说明，退回时必填
	fields     *form.ArticleFields // 创建或编辑修订的内容，流程动作不携带
}

// Create 在指定归属部门创建文章及第一份草稿，返回版本号。
func (s *Service) Create(ctx context.Context, actor access.DataScopeInput, p *form.ArticleCreate) (*resources.ArticleMutation, error) {
	return s.change(ctx, actor, change{deptID: p.DeptID, editorType: p.EditorType, action: model.ArticleActionCreate, fields: &p.ArticleFields})
}

// Update 在客户端提交的文章版本上保存新草稿，已发布版本继续供读者查看。
func (s *Service) Update(ctx context.Context, actor access.DataScopeInput, p *form.ArticleUpdate) (*resources.ArticleMutation, error) {
	return s.change(ctx, actor, change{id: p.ID, version: p.Version, deptID: p.DeptID, editorType: p.EditorType, action: model.ArticleActionUpdate, fields: &p.ArticleFields})
}

// Transition 校验发布流程动作，并将退回理由等信息交给事务处理。
func (s *Service) Transition(ctx context.Context, actor access.DataScopeInput, action model.ArticleAction, p *form.ArticleAction) (*resources.ArticleMutation, error) {
	switch action {
	case model.ArticleActionSubmit, model.ArticleActionApprove, model.ArticleActionReject, model.ArticleActionPublish, model.ArticleActionPublishPublic, model.ArticleActionUnpublish, model.ArticleActionPublishImmediately:
	default:
		return nil, e.NewBusinessError(e.InvalidParameter)
	}
	return s.change(ctx, actor, change{id: p.ID, version: p.Version, action: action, reason: strings.TrimSpace(p.Reason)})
}

// change 在同一事务中检查数据权限与文章版本，更新修订指针并记录操作历史。
func (s *Service) change(ctx context.Context, actor access.DataScopeInput, c change) (*resources.ArticleMutation, error) {
	if actor.UID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	if c.action == model.ArticleActionReject && c.reason == "" {
		return nil, e.NewBusinessError(e.InvalidParameter, "请填写退回原因")
	}
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	// 普通管理员必须携带实际动作通过中间件时取得的版本，不能将其他接口的准入结果用于写入。
	if !actor.IsSuperAdmin && !access.HasVerifiedOperation(ctx, http.MethodPost, actionRoutes[c.action]) {
		return nil, e.NewBusinessError(e.AuthorizationErr)
	}
	scopes, err := access.NewDataScopeFilter().ResolveRecordScopes(ctx, actor)
	if err != nil {
		return nil, err
	}
	rows := scopes.Rows(ctx)
	var publicationGrants map[model.ArticleAction]access.RecordRows
	if c.action == model.ArticleActionApprove {
		// 审核会同时生效发布，先用与审批请求相同的权限版本校验两个实际发布接口。
		publicationGrants, err = operationRows(ctx, actor, scopes, []model.ArticleAction{model.ArticleActionPublish, model.ArticleActionPublishPublic})
		if err != nil {
			return nil, err
		}
	}
	var result resources.ArticleMutation
	err = writeWithTagNames(db.WithContext(ctx), c.fields, func(tx *gorm.DB, tags taxonomy.TagNames) error {
		if actor.UID != global.SuperAdminId {
			if err := access.VerifyOperationForWrite(ctx, tx); err != nil {
				return err
			}
			if actor.IsSuperAdmin {
				var count int64
				if err := tx.Model(&model.AdminUser{}).Where("id = ? AND is_super_admin = ? AND status = ?", actor.UID, global.Yes, global.Yes).Count(&count).Error; err != nil {
					return err
				}
				if count != 1 {
					return e.NewBusinessError(e.AuthorizationErr)
				}
			}
		}
		a := model.Article{DeptID: c.deptID, CreatedBy: actor.UID}
		var current model.ArticleRevision
		var approvedPublication model.ArticleAction // 审核通过时同时执行的发布动作，其他动作时为零
		protectDepartmentIdentity := tx.Dialector.Name() == "mysql" && actor.UID == global.SuperAdminId && actor.IsSuperAdmin
		if c.action == model.ArticleActionCreate {
			a.EditorType = model.ArticleEditorMarkdown
			if c.editorType != nil {
				a.EditorType = *c.editorType
			}
			var member bool
			if protectDepartmentIdentity {
				// 根账号只需保护活动部门身份，避免与先改成员关系再更新部门人数的事务反向取锁。
				count, err := lockArticleDepartmentKeys(tx, []uint{a.DeptID})
				if err != nil {
					return err
				}
				if count != 1 {
					return e.NewBusinessError(e.NotFound)
				}
			} else {
				var target struct {
					Member bool // 操作者是否为拟归属部门的成员
				}
				err := departmentQuery(tx, actor.UID).Clauses(clause.Locking{Strength: "SHARE"}).
					Select("(membership.uid IS NOT NULL) AS member").Where("department.id = ?", a.DeptID).Take(&target).Error
				if err != nil {
					return notFound(err)
				}
				member = target.Member
			}
			if !rows.AllowsCreate(a.DeptID, a.CreatedBy, member) {
				return e.NewBusinessError(e.AuthorizationErr)
			}
			if err := tx.Create(&a).Error; err != nil {
				return err
			}
		} else {
			q := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", c.id)
			if cond, args := rows.Condition(activeArticleOwnerDepartmentSQL, "created_by"); cond != "" {
				q = q.Where(cond, args...)
			}
			if err := q.Take(&a).Error; err != nil {
				return notFound(err)
			}
			// 持有文章行锁后再比较客户端版本，避免两个编辑或审核请求先后覆盖同一版本。
			if a.Version != c.version {
				return e.NewBusinessError(e.ArticleVersionConflict)
			}
			if c.deptID != 0 && c.deptID != a.DeptID {
				return e.NewBusinessError(e.InvalidParameter, "文章归属部门不可变更")
			}
			if a.EditorType == 0 {
				a.EditorType = model.ArticleEditorMarkdown
			}
			if err := tx.Where("id = ? AND article_id = ?", a.CurrentRevisionID, a.ID).Take(&current).Error; err != nil {
				return err
			}
			state := articleState{Status: current.Status, Visibility: current.Visibility, EditedBy: current.EditedBy, SubmittedBy: current.SubmittedBy, PublishedRevisionID: a.PublishedRevisionID}
			if !state.eligible(c.action, actor.UID) {
				return e.NewBusinessError(e.AuthorizationErr)
			}
			if !state.ready(c.action) {
				return e.NewBusinessError(e.InvalidParameter, "当前文章版本状态不允许此操作")
			}
			if c.action == model.ArticleActionApprove {
				// 保持权限快照共享锁，在文章写锁内使用工作稿实际受众和归属部门。
				approvedPublication = state.publicationAction()
				if !publicationGrants[approvedPublication].Allows(a.DeptID, a.CreatedBy) {
					return e.NewBusinessError(e.AuthorizationErr, "缺少此文章阅读范围对应的发布权限")
				}
			}
		}
		eventRevisionID := a.CurrentRevisionID
		switch c.action {
		case model.ArticleActionCreate, model.ArticleActionUpdate:
			next, err := saveRevision(tx, actor, a.ID, &current, c.fields, tags, protectDepartmentIdentity)
			if err != nil {
				return err
			}
			// 编辑仅切换管理端的当前修订，阅读端继续使用上一次发布的版本。
			a.CurrentRevisionID = next
			eventRevisionID = next
		case model.ArticleActionSubmit:
			if err := tx.Model(&current).Updates(map[string]any{"status": model.ArticleStatusPending, "submitted_by": actor.UID}).Error; err != nil {
				return err
			}
		case model.ArticleActionReject:
			if err := tx.Model(&current).Update("status", model.ArticleStatusRejected).Error; err != nil {
				return err
			}
		case model.ArticleActionApprove, model.ArticleActionPublish, model.ArticleActionPublishPublic, model.ArticleActionPublishImmediately:
			// 只切换发布指针，读者范围仍取自该修订已保存的快照。
			if err := tx.Model(&current).Updates(map[string]any{"status": model.ArticleStatusPublished, "published_at": tx.NowFunc()}).Error; err != nil {
				return err
			}
			a.PublishedRevisionID = current.ID
		case model.ArticleActionUnpublish:
			// 当前可能已有新草稿，只下架真正对读者生效的那个版本。
			eventRevisionID = a.PublishedRevisionID
			if err := tx.Model(&model.ArticleRevision{}).Where("id = ? AND article_id = ?", eventRevisionID, a.ID).Update("status", model.ArticleStatusOffline).Error; err != nil {
				return err
			}
			a.PublishedRevisionID = 0
		}
		a.Version++
		fields := map[string]any{"current_revision_id": a.CurrentRevisionID, "published_revision_id": a.PublishedRevisionID, "version": a.Version}
		if c.action == model.ArticleActionUpdate && c.editorType != nil {
			// 显式切换的编辑器类型与工作稿修订在同一事务保存。
			a.EditorType = *c.editorType
			fields["editor_type"] = a.EditorType
		}
		if err := tx.Model(&a).Updates(fields).Error; err != nil {
			return err
		}
		event := model.ArticleEvent{ArticleID: a.ID, RevisionID: eventRevisionID, Action: c.action, ActorID: actor.UID, Reason: c.reason}
		if c.action == model.ArticleActionPublishImmediately {
			// 自动审核与发布分别留痕，保留修订原有的提交人信息。
			approval := event
			approval.Action = model.ArticleActionApprove
			approval.Reason = "立即发布自动通过审核"
			if err := tx.Create(&approval).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(&event).Error; err != nil {
			return err
		}
		if approvedPublication != 0 {
			publicationEvent := model.ArticleEvent{ArticleID: a.ID, RevisionID: eventRevisionID, Action: approvedPublication, ActorID: actor.UID}
			if err := tx.Create(&publicationEvent).Error; err != nil {
				return err
			}
		}
		result = resources.ArticleMutation{ID: a.ID, Version: a.Version, EditorType: a.EditorType}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// saveRevision 创建一份草稿，并在同一事务保存其受众、分类标签快照和附件引用。
func saveRevision(tx *gorm.DB, actor access.DataScopeInput, articleID uint, previous *model.ArticleRevision, fields *form.ArticleFields, tags taxonomy.TagNames, protectDepartmentIdentity bool) (uint, error) {
	r := model.ArticleRevision{ArticleID: articleID, Title: strings.TrimSpace(fields.Title), Summary: strings.TrimSpace(fields.Summary), Content: fields.Content, EditedBy: actor.UID, Status: model.ArticleStatusDraft}
	if r.Title == "" || strings.TrimSpace(r.Content) == "" {
		return 0, e.NewBusinessError(e.InvalidParameter, "文章标题和正文不能为空")
	}
	// 省略受众时首稿默认公开，编辑已有文章则沿用上一版，避免隐式扩大阅读范围。
	switch {
	case fields.Visibility != nil:
		r.Visibility = *fields.Visibility
	case previous.ID != 0:
		r.Visibility = previous.Visibility
	default:
		r.Visibility = model.ArticleVisibilityPublic
	}
	depts := access.UniqueUintSlice(fields.ReaderDeptIDs)
	inheritReaders := fields.ReaderDeptIDs == nil && previous.ID != 0 && previous.Visibility == model.ArticleVisibilitySelected
	if r.Visibility == model.ArticleVisibilitySelected && inheritReaders {
		var err error
		depts, err = activeArticleReaderDepartmentIDs(tx, previous.ID)
		if err != nil {
			return 0, err
		}
	}
	switch r.Visibility {
	case model.ArticleVisibilitySelected:
		if len(depts) == 0 && !inheritReaders {
			return 0, e.NewBusinessError(e.InvalidParameter, "请选择至少一个阅读部门")
		}
		if len(depts) > 0 {
			count, err := lockArticleReaderDepartments(tx, depts, protectDepartmentIdentity)
			if err != nil {
				return 0, err
			}
			if count != len(depts) {
				return 0, e.NewBusinessError(e.DepartmentNotFound)
			}
		}
	case model.ArticleVisibilityPublic, model.ArticleVisibilityDepartment:
		if len(depts) > 0 {
			return 0, e.NewBusinessError(e.InvalidParameter, "只有指定部门可见的版本可以设置阅读部门")
		}
	default:
		return 0, e.NewBusinessError(e.InvalidParameter)
	}
	if err := setTaxonomy(tx, &r, previous, fields, tags); err != nil {
		return 0, err
	}
	if err := tx.Create(&r).Error; err != nil {
		return 0, err
	}
	if len(depts) > 0 {
		audience := make([]model.ArticleRevisionDepartment, 0, len(depts))
		for _, dept := range depts {
			audience = append(audience, model.ArticleRevisionDepartment{RevisionID: r.ID, DeptID: dept})
		}
		if err := tx.Create(&audience).Error; err != nil {
			return 0, err
		}
	}
	uuids := fields.AttachmentUUIDs
	if uuids == nil && previous.ID != 0 {
		existing, err := revisionAttachments(tx, previous.ID)
		if err != nil {
			return 0, err
		}
		for _, attachment := range existing {
			uuids = append(uuids, attachment.UUID)
		}
	}
	if err := replaceRevisionAttachments(tx, actor, previous.ID, r.ID, uuids); err != nil {
		return 0, err
	}
	return r.ID, nil
}
