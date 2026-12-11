package dashboard

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/service"
)

// notificationWSRequestPath 标识后台通知长连接，以便统计时区分普通 HTTP 请求。
const notificationWSRequestPath = "/admin/v1/common/ws"

// personalActivityExcludedPaths 列出个人操作统计和最近动态排除的通知连接、票据及日志查询路由。
var personalActivityExcludedPaths = []string{
	notificationWSRequestPath,
	"/admin/v1/common/ws-ticket",
	"/admin/v1/log/request/self-list",
	"/admin/v1/log/request/self-detail",
}

// Metric 描述首页一项运营指标及其对比数据。
type Metric struct {
	Key     uint8   `json:"key"`     // 指标类型，1=活跃用户，2=请求总量，3=异常告警，4=任务完成率
	Title   string  `json:"title"`   // 指标展示名称
	Value   float64 `json:"value"`   // 该指标在统计周期内的数值
	Suffix  string  `json:"suffix"`  // 数值后显示的单位或符号
	Compare string  `json:"compare"` // 说明指标变化所用的比较基准
	Change  string  `json:"change"`  // 与比较基准相比的变化百分比文本
	Type    string  `json:"type"`    // 展示样式，success=正向，warning=提醒，danger=告警，primary=常规指标
}

// ActivityItem 表示从请求日志整理出的近期操作，保留关联日志和风险信息。
type ActivityItem struct {
	Key             string    `json:"key"`              // 请求日志主键的字符串形式，供前端列表定位
	Title           string    `json:"title"`            // 最近操作的展示标题
	Desc            string    `json:"desc"`             // 最近操作的摘要
	Time            string    `json:"time"`             // 列表展示的操作时间，格式 HH:mm
	Type            string    `json:"type"`             // 操作结果的展示样式，success=成功，warning=失败
	RequestLogID    uint      `json:"request_log_id"`   // 请求日志的数据库主键，可用于查看操作详情
	RequestID       string    `json:"request_id"`       // 用于串联同次请求的追踪 ID
	OperationName   string    `json:"operation_name"`   // 请求日志中的业务操作名称
	Method          string    `json:"method"`           // 操作请求的 HTTP 方法
	BaseURL         string    `json:"base_url"`         // 请求路径，不含查询参数
	OperatorID      uint      `json:"operator_id"`      // 执行操作的管理员 ID
	OperatorAccount string    `json:"operator_account"` // 请求发生时的操作人账号
	OperatorName    string    `json:"operator_name"`    // 操作发生时的管理员名称
	OperationStatus int       `json:"operation_status"` // 操作结果，0=成功，非零为业务错误码或未经统一包装的 HTTP 错误状态码
	IsHighRisk      uint8     `json:"is_high_risk"`     // 风险标记，0=普通操作，1=高风险操作
	HasChangeDiff   bool      `json:"has_change_diff"`  // 是否记录了可供详情页展示的字段差异
	CreatedAt       time.Time `json:"created_at"`       // 操作日志生成时间
}

// UserLogin 汇总当前管理员最近登录的时间和地址。
type UserLogin struct {
	LastLogin string `json:"last_login"` // 最近一次登录时间
	LastIP    string `json:"last_ip"`    // 最近登录关联的 IP 地址
}

// TrendData 按日期并列存放请求量、错误量和登录量。
type TrendData struct {
	Dates    []string `json:"dates"`    // 与各趋势序列按下标对应的日期
	Requests []int64  `json:"requests"` // 与日期一一对应的每日请求数
	Errors   []int64  `json:"errors"`   // 与日期一一对应的每日错误数
	Logins   []int64  `json:"logins"`   // 与日期一一对应的每日登录数
}

// ResponseTimeBucket 表示请求耗时分桶统计中的单个区间。
type ResponseTimeBucket struct {
	Label   string `json:"label"`              // 当前耗时区间的显示标识
	LowerMs int    `json:"lower_ms"`           // 耗时区间下界，单位毫秒
	UpperMs int    `json:"upper_ms,omitempty"` // 耗时区间上界，单位毫秒；0 表示无上界
	Count   int64  `json:"count"`              // 落入该耗时区间的请求数
}

