// Package taxonomy 提供公共标签与文章类目的后台维护。
package taxonomy

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// Catalog 指定维护的目录与标签业务范围，均由服务端路由选择。
type Catalog struct {
	category bool   // true=文章类目，false=共享标签表
	scoped   bool   // true=仅可访问指定业务类型的标签
	business string // scoped 为 true 时使用的业务标识
}

var (
	// Tags 表示按业务类型区分的公共标签目录。
	Tags = Catalog{}
	// ArticleCategories 表示文章的单选类目目录。
	ArticleCategories = Catalog{category: true}
)

// BusinessTags 限定共享标签目录的业务范围，供各业务的管理路由复用。
func BusinessTags(businessType string) Catalog {
	return Catalog{scoped: true, business: businessType}
}

// ErrTagNameWriteConflict 表示新建标签与并发写入冲突，调用方须结束事务后重新查询候选。
var ErrTagNameWriteConflict = errors.New("tag creation conflicted with a concurrent write")

// TagNames 保存手填标签和事务外查到的候选主键，包含已选标签；候选需在写事务内复核。
type TagNames struct {
	businessType string   // 调用方指定的标签业务类型
	names        []string // 去除首尾空白的手填名称，保留原始顺序
	candidateIDs []uint   // 写事务开始前查到的已选和同名标签主键
}

// FindTagNames 在写事务外查找已选和同名标签主键，避免受文章写事务中旧快照影响。
func FindTagNames(db *gorm.DB, businessType string, input []string, selectedIDs []uint) (TagNames, error) {
	if len(input) == 0 {
		return TagNames{}, nil
	}
	tags := TagNames{businessType: businessType, names: make([]string, len(input))}
	for i, value := range input {
		tags.names[i] = strings.TrimSpace(value)
		if tags.names[i] == "" {
			// 名称校验仍由写事务按原有的文章字段校验顺序返回。
			return tags, nil
		}
	}
	query := db.Model(&model.Tag{}).Where("business_type = ?", businessType)
	if len(selectedIDs) != 0 {
		query = query.Where("(name IN ? OR id IN ?)", tags.names, selectedIDs)
	} else {
		query = query.Where("name IN ?", tags.names)
	}
	err := query.Pluck("id", &tags.candidateIDs).Error
	return tags, err
}

// Resolve 在同一主键顺序中保护显式选择和手填候选，再创建缺少的标签，按手填顺序返回 ID。
func (tags TagNames) Resolve(tx *gorm.DB) ([]uint, error) {
	if len(tags.names) == 0 {
		return nil, nil
	}
	for _, name := range tags.names {
		if name == "" {
			return nil, e.NewBusinessError(e.InvalidParameter, "标签名称不能为空")
		}
	}
	byName := make(map[string]uint, len(tags.names))
	if len(tags.candidateIDs) != 0 {
		query := tx.Model(&model.Tag{}).Clauses(clause.Locking{Strength: "SHARE"})
		if tx.Dialector.Name() == "mysql" {
			query = query.Table("`tag` FORCE INDEX (`PRIMARY`)")
		}
		var rows []model.Tag
		// 改名先锁旧主键再改唯一键，显式选择也要在插入新名称前按主键保护。
		// 预查不到的 ID 留到最终校验，避免在插入前锁住不属于任何标签的主键间隙。
		if err := query.Select("id, name").Where("id IN ? AND business_type = ?", tags.candidateIDs, tags.businessType).
			Order("id").Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			name := strings.TrimRight(row.Name, " ")
			// utf8mb4_bin 忽略尾部空格，旧数据只有精确名称匹配才返回 ID。
			if name == row.Name {
				byName[name] = row.ID
			} else {
				byName[name] = 0
			}
		}
	}
	ordered := slices.Clone(tags.names)
	slices.Sort(ordered)
	for _, name := range slices.Compact(ordered) {
		if _, found := byName[name]; found {
			continue
		}
		record := model.Tag{BusinessType: tags.businessType, Name: name, Status: global.Yes}
		if err := tx.Create(&record).Error; err != nil {
			var mysqlErr *mysql.MySQLError
			if errors.Is(err, gorm.ErrDuplicatedKey) || errors.As(err, &mysqlErr) && (mysqlErr.Number == 1062 || mysqlErr.Number == 1213) {
				// 唯一键冲突可能留下索引锁，结束事务后才能按主键重新定位。
				return nil, errors.Join(ErrTagNameWriteConflict, err)
			}
			return nil, err
		}
		byName[name] = record.ID
	}
	ids := make([]uint, len(tags.names))
	for i, name := range tags.names {
		ids[i] = byName[name]
	}
	return ids, nil
}

