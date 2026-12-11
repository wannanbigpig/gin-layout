package dashboard

import (
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/logger"
)

// statisticsWindowDays 是未指定日期范围时统计的天数。
const statisticsWindowDays = 7

// statisticsMaxWindowDays 是允许查询的最长统计窗口天数。
const statisticsMaxWindowDays = 90

// Statistics 汇总选定日期窗口内的趋势、错误、响应时间和存储数据。
type Statistics struct {
	WindowDays   int                `json:"window_days"`             // 统计窗口包含的自然日天数
	WindowStart  string             `json:"window_start"`            // 统计起始日期，格式 YYYY-MM-DD
	WindowEnd    string             `json:"window_end"`              // 统计日期范围最后一天的结束时刻，格式 RFC 3339
	GeneratedAt  string             `json:"generated_at"`            // 生成统计结果的时间，格式 RFC 3339
	Summary      StatisticsSummary  `json:"summary"`                 // 所选时段的请求、登录及存储汇总
	Trend        StatisticsTrend    `json:"trend"`                   // 按日排列的统计数据
	ResponseTime *ResponseTimeStats `json:"response_time,omitempty"` // 请求耗时分布与平均耗时
	Errors       ErrorDistribution  `json:"errors"`                  // 错误分类与计数
	Storage      *StorageStats      `json:"storage,omitempty"`       // 文件存储用量与类型分布
}

// StatisticsSummary 保存窗口内的请求、登录、错误总数及响应耗时等汇总指标。
type StatisticsSummary struct {
	TotalRequests         int64   `json:"total_requests"`           // 统计窗口内的请求总数
	TotalErrors           int64   `json:"total_errors"`             // 统计窗口内的错误总数
	TotalLogins           int64   `json:"total_logins"`             // 统计窗口内的登录总数
	AvgResponseMs         float64 `json:"avg_response_ms"`          // 统计窗口内请求的平均响应毫秒数
	StorageTotalCount     int64   `json:"storage_total_count"`      // 纳入统计的文件数
	StorageTotalSizeBytes int64   `json:"storage_total_size_bytes"` // 当前统计文件的总字节数
}

// StatisticsTrend 按日组织运营统计趋势。
type StatisticsTrend struct {
	Days []StatisticsTrendDay `json:"days"` // 按日期顺序返回的趋势数据
}

// StatisticsTrendDay 保存同一天的请求数、错误数和登录数。
type StatisticsTrendDay struct {
	Date         string `json:"date"`          // 该条趋势对应的自然日
	RequestCount int64  `json:"request_count"` // 当日请求总数
	ErrorCount   int64  `json:"error_count"`   // 当日错误请求数
	LoginCount   int64  `json:"login_count"`   // 当日登录次数
}

// ErrorDistribution 汇总错误总数，并按类别、HTTP 状态码及业务码分组。
type ErrorDistribution struct {
	Total          int64                 `json:"total"`            // 统计窗口内失败的请求数，每次请求最多计一次；同一请求可出现在多个错误分类中
	Categories     []ErrorCategoryBucket `json:"categories"`       // 按错误类型拆分的统计项
	StatusCode     []ErrorCodeBucket     `json:"status_codes"`     // 按 HTTP 响应状态码汇总的错误次数
	BizStatusCodes []ErrorCodeBucket     `json:"biz_status_codes"` // 按非零操作结果码分组，未使用统一响应的 HTTP 错误按实际状态码计入
}

// ErrorCategoryBucket 保存一类错误的展示标识、名称和数量。
type ErrorCategoryBucket struct {
	Key   uint8  `json:"key"`   // 错误分类，1=HTTP 4xx，2=HTTP 5xx，3=业务失败
	Title string `json:"title"` // 错误分类的展示名称
	Count int64  `json:"count"` // 归入此分类的错误次数
}

// Statistics 查询默认日期区间内的工作台统计。
func (s *OverviewService) Statistics() (*Statistics, error) {
	return s.StatisticsRange("", "")
}

// StatisticsRange 汇总包含起止日期的运营统计，两端日期均省略时沿用最近七天。
func (s *OverviewService) StatisticsRange(startDate string, endDate string) (*Statistics, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	start, end, err := normalizeStatisticsRange(startDate, endDate, now)
	if err != nil {
		return nil, err
	}
	return buildStatisticsRange(db, now, start, end)
}

// buildStatistics 以给定日期为终点构造默认窗口内的统计数据。
func buildStatistics(db *gorm.DB, now time.Time) (*Statistics, error) {
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	return buildStatisticsRange(db, now, todayStart.AddDate(0, 0, -(statisticsWindowDays-1)), todayStart)
}