// ResponseTimeStats 汇总请求耗时分布与平均耗时。
type ResponseTimeStats struct {
	Buckets []ResponseTimeBucket `json:"buckets"` // 各耗时区间及其请求数
	AvgMs   float64              `json:"avg_ms"`  // 按请求次数加权的平均耗时，单位毫秒
}

// ErrorCodeBucket 表示错误状态码聚合中的单条数据。
type ErrorCodeBucket struct {
	StatusCode int   `json:"status_code"` // HTTP 分布使用实际响应状态码，操作结果分布使用非零结果码（含未包装的 HTTP 错误）
	Count      int64 `json:"count"`       // 出现该状态码或结果码的请求数
}

// StorageTypeBucket 表示文件存储按 file_type 聚合的单条数据。
type StorageTypeBucket struct {
	FileType  uint8 `json:"file_type"`  // 文件类型，1=图片，2=PDF，3=文字文档，4=表格，5=演示文稿，6=压缩包，7=文本，8=音频，9=视频，10=其他
	Count     int64 `json:"count"`      // 该分类下的文件数
	SizeBytes int64 `json:"size_bytes"` // 此分类中文件的大小之和，单位字节
}

// StorageStats 汇总文件存储占用情况。
type StorageStats struct {
	TotalCount     int64               `json:"total_count"`      // 统计范围内的文件总数
	TotalSizeBytes int64               `json:"total_size_bytes"` // 所有被统计文件的大小之和，单位字节
	ByType         []StorageTypeBucket `json:"by_type"`          // 按文件类型分组的数量及容量
}

// Overview 汇集全局运营指标、近期操作、趋势和存储统计。
type Overview struct {
	Metrics      []Metric           `json:"metrics"`                 // 工作台展示的运营指标
	Activities   []ActivityItem     `json:"activities"`              // 全局最近操作列表
	UserLogin    UserLogin          `json:"user_login"`              // 当前管理员最近一次登录的信息
	Trend        *TrendData         `json:"trend"`                   // 按日统计的请求、错误与登录趋势
	ResponseTime *ResponseTimeStats `json:"response_time,omitempty"` // 请求耗时分布及平均值
	ErrorCodes   []ErrorCodeBucket  `json:"error_codes,omitempty"`   // 按错误码汇总的请求数
	Storage      *StorageStats      `json:"storage,omitempty"`       // 文件存储容量及按类型分布
}

// Personal 表示当前登录用户的个人工作台数据。
type Personal struct {
	UserLogin  UserLogin       `json:"user_login"` // 当前管理员最近一次登录的信息
	Activities []ActivityItem  `json:"activities"` // 当前管理员的最近操作
	Summary    PersonalSummary `json:"summary"`    // 当前管理员当日操作和未读通知汇总
}

// PersonalSummary 汇总当前管理员当天的操作、失败、变更及未读通知数量。
type PersonalSummary struct {
	TodayOperations     int64 `json:"today_operations"`     // 当前用户今天触发并纳入个人动态条件的操作数
	TodayFailures       int64 `json:"today_failures"`       // 今日个人动态中结果码非零的操作数
	TodayChanges        int64 `json:"today_changes"`        // 今日个人动态中记录了非空字段差异的操作数
	UnreadNotifications int64 `json:"unread_notifications"` // 该用户尚未删除的未读站内通知数
}

// OverviewService 从业务库聚合全局和个人工作台数据。
type OverviewService struct {
	service.Base          // 当前请求上下文及操作管理员身份
	db           *gorm.DB // 工作台聚合查询使用的数据库连接
}

// NewOverviewService 创建工作台概览和统计查询服务。
func NewOverviewService() *OverviewService {
	return &OverviewService{}
}

// dbOrDefault 优先使用概览服务注入的数据库，否则获取默认连接。
func (s *OverviewService) dbOrDefault() (*gorm.DB, error) {
	if s.db != nil {
		return s.db, nil
	}
	return model.GetDB()
}

// Personal 返回当前登录用户自己的登录摘要和最近操作，不包含全局统计。
func (s *OverviewService) Personal() (*Personal, error) {
	uid := s.GetAdminUserId()
	if uid == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	userLogin, err := buildUserLogin(db, uid)
	if err != nil {
		return nil, err
	}
	summary, err := buildPersonalSummary(db, uid, time.Now())
	if err != nil {
		return nil, err
	}
	return &Personal{
		UserLogin:  userLogin,
		Activities: buildActivities(db, uid),
		Summary:    summary,
	}, nil
}

