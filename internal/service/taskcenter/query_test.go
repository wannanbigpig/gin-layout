package taskcenter

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	baseservice "github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
	"gorm.io/gorm"
)

// TestNormalizeTaskRunStatsRangeDefaultsToRecentWindow 验证未指定统计范围时以当前时间为终点，并回溯默认窗口。
func TestNormalizeTaskRunStatsRangeDefaultsToRecentWindow(t *testing.T) {
	now := time.Date(2026, 6, 9, 12, 0, 0, 0, time.Local)

	start, end, err := normalizeTaskRunStatsRange(&form.TaskRunStatsQuery{}, now)
	if err != nil {
		t.Fatalf("normalizeTaskRunStatsRange returned error: %v", err)
	}
	if !end.Equal(now) {
		t.Fatalf("expected end to be now, got %s", end)
	}
	if !start.Equal(now.Add(-taskRunStatsDefaultWindow)) {
		t.Fatalf("expected default start %s, got %s", now.Add(-taskRunStatsDefaultWindow), start)
	}
}

// TestNormalizeTaskRunStatsRangeRejectsOversizedWindow 验证查询范围超过统计窗口上限时返回 InvalidParameter。
func TestNormalizeTaskRunStatsRangeRejectsOversizedWindow(t *testing.T) {
	_, _, err := normalizeTaskRunStatsRange(&form.TaskRunStatsQuery{
		StartTime: "2026-01-01 00:00:00",
		EndTime:   "2026-02-02 00:00:00",
	}, time.Date(2026, 2, 2, 0, 0, 0, 0, time.Local))
	if err == nil {
		t.Fatal("expected oversized stats range to fail")
	}
	if be, ok := err.(*e.BusinessError); !ok || be.GetCode() != e.InvalidParameter {
		t.Fatalf("expected InvalidParameter business error, got %T %v", err, err)
	}
}

// TestTaskRunStatsTrendDefaultWindowExcludesOldRows 验证默认统计摘要和趋势均排除窗口外的旧记录。
func TestTaskRunStatsTrendDefaultWindowExcludesOldRows(t *testing.T) {
	db := newTaskCenterTestDB(t)
	service := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
	now := time.Now()
	insertTaskRunStat(t, db, "demo:send", now.Add(-10*24*time.Hour), 99)
	insertTaskRunStat(t, db, "demo:send", now.Add(-time.Hour), 3)

	summary, err := service.TaskRunStats(&form.TaskRunStatsQuery{TaskCode: "demo:send"})
	if err != nil {
		t.Fatalf("TaskRunStats returned error: %v", err)
	}
	if summary.TotalCount != 3 {
		t.Fatalf("expected summary to exclude old rows, got total %d", summary.TotalCount)
	}

	trend, err := service.TaskRunStatsTrend(&form.TaskRunStatsQuery{TaskCode: "demo:send"})
	if err != nil {
		t.Fatalf("TaskRunStatsTrend returned error: %v", err)
	}
	if len(trend) != 1 {
		t.Fatalf("expected one trend point, got %d", len(trend))
	}
	if trend[0].TotalCount != 3 {
		t.Fatalf("expected trend to exclude old rows, got total %d", trend[0].TotalCount)
	}
}

// TestTaskRunStatsNilQuery 验证摘要和趋势使用相同的默认筛选条件。
func TestTaskRunStatsNilQuery(t *testing.T) {
	db := newTaskCenterTestDB(t)
	service := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
	insertTaskRunStat(t, db, "demo:send", time.Now().Add(-time.Hour), 3)

	summary, err := service.TaskRunStats(nil)
	if err != nil {
		t.Fatal(err)
	}
	trend, err := service.TaskRunStatsTrend(nil)
	if err != nil {
		t.Fatal(err)
	}
	if summary.TotalCount != 3 || len(trend) != 1 || trend[0].TotalCount != 3 {
		t.Fatalf("unexpected default stats: summary=%+v trend=%+v", summary, trend)
	}
}