// TagBusinessTypes 返回文章类型和所有未删除标签的业务标识，停用标签仍可在管理页筛选。
func TagBusinessTypes(ctx context.Context) (*resources.TagBusinessTypes, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	var others []string
	err = db.WithContext(ctx).Model(model.NewTag()).Distinct("business_type").
		Where("business_type NOT IN ?", []string{"", model.TagBusinessTypeArticle}).
		Order("business_type ASC").Pluck("business_type", &others).Error
	if err != nil {
		return nil, err
	}
	return &resources.TagBusinessTypes{Types: append([]string{model.TagBusinessTypeArticle}, others...)}, nil
}

// model 返回当前目录对应的数据库模型。
func (c Catalog) model() any {
	if c.category {
		return model.NewArticleCategory()
	}
	return model.NewTag()
}

// query 由路由选定数据表及业务范围，列表统计、行锁和写操作共用同一范围。
func (c Catalog) query(db *gorm.DB) *gorm.DB {
	q := db.Model(c.model())
	if c.scoped {
		return q.Where("business_type = ?", c.business)
	}
	return q
}

// selectRows 从已限定目录范围的查询中读取展示字段，标签额外读取业务类型。
func (c Catalog) selectRows(q *gorm.DB) *gorm.DB {
	columns := "id, name, status, sort, created_at, updated_at"
	if !c.category {
		columns += ", business_type"
	}
	return q.Select(columns)
}

// List 按名称、状态及标签业务类型分页查询目录项。
func (c Catalog) List(ctx context.Context, p *form.TaxonomyList) (*resources.Collection, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	q := c.query(db.WithContext(ctx))
	if keyword := strings.TrimSpace(p.Keyword); keyword != "" {
		q = q.Where("name LIKE ?", "%"+keyword+"%")
	}
	if p.Status != nil {
		q = q.Where("status = ?", *p.Status)
	}
	if p.BusinessType != "" {
		if c.category || (c.scoped && p.BusinessType != c.business) {
			return nil, e.NewBusinessError(e.InvalidParameter)
		}
		if !c.scoped {
			q = q.Where("business_type = ?", p.BusinessType)
		}
	}
	var total int64
	if err = q.Count(&total).Error; err != nil {
		return nil, err
	}
	var rows []resources.TaxonomyItem
	err = c.selectRows(q).Scopes((&model.BaseModel{}).Paginate(p.Page, p.PerPage)).
		Order("sort DESC, id DESC").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return resources.ToRawCollection(p.Page, p.PerPage, total, rows), nil
}

// auditRules 定义目录项审计差异中保留的字段及状态文案。
var auditRules = []auditdiff.FieldRule{
	{Field: "id", Label: "ID"}, {Field: "name", Label: "名称"}, {Field: "business_type", Label: "业务类型"},
	{Field: "sort", Label: "排序"}, {Field: "status", Label: "状态", ValueLabels: map[string]string{"1": "启用", "0": "停用"}},
}

// snapshot 提取目录项的可审计字段，标签额外包含业务类型。
func snapshot(row resources.TaxonomyItem) map[string]any {
	s := map[string]any{"id": row.ID, "name": row.Name, "sort": row.Sort, "status": row.Status}
	if row.BusinessType != "" {
		s["business_type"] = row.BusinessType
	}
	return s
}

// applyFields 清理并校验名称、保持业务类型，按请求更新排序和启停状态。
func applyFields(row *resources.TaxonomyItem, p *form.TaxonomyFields) error {
	row.Name = strings.TrimSpace(p.Name)
	if row.Name == "" || (p.BusinessType != "" && p.BusinessType != row.BusinessType) {
		return e.NewBusinessError(e.InvalidParameter)
	}
	if p.Sort != nil {
		row.Sort = *p.Sort
	}
	if p.Status != nil {
		row.Status = *p.Status
	}
	return nil
}

// writeError 将同一目录中重复名称的唯一键冲突转换为业务错误。
func writeError(err error) error {
	var dup *mysql.MySQLError
	if errors.Is(err, gorm.ErrDuplicatedKey) || errors.As(err, &dup) && dup.Number == 1062 {
		return e.NewBusinessError(e.InvalidParameter, "当前目录中已有同名记录")
	}
	return err
}