// buildPersonalSummary 汇总用户今日操作、异常和变更次数，以及尚未阅读的站内消息数。
func buildPersonalSummary(db *gorm.DB, uid uint, now time.Time) (PersonalSummary, error) {
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	tomorrowStart := todayStart.AddDate(0, 0, 1)
	// 按个人动态的筛选条件统计当日操作、失败及字段变更。
	type requestSummary struct {
		TodayOperations int64 // 当日纳入个人动态的操作数
		TodayFailures   int64 // 当日个人操作中结果码非零的次数
		TodayChanges    int64 // 当日含字段变更的个人操作数
	}
	var requests requestSummary
	if err := db.Table("request_logs").
		Select(`COUNT(*) AS today_operations,
			COALESCE(SUM(CASE WHEN operation_status <> 0 THEN 1 ELSE 0 END), 0) AS today_failures,
			COALESCE(SUM(CASE WHEN change_diff IS NOT NULL AND TRIM(change_diff) NOT IN ('', '[]', '{}') THEN 1 ELSE 0 END), 0) AS today_changes`).
		Where("operator_id = ? AND created_at >= ? AND created_at < ?", uid, todayStart, tomorrowStart).
		Where("base_url NOT IN ?", personalActivityExcludedPaths).
		Where("operation_status <> 0 OR is_high_risk = 1 OR (change_diff IS NOT NULL AND TRIM(change_diff) NOT IN ('', '[]', '{}')) OR method IN ?", []string{"POST", "PUT", "PATCH", "DELETE"}).
		Scan(&requests).Error; err != nil {
		return PersonalSummary{}, err
	}

	var unread int64
	if err := db.Table("sys_messages").
		Where("user_id = ? AND is_read = ? AND deleted_at = 0", uid, model.MessageUnread).
		Count(&unread).Error; err != nil {
		return PersonalSummary{}, err
	}
	return PersonalSummary{
		TodayOperations:     requests.TodayOperations,
		TodayFailures:       requests.TodayFailures,
		TodayChanges:        requests.TodayChanges,
		UnreadNotifications: unread,
	}, nil
}

// Overview 汇总全局运营指标，并计算与上一日的变化。
func (s *OverviewService) Overview() (*Overview, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}

	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	tomorrowStart := todayStart.AddDate(0, 0, 1)
	yesterdayStart := todayStart.AddDate(0, 0, -1)

	activeUsers, err := countDistinct(db.Table("admin_login_logs").Where("deleted_at = 0 AND login_status = ? AND uid > 0 AND created_at >= ? AND created_at < ?", model.LoginStatusSuccess, todayStart, tomorrowStart), "uid")
	if err != nil {
		return nil, err
	}
	activeUsersYesterday, err := countDistinct(db.Table("admin_login_logs").Where("deleted_at = 0 AND login_status = ? AND uid > 0 AND created_at >= ? AND created_at < ?", model.LoginStatusSuccess, yesterdayStart, todayStart), "uid")
	if err != nil {
		return nil, err
	}

	requestsToday, errorsToday, err := requestStatsForRange(db, todayStart, tomorrowStart)
	if err != nil {
		return nil, err
	}
	requestsYesterday, errorsYesterday, err := requestStatsForRange(db, yesterdayStart, todayStart)
	if err != nil {
		return nil, err
	}

	taskCompletion, err := taskCompletionRate(db, todayStart, tomorrowStart)
	if err != nil {
		return nil, err
	}

	// 保持原有 overview 容错语义：个人登录信息读取失败不阻断全局概览。
	userLogin, _ := buildUserLogin(db, s.GetAdminUserId())

	trend, err := buildTrendData(db, todayStart)
	if err != nil {
		return nil, err
	}

	// 以下三段统计为增量扩展，失败不阻断主流程。
	responseTime := buildResponseTimeStats(db, todayStart, tomorrowStart)
	errorCodes := buildErrorCodeStats(db, todayStart, tomorrowStart)
	storage := buildStorageStats(db)
	errorChangeType := "danger"
	if errorsToday <= errorsYesterday {
		errorChangeType = "success"
	}

	return &Overview{
		Metrics: []Metric{
			{Key: 1, Title: "活跃用户", Value: float64(activeUsers), Compare: "较昨日", Change: formatChange(activeUsers, activeUsersYesterday), Type: changeType(activeUsers, activeUsersYesterday)},
			{Key: 2, Title: "请求总量", Value: float64(requestsToday), Compare: "较昨日", Change: formatChange(requestsToday, requestsYesterday), Type: changeType(requestsToday, requestsYesterday)},
			{Key: 3, Title: "异常告警", Value: float64(errorsToday), Compare: "较昨日", Change: formatChange(errorsToday, errorsYesterday), Type: errorChangeType},
			{Key: 4, Title: "任务完成率", Value: taskCompletion, Suffix: "%", Compare: "计划完成", Change: "+0.0%", Type: "primary"},
		},
		Activities:   buildActivities(db, s.GetAdminUserId()),
		UserLogin:    userLogin,
		Trend:        trend,
		ResponseTime: responseTime,
		ErrorCodes:   errorCodes,
		Storage:      storage,
	}, nil
}