// TestTaskRunStatsTrendUsesHourWindowWithinOneDay 验证一天以内的任务趋势按小时展示。
func TestTaskRunStatsTrendUsesHourWindowWithinOneDay(t *testing.T) {
	db := newTaskCenterTestDB(t)
	service := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
	start := time.Date(2026, 6, 10, 8, 0, 0, 0, time.Local)
	insertTaskRunStat(t, db, "demo:send", start.Add(time.Hour), 3)
	insertTaskRunStat(t, db, "demo:send", start.Add(2*time.Hour), 5)

	trend, err := service.TaskRunStatsTrend(&form.TaskRunStatsQuery{
		TaskCode:  "demo:send",
		StartTime: "2026-06-10 00:00:00",
		EndTime:   "2026-06-11 00:00:00",
	})
	if err != nil {
		t.Fatalf("TaskRunStatsTrend returned error: %v", err)
	}
	if len(trend) != 2 {
		t.Fatalf("expected hourly trend points, got %d", len(trend))
	}
	for _, item := range trend {
		if item.WindowSize != model.TaskRunStatsWindowHour {
			t.Fatalf("expected hour window size, got %#v", item)
		}
	}
}

// TestTaskRunStatsTrendAggregatesByDayWhenRangeExceedsOneDay 验证超过一天时将同一日期的小时统计合并为日趋势。
func TestTaskRunStatsTrendAggregatesByDayWhenRangeExceedsOneDay(t *testing.T) {
	db := newTaskCenterTestDB(t)
	service := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
	firstDay := time.Date(2026, 6, 9, 18, 0, 0, 0, time.Local)
	secondDay := time.Date(2026, 6, 10, 9, 0, 0, 0, time.Local)
	insertTaskRunStatDetail(t, db, taskRunStatSeed{
		TaskCode:        "demo:send",
		WindowStart:     firstDay,
		TotalCount:      3,
		SuccessCount:    2,
		FailedCount:     1,
		DurationTotalMS: 30,
		DurationMaxMS:   20,
	})
	insertTaskRunStatDetail(t, db, taskRunStatSeed{
		TaskCode:        "demo:send",
		WindowStart:     firstDay.Add(time.Hour),
		TotalCount:      5,
		SuccessCount:    4,
		FailedCount:     1,
		DurationTotalMS: 80,
		DurationMaxMS:   50,
	})
	insertTaskRunStatDetail(t, db, taskRunStatSeed{
		TaskCode:        "demo:send",
		WindowStart:     secondDay,
		TotalCount:      7,
		SuccessCount:    7,
		DurationTotalMS: 70,
		DurationMaxMS:   30,
	})

	trend, err := service.TaskRunStatsTrend(&form.TaskRunStatsQuery{
		TaskCode:  "demo:send",
		StartTime: "2026-06-09 18:00:00",
		EndTime:   "2026-06-10 18:00:01",
	})
	if err != nil {
		t.Fatalf("TaskRunStatsTrend returned error: %v", err)
	}
	if len(trend) != 2 {
		t.Fatalf("expected daily trend points, got %d", len(trend))
	}
	if trend[0].WindowSize != model.TaskRunStatsWindowDay || trend[0].WindowStart.String() != "2026-06-09 00:00:00" {
		t.Fatalf("expected first point to be 2026-06-09 day, got %#v", trend[0])
	}
	if trend[0].TotalCount != 8 || trend[0].SuccessCount != 6 || trend[0].FailedCount != 2 || trend[0].DurationTotalMS != 110 || trend[0].DurationMaxMS != 50 {
		t.Fatalf("expected first day totals to aggregate hourly rows, got %#v", trend[0])
	}
	if trend[1].WindowSize != model.TaskRunStatsWindowDay || trend[1].WindowStart.String() != "2026-06-10 00:00:00" || trend[1].TotalCount != 7 {
		t.Fatalf("expected second point to be 2026-06-10 day, got %#v", trend[1])
	}
}

// TestTaskRunStatsReturnsMatchingDetailTimeRange 验证统计摘要提供可按完成时间查询对应明细的起止范围。
func TestTaskRunStatsReturnsMatchingDetailTimeRange(t *testing.T) {
	db := newTaskCenterTestDB(t)
	service := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})

	summary, err := service.TaskRunStats(&form.TaskRunStatsQuery{
		StartTime: "2026-06-10 08:30:00",
		EndTime:   "2026-06-10 10:15:00",
	})
	if err != nil {
		t.Fatalf("TaskRunStats returned error: %v", err)
	}
	if summary.DetailTimeBasis != form.TaskRunTimeBasisFinishedAt {
		t.Fatalf("expected finished_at detail basis, got %d", summary.DetailTimeBasis)
	}
	if got := summary.DetailStartTime.String(); got != "2026-06-10 09:00:00" {
		t.Fatalf("unexpected detail start: %s", got)
	}
	if got := summary.DetailEndTime.String(); got != "2026-06-10 10:59:59" {
		t.Fatalf("unexpected detail end: %s", got)
	}
}

