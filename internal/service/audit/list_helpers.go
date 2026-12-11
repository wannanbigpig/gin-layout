package audit

import (
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// logListQuery 组合审计日志列表使用的 SQL 筛选条件。
type logListQuery struct {
	*query_builder.QueryBuilder // 组合日志查询条件与绑定参数
}

// newLogListQuery 创建用于组合日志列表筛选条件的查询构造器。
func newLogListQuery() *logListQuery {
	return &logListQuery{QueryBuilder: query_builder.New()}
}

// addEq 向日志查询追加字段等值筛选。
func (q *logListQuery) addEq(field string, value any) *logListQuery {
	q.QueryBuilder.AddEq(field, value)
	return q
}

// addLike 向日志查询追加字段模糊匹配条件。
func (q *logListQuery) addLike(field, value string) *logListQuery {
	q.QueryBuilder.AddLike(field, value)
	return q
}

// addCondition 向日志查询追加带绑定参数的自定义条件。
func (q *logListQuery) addCondition(condition string, args ...any) *logListQuery {
	q.QueryBuilder.AddCondition(condition, args...)
	return q
}

// addCreatedAtRange 将可解析的起止时间转换为日志创建时间的筛选条件。
func (q *logListQuery) addCreatedAtRange(startTime, endTime string) *logListQuery {
	if t, ok := utils.ParseTimeBoundary(startTime); ok {
		q.QueryBuilder.AddCondition("created_at >= ?", t)
	}
	if t, ok := utils.ParseTimeBoundary(endTime); ok {
		q.QueryBuilder.AddCondition("created_at <= ?", t)
	}
	return q
}
