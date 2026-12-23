package taskcenter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// TestRecorderStartAndFinishSuccess 验证成功执行保存任务记录、开始和结束事件，并更新成功统计。
func TestRecorderStartAndFinishSuccess(t *testing.T) {
	db := newTaskCenterTestDB(t)
	recorder := NewRecorderWithDB(db)

	run, err := recorder.Start(context.Background(), RunStart{
		TaskCode: "demo:send",
		Kind:     model.TaskKindAsync,
		Source:   model.TaskSourceQueue,
		SourceID: "task-1",
		Queue:    "default",
		Attempt:  1,
		MaxRetry: 3,
		Payload:  []byte(`{"name":"codex"}`),
	})
	if err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	if run.ID == 0 {
		t.Fatal("expected run id to be assigned")
	}

	if err := recorder.Finish(context.Background(), run, RunFinish{}); err != nil {
		t.Fatalf("Finish returned error: %v", err)
	}

	var stored model.TaskRun
	if err := db.First(&stored, run.ID).Error; err != nil {
		t.Fatalf("query task run failed: %v", err)
	}
	if stored.Status != model.TaskRunStatusSuccess {
		t.Fatalf("unexpected status: %d", stored.Status)
	}
	if stored.Payload != `{"name":"codex"}` {
		t.Fatalf("unexpected payload: %s", stored.Payload)
	}

	var count int64
	if err := db.Model(&model.TaskRunEvent{}).Where("run_id = ?", run.ID).Count(&count).Error; err != nil {
		t.Fatalf("count events failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 events, got %d", count)
	}
	var stat model.TaskRunStat
	if err := db.Where("task_code = ?", "demo:send").First(&stat).Error; err != nil {
		t.Fatalf("query task run stat failed: %v", err)
	}
	if stat.TotalCount != 1 || stat.SuccessCount != 1 || stat.SampledSuccessCount != 1 {
		t.Fatalf("unexpected task run stat: %#v", stat)
	}
}

