package model

import (
	"fmt"
	"regexp"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// BaseModelInterface 约束通用列表查询所接受的模型指针及其计数、分页和连接方法。
type BaseModelInterface[T any] interface {
	// Count 按条件和绑定参数统计模型记录数。
	Count(condition string, args ...any) (int64, error)
	// Paginate 返回可应用到 GORM 查询的分页条件。
	Paginate(page, perPage int) func(*gorm.DB) *gorm.DB
	// TableName 返回列表查询所用业务模型的表名。
	TableName() string
	// GetDB 获取当前模型使用的数据库连接，可指定查询所绑定的模型。
	GetDB(...any) (*gorm.DB, error)
	*T
}

// ListOptionalParams 定义列表查询的可选参数。
type ListOptionalParams struct {
	SelectFields  []string                              // 列表需要返回的列
	Preload       map[string]func(db *gorm.DB) *gorm.DB // 按关联名称预加载，可为各关联指定查询条件
	AllPreLoad    bool                                  // 预加载全部直接关联，启用后忽略 Preload 的逐项设置
	OrderBy       string                                // 列表排序，默认按 id 降序
	OrderAllowMap map[string]struct{}                   // 可排序的列名集合，留空时仅校验标识符格式
	Joins         []string                              // 查询调用方定义的关联子句
	Distinct      string                                // 列表结果用于去重的列
	CountDistinct string                                // 统计总数时用于去重的列，适用于一对多关联
}

// orderByPattern 匹配单个排序列及其可选表名、排序方向。
var orderByPattern = regexp.MustCompile(`(?i)^([a-z_][a-z0-9_]*)(?:\.([a-z_][a-z0-9_]*))?(?:\s+(asc|desc))?$`)

// selectFieldPattern 匹配普通列名或带表名的列名，用于校验去重字段。
var selectFieldPattern = regexp.MustCompile(`(?i)^([a-z_][a-z0-9_]*)(?:\.([a-z_][a-z0-9_]*))?$`)

// normalizeOrderBy 校验排序列及方向，并按允许字段整理为可用于查询的排序表达式。
func normalizeOrderBy(orderBy string, allowed map[string]struct{}) (string, error) {
	orderBy = strings.TrimSpace(orderBy)
	if orderBy == "" {
		return "", nil
	}

	parts := strings.Split(orderBy, ",")
	res := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}

		// 排序列和方向不能通过 SQL 占位符绑定，先限制表达式形状，再校验调用方允许的列。
		matches := orderByPattern.FindStringSubmatch(part)
		if len(matches) == 0 {
			return "", fmt.Errorf("invalid order by clause: %s", part)
		}

		field := matches[1]
		column := field
		if matches[2] != "" {
			column = matches[2]
			field += "." + column
		}

		if len(allowed) > 0 {
			if _, ok := allowed[column]; !ok {
				return "", fmt.Errorf("order field not allowed: %s", column)
			}
		}

		direction := "ASC"
		if strings.EqualFold(matches[3], "desc") {
			direction = "DESC"
		}
		res = append(res, fmt.Sprintf("%s %s", field, direction))
	}

	if len(res) == 0 {
		return "", nil
	}
	return strings.Join(res, ", "), nil
}

// normalizeSelectFields 校验并整理逗号分隔的查询字段，拒绝不符合格式的表达式。
func normalizeSelectFields(fields string) (string, error) {
	fields = strings.TrimSpace(fields)
	if fields == "" {
		return "", nil
	}

	parts := strings.Split(fields, ",")
	res := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}

		matches := selectFieldPattern.FindStringSubmatch(part)
		if len(matches) == 0 {
			return "", fmt.Errorf("invalid select field: %s", part)
		}
		if matches[2] != "" {
			res = append(res, fmt.Sprintf("%s.%s", matches[1], matches[2]))
			continue
		}
		res = append(res, matches[1])
	}
	if len(res) == 0 {
		return "", nil
	}
	return strings.Join(res, ", "), nil
}

// buildListQuery 根据连接、筛选和去重选项构造列表查询，供分页和计数复用。
func buildListQuery[T any, M BaseModelInterface[T]](model M, condition string, args []any, listParams ListOptionalParams) (*gorm.DB, error) {
	query, err := model.GetDB(model)
	if err != nil {
		return nil, err
	}

	if len(listParams.Joins) > 0 {
		for _, join := range listParams.Joins {
			query = query.Joins(join)
		}
	}

	if condition != "" {
		query = query.Where(condition, args...)
	}

	if listParams.Distinct != "" {
		distinctFields, err := normalizeSelectFields(listParams.Distinct)
		if err != nil {
			return nil, err
		}
		if distinctFields != "" {
			query = query.Distinct(distinctFields)
		}
	}

	if len(listParams.SelectFields) > 0 {
		query = query.Select(listParams.SelectFields)
	}

	if listParams.OrderBy != "" {
		safeOrderBy, err := normalizeOrderBy(listParams.OrderBy, listParams.OrderAllowMap)
		if err != nil {
			return nil, err
		}
		if safeOrderBy != "" {
			query = query.Order(safeOrderBy)
		} else {
			query = query.Order("id desc")
		}
	} else {
		query = query.Order("id desc")
	}

	if listParams.AllPreLoad {
		query = query.Preload(clause.Associations)
	} else if len(listParams.Preload) > 0 {
		for key, value := range listParams.Preload {
			if value == nil {
				query = query.Preload(key)
			} else {
				query = query.Preload(key, value)
			}
		}
	}

	return query, nil
}

