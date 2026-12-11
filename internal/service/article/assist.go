package article

import (
	"context"
	"net/http"
	"strings"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/aiprovider"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// Assist 对当前可写稿件调用默认供应商，建议由作者选择应用，调用过程不修改修订。
func (s *Service) Assist(ctx context.Context, actor access.DataScopeInput, p *form.ArticleAssist) (*resources.ArticleAssist, error) {
	if strings.TrimSpace(p.Content) == "" {
		return nil, e.NewBusinessError(e.InvalidParameter, "请先填写正文")
	}
	if err := authorizeAssist(ctx, actor, p); err != nil {
		return nil, err
	}
	cfg, err := aiprovider.Default(ctx)
	if err != nil {
		return nil, err
	}
	return requestSuggestion(ctx, suggestionClient, cfg, p)
}

// authorizeAssist 同时检查写作辅助和原创建或编辑动作的部门、本人及稿件状态。
func authorizeAssist(ctx context.Context, actor access.DataScopeInput, p *form.ArticleAssist) error {
	if actor.UID == 0 || (!actor.IsSuperAdmin && !access.HasVerifiedOperation(ctx, http.MethodPost, managePrefix+"ai-assist")) {
		return e.NewBusinessError(e.AuthorizationErr)
	}
	scopes, err := access.NewDataScopeFilter().ResolveRecordScopes(ctx, actor)
	if err != nil {
		return err
	}
	action := model.ArticleActionCreate
	if p.ID != 0 {
		action = model.ArticleActionUpdate
	}
	grants, err := operationRows(ctx, actor, scopes, []model.ArticleAction{action})
	if err != nil {
		return err
	}
	db, err := model.GetDB()
	if err != nil {
		return err
	}
	db = db.WithContext(ctx)
	assist, write := scopes.Rows(ctx), grants[action]
	if p.ID == 0 {
		var target struct{ Member bool } // 归属部门是否有操作者的成员记录
		err = departmentQuery(db, actor.UID).Select("(membership.uid IS NOT NULL) AS member").Where("department.id = ?", p.DeptID).Take(&target).Error
		if err != nil {
			return notFound(err)
		}
		if !assist.AllowsCreate(p.DeptID, actor.UID, target.Member) || !write.AllowsCreate(p.DeptID, actor.UID, target.Member) {
			return e.NewBusinessError(e.AuthorizationErr)
		}
		return nil
	}
	var row manageRow
	err = managementQuery(db, assist, 0).Select(manageColumns).Where("a.id = ?", p.ID).Take(&row).Error
	if err != nil {
		return notFound(err)
	}
	if row.DeptID != p.DeptID || !write.Allows(row.DeptID, row.CreatedBy) || !(articleState{Status: row.Status}).ready(action) {
		return e.NewBusinessError(e.AuthorizationErr)
	}
	return nil
}
