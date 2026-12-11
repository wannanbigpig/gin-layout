package query_builder

import "strings"

// QueryBuilder 收集查询条件及其绑定参数，供 GORM 查询使用。
type QueryBuilder struct {
	conditions []string // 等待合并的 SQL 条件片段
	args       []any    // 与各条件占位符顺序一致的绑定值
}

// New 创建可逐项累加筛选条件的查询构建器。
func New() *QueryBuilder {
	return &QueryBuilder{
		conditions: make([]string, 0),
		args:       make([]any, 0),
	}
}

// AddCondition 追加非空 SQL 条件及其绑定参数。
func (qb *QueryBuilder) AddCondition(cond string, args ...any) *QueryBuilder {
	if cond != "" {
		qb.conditions = append(qb.conditions, cond)
		qb.args = append(qb.args, args...)
	}
	return qb
}

// AddLike 为非空字符串添加包含匹配的 LIKE 条件。
func (qb *QueryBuilder) AddLike(field, value string) *QueryBuilder {
	if value != "" {
		qb.conditions = append(qb.conditions, field+" like ?")
		qb.args = append(qb.args, "%"+value+"%")
	}
	return qb
}

// AddEq 为已提供的字段值添加等值匹配条件。
func (qb *QueryBuilder) AddEq(field string, value any) *QueryBuilder {
	if hasValue(value) {
		qb.conditions = append(qb.conditions, field+" = ?")
		qb.args = append(qb.args, value)
	}
	return qb
}

// AddIn 为非空 ID 列表添加 IN 条件。
func (qb *QueryBuilder) AddIn(field string, values []uint) *QueryBuilder {
	if len(values) > 0 {
		qb.conditions = append(qb.conditions, field+" IN (?)")
		qb.args = append(qb.args, values)
	}
	return qb
}

// AddExists 为非空子查询添加 EXISTS 条件。
func (qb *QueryBuilder) AddExists(subQuery string) *QueryBuilder {
	if subQuery != "" {
		qb.conditions = append(qb.conditions, "EXISTS ("+subQuery+")")
	}
	return qb
}

// AddConditionf 将带占位符的条件和参数追加到查询。
func (qb *QueryBuilder) AddConditionf(cond string, args ...any) *QueryBuilder {
	return qb.AddCondition(cond, args...)
}

// AddKeywordLike 在指定字段之间以 OR 组合关键词的模糊匹配条件。
func (qb *QueryBuilder) AddKeywordLike(keyword string, fields ...string) *QueryBuilder {
	if keyword == "" || len(fields) == 0 {
		return qb
	}

	clauses := make([]string, 0, len(fields))
	for range fields {
		qb.args = append(qb.args, "%"+keyword+"%")
	}
	for _, field := range fields {
		clauses = append(clauses, field+" like ?")
	}
	qb.conditions = append(qb.conditions, "("+strings.Join(clauses, " OR ")+")")
	return qb
}

// Build 用 AND 拼接所有条件，并返回与占位符对应的参数。
func (qb *QueryBuilder) Build() (string, []any) {
	if len(qb.conditions) == 0 {
		return "", nil
	}
	return strings.Join(qb.conditions, " AND "), qb.args
}

// hasValue 判断可选筛选值是否已提供，区分空指针、空字符串和数值零。
func hasValue(value any) bool {
	if value == nil {
		return false
	}

	switch typed := value.(type) {
	case string:
		return typed != ""
	case *string:
		return typed != nil && *typed != ""
	case *int8:
		return typed != nil
	case *uint8:
		return typed != nil
	case *uint:
		return typed != nil
	case *int:
		return typed != nil
	default:
		return true
	}
}