// buildUserLogin 读取管理员最近一次登录的时间和 IP。
func buildUserLogin(db *gorm.DB, uid uint) (UserLogin, error) {
	userLogin := UserLogin{}
	if uid == 0 {
		return userLogin, nil
	}
	var user model.AdminUser
	if err := db.Table("admin_user").Select("last_login,last_ip").Where("id = ? AND deleted_at = 0", uid).First(&user).Error; err != nil {
		return userLogin, err
	}
	userLogin.LastLogin = user.LastLogin.String()
	userLogin.LastIP = user.LastIp
	return userLogin, nil
}

// requestStatsForRange 汇总指定日期范围内的请求数和错误数。
func requestStatsForRange(db *gorm.DB, start time.Time, end time.Time) (int64, int64, error) {
	if db == nil {
		return 0, 0, nil
	}

	// 从日汇总表读取的请求总量与错误量。
	type statSum struct {
		TotalRequests int64 // 所选日期范围的 HTTP 请求总数
		ErrorRequests int64 // 所选日期范围的错误请求数
	}
	var stat statSum
	if err := db.Table("daily_request_stats").
		Select("COALESCE(SUM(total_requests), 0) AS total_requests, COALESCE(SUM(error_requests), 0) AS error_requests").
		Where("date >= ? AND date < ?", statsDateKey(start), statsDateKey(end)).
		Scan(&stat).Error; err != nil {
		return 0, 0, err
	}
	return stat.TotalRequests, stat.ErrorRequests, nil
}