// TestRecorderSuccessWithoutDetailStillUpdatesStats 验证成功执行不保留明细时仍更新统计，同时清理执行记录和事件。
func TestRecorderSuccessWithoutDetailStillUpdatesStats(t *testing.T) {
	db := newTaskCenterTestDB(t)
	insertTaskDefinition(t, db, "audit:request_log.write", model.TaskRecordSuccessNone)
	recorder := NewRecorderWithDB(db)

	run, err := recorder.Start(context.Background(), RunStart{
		TaskCode: "audit:request_log.write",
		Kind:     model.TaskKindAsync,
		Source:   model.TaskSourceQueue,
		SourceID: "task-1",
		Queue:    "audit",
	})
	if err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	var detailDeleted bool
	if err := db.Callback().Delete().After("gorm:delete").Register("observe_task_detail_delete", func(tx *gorm.DB) {
		if tx.Statement.Table == "task_runs" && tx.Error == nil {
			detailDeleted = true
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Create().Before("gorm:create").Register("check_task_stats_write_order", func(tx *gorm.DB) {
		if tx.Statement.Table == "task_run_stats" && !detailDeleted {
			_ = tx.AddError(errors.New("task detail must be deleted before writing stats"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := recorder.Finish(context.Background(), run, RunFinish{}); err != nil {
		t.Fatalf("Finish returned error: %v", err)
	}

	var count int64
	if err := db.Model(&model.TaskRun{}).Where("id = ?", run.ID).Count(&count).Error; err != nil {
		t.Fatalf("count task runs failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected success detail to be deleted, got %d", count)
	}
	if err := db.Model(&model.TaskRunEvent{}).Where("run_id = ?", run.ID).Count(&count).Error; err != nil {
		t.Fatalf("count task events failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected success events to be deleted, got %d", count)
	}
	var stat model.TaskRunStat
	if err := db.Where("task_code = ?", "audit:request_log.write").First(&stat).Error; err != nil {
		t.Fatalf("query task run stat failed: %v", err)
	}
	if stat.TotalCount != 1 || stat.SuccessCount != 1 || stat.SampledSuccessCount != 0 {
		t.Fatalf("unexpected task run stat: %#v", stat)
	}
}

// TestPeriodicCronStartsWithoutLookingUpRuns 验证相同来源名称的周期触发直接创建独立的运行记录。
func TestPeriodicCronStartsWithoutLookingUpRuns(t *testing.T) {
	db := newTaskCenterTestDB(t)
	recorder := NewRecorderWithDB(db)
	runLookups := 0
	if err := db.Callback().Query().Before("gorm:query").Register("count_run_lookups", func(tx *gorm.DB) {
		if tx.Statement.Table == "task_runs" {
			runLookups++
		}
	}); err != nil {
		t.Fatal(err)
	}

	input := RunStart{TaskCode: "cron:demo", Kind: model.TaskKindCron, Source: model.TaskSourceCron, SourceID: "demo"}
	first, err := recorder.Start(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	second, err := recorder.Start(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if runLookups != 0 || first.ID == 0 || second.ID == 0 || first.ID == second.ID {
		t.Fatalf("unexpected periodic starts: lookups=%d, run IDs=%d,%d", runLookups, first.ID, second.ID)
	}
}

// TestPeriodicCronStartChecksLostCommitAcknowledgement 验证开始事务提交结果不明时只认本轮主键，不能借用同名历史记录。
func TestPeriodicCronStartChecksLostCommitAcknowledgement(t *testing.T) {
	for _, tc := range []struct {
		name      string
		committed bool
		wantCount int64
	}{
		{"committed", true, 2},
		{"rolled_back", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTaskCenterTestDB(t)
			recorder := NewRecorderWithDB(db)
			input := RunStart{TaskCode: "cron:demo", Kind: model.TaskKindCron, Source: model.TaskSourceCron, SourceID: "demo"}
			older, err := recorder.Start(context.Background(), input)
			if err != nil {
				t.Fatal(err)
			}

			pooledDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			commitErr := errors.New("lost commit acknowledgement")
			db.Statement.ConnPool = &cronStartCommitPool{DB: pooledDB, committed: tc.committed, err: commitErr}
			run, err := recorder.Start(context.Background(), input)
			if tc.committed {
				if err != nil || run == nil || run.ID == older.ID || run.Status != model.TaskRunStatusRunning {
					t.Fatalf("expected the confirmed new run, got run=%+v err=%v", run, err)
				}
			} else if run != nil || !errors.Is(err, commitErr) {
				t.Fatalf("expected the original commit error, got run=%+v err=%v", run, err)
			}

			var count int64
			if err := db.Model(&model.TaskRun{}).Count(&count).Error; err != nil || count != tc.wantCount {
				t.Fatalf("expected %d runs, got %d, err=%v", tc.wantCount, count, err)
			}
		})
	}
}

type cronStartCommitPool struct {
	*sql.DB
	committed bool
	err       error
}

func (pool *cronStartCommitPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := pool.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &cronStartCommitTx{Tx: tx, pool: pool}, nil
}

type cronStartCommitTx struct {
	*sql.Tx
	pool *cronStartCommitPool
}

func (tx *cronStartCommitTx) Commit() error {
	var err error
	if tx.pool.committed {
		err = tx.Tx.Commit()
	} else {
		err = tx.Tx.Rollback()
	}
	if err != nil {
		return err
	}
	return tx.pool.err
}

func TestCronRecorderPreservesActiveSchedule(t *testing.T) {
	db := newTaskCenterTestDB(t)
	now := time.Now().Truncate(time.Second)
	configuredNext := utils.FormatDate{Time: now.Add(time.Hour)}
	const taskCode = "cron:demo"
	const currentSpec = "0 0 6 * * *"
	const priorSpec = "0 0 5 * * *"
	if err := db.Create(&model.CronTaskState{
		TaskCode: taskCode, CronSpec: currentSpec, ActiveCronSpec: currentSpec,
		ActiveStatus: model.TaskStatusEnabled, NextRunAt: &configuredNext,
	}).Error; err != nil {
		t.Fatal(err)
	}
	assertSchedule := func() {
		t.Helper()
		var state model.CronTaskState
		if err := db.Where("task_code = ?", taskCode).First(&state).Error; err != nil {
			t.Fatal(err)
		}
		if state.NextRunAt == nil || !state.NextRunAt.Equal(configuredNext.Time) ||
			state.CronSpec != currentSpec || state.ActiveCronSpec != currentSpec {
			t.Fatalf("recording overwrote the current schedule: %+v", state)
		}
	}
	recorder := NewRecorderWithDB(db)
	run, err := recorder.Start(t.Context(), RunStart{
		TaskCode: taskCode, Kind: model.TaskKindCron, Source: model.TaskSourceCron,
		SourceID: "demo", CronSpec: priorSpec,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertSchedule()
	priorNext := now.Add(30 * time.Minute)
	if err := recorder.Finish(t.Context(), run, RunFinish{NextRunAt: &priorNext}); err != nil {
		t.Fatal(err)
	}
	assertSchedule()
}

// TestRecorderFinishFailureUpdatesCronState 验证定时任务失败时在执行记录、失败事件和调度状态中保留错误信息。
func TestRecorderFinishFailureUpdatesCronState(t *testing.T) {
	db := newTaskCenterTestDB(t)
	recorder := NewRecorderWithDB(db)

	run, err := recorder.Start(context.Background(), RunStart{
		TaskCode: "cron:demo",
		Kind:     model.TaskKindCron,
		Source:   model.TaskSourceCron,
		SourceID: "demo",
		CronSpec: "0/5 * * * * *",
	})
	if err != nil {
		t.Fatalf("Start returned error: %v", err)
	}

	taskErr := errors.New("boom")
	// 指定与写库时刻不同的小时，验证重试收尾仍按实际结束时刻计算耗时和归集统计。
	finishedAt := run.StartedAt.Add(2 * time.Hour)
	if err := recorder.Finish(context.Background(), run, RunFinish{Error: taskErr, FinishedAt: finishedAt}); err != nil {
		t.Fatalf("Finish returned error: %v", err)
	}

	var stored model.TaskRun
	if err := db.First(&stored, run.ID).Error; err != nil {
		t.Fatalf("query task run failed: %v", err)
	}
	if stored.Status != model.TaskRunStatusFailed {
		t.Fatalf("unexpected status: %d", stored.Status)
	}
	if stored.ErrorMessage != "boom" {
		t.Fatalf("unexpected error message: %s", stored.ErrorMessage)
	}
	// 写库时间按 DATETIME 的秒精度对齐，实际执行耗时仍为完整的两小时。
	wantFinish := finishedAt.Round(time.Second)
	if stored.FinishedAt == nil || !stored.FinishedAt.Equal(wantFinish) || stored.DurationMS != float64((2*time.Hour).Milliseconds()) {
		t.Fatalf("unexpected completion time or duration: %+v", stored)
	}
	var stat model.TaskRunStat
	if err := db.Where("task_code = ?", run.TaskCode).First(&stat).Error; err != nil {
		t.Fatal(err)
	}
	if !stat.WindowStart.Equal(wantFinish.Truncate(time.Hour)) || stat.FailedCount != 1 || stat.DurationTotalMS != stored.DurationMS {
		t.Fatalf("unexpected failed run statistics: %+v", stat)
	}

	var state model.CronTaskState
	if err := db.Where("task_code = ?", "cron:demo").First(&state).Error; err != nil {
		t.Fatalf("query cron state failed: %v", err)
	}
	if state.LastRunID != run.ID || state.LastStatus != model.TaskRunStatusFailed {
		t.Fatalf("unexpected cron state: %#v", state)
	}
	if state.LastFinishedAt == nil || !state.LastFinishedAt.Equal(wantFinish) ||
		state.LastStatsWindowStart == nil || !state.LastStatsWindowStart.Equal(stat.WindowStart.Time) {
		t.Fatalf("cron state differs from run and statistics: %+v", state)
	}
	if state.LastError != "boom" {
		t.Fatalf("unexpected cron state error: %s", state.LastError)
	}

	var event model.TaskRunEvent
	if err := db.Where("run_id = ? AND event_type = ?", run.ID, model.TaskEventFail).First(&event).Error; err != nil {
		t.Fatalf("query fail event failed: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(event.Meta), &meta); err != nil {
		t.Fatalf("unmarshal fail meta failed: %v", err)
	}
	if meta["status"] != float64(model.TaskRunStatusFailed) {
		t.Fatalf("unexpected fail meta: %#v", meta)
	}
}

// TestRecorderFailureAlwaysKeepsDetail 验证成功明细不保留的配置下，失败执行仍保留明细并计入统计。
func TestRecorderFailureAlwaysKeepsDetail(t *testing.T) {
	db := newTaskCenterTestDB(t)
	insertTaskDefinition(t, db, "audit:request_log.write", model.TaskRecordSuccessNone)
	recorder := NewRecorderWithDB(db)

	run, err := recorder.Start(context.Background(), RunStart{
		TaskCode: "audit:request_log.write",
		Kind:     model.TaskKindAsync,
		Source:   model.TaskSourceQueue,
		SourceID: "task-1",
		Queue:    "audit",
	})
	if err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	if err := recorder.Finish(context.Background(), run, RunFinish{Error: errors.New("boom")}); err != nil {
		t.Fatalf("Finish returned error: %v", err)
	}

	var stored model.TaskRun
	if err := db.First(&stored, run.ID).Error; err != nil {
		t.Fatalf("query task run failed: %v", err)
	}
	if stored.Status != model.TaskRunStatusFailed || stored.DetailRecordMode != model.TaskDetailRecordForced {
		t.Fatalf("unexpected failed run: %#v", stored)
	}
	var stat model.TaskRunStat
	if err := db.Where("task_code = ?", "audit:request_log.write").First(&stat).Error; err != nil {
		t.Fatalf("query task run stat failed: %v", err)
	}
	if stat.TotalCount != 1 || stat.FailedCount != 1 {
		t.Fatalf("unexpected task run stat: %#v", stat)
	}
}

// TestRecorderFinishCancelWritesOperatorMeta 验证取消事件和入队事件分别保留对应的操作信息。
func TestRecorderFinishCancelWritesOperatorMeta(t *testing.T) {
	db := newTaskCenterTestDB(t)
	recorder := NewRecorderWithDB(db)

	run, err := recorder.Enqueue(context.Background(), RunStart{
		TaskCode:       "demo:send",
		Kind:           model.TaskKindAsync,
		Source:         model.TaskSourceManual,
		SourceID:       "task-1",
		TriggerUserID:  7,
		TriggerAccount: "starter",
		TriggerConfirm: "CONFIRM",
		TriggerReason:  "manual run",
	})
	if err != nil {
		t.Fatalf("Enqueue returned error: %v", err)
	}

	if err := recorder.Finish(context.Background(), run, RunFinish{
		Status:            model.TaskRunStatusCanceled,
		CanceledBy:        9,
		CanceledByAccount: "operator",
		CancelReason:      "manual cancel",
	}); err != nil {
		t.Fatalf("Finish returned error: %v", err)
	}

	var event model.TaskRunEvent
	if err := db.Where("run_id = ? AND event_type = ?", run.ID, model.TaskEventCancel).First(&event).Error; err != nil {
		t.Fatalf("query cancel event failed: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(event.Meta), &meta); err != nil {
		t.Fatalf("unmarshal cancel meta failed: %v", err)
	}
	if meta["canceled_by_account"] != "operator" || meta["cancel_reason"] != "manual cancel" {
		t.Fatalf("unexpected cancel meta: %#v", meta)
	}

	var enqueueEvent model.TaskRunEvent
	if err := db.Where("run_id = ? AND event_type = ?", run.ID, model.TaskEventEnqueue).First(&enqueueEvent).Error; err != nil {
		t.Fatalf("query enqueue event failed: %v", err)
	}
	var enqueueMeta map[string]any
	if err := json.Unmarshal([]byte(enqueueEvent.Meta), &enqueueMeta); err != nil {
		t.Fatalf("unmarshal enqueue meta failed: %v", err)
	}
	if enqueueMeta["trigger_account"] != "starter" || enqueueMeta["trigger_confirm"] != "CONFIRM" || enqueueMeta["trigger_reason"] != "manual run" {
		t.Fatalf("unexpected enqueue meta: %#v", enqueueMeta)
	}
}

// TestRecorderFinishStatusChangedDoesNotWriteFinishEvent 验证执行已被取消时返回状态变更错误，并阻止迟到的成功事件写入。
func TestRecorderFinishStatusChangedDoesNotWriteFinishEvent(t *testing.T) {
	db := newTaskCenterTestDB(t)
	recorder := NewRecorderWithDB(db)

	run, err := recorder.Start(context.Background(), RunStart{
		TaskCode: "demo:send",
		Kind:     model.TaskKindAsync,
		Source:   model.TaskSourceQueue,
		SourceID: "task-1",
	})
	if err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	if err := db.Model(&model.TaskRun{}).Where("id = ?", run.ID).Update("status", model.TaskRunStatusCanceled).Error; err != nil {
		t.Fatalf("mark run canceled failed: %v", err)
	}

	err = recorder.Finish(context.Background(), run, RunFinish{})
	if !errors.Is(err, ErrTaskRunStatusChanged) {
		t.Fatalf("expected ErrTaskRunStatusChanged, got %v", err)
	}
	var successEvents int64
	if err := db.Model(&model.TaskRunEvent{}).
		Where("run_id = ? AND event_type = ?", run.ID, model.TaskEventSuccess).
		Count(&successEvents).Error; err != nil {
		t.Fatalf("count success events failed: %v", err)
	}
	if successEvents != 0 {
		t.Fatalf("expected no success event when status changed, got %d", successEvents)
	}
}

// TestRecorderEnqueuePersistsRetryChain 验证入队时在执行记录和事件中保存重试链信息。
func TestRecorderEnqueuePersistsRetryChain(t *testing.T) {
	db := newTaskCenterTestDB(t)
	recorder := NewRecorderWithDB(db)

	run, err := recorder.Enqueue(context.Background(), RunStart{
		TaskCode:       "demo:send",
		Kind:           model.TaskKindAsync,
		Source:         model.TaskSourceManual,
		SourceID:       "retry:101:1",
		MaxRetry:       3,
		RetryOfRunID:   101,
		RetryRootRunID: 88,
		RetrySeq:       2,
	})
	if err != nil {
		t.Fatalf("Enqueue returned error: %v", err)
	}

	var stored model.TaskRun
	if err := db.First(&stored, run.ID).Error; err != nil {
		t.Fatalf("query task run failed: %v", err)
	}
	if stored.RetryOfRunID != 101 || stored.RetryRootRunID != 88 || stored.RetrySeq != 2 {
		t.Fatalf("unexpected retry chain fields: %#v", stored)
	}

	var event model.TaskRunEvent
	if err := db.Where("run_id = ? AND event_type = ?", run.ID, model.TaskEventEnqueue).First(&event).Error; err != nil {
		t.Fatalf("query enqueue event failed: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(event.Meta), &meta); err != nil {
		t.Fatalf("unmarshal enqueue meta failed: %v", err)
	}
	if meta["retry_of_run_id"] != float64(101) || meta["retry_root_run_id"] != float64(88) || meta["retry_seq"] != float64(2) {
		t.Fatalf("unexpected retry meta: %#v", meta)
	}
}

// TestRecorderStartPreservesRetryChainWhenReusingPendingRun 验证开始执行时复用待执行记录，并保留手动来源和重试链信息。
func TestRecorderStartPreservesRetryChainWhenReusingPendingRun(t *testing.T) {
	db := newTaskCenterTestDB(t)
	recorder := NewRecorderWithDB(db)

	queued, err := recorder.Enqueue(context.Background(), RunStart{
		TaskCode:       "demo:send",
		Kind:           model.TaskKindAsync,
		Source:         model.TaskSourceManual,
		SourceID:       "retry:88:2",
		Queue:          "default",
		MaxRetry:       3,
		RetryOfRunID:   101,
		RetryRootRunID: 88,
		RetrySeq:       2,
	})
	if err != nil {
		t.Fatalf("Enqueue returned error: %v", err)
	}

	started, err := recorder.Start(context.Background(), RunStart{
		TaskCode: "demo:send",
		Kind:     model.TaskKindAsync,
		Source:   model.TaskSourceQueue,
		SourceID: "retry:88:2",
		Queue:    "default",
		Attempt:  1,
		MaxRetry: 3,
		Payload:  []byte(`{"retry":true}`),
	})
	if err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	if started.ID != queued.ID {
		t.Fatalf("expected start to reuse queued run %d, got %d", queued.ID, started.ID)
	}

	var stored model.TaskRun
	if err := db.First(&stored, queued.ID).Error; err != nil {
		t.Fatalf("query task run failed: %v", err)
	}
	if stored.Status != model.TaskRunStatusRunning {
		t.Fatalf("unexpected status: %d", stored.Status)
	}
	if stored.Source != model.TaskSourceManual {
		t.Fatalf("expected source to stay manual, got %d", stored.Source)
	}
	if stored.RetryOfRunID != 101 || stored.RetryRootRunID != 88 || stored.RetrySeq != 2 {
		t.Fatalf("retry chain fields were not preserved: %#v", stored)
	}

	var event model.TaskRunEvent
	if err := db.Where("run_id = ? AND event_type = ?", queued.ID, model.TaskEventStart).First(&event).Error; err != nil {
		t.Fatalf("query start event failed: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(event.Meta), &meta); err != nil {
		t.Fatalf("unmarshal start meta failed: %v", err)
	}
	if meta["retry_of_run_id"] != float64(101) || meta["retry_root_run_id"] != float64(88) || meta["retry_seq"] != float64(2) {
		t.Fatalf("unexpected start retry meta: %#v", meta)
	}
}

// TestTaskRunEventsReturnsCreatedAtAscending 验证执行事件按创建时间升序返回。
func TestTaskRunEventsReturnsCreatedAtAscending(t *testing.T) {
	db := newTaskCenterTestDB(t)
	events := []model.TaskRunEvent{
		{RunID: 7, EventType: model.TaskEventStart, Message: "start"},
		{RunID: 7, EventType: model.TaskEventSuccess, Message: "success"},
	}
	for i := range events {
		if err := db.Create(&events[i]).Error; err != nil {
			t.Fatalf("create event failed: %v", err)
		}
	}

	result, err := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db}).TaskRunEvents(7)
	if err != nil {
		t.Fatalf("TaskRunEvents returned error: %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("expected 2 events, got %d", len(result))
	}
	if result[0].EventType != model.TaskEventStart || result[1].EventType != model.TaskEventSuccess {
		t.Fatalf("unexpected event order: %#v", result)
	}
}

func newTaskCenterTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	statements := []string{
		`CREATE TABLE task_runs (
			id integer primary key autoincrement,
			created_at datetime,
			updated_at datetime,
			task_code text,
			kind integer,
			source integer,
			source_id text,
			queue text,
			trigger_user_id integer,
			trigger_account text,
			status integer,
			attempt integer,
			max_retry integer,
			retry_of_run_id integer,
			retry_root_run_id integer,
			retry_seq integer,
			payload text,
			error_message text,
			started_at datetime,
			finished_at datetime,
			cancel_requested_at datetime,
			duration_ms real,
			detail_record_mode integer
		)`,
		`CREATE TABLE task_run_events (
			id integer primary key autoincrement,
			created_at datetime,
			updated_at datetime,
			run_id integer,
			event_type integer,
			message text,
			meta text
		)`,
		`CREATE TABLE cron_task_states (
			id integer primary key autoincrement,
			created_at datetime,
				updated_at datetime,
				task_code text unique,
				cron_spec text,
				active_status integer,
				active_cron_spec text,
				last_sync_at datetime,
				last_sync_status integer,
				last_sync_error text,
				scheduler_instance text,
				last_run_id integer,
				last_status integer,
				last_started_at datetime,
			last_finished_at datetime,
			next_run_at datetime,
			last_success_at datetime,
			last_failed_at datetime,
			last_stats_window_start datetime,
			last_error text
		)`,
		`CREATE TABLE task_definitions (
			id integer primary key autoincrement,
			created_at datetime,
			updated_at datetime,
			deleted_at integer default 0,
			code text,
			name text,
			kind integer,
			queue text,
			cron_spec text,
			handler text,
			status integer,
			allow_manual integer,
			allow_retry integer,
			is_high_risk integer,
			record_success_mode integer,
			record_success_rate integer,
			record_success_interval_seconds integer,
			record_detail_on_manual integer,
			record_detail_on_failure integer,
			remark text
		)`,
		`CREATE TABLE task_run_stats (
			id integer primary key autoincrement,
			created_at datetime,
			updated_at datetime,
			task_code text,
			kind integer,
			source integer,
			window_start datetime,
			window_size integer,
			total_count integer default 0,
			success_count integer default 0,
			failed_count integer default 0,
			canceled_count integer default 0,
			timeout_count integer default 0,
			interrupted_count integer default 0,
			sampled_success_count integer default 0,
			duration_total_ms real default 0,
			duration_max_ms real default 0,
			unique(task_code, kind, source, window_start, window_size)
		)`,
		`CREATE TABLE admin_user (
			id integer primary key autoincrement,
			created_at datetime,
			updated_at datetime,
			deleted_at integer default 0,
			username text,
			nickname text
		)`,
	}
	for _, statement := range statements {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("create test table failed: %v", err)
		}
	}
	return db
}

func insertTaskDefinition(t *testing.T, db *gorm.DB, code string, successMode uint8) {
	t.Helper()
	now := time.Now()
	if err := db.Exec(`INSERT INTO task_definitions (created_at, updated_at, deleted_at, code, name, kind, queue, status, allow_manual, allow_retry, is_high_risk, record_success_mode, record_success_rate, record_success_interval_seconds, record_detail_on_manual, record_detail_on_failure) VALUES (?, ?, 0, ?, ?, ?, ?, 1, 0, 1, 0, ?, 0, 0, 1, 1)`,
		now, now, code, code, model.TaskKindAsync, "default", successMode).Error; err != nil {
		t.Fatalf("insert task definition failed: %v", err)
	}
}
