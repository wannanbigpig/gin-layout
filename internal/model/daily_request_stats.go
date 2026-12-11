package model

import (
	"time"
)

// DailyRequestStats 每日请求与错误统计表
type DailyRequestStats struct {
	ID                     uint64    `gorm:"column:id;primaryKey;autoIncrement" json:"id"`                                         // 记录主键
	Date                   time.Time `gorm:"column:date;type:date;uniqueIndex;not null" json:"date"`                               // 统计日期
	TotalRequests          uint64    `gorm:"column:total_requests;type:bigint;not null;default:0" json:"total_requests"`           // 当天纳入统计的 HTTP 请求总数
	ErrorRequests          uint64    `gorm:"column:error_requests;type:bigint;not null;default:0" json:"error_requests"`           // 业务码非零或 HTTP 状态码大于等于 400 的请求数
	DurationLt100ms        uint64    `gorm:"column:duration_lt_100ms;type:bigint;not null;default:0" json:"duration_lt_100ms"`     // 耗时低于 100 毫秒的请求数
	Duration100To300ms     uint64    `gorm:"column:duration_100_300ms;type:bigint;not null;default:0" json:"duration_100_300ms"`   // 耗时大于等于 100 毫秒、小于 300 毫秒的请求数
	Duration300To1000ms    uint64    `gorm:"column:duration_300_1000ms;type:bigint;not null;default:0" json:"duration_300_1000ms"` // 耗时大于等于 300 毫秒、小于 1 秒的请求数
	Duration1sTo3s         uint64    `gorm:"column:duration_1s_3s;type:bigint;not null;default:0" json:"duration_1s_3s"`           // 耗时大于等于 1 秒、小于 3 秒的请求数
	DurationGt3s           uint64    `gorm:"column:duration_gt_3s;type:bigint;not null;default:0" json:"duration_gt_3s"`           // 耗时大于等于 3 秒的请求数
	TotalDurationMs        uint64    `gorm:"column:total_duration_ms;type:bigint;not null;default:0" json:"total_duration_ms"`     // 总耗时毫秒
	HttpStatusDistribution string    `gorm:"column:http_status_distribution;type:text" json:"http_status_distribution"`            // JSON 对象，键为 HTTP 状态码，值为当天出现次数
	BizStatusDistribution  string    `gorm:"column:biz_status_distribution;type:text" json:"biz_status_distribution"`              // JSON 对象，键为非零操作结果码，值为当天出现次数
	CreatedAt              time.Time `gorm:"column:created_at" json:"created_at"`                                                  // 记录创建时间
	UpdatedAt              time.Time `gorm:"column:updated_at" json:"updated_at"`                                                  // 最近更新时间
}

// TableName 获取表名
func (DailyRequestStats) TableName() string {
	return "daily_request_stats"
}