// TestTaskRunStatsWithoutHourBoundary 验证未选中任何整点时不返回倒置的明细范围。
func TestTaskRunStatsWithoutHourBoundary(t *testing.T) {
	service := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: newTaskCenterTestDB(t)})
	summary, err := service.TaskRunStats(&form.TaskRunStatsQuery{
		StartTime: "2026-06-10 10:01:00", EndTime: "2026-06-10 10:50:00",
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(summary)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"detail_start_time", "detail_end_time", "detail_start_at", "detail_end_at"} {
		if value, ok := fields[key]; !ok || value != nil {
			t.Errorf("expected null %s, got %v", key, value)
		}
	}
}

// TestTaskRunFinishWindowPrecision 验证完成时间与统计窗口按相同的数据库秒精度对齐，耗时保留毫秒。
func TestTaskRunFinishWindowPrecision(t *testing.T) {
	db := newTaskCenterTestDB(t)
	r := NewRecorderWithDB(db)
	ctx := t.Context()
	hour := time.Date(2026, 6, 10, 12, 0, 0, 0, time.Local)
	for _, delta := range []time.Duration{-650 * time.Millisecond, -350 * time.Millisecond} {
		run, err := r.Start(ctx, RunStart{TaskCode: "test:precision", SourceID: delta.String()})
		if err != nil {
			t.Fatal(err)
		}
		finished := hour.Add(delta)
		run.StartedAt.Time = finished.Add(-1500 * time.Millisecond)
		if err := r.Finish(ctx, run, RunFinish{Status: model.TaskRunStatusFailed, FinishedAt: finished}); err != nil {
			t.Fatal(err)
		}
		var stored model.TaskRun
		if err := db.First(&stored, run.ID).Error; err != nil {
			t.Fatal(err)
		}
		if !stored.FinishedAt.Equal(finished.Round(time.Second)) || stored.DurationMS != 1500 {
			t.Errorf("finished_at=%v duration=%v", stored.FinishedAt.Time, stored.DurationMS)
		}
	}
	for _, start := range []time.Time{hour.Add(-time.Hour), hour} {
		var stat model.TaskRunStat
		if err := db.Where("window_start = ?", start).First(&stat).Error; err != nil || stat.FailedCount != 1 {
			t.Errorf("window=%s failed=%d err=%v", start, stat.FailedCount, err)
		}
	}
}

// TestListTaskRunsCanFilterByFinishedAt 验证执行记录列表可按完成时间筛选出指定区间内的记录。
func TestListTaskRunsCanFilterByFinishedAt(t *testing.T) {
	db := newTaskCenterTestDB(t)
	createdBeforeRange := time.Date(2026, 6, 10, 7, 30, 0, 0, time.Local)
	createdInsideRange := time.Date(2026, 6, 10, 9, 30, 0, 0, time.Local)
	insertTaskRun(t, db, 201, 0, "", createdBeforeRange)
	insertTaskRun(t, db, 202, 0, "", createdInsideRange)
	if err := db.Model(&model.TaskRun{}).Where("id = ?", 201).Update("finished_at", time.Date(2026, 6, 10, 9, 45, 0, 0, time.Local)).Error; err != nil {
		t.Fatalf("set first finished_at: %v", err)
	}
	if err := db.Model(&model.TaskRun{}).Where("id = ?", 202).Update("finished_at", time.Date(2026, 6, 10, 11, 0, 0, 0, time.Local)).Error; err != nil {
		t.Fatalf("set second finished_at: %v", err)
	}

	result, err := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db}).ListTaskRuns(&form.TaskRunList{
		Paginate:  form.Paginate{Page: 1, PerPage: 10},
		TimeBasis: form.TaskRunTimeBasisFinishedAt,
		StartTime: "2026-06-10 09:00:00",
		EndTime:   "2026-06-10 10:59:59",
	})
	if err != nil {
		t.Fatalf("list task runs by finished_at failed: %v", err)
	}
	if result.Total != 1 || len(result.Data) != 1 {
		t.Fatalf("expected one finished run, got %#v", result)
	}
	item, ok := result.Data[0].(*resources.TaskRunListResources)
	if !ok || item.ID != 201 {
		t.Fatalf("expected run 201, got %#v", result.Data[0])
	}
}

