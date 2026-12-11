package article

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/taxonomy"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TaxonomyOptions 返回可供新修订选择的启用文章类目和文章标签。
func (s *Service) TaxonomyOptions(ctx context.Context) (*resources.ArticleTaxonomyOptions, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	db = db.WithContext(ctx)
	options := resources.ArticleTaxonomyOptions{Categories: []model.ArticleTaxon{}, Tags: []model.ArticleTaxon{}}
	if err := db.Model(&model.ArticleCategory{}).Select("id, name").Where("status = ?", 1).Order("sort DESC, id").Scan(&options.Categories).Error; err != nil {
		return nil, err
	}
	err = db.Model(&model.Tag{}).Select("id, name").Where("business_type = ? AND status = ?", model.TagBusinessTypeArticle, 1).Order("sort DESC, id").Scan(&options.Tags).Error
	return &options, err
}

// writeWithTagNames 在文章写入前查找手填标签候选，新建遇到并发冲突时才结束事务并重新查找。
func writeWithTagNames(db *gorm.DB, fields *form.ArticleFields, write func(*gorm.DB, taxonomy.TagNames) error) error {
	const maxTagNameWriteAttempts = 3
	var names []string
	var ids []uint
	if fields != nil {
		names = fields.TagNames
		ids = fields.TagIDs
	}
	var err error
	for range maxTagNameWriteAttempts {
		tags, lookupErr := taxonomy.FindTagNames(db, model.TagBusinessTypeArticle, names, ids)
		if lookupErr != nil {
			return lookupErr
		}
		err = access.RunInTransaction(db, func(tx *gorm.DB) error {
			return write(tx, tags)
		})
		if !errors.Is(err, taxonomy.ErrTagNameWriteConflict) {
			return err
		}
	}
	return err
}

// setTaxonomy 将类目和标签的 ID、名称快照写入新修订，保留请求省略的既有标签。
func setTaxonomy(tx *gorm.DB, revision, previous *model.ArticleRevision, fields *form.ArticleFields, tags taxonomy.TagNames) error {
	if err := setCategory(tx, revision, previous, fields); err != nil {
		return err
	}
	revision.Tags = []model.ArticleTaxon{}
	ids := fields.TagIDs
	if ids == nil {
		revision.Tags = append(revision.Tags, previous.Tags...)
	}
	if len(fields.TagNames) > 0 {
		typed, err := tags.Resolve(tx)
		if err != nil {
			return err
		}
		seen := make(map[uint]bool, len(revision.Tags)+len(ids)+len(typed))
		for _, tag := range revision.Tags {
			seen[tag.ID] = true
		}
		for _, id := range ids {
			seen[id] = true
		}
		for _, id := range typed {
			if !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
		}
		if len(seen) > 100 {
			return e.NewBusinessError(e.InvalidParameter, "文章最多可选择 100 个标签")
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var rows []model.Tag
	query := tx.Model(&model.Tag{}).Clauses(clause.Locking{Strength: "SHARE"})
	if len(fields.TagNames) > 0 && tx.Dialector.Name() == "mysql" {
		query = query.Table("`tag` FORCE INDEX (`PRIMARY`)")
	}
	err := query.Select("id, name, status").
		Where("business_type = ? AND id IN ?", model.TagBusinessTypeArticle, ids).Order("id").Find(&rows).Error
	if err != nil {
		return err
	}
	if len(rows) != len(ids) {
		return e.NewBusinessError(e.InvalidParameter, "只能选择有效的文章标签")
	}
	retained := make(map[uint]string, len(previous.Tags))
	for _, tag := range previous.Tags {
		retained[tag.ID] = tag.Name
	}
	names := make(map[uint]string, len(rows))
	for _, row := range rows {
		name := row.Name
		// 停用的标签仅可沿用上一修订已保存的名称，避免修改草稿时重写历史标签。
		if row.Status == 0 {
			var ok bool
			if name, ok = retained[row.ID]; !ok {
				return e.NewBusinessError(e.InvalidParameter, "不能新增停用的文章标签")
			}
		}
		names[row.ID] = name
	}
	for _, id := range ids {
		revision.Tags = append(revision.Tags, model.ArticleTaxon{ID: id, Name: names[id]})
	}
	return nil
}

// setCategory 解析结构化类目或旧文本输入，保留已有停用类目的历史名称。
func setCategory(tx *gorm.DB, revision, previous *model.ArticleRevision, fields *form.ArticleFields) error {
	// 旧客户端只提交 category 文本。若重复提交当前名称，保留关联 ID；
	// 已迁移到结构化类目的调用方省略字段时保留选择。
	if fields.CategoryID == nil {
		if fields.Category != nil {
			revision.Category = strings.TrimSpace(*fields.Category)
			if revision.Category == previous.Category {
				revision.CategoryID = previous.CategoryID
			}
		} else if previous.CategoryID != 0 {
			revision.CategoryID, revision.Category = previous.CategoryID, previous.Category
		}
		return nil
	}
	if *fields.CategoryID == 0 {
		return nil
	}
	var category model.ArticleCategory
	err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id, name, status").Take(&category, *fields.CategoryID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return e.NewBusinessError(e.InvalidParameter, "文章类目不存在")
	}
	if err != nil {
		return err
	}
	revision.CategoryID, revision.Category = category.ID, category.Name
	if category.Status == 0 {
		if category.ID != previous.CategoryID {
			return e.NewBusinessError(e.InvalidParameter, "不能新增停用的文章类目")
		}
		revision.Category = previous.Category
	}
	return nil
}
