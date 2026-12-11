package article

import (
	"context"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// publishedQuery 按发布指针选择读者可见的版本，并在读取时核对当前部门成员关系。草稿的受众设置仅在发布后生效。
func publishedQuery(db *gorm.DB, uid uint) *gorm.DB {
	q := db.Table("article AS a").Joins("JOIN article_revision AS r ON r.id = a.published_revision_id AND r.article_id = a.id AND r.status = ?", model.ArticleStatusPublished)
	return q.Where(`(r.visibility = ? OR EXISTS (
		SELECT 1 FROM admin_user_department_map AS m
		JOIN department AS d ON d.id = m.dept_id AND d.deleted_at = 0
		WHERE m.uid = ? AND ((r.visibility = ? AND m.dept_id = a.dept_id)
		  OR (r.visibility = ? AND EXISTS (
			SELECT 1 FROM article_revision_department AS rd WHERE rd.revision_id = r.id AND rd.dept_id = m.dept_id)))))`, model.ArticleVisibilityPublic, uid, model.ArticleVisibilityDepartment, model.ArticleVisibilitySelected)
}

// publishedColumns 是阅读端列表和详情共用的已发布修订投影。
const publishedColumns = "a.id, r.title, r.summary, r.category_id, r.category, COALESCE(r.tags, JSON_ARRAY()) AS tags, r.published_at"

// ReadList 分页返回登录读者可见的已发布文章。
func (s *Service) ReadList(ctx context.Context, uid uint, params *form.ArticleReadList) (*resources.Collection, error) {
	if uid == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	q := filterArticles(publishedQuery(db.WithContext(ctx), uid), params)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}
	page, perPage := pageBounds(params.Paginate)
	var result []resources.ArticlePublishedItem
	if err := q.Select(publishedColumns).Order("r.published_at DESC, a.id DESC").Offset((page - 1) * perPage).Limit(perPage).Scan(&result).Error; err != nil {
		return nil, err
	}
	return resources.ToRawCollection(page, perPage, total, result), nil
}

// ReadDetail 读取指定文章对当前读者生效的已发布正文及附件。
func (s *Service) ReadDetail(ctx context.Context, uid, id uint) (*resources.ArticlePublishedDetail, error) {
	if uid == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	db = db.WithContext(ctx)
	var row struct {
		resources.ArticlePublishedDetail      // 读者可见的文章正文和摘要
		RevisionID                       uint // 该正文对应的已发布修订 ID，按此读取附件
	}
	err = publishedQuery(db, uid).Select(publishedColumns+", r.content, r.id AS revision_id").Where("a.id = ?", id).Take(&row).Error
	if err != nil {
		return nil, notFound(err)
	}
	row.Attachments, err = revisionAttachments(db, row.RevisionID)
	return &row.ArticlePublishedDetail, err
}