// TestListTaskRunsFillsMissingTriggerAccountFromAdminUser 验证列表只为缺失触发账号的记录回填管理员账号。
func TestListTaskRunsFillsMissingTriggerAccountFromAdminUser(t *testing.T) {
	db := newTaskCenterTestDB(t)
	now := time.Now()
	insertAdminUser(t, db, 1, "super_admin", 0)
	insertTaskRun(t, db, 101, 1, "", now)
	insertTaskRun(t, db, 102, 1, "recorded_admin", now.Add(time.Second))

	result, err := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db}).ListTaskRuns(&form.TaskRunList{
		Paginate: form.Paginate{Page: 1, PerPage: 10},
	})
	if err != nil {
		t.Fatalf("list task runs failed: %v", err)
	}
	if result.Total != 2 || len(result.Data) != 2 {
		t.Fatalf("expected 2 task runs, got %#v", result)
	}
	first, ok := result.Data[0].(*resources.TaskRunListResources)
	if !ok {
		t.Fatalf("unexpected first item type: %T", result.Data[0])
	}
	if first.ID != 102 || first.TriggerAccount != "recorded_admin" {
		t.Fatalf("expected existing trigger_account to be kept, got %#v", first)
	}
	second, ok := result.Data[1].(*resources.TaskRunListResources)
	if !ok {
		t.Fatalf("unexpected second item type: %T", result.Data[1])
	}
	if second.ID != 101 || second.TriggerAccount != "super_admin" {
		t.Fatalf("expected missing trigger_account to be filled, got %#v", second)
	}
}

// TestListTaskRunsInTransaction 验证分页计数与排序查询共享注入事务，回滚后返回空列表。
func TestListTaskRunsInTransaction(t *testing.T) {
	db := newTaskCenterTestDB(t)
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	now := time.Now()
	insertTaskRun(t, tx, 101, 0, "", now)
	insertTaskRun(t, tx, 102, 0, "", now)
	params := &form.TaskRunList{
		Paginate: form.Paginate{Page: 2, PerPage: 1},
		ListSort: form.ListSort{SortBy: "id", SortOrder: query_builder.SortAscending},
	}
	page, err := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: tx}).ListTaskRuns(params)
	if rollbackErr := tx.Rollback().Error; rollbackErr != nil {
		t.Fatal(rollbackErr)
	}
	if err != nil || page.Total != 2 || len(page.Data) != 1 || page.Data[0].(*resources.TaskRunListResources).ID != 102 {
		t.Fatalf("unexpected transaction page: %+v, err=%v", page, err)
	}
	empty, err := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db}).ListTaskRuns(params)
	if err != nil || empty.Total != 0 || len(empty.Data) != 0 {
		t.Fatalf("expected empty page after rollback: %+v, err=%v", empty, err)
	}
}

// TestTaskRunDetailFillsMissingTriggerAccountFromAdminUser 验证执行详情从管理员记录补全缺失的触发账号。
func TestTaskRunDetailFillsMissingTriggerAccountFromAdminUser(t *testing.T) {
	db := newTaskCenterTestDB(t)
	insertAdminUser(t, db, 1, "super_admin", 0)
	insertTaskRun(t, db, 101, 1, "", time.Now())

	detail, err := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db}).TaskRunDetail(101)
	if err != nil {
		t.Fatalf("TaskRunDetail returned error: %v", err)
	}
	item, ok := detail.(*resources.TaskRunResources)
	if !ok {
		t.Fatalf("unexpected detail type: %T", detail)
	}
	if item.TriggerAccount != "super_admin" {
		t.Fatalf("expected trigger_account to be filled, got %#v", item)
	}
}

// TestTaskRunDetailNotFound 验证主键查询没有匹配记录时返回业务错误。
func TestTaskRunDetailNotFound(t *testing.T) {
	service := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: newTaskCenterTestDB(t)})
	_, err := service.TaskRunDetail(101)
	var businessErr *e.BusinessError
	if !errors.As(err, &businessErr) || businessErr.GetCode() != e.NotFound {
		t.Fatalf("expected NotFound, got %v", err)
	}
}

