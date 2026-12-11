package form

// DashboardStatisticsQuery 指定工作台趋势统计的起止日期，包含首尾两天。筛选时须同时提供两个日期。
type DashboardStatisticsQuery struct {
	StartDate string `form:"start_date" json:"start_date" binding:"omitempty,datetime=2006-01-02" label:"开始日期"` // 统计开始日期
	EndDate   string `form:"end_date" json:"end_date" binding:"omitempty,datetime=2006-01-02" label:"结束日期"`     // 统计结束日期
}

// NewDashboardStatisticsQuery 创建工作台统计指标的日期范围查询参数。
func NewDashboardStatisticsQuery() *DashboardStatisticsQuery {
	return &DashboardStatisticsQuery{}
}