// countListTotal 根据列表条件统计记录总数，支持按指定字段去重计数。
func countListTotal[T any, M BaseModelInterface[T]](model M, baseQuery *gorm.DB, condition string, args []any, listParams ListOptionalParams) (int64, error) {
	// 关联表可能使同一业务记录出现多行，按调用方给定的列去重后再统计。
	if listParams.CountDistinct != "" {
		countDistinctFields, err := normalizeSelectFields(listParams.CountDistinct)
		if err != nil {
			return 0, err
		}
		if countDistinctFields == "" {
			return 0, fmt.Errorf("count distinct fields are required")
		}
		countQuery := baseQuery
		if condition != "" {
			countQuery = countQuery.Where(condition, args...)
		}
		var total int64
		err = countQuery.Model(model).
			Select(fmt.Sprintf("COUNT(DISTINCT %s)", countDistinctFields)).
			Scan(&total).Error
		return total, err
	}

	if len(listParams.Joins) > 0 {
		countQuery := baseQuery
		if condition != "" {
			countQuery = countQuery.Where(condition, args...)
		}
		var total int64
		err := countQuery.Model(model).Count(&total).Error
		return total, err
	}

	if condition != "" {
		return model.Count(condition, args...)
	}
	return model.Count("")
}

// ListPageE 按条件分页查询列表，并返回总数与结果集。
func ListPageE[T any, M BaseModelInterface[T]](model M, page, perPage int, condition string, args []any, optional ...ListOptionalParams) (int64, []*T, error) {
	if condition != "" {
		condition = utils.TrimPrefixAndSuffixAND(condition)
	}

	var listParams ListOptionalParams
	if len(optional) > 0 {
		listParams = optional[0]
	}

	baseQuery, err := model.GetDB(model)
	if err != nil {
		return 0, nil, err
	}
	if len(listParams.Joins) > 0 {
		for _, join := range listParams.Joins {
			baseQuery = baseQuery.Joins(join)
		}
	}

	total, err := countListTotal(model, baseQuery, condition, args, listParams)
	if err != nil || total == 0 {
		return total, nil, err
	}

	query, err := buildListQuery(model, condition, args, listParams)
	if err != nil {
		return total, nil, err
	}
	query = query.Scopes(model.Paginate(page, perPage))

	res := make([]*T, 0, perPage)
	err = query.Find(&res).Error
	if err != nil {
		return total, nil, err
	}
	return total, res, nil
}

// ListE 按条件查询列表，支持预加载、排序、字段选择等可选参数。
func ListE[T any, M BaseModelInterface[T]](model M, condition string, args []any, optional ...ListOptionalParams) ([]*T, error) {
	if condition != "" {
		condition = utils.TrimPrefixAndSuffixAND(condition)
	}

	var listParams ListOptionalParams
	if len(optional) > 0 {
		listParams = optional[0]
	}

	query, err := buildListQuery(model, condition, args, listParams)
	if err != nil {
		return nil, err
	}

	var res []*T
	err = query.Find(&res).Error
	if err != nil {
		return nil, err
	}
	return res, nil
}

// VerifyExistingIDs 返回输入 ID 中数据库实际存在的 ID 列表。
func VerifyExistingIDs[T any, M BaseModelInterface[T]](model M, ids []uint) ([]uint, error) {
	if len(ids) == 0 {
		return ids, nil
	}

	var existIds []uint
	db, err := model.GetDB(model)
	if err != nil {
		return nil, err
	}
	if err := db.Where("id IN (?)", ids).Pluck("id", &existIds).Error; err != nil {
		return nil, err
	}

	return existIds, nil
}

// ExtractColumnsByCondition 按条件提取指定列的值列表。
func ExtractColumnsByCondition[T any, M BaseModelInterface[T], R any](model M, column string, condition string, args ...any) ([]R, error) {
	var columns []R
	if condition == "" {
		return nil, fmt.Errorf("condition is required")
	}
	if column == "" {
		return nil, fmt.Errorf("column name is required")
	}

	db, err := model.GetDB(model)
	if err != nil {
		return nil, err
	}
	if err := db.Where(condition, args...).Pluck(column, &columns).Error; err != nil {
		return nil, err
	}

	return columns, nil
}