// countDistinct 在给定查询范围内统计指定字段的不同取值数。
func countDistinct(db *gorm.DB, field string) (int64, error) {
	var count int64
	if err := db.Select("COUNT(DISTINCT " + field + ")").Scan(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// taskCompletionRate 根据区间内任务的成功次数和总次数计算完成率。
func taskCompletionRate(db *gorm.DB, start time.Time, end time.Time) (float64, error) {
	// 用于计算任务完成率的运行总数和成功数。
	type taskStat struct {
		TotalCount   uint64 // 所选时段的任务执行总数
		SuccessCount uint64 // 所选时段成功完成的任务数
	}
	var stat taskStat
	if err := db.Table("task_run_stats").
		Select("COALESCE(SUM(total_count), 0) AS total_count, COALESCE(SUM(success_count), 0) AS success_count").
		Where("window_start >= ? AND window_start < ?", start, end).
		Scan(&stat).Error; err != nil {
		return 0, err
	}
	if stat.TotalCount == 0 {
		return 0, nil
	}
	return math.Round(float64(stat.SuccessCount)*1000/float64(stat.TotalCount)) / 10, nil
}

// buildActivities 从操作日志组装最近活动列表，可按操作人筛选。
func buildActivities(db *gorm.DB, operatorID uint) []ActivityItem {
	// 最近操作列表只取展示字段，变更详情在此投影为是否存在差异。
	type row struct {
		ID              uint      // 用于跳转详情的请求日志 ID
		RequestID       string    // 用于关联同一次请求的追踪 ID
		OperatorID      uint      // 发起操作的管理员 ID
		OperatorAccount string    // 日志保存的操作人账号
		OperatorName    string    // 日志保存的操作人名称
		OperationName   string    // 路由对应的业务操作名称
		Method          string    // 请求使用的 HTTP 方法
		BaseURL         string    // 请求路径，不含查询参数
		CreatedAt       time.Time // 操作日志生成时间
		OperationStatus int       // 操作结果，0=成功，非零为业务错误码或未包装的 HTTP 错误状态码
		IsHighRisk      uint8     // 风险标记，0=普通操作，1=高风险操作
		HasChangeDiff   bool      // 是否附带非空的字段变更记录
	}
	var rows []row
	query := db.Table("request_logs").
		Select("id, request_id, operator_id, operator_account, operator_name, operation_name, method, base_url, created_at, operation_status, is_high_risk, (change_diff IS NOT NULL AND change_diff <> '' AND change_diff <> '{}') AS has_change_diff").
		Where("operation_status <> 0 OR is_high_risk = 1 OR (change_diff IS NOT NULL AND change_diff <> '' AND change_diff <> '{}') OR method IN ?", []string{"POST", "PUT", "PATCH", "DELETE"}).
		Where("base_url NOT IN ?", personalActivityExcludedPaths)
	if operatorID > 0 {
		// 首页"最近动态"只展示当前登录用户自己的操作记录。
		query = query.Where("operator_id = ?", operatorID)
	}
	if err := query.
		Order("created_at DESC, id DESC").
		Limit(6).
		Scan(&rows).Error; err != nil {
		log.Warn("查询最近动态失败", zap.Error(err))
	}

	activities := make([]ActivityItem, 0, len(rows))
	for _, item := range rows {
		title := item.OperationName
		if title == "" {
			title = item.Method + " " + item.BaseURL
		}
		activityStatus := "warning"
		if item.OperationStatus == 0 {
			activityStatus = "success"
		}
		activities = append(activities, ActivityItem{
			Key:             strconv.FormatUint(uint64(item.ID), 10),
			Title:           title,
			Desc:            item.OperatorAccount,
			Time:            item.CreatedAt.Format("15:04"),
			Type:            activityStatus,
			RequestLogID:    item.ID,
			RequestID:       item.RequestID,
			OperationName:   item.OperationName,
			Method:          item.Method,
			BaseURL:         item.BaseURL,
			OperatorID:      item.OperatorID,
			OperatorAccount: item.OperatorAccount,
			OperatorName:    item.OperatorName,
			OperationStatus: item.OperationStatus,
			IsHighRisk:      item.IsHighRisk,
			HasChangeDiff:   item.HasChangeDiff,
			CreatedAt:       item.CreatedAt,
		})
	}
	return activities
}

// formatChange 将两个统计值的变化格式化为带符号的百分比。
func formatChange(current int64, previous int64) string {
	if previous == 0 {
		if current == 0 {
			return "+0.0%"
		}
		return "+100.0%"
	}
	change := (float64(current) - float64(previous)) * 100 / float64(previous)
	prefix := "+"
	if change < 0 {
		prefix = ""
	}
	return prefix + strconv.FormatFloat(math.Round(change*10)/10, 'f', 1, 64) + "%"
}

// changeType 根据指标是否较上一期下降选择展示状态。
func changeType(current int64, previous int64) string {
	if current >= previous {
		return "success"
	}
	return "warning"
}

// buildTrendData 构造包含当天在内的近七天趋势。
func buildTrendData(db *gorm.DB, todayStart time.Time) (*TrendData, error) {
	return buildTrendDataRange(db, todayStart.AddDate(0, 0, -6), todayStart.AddDate(0, 0, 1))
}

// buildTrendDataRange 按自然日组装请求、错误及登录趋势，为无记录的日期补零。
func buildTrendDataRange(db *gorm.DB, start time.Time, end time.Time) (*TrendData, error) {
	days := calendarDays(start, end)
	if days <= 0 {
		return &TrendData{Dates: []string{}, Requests: []int64{}, Errors: []int64{}, Logins: []int64{}}, nil
	}

	// 构建日期列表
	dates := make([]string, days)
	for i := 0; i < days; i++ {
		dates[i] = start.AddDate(0, 0, i).Format("01-02")
	}

	// 按日期汇总的成功登录次数，用于补齐趋势序列。
	type dayCount struct {
		Date  string // 聚合统计对应的日期
		Count int64  // 该日查询命中的记录数
	}

	requestMap, errorMap, err := requestTrendFromStats(db, start, end)
	if err != nil {
		return nil, err
	}

	dateExpr := requestLogDateExpr(db)

	// 查询每日登录数
	var loginCounts []dayCount
	if err := db.Table("admin_login_logs").
		Select(dateExpr+" AS date, COUNT(*) AS count").
		Where("deleted_at = 0 AND login_status = ? AND uid > 0 AND created_at >= ? AND created_at < ?", model.LoginStatusSuccess, start, end).
		Group(dateExpr).
		Order("date ASC").
		Scan(&loginCounts).Error; err != nil {
		return nil, err
	}

	loginMap := make(map[string]int64, len(loginCounts))
	for _, c := range loginCounts {
		loginMap[c.Date] = c.Count
	}

	requests := make([]int64, days)
	errors := make([]int64, days)
	logins := make([]int64, days)
	for i := 0; i < days; i++ {
		dateKey := start.AddDate(0, 0, i).Format("2006-01-02")
		requests[i] = requestMap[dateKey]
		errors[i] = errorMap[dateKey]
		logins[i] = loginMap[dateKey]
	}

	return &TrendData{
		Dates:    dates,
		Requests: requests,
		Errors:   errors,
		Logins:   logins,
	}, nil
}

// requestTrendFromStats 从每日请求统计中按日期汇总请求数和错误数。
func requestTrendFromStats(db *gorm.DB, start time.Time, end time.Time) (map[string]int64, map[string]int64, error) {
	// 每个统计日的请求数和失败数。
	type row struct {
		Date         string // 请求统计对应的日期
		RequestCount int64  // 当日请求总数
		ErrorCount   int64  // 当日错误请求总数
	}
	dateExpr := dailyRequestStatsDateExpr(db)
	var rows []row
	if err := db.Table("daily_request_stats").
		Select(dateExpr+" AS date, COALESCE(SUM(total_requests), 0) AS request_count, COALESCE(SUM(error_requests), 0) AS error_count").
		Where("date >= ? AND date < ?", statsDateKey(start), statsDateKey(end)).
		Group(dateExpr).
		Order("date ASC").
		Scan(&rows).Error; err != nil {
		return nil, nil, err
	}

	requests := make(map[string]int64, len(rows))
	errors := make(map[string]int64, len(rows))
	for _, item := range rows {
		requests[item.Date] = item.RequestCount
		errors[item.Date] = item.ErrorCount
	}
	return requests, errors, nil
}

// requestLogDateExpr 按数据库方言生成从日志创建时间提取日期的 SQL 表达式。
func requestLogDateExpr(db *gorm.DB) string {
	if db == nil || db.Dialector == nil {
		panic("requestLogDateExpr: db or db.Dialector is nil")
	}

	switch db.Dialector.Name() {
	case "sqlite":
		return "strftime('%Y-%m-%d', created_at)"
	case "mysql":
		// DSN 启用 parseTime=true 后，DATE() 会被驱动转为 time.Time，Scan 到 string 字段时会被
		// database/sql 用 RFC3339Nano 序列化为 "2006-01-02T00:00:00+08:00"，无法匹配下方按
		// "2006-01-02" 构造的 map key。MySQL 下使用 DATE_FORMAT 直接返回字符串规避此行为。
		return "DATE_FORMAT(created_at, '%Y-%m-%d')"
	default:
		panic(fmt.Sprintf("requestLogDateExpr: unsupported database driver: %s", db.Dialector.Name()))
	}
}

// dailyRequestStatsDateExpr 按数据库方言生成日报日期的 SQL 分组表达式。
func dailyRequestStatsDateExpr(db *gorm.DB) string {
	if db == nil || db.Dialector == nil {
		panic("dailyRequestStatsDateExpr: db or db.Dialector is nil")
	}

	switch db.Dialector.Name() {
	case "sqlite":
		return "strftime('%Y-%m-%d', date)"
	case "mysql":
		return "DATE_FORMAT(date, '%Y-%m-%d')"
	default:
		panic(fmt.Sprintf("dailyRequestStatsDateExpr: unsupported database driver: %s", db.Dialector.Name()))
	}
}

// statsDateKey 将时间格式化为与日报分组一致的日期键。
func statsDateKey(t time.Time) string {
	return t.Format("2006-01-02")
}

// responseTimeBucketDefs 定义耗时分桶边界，遵循左闭右开规则，最后一个桶为开区间。
// 边界归属：100ms 落入 100_300ms；300ms 落入 300_1000ms；1000ms 落入 1s_3s；3000ms 落入 gt_3s。
var responseTimeBucketDefs = []struct {
	Label   string // 用于标识耗时区间的键
	LowerMs int    // 耗时区间下界，单位毫秒，含该值
	UpperMs int    // 0 表示无上界
}{
	{Label: "lt_100ms", LowerMs: 0, UpperMs: 100},
	{Label: "100_300ms", LowerMs: 100, UpperMs: 300},
	{Label: "300_1000ms", LowerMs: 300, UpperMs: 1000},
	{Label: "1s_3s", LowerMs: 1000, UpperMs: 3000},
	{Label: "gt_3s", LowerMs: 3000, UpperMs: 0},
}

// buildResponseTimeStats 聚合 daily_request_stats 的请求耗时分桶与平均耗时（输出毫秒）。
func buildResponseTimeStats(db *gorm.DB, start time.Time, end time.Time) *ResponseTimeStats {
	if db == nil {
		return nil
	}

	// 从日汇总表读取的耗时分桶计数和总耗时。
	type row struct {
		TotalRequests       int64 // 参与耗时统计的请求总数
		DurationLt100ms     int64 // 耗时小于 100 毫秒的请求数
		Duration100To300ms  int64 // 耗时在 100 毫秒至不足 300 毫秒的请求数
		Duration300To1000ms int64 // 耗时在 300 毫秒至不足 1 秒的请求数
		Duration1sTo3s      int64 // 耗时在 1 秒至不足 3 秒的请求数
		DurationGt3s        int64 // 耗时至少 3 秒的请求数
		TotalDurationMs     int64 // 所有请求的累计耗时，单位毫秒
	}
	var stat row
	if err := db.Table("daily_request_stats").
		Select(`
			COALESCE(SUM(total_requests), 0) AS total_requests,
			COALESCE(SUM(duration_lt_100ms), 0) AS duration_lt100ms,
			COALESCE(SUM(duration_100_300ms), 0) AS duration100_to300ms,
			COALESCE(SUM(duration_300_1000ms), 0) AS duration300_to1000ms,
			COALESCE(SUM(duration_1s_3s), 0) AS duration1s_to3s,
			COALESCE(SUM(duration_gt_3s), 0) AS duration_gt3s,
			COALESCE(SUM(total_duration_ms), 0) AS total_duration_ms
		`).
		Where("date >= ? AND date < ?", statsDateKey(start), statsDateKey(end)).
		Scan(&stat).Error; err != nil {
		if log.Logger != nil {
			log.Logger.Warn("统计请求耗时分桶失败", zap.Error(err))
		}
		return nil
	}

	counts := []int64{
		stat.DurationLt100ms,
		stat.Duration100To300ms,
		stat.Duration300To1000ms,
		stat.Duration1sTo3s,
		stat.DurationGt3s,
	}
	stats := &ResponseTimeStats{
		Buckets: make([]ResponseTimeBucket, 0, len(responseTimeBucketDefs)),
	}
	for i, def := range responseTimeBucketDefs {
		stats.Buckets = append(stats.Buckets, ResponseTimeBucket{
			Label:   def.Label,
			LowerMs: def.LowerMs,
			UpperMs: def.UpperMs,
			Count:   counts[i],
		})
	}
	if stat.TotalRequests > 0 {
		avgMs := float64(stat.TotalDurationMs) / float64(stat.TotalRequests)
		stats.AvgMs = math.Round(avgMs*100) / 100
	}
	return stats
}

// buildErrorCodeStats 聚合指定时间窗口内 HTTP 错误 response_status 分布，按数量降序取 TOP10。
func buildErrorCodeStats(db *gorm.DB, start time.Time, end time.Time, all ...bool) []ErrorCodeBucket {
	if db == nil {
		return nil
	}
	var rows []statusDistributionRow
	if err := db.Table("daily_request_stats").
		Select("http_status_distribution AS distribution").
		Where("date >= ? AND date < ?", statsDateKey(start), statsDateKey(end)).
		Scan(&rows).Error; err != nil {
		if log.Logger != nil {
			log.Logger.Warn("统计响应状态码分布失败", zap.Error(err))
		}
		return nil
	}
	return topErrorCodeBuckets(rows, true, all...)
}

// statusDistributionRow 承接查询返回的状态码分布数据。
type statusDistributionRow struct {
	Distribution string // 按状态码或结果码记录次数的日分布数据
}

// topErrorCodeBuckets 合并各日状态码分布并按次数排名，可只统计 HTTP 错误码。
func topErrorCodeBuckets(rows []statusDistributionRow, httpErrorsOnly bool, all ...bool) []ErrorCodeBucket {
	counts := map[int]int64{}
	for _, row := range rows {
		if row.Distribution == "" {
			continue
		}
		values := map[string]int64{}
		if err := json.Unmarshal([]byte(row.Distribution), &values); err != nil {
			continue
		}
		for key, count := range values {
			statusCode, err := strconv.Atoi(key)
			if err != nil {
				continue
			}
			if httpErrorsOnly && statusCode < 400 {
				continue
			}
			counts[statusCode] += count
		}
	}
	buckets := make([]ErrorCodeBucket, 0, len(counts))
	for statusCode, count := range counts {
		buckets = append(buckets, ErrorCodeBucket{StatusCode: statusCode, Count: count})
	}
	sortErrorCodeBuckets(buckets)
	if len(buckets) > 10 && (len(all) == 0 || !all[0]) {
		return buckets[:10]
	}
	return buckets
}

// sortErrorCodeBuckets 按次数降序排列状态码统计，同次数时按状态码升序排列。
func sortErrorCodeBuckets(buckets []ErrorCodeBucket) {
	sort.Slice(buckets, func(i, j int) bool {
		if buckets[i].Count == buckets[j].Count {
			return buckets[i].StatusCode < buckets[j].StatusCode
		}
		return buckets[i].Count > buckets[j].Count
	})
}

// buildStorageStats 统计 upload_files 表中存活文件的总量、总大小，并按 file_type 聚合。
func buildStorageStats(db *gorm.DB) *StorageStats {
	if db == nil {
		return nil
	}
	stats := &StorageStats{ByType: []StorageTypeBucket{}}

	var summary struct {
		TotalCount int64 // 纳入存储统计的文件数
		TotalSize  int64 // 纳入存储统计的文件总字节数
	}
	if err := db.Table("upload_files").
		Select("COUNT(*) AS total_count, COALESCE(SUM(size), 0) AS total_size").
		Where("deleted_at = ?", 0).
		Scan(&summary).Error; err != nil {
		if log.Logger != nil {
			log.Logger.Warn("统计文件存储总量失败", zap.Error(err))
		}
		return nil
	}
	stats.TotalCount = summary.TotalCount
	stats.TotalSizeBytes = summary.TotalSize

	// 按文件类型归集的文件数与总字节数。
	type row struct {
		FileType  uint8 // 文件分类，1=图片，2=PDF，3=文字文档，4=电子表格，5=演示文稿，6=压缩包，7=文本，8=音频，9=视频，10=其他
		Count     int64 // 该分类下的文件数
		SizeBytes int64 // 该分类的文件总字节数
	}
	var rows []row
	if err := db.Table("upload_files").
		Select("file_type AS file_type, COUNT(*) AS count, COALESCE(SUM(size), 0) AS size_bytes").
		Where("deleted_at = ?", 0).
		Group("file_type").
		Order("size_bytes DESC, count DESC").
		Scan(&rows).Error; err != nil {
		if log.Logger != nil {
			log.Logger.Warn("统计文件存储分类失败", zap.Error(err))
		}
		return stats
	}
	for _, r := range rows {
		fileType := r.FileType
		if fileType == 0 {
			fileType = model.FileTypeOther
		}
		stats.ByType = append(stats.ByType, StorageTypeBucket{
			FileType:  fileType,
			Count:     r.Count,
			SizeBytes: r.SizeBytes,
		})
	}
	return stats
}