// buildStatisticsRange 汇总指定日期区间的趋势、错误分布及业务状态码等统计数据。
func buildStatisticsRange(db *gorm.DB, now time.Time, windowStart time.Time, inclusiveEnd time.Time) (*Statistics, error) {
	windowEnd := inclusiveEnd.AddDate(0, 0, 1)
	windowDays := calendarDays(windowStart, windowEnd)

	trendData, err := buildTrendDataRange(db, windowStart, windowEnd)
	if err != nil {
		return nil, err
	}
	trend := StatisticsTrend{Days: make([]StatisticsTrendDay, 0, windowDays)}
	for i, date := range trendData.Dates {
		trend.Days = append(trend.Days, StatisticsTrendDay{
			Date: date, RequestCount: trendData.Requests[i],
			ErrorCount: trendData.Errors[i], LoginCount: trendData.Logins[i],
		})
	}

	responseTime := buildResponseTimeStats(db, windowStart, windowEnd)
	errors := buildErrorDistribution(db, windowStart, windowEnd)
	storage := buildStorageStats(db)

	summary := StatisticsSummary{}
	for _, day := range trend.Days {
		summary.TotalRequests += day.RequestCount
		summary.TotalErrors += day.ErrorCount
		summary.TotalLogins += day.LoginCount
	}
	if responseTime != nil {
		summary.AvgResponseMs = responseTime.AvgMs
	}
	if storage != nil {
		summary.StorageTotalCount = storage.TotalCount
		summary.StorageTotalSizeBytes = storage.TotalSizeBytes
	}

	return &Statistics{
		WindowDays:   windowDays,
		WindowStart:  windowStart.Format("2006-01-02"),
		WindowEnd:    windowEnd.Add(-time.Nanosecond).Format(time.RFC3339),
		GeneratedAt:  now.Format(time.RFC3339),
		Summary:      summary,
		Trend:        trend,
		ResponseTime: responseTime,
		Errors:       errors,
		Storage:      storage,
	}, nil
}

// normalizeStatisticsRange 解析并校验统计起止日期，缺省时采用默认统计窗口。
func normalizeStatisticsRange(startDate string, endDate string, now time.Time) (time.Time, time.Time, error) {
	startDate = strings.TrimSpace(startDate)
	endDate = strings.TrimSpace(endDate)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if startDate == "" && endDate == "" {
		return today.AddDate(0, 0, -(statisticsWindowDays - 1)), today, nil
	}
	if startDate == "" || endDate == "" {
		return time.Time{}, time.Time{}, e.NewBusinessError(e.InvalidParameter, "开始日期和结束日期必须同时提供")
	}
	start, startErr := time.ParseInLocation("2006-01-02", startDate, now.Location())
	end, endErr := time.ParseInLocation("2006-01-02", endDate, now.Location())
	if startErr != nil || endErr != nil {
		return time.Time{}, time.Time{}, e.NewBusinessError(e.InvalidParameter, "统计日期格式必须为 YYYY-MM-DD")
	}
	if end.Before(start) {
		return time.Time{}, time.Time{}, e.NewBusinessError(e.InvalidParameter, "统计结束日期不能早于开始日期")
	}
	if end.After(start.AddDate(0, 0, statisticsMaxWindowDays-1)) {
		return time.Time{}, time.Time{}, e.NewBusinessError(e.InvalidParameter, "统计时间范围不能超过90天")
	}
	return start, end, nil
}

// calendarDays 计算从起始日期到结束日期之前的自然日数。
func calendarDays(start time.Time, exclusiveEnd time.Time) int {
	days := 0
	for current := start; current.Before(exclusiveEnd); current = current.AddDate(0, 0, 1) {
		days++
	}
	return days
}

// buildErrorDistribution 按 HTTP 客户端错误、服务端错误及业务失败等类别汇总错误分布。
func buildErrorDistribution(db *gorm.DB, start time.Time, end time.Time) ErrorDistribution {
	distribution := ErrorDistribution{
		Categories: []ErrorCategoryBucket{
			{Key: 1, Title: "HTTP 4xx"},
			{Key: 2, Title: "HTTP 5xx"},
			{Key: 3, Title: "业务失败"},
		},
		StatusCode:     buildErrorCodeStats(db, start, end, true),
		BizStatusCodes: buildBizStatusCodeStats(db, start, end, true),
	}
	if db == nil {
		return distribution
	}

	// 统计日期范围内的失败请求总量，作为错误分布的总数。
	type categoryCount struct {
		ErrorRequests int64 // 汇总表中的错误请求数
	}
	var counts categoryCount
	if err := db.Table("daily_request_stats").
		Select("COALESCE(SUM(error_requests), 0) AS error_requests").
		Where("date >= ? AND date < ?", statsDateKey(start), statsDateKey(end)).
		Scan(&counts).Error; err != nil {
		logger.Warn("query daily_request_stats error distribution failed", zap.Error(err))
	}

	for _, bucket := range distribution.StatusCode {
		if bucket.StatusCode >= 400 && bucket.StatusCode < 500 {
			distribution.Categories[0].Count += bucket.Count
		}
		if bucket.StatusCode >= 500 {
			distribution.Categories[1].Count += bucket.Count
		}
	}
	bizFailureTotal := int64(0)
	for _, bucket := range distribution.BizStatusCodes {
		bizFailureTotal += bucket.Count
	}
	distribution.Categories[2].Count = bizFailureTotal
	distribution.Total = counts.ErrorRequests
	// 类别总量先按完整分布计算，展示列表仍只保留 Top10。
	if len(distribution.StatusCode) > 10 {
		distribution.StatusCode = distribution.StatusCode[:10]
	}
	if len(distribution.BizStatusCodes) > 10 {
		distribution.BizStatusCodes = distribution.BizStatusCodes[:10]
	}

	return distribution
}

// buildBizStatusCodeStats 从每日请求统计中汇总指定日期范围的业务状态码分布。
func buildBizStatusCodeStats(db *gorm.DB, start time.Time, end time.Time, all ...bool) []ErrorCodeBucket {
	if db == nil {
		return nil
	}
	var rows []statusDistributionRow
	if err := db.Table("daily_request_stats").
		Select("biz_status_distribution AS distribution").
		Where("date >= ? AND date < ?", statsDateKey(start), statsDateKey(end)).
		Scan(&rows).Error; err != nil {
		return nil
	}
	return topErrorCodeBuckets(rows, false, all...)
}