// TestTaskRunDetailPreservesDatabaseFailure 验证执行详情查询保留数据库故障，避免误报运行记录缺失。
func TestTaskRunDetailPreservesDatabaseFailure(t *testing.T) {
	db := newTaskCenterTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close sql db: %v", err)
	}

	_, err = NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db}).TaskRunDetail(101)
	if err == nil {
		t.Fatal("expected database error")
	}
	var businessErr *e.BusinessError
	if errors.As(err, &businessErr) && businessErr.GetCode() == e.NotFound {
		t.Fatalf("database failure must not be reported as NotFound: %v", err)
	}
}

// TestTaskRunDetailExposesLatestRetryRunForRootFailure 验证失败根任务的详情返回最近一次重试摘要。
func TestTaskRunDetailExposesLatestRetryRunForRootFailure(t *testing.T) {
	db := newTaskCenterTestDB(t)
	now := time.Now()
	insertTaskRunWithRetry(t, db, taskRunSeed{
		ID:        166,
		CreatedAt: now,
		Status:    model.TaskRunStatusFailed,
		MaxRetry:  25,
	})
	insertTaskRunWithRetry(t, db, taskRunSeed{
		ID:             1709,
		CreatedAt:      now.Add(time.Second),
		Status:         model.TaskRunStatusSuccess,
		MaxRetry:       25,
		RetryOfRunID:   166,
		RetryRootRunID: 166,
		RetrySeq:       1,
	})

	detail, err := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db}).TaskRunDetail(166)
	if err != nil {
		t.Fatalf("TaskRunDetail returned error: %v", err)
	}
	item, ok := detail.(*resources.TaskRunResources)
	if !ok {
		t.Fatalf("unexpected detail type: %T", detail)
	}
	if item.RetryCount != 1 || item.LatestRetryRunID != 1709 || item.LatestRetryStatus != model.TaskRunStatusSuccess {
		t.Fatalf("expected root failure to expose latest retry summary, got %#v", item)
	}
}

// TestExportRetryFollowsRecordBinding 验证导出只能从实际关联的运行重试，普通任务不依赖导出记录。
func TestExportRetryFollowsRecordBinding(t *testing.T) {
	db := newTaskCenterTestDB(t)
	if err := db.AutoMigrate(&struct {
		model.SysExportRecord
		ID uint `gorm:"primaryKey;autoIncrement"`
	}{}); err != nil {
		t.Fatal(err)
	}
	insertTaskDefinition(t, db, "export:request-log", model.TaskRecordSuccessAll)
	insertTaskDefinition(t, db, "test:ordinary", model.TaskRecordSuccessAll)
	insertTaskRunWithRetry(t, db, taskRunSeed{ID: 166, MaxRetry: 3})
	insertTaskRunWithRetry(t, db, taskRunSeed{ID: 1709, MaxRetry: 3, RetryOfRunID: 166, RetryRootRunID: 166, RetrySeq: 1})
	ordinary := &model.TaskRun{TaskCode: "test:ordinary", Kind: model.TaskKindAsync, Status: model.TaskRunStatusFailed}
	if err := db.Create(ordinary).Error; err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	exporter := baseservice.NewExportCenterServiceWithDeps(baseservice.ExportCenterServiceDeps{DB: db})
	if _, err := exporter.CreateRecord(ctx, baseservice.ExportRecordCreateInput{Scene: model.ExportSceneRequestLog, TaskRunID: 166}); err != nil {
		t.Fatal(err)
	}
	s := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
	// 旧流程创建重试后才会改绑，改绑失败时仍应允许从原运行重试。
	detail, err := s.TaskRunDetail(166)
	if err != nil || !detail.(*resources.TaskRunResources).CanRetry {
		t.Fatalf("original binding: detail=%+v err=%v", detail, err)
	}
	if ok, err := exporter.ReassignTaskRun(ctx, 166, 1709, "export"); err != nil || !ok {
		t.Fatalf("reassigned=%v err=%v", ok, err)
	}
	list, err := s.ListTaskRuns(&form.TaskRunList{Paginate: form.Paginate{Page: 1, PerPage: 10}})
	if err != nil || len(list.Data) != 3 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	for _, record := range list.Data {
		row := record.(*resources.TaskRunListResources)
		want := row.ID != 166
		if row.CanRetry != want || (!want && (row.RetryBlockReason == "" || row.LatestRetryRunID != 1709)) {
			t.Fatalf("retry eligibility: %+v", row)
		}
		detail, err := s.TaskRunDetail(row.ID)
		if err != nil {
			t.Fatal(err)
		}
		item := detail.(*resources.TaskRunResources)
		if item.CanRetry != want || item.RetryBlockReason != row.RetryBlockReason || item.LatestRetryRunID != row.LatestRetryRunID {
			t.Fatalf("list=%+v detail=%+v", row, item)
		}
	}
}

