package taskcenter

import (
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// listQuery 封装任务列表使用的查询条件构造器。
type listQuery struct {
	*query_builder.QueryBuilder // 组合任务列表查询条件与绑定参数
}

// newListQuery 创建任务列表使用的查询条件构造器。
func newListQuery() *listQuery {
	return &listQuery{QueryBuilder: query_builder.New()}
}

// addEq 向任务列表查询追加字段等值筛选。
func (q *listQuery) addEq(field string, value any) *listQuery {
	if code, ok := value.(uint8); ok && code == 0 {
		return q
	}
	q.QueryBuilder.AddEq(field, value)
	return q
}

// addLike 向任务列表查询追加字段模糊匹配条件。
func (q *listQuery) addLike(field, value string) *listQuery {
	q.QueryBuilder.AddLike(field, value)
	return q
}

// addTimeRange 按创建或结束时间追加任务区间筛选，默认使用创建时间。
func (q *listQuery) addTimeRange(basis uint8, startTime, endTime string) *listQuery {
	field := "created_at"
	if basis == form.TaskRunTimeBasisFinishedAt {
		field = "finished_at"
	}
	if t, ok := utils.ParseTimeBoundary(startTime); ok {
		q.QueryBuilder.AddCondition(field+" >= ?", t)
	}
	if t, ok := utils.ParseTimeBoundary(endTime); ok {
		q.QueryBuilder.AddCondition(field+" <= ?", t)
	}
	return q
}
