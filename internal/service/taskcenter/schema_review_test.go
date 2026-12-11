package taskcenter

import (
	"context"
	"errors"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

// TestSchemaReviewCronHistorySurvivesNextStartAndOppositeResult 验证再次启动及后续相反结果不会清除定时任务已有的最近成功和失败时间。
func TestSchemaReviewCronHistorySurvivesNextStartAndOppositeResult(t *testing.T) {
	db := newTaskCenterTestDB(t)
	recorder := NewRecorderWithDB(db)
	start := func() *model.TaskRun {
		t.Helper()
		run, err := recorder.Start(context.Background(), RunStart{
			TaskCode: "cron:history",
			Kind:     model.TaskKindCron,
			Source:   model.TaskSourceCron,
		})
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	first := start()
	if err := recorder.Finish(context.Background(), first, RunFinish{}); err != nil {
		t.Fatal(err)
	}
	second := start()
	var state model.CronTaskState
	if err := db.Where("task_code = ?", first.TaskCode).First(&state).Error; err != nil {
		t.Fatal(err)
	}
	if state.LastSuccessAt == nil {
		t.Fatal("starting another run erased the last successful completion")
	}
	if err := recorder.Finish(context.Background(), second, RunFinish{Error: errors.New("failed")}); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("task_code = ?", first.TaskCode).First(&state).Error; err != nil {
		t.Fatal(err)
	}
	if state.LastSuccessAt == nil || state.LastFailedAt == nil {
		t.Fatalf("opposite completion erased history: %+v", state)
	}
	third := start()
	if err := recorder.Finish(context.Background(), third, RunFinish{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("task_code = ?", first.TaskCode).First(&state).Error; err != nil {
		t.Fatal(err)
	}
	if state.LastSuccessAt == nil || state.LastFailedAt == nil {
		t.Fatalf("success erased the last failure: %+v", state)
	}
}

// TestSchemaReviewCronDiscardedDetailHasNoDanglingRun 验证成功执行明细被丢弃后，调度状态清空执行 ID 并保留成功时间和统计窗口。
func TestSchemaReviewCronDiscardedDetailHasNoDanglingRun(t *testing.T) {
	db := newTaskCenterTestDB(t)
	insertTaskDefinition(t, db, "cron:sample", model.TaskRecordSuccessNone)
	recorder := NewRecorderWithDB(db)
	run, err := recorder.Start(context.Background(), RunStart{
		TaskCode: "cron:sample",
		Kind:     model.TaskKindCron,
		Source:   model.TaskSourceCron,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := recorder.Finish(context.Background(), run, RunFinish{}); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&model.TaskRun{}).Where("id = ?", run.ID).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("detail was not discarded: count=%d", count)
	}
	var state model.CronTaskState
	if err := db.Where("task_code = ?", run.TaskCode).First(&state).Error; err != nil {
		t.Fatal(err)
	}
	if state.LastRunID != 0 || state.LastSuccessAt == nil || state.LastStatsWindowStart == nil {
		t.Fatalf("invalid sampled state: %+v", state)
	}
}