func insertTaskRunStat(t *testing.T, db *gorm.DB, taskCode string, windowStart time.Time, total uint64) {
	t.Helper()
	insertTaskRunStatDetail(t, db, taskRunStatSeed{
		TaskCode:     taskCode,
		WindowStart:  windowStart,
		TotalCount:   total,
		SuccessCount: total,
	})
}

type taskRunStatSeed struct {
	TaskCode        string
	WindowStart     time.Time
	TotalCount      uint64
	SuccessCount    uint64
	FailedCount     uint64
	DurationTotalMS float64
	DurationMaxMS   float64
}

func insertTaskRunStatDetail(t *testing.T, db *gorm.DB, seed taskRunStatSeed) {
	t.Helper()
	if seed.TaskCode == "" {
		seed.TaskCode = "demo:send"
	}
	stat := &model.TaskRunStat{
		TaskCode:        seed.TaskCode,
		Kind:            model.TaskKindAsync,
		Source:          model.TaskSourceQueue,
		WindowStart:     utils.FormatDate{Time: seed.WindowStart},
		WindowSize:      model.TaskRunStatsWindowHour,
		TotalCount:      seed.TotalCount,
		SuccessCount:    seed.SuccessCount,
		FailedCount:     seed.FailedCount,
		DurationTotalMS: seed.DurationTotalMS,
		DurationMaxMS:   seed.DurationMaxMS,
	}
	if err := db.Create(stat).Error; err != nil {
		t.Fatalf("insert task run stat failed: %v", err)
	}
}

func insertAdminUser(t *testing.T, db *gorm.DB, id uint, username string, deletedAt int64) {
	t.Helper()
	now := time.Now()
	if err := db.Exec(`INSERT INTO admin_user (id, created_at, updated_at, deleted_at, username, nickname) VALUES (?, ?, ?, ?, ?, ?)`,
		id, now, now, deletedAt, username, username).Error; err != nil {
		t.Fatalf("insert admin user failed: %v", err)
	}
}

func insertTaskRun(t *testing.T, db *gorm.DB, id uint, triggerUserID uint, triggerAccount string, createdAt time.Time) {
	t.Helper()
	if err := db.Exec(`INSERT INTO task_runs (id, created_at, updated_at, task_code, kind, source, source_id, queue, status, trigger_user_id, trigger_account, detail_record_mode) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, createdAt, createdAt, "export:request-log", model.TaskKindAsync, model.TaskSourceManual, "manual:test", "export", model.TaskRunStatusSuccess, triggerUserID, triggerAccount, model.TaskDetailRecordForced).Error; err != nil {
		t.Fatalf("insert task run failed: %v", err)
	}
}

type taskRunSeed struct {
	ID             uint
	CreatedAt      time.Time
	Status         uint8
	MaxRetry       int
	RetryOfRunID   uint
	RetryRootRunID uint
	RetrySeq       int
}

func insertTaskRunWithRetry(t *testing.T, db *gorm.DB, seed taskRunSeed) {
	t.Helper()
	if seed.CreatedAt.IsZero() {
		seed.CreatedAt = time.Now()
	}
	if seed.Status == 0 {
		seed.Status = model.TaskRunStatusFailed
	}
	if err := db.Exec(`INSERT INTO task_runs (id, created_at, updated_at, task_code, kind, source, source_id, queue, status, max_retry, retry_of_run_id, retry_root_run_id, retry_seq, detail_record_mode) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		seed.ID, seed.CreatedAt, seed.CreatedAt, "export:request-log", model.TaskKindAsync, model.TaskSourceManual, "manual:test", "export", seed.Status, seed.MaxRetry, seed.RetryOfRunID, seed.RetryRootRunID, seed.RetrySeq, model.TaskDetailRecordForced).Error; err != nil {
		t.Fatalf("insert task run failed: %v", err)
	}
}