// writeCatalog 在事务内复核鉴权版本，使目录写入与离岗等权限调整按同一版本行排定提交顺序。
func writeCatalog(ctx context.Context, write func(*gorm.DB) error) error {
	db, err := model.GetDB()
	if err != nil {
		return err
	}
	return access.RunInTransaction(db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := access.VerifyOperationForWrite(ctx, tx); err != nil {
			return err
		}
		return write(tx)
	})
}

// Create 创建标签或文章类目，返回新增记录的审计差异。
func (c Catalog) Create(ctx context.Context, p *form.TaxonomyFields) (string, error) {
	row := resources.TaxonomyItem{Status: global.Yes}
	if !c.category {
		row.BusinessType = p.BusinessType
		if c.scoped {
			row.BusinessType = c.business
		}
		if row.BusinessType == "" {
			return "", e.NewBusinessError(e.InvalidParameter, "请选择标签业务类型")
		}
	}
	if err := applyFields(&row, p); err != nil {
		return "", err
	}
	err := writeCatalog(ctx, func(tx *gorm.DB) error {
		if !c.category {
			record := model.Tag{Name: row.Name, Status: row.Status, Sort: row.Sort, BusinessType: row.BusinessType}
			err := tx.Create(&record).Error
			row.ID = record.ID
			return err
		}
		record := model.ArticleCategory{Name: row.Name, Status: row.Status, Sort: row.Sort}
		err := tx.Create(&record).Error
		row.ID = record.ID
		return err
	})
	if err != nil {
		return "", writeError(err)
	}
	return auditdiff.Marshal(auditdiff.BuildFieldDiff(nil, snapshot(row), auditRules)), nil
}

// mutate 和新修订的共享锁使用相同的目录主键，防止同时删除和挂入修订。
func (c Catalog) mutate(ctx context.Context, id uint, change func(*gorm.DB, *resources.TaxonomyItem) (map[string]any, error)) (string, error) {
	var before, after map[string]any
	err := writeCatalog(ctx, func(tx *gorm.DB) error {
		var row resources.TaxonomyItem
		err := c.selectRows(c.query(tx)).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return e.NewBusinessError(e.NotFound)
		}
		if err != nil {
			return err
		}
		before = snapshot(row)
		after, err = change(tx, &row)
		return err
	})
	if err != nil {
		return "", err
	}
	return auditdiff.Marshal(auditdiff.BuildFieldDiff(before, after, auditRules)), nil
}

// Update 在锁定目录项后修改其资料，并返回审计差异。
func (c Catalog) Update(ctx context.Context, id uint, p *form.TaxonomyFields) (string, error) {
	return c.mutate(ctx, id, func(tx *gorm.DB, row *resources.TaxonomyItem) (map[string]any, error) {
		if err := applyFields(row, p); err != nil {
			return nil, err
		}
		err := c.query(tx).Where("id = ?", id).Updates(map[string]any{"name": row.Name, "sort": row.Sort, "status": row.Status}).Error
		return snapshot(*row), writeError(err)
	})
}

// Delete 检查文章历史修订中的引用，删除未被使用的目录项并返回审计差异。
func (c Catalog) Delete(ctx context.Context, id uint) (string, error) {
	return c.mutate(ctx, id, func(tx *gorm.DB, row *resources.TaxonomyItem) (map[string]any, error) {
		if c.category || row.BusinessType == model.TagBusinessTypeArticle {
			refs := tx.Model(&model.ArticleRevision{})
			if c.category {
				refs = refs.Where("category_id = ?", id)
			} else {
				refs = refs.Where("JSON_CONTAINS(tags, JSON_OBJECT('id', CAST(? AS UNSIGNED)))", id)
			}
			var used []uint
			if err := refs.Limit(1).Pluck("id", &used).Error; err != nil {
				return nil, err
			}
			if len(used) != 0 {
				return nil, e.NewBusinessError(e.InvalidParameter, "文章版本仍在使用此项，可将其停用")
			}
		}
		return nil, c.query(tx).Delete(c.model(), id).Error
	})
}

// DeleteBusinessTag 仅允许删除本业务的标签，客户端显式指定的类型必须与路由一致。
func (c Catalog) DeleteBusinessTag(ctx context.Context, p *form.BusinessTagDelete) (string, error) {
	if !c.scoped || (p.BusinessType != "" && p.BusinessType != c.business) {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	return c.Delete(ctx, p.ID)
}
