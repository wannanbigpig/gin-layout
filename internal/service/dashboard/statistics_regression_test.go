package dashboard

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

// TestErrorCategoryTotalsIncludeCodesOutsideTopTen 验证展示前十个状态码时，各错误类别的总数仍计入其余状态码。
func TestErrorCategoryTotalsIncludeCodesOutsideTopTen(t *testing.T) {
	db := newDashboardTestDB(t)
	now := time.Date(2026, 9, 16, 0, 0, 0, 0, time.UTC)
	httpCodes, bizCodes := map[string]int64{}, map[string]int64{}
	for i := 0; i < 12; i++ {
		httpCodes[strconv.Itoa(400+i)] = 1
		httpCodes[strconv.Itoa(500+i)] = 2
		bizCodes[strconv.Itoa(1000+i)] = 3
	}
	h, _ := json.Marshal(httpCodes)
	b, _ := json.Marshal(bizCodes)
	insertDailyRequestStatFull(t, db, now, map[string]any{"http_status_distribution": string(h), "biz_status_distribution": string(b), "error_requests": int64(72)})
	got := buildErrorDistribution(db, now, now.Add(24*time.Hour))
	if len(got.StatusCode) != 10 || len(got.BizStatusCodes) != 10 {
		t.Fatalf("expected Top10 display: %+v", got)
	}
	if got.Categories[0].Count != 12 || got.Categories[1].Count != 24 || got.Categories[2].Count != 36 || got.Total != 72 {
		t.Fatalf("incomplete category totals: %+v", got)
	}
}

func TestStatisticsRangeReportsTrendQueryFailure(t *testing.T) {
	db := newDashboardTestDB(t)
	now := time.Now()
	insertDailyRequestStat(t, db, now, 3, 0)
	if err := db.Exec("DROP TABLE admin_login_logs").Error; err != nil {
		t.Fatal(err)
	}
	if got, err := buildStatisticsRange(db, now, now, now); err == nil || got != nil {
		t.Fatalf("trend query failure returned data: %+v, %v", got, err)
	}
}
