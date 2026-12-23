package asynqx

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/jobs"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/taskcenter"
)

func newFinalizationDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// 覆盖基础模型的 MySQL 专用整数声明，业务字段仍由真实模型生成。
	if err := db.AutoMigrate(
		&struct {
			model.TaskRun
			ID uint `gorm:"primaryKey;autoIncrement"`
		}{},
		&struct {
			model.TaskRunEvent
			ID uint `gorm:"primaryKey;autoIncrement"`
		}{},
		&struct {
			model.TaskRunStat
			ID uint `gorm:"primaryKey;autoIncrement"`
		}{},
		&struct {
			model.TaskDefinition
			ID        uint `gorm:"primaryKey;autoIncrement"`
			DeletedAt uint `gorm:"default:0"`
		}{},
		&struct {
			model.SysExportRecord
			ID uint `gorm:"primaryKey;autoIncrement"`
		}{},
	); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE UNIQUE INDEX task_run_stats_window ON task_run_stats (task_code, kind, source, window_start, window_size)").Error; err != nil {
		t.Fatal(err)
	}
	return db
}

type handlerCancelInspector struct {
	queue.Inspector
	cancel context.CancelFunc
}

func (i handlerCancelInspector) CancelProcessing(context.Context, string) error {
	i.cancel()
	return nil
}

// TestRunningCancelWaitsForHandlerResult 验证 Asynq 提前报告上下文取消或重投时，只有原处理器可以完成记账。
func TestRunningCancelWaitsForHandlerResult(t *testing.T) {
	for _, tt := range []struct {
		name   string
		result error
		status uint8
		event  uint8
	}{
		{"cooperative cancellation", context.Canceled, model.TaskRunStatusCanceled, model.TaskEventCancel},
		{"completed side effect", nil, model.TaskRunStatusSuccess, model.TaskEventSuccess},
		{"independent handler error", errors.New("handler failed"), model.TaskRunStatusFailed, model.TaskEventFail},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := newFinalizationDB(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r := taskcenter.NewRecorderWithDB(db)
			defer taskcenter.SetRecorderForTesting(r)()
			defer queue.SetInspectorForTesting(handlerCancelInspector{cancel: cancel})()
			input := taskcenter.RunStart{TaskCode: "test:active", SourceID: "task-id", Queue: "default", Attempt: 1}
			run, err := r.Start(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			workerErr, finishErr := processAsynqTaskHandler(ctx, run, func(ctx context.Context, _ []byte) error {
				center := taskcenter.NewTaskCenterServiceWithDeps(taskcenter.TaskCenterServiceDeps{DB: db})
				result, err := center.CancelTask(ctx, run.ID, 17, "manager", "stop")
				if err != nil || result["status"] != model.TaskRunStatusCanceling || ctx.Err() != context.Canceled {
					t.Fatalf("request=%+v err=%v ctx.Err=%v", result, err, ctx.Err())
				}
				callback := taskcenter.RunFinish{Status: model.TaskRunStatusRetrying, Error: context.Canceled}
				if err := finishActiveAsynqTask(ctx, db, input.TaskCode, input.SourceID, input.Attempt, callback); err != nil {
					t.Fatal(err)
				}
				var stored model.TaskRun
				if err := db.First(&stored, run.ID).Error; err != nil {
					t.Fatal(err)
				}
				if stored.Status != model.TaskRunStatusCanceling || stored.FinishedAt != nil || stored.CancelRequestedAt == nil {
					t.Fatalf("callback settled an active handler: %+v", stored)
				}
				var statsCount int64
				if err := db.Model(&model.TaskRunStat{}).Count(&statsCount).Error; err != nil || statsCount != 0 {
					t.Fatalf("callback recorded stats prematurely: count=%d err=%v", statsCount, err)
				}
				input.Attempt++
				if _, err := r.Start(context.Background(), input); !errors.Is(err, taskcenter.ErrTaskCanceled) {
					t.Fatalf("redelivery started during cancellation: %v", err)
				}
				return tt.result
			}, nil)
			if workerErr != tt.result || finishErr != nil {
				t.Fatalf("workerErr=%v finishErr=%v", workerErr, finishErr)
			}
			if _, err := r.Start(context.Background(), input); !errors.Is(err, taskcenter.ErrTaskCanceled) {
				t.Fatalf("redelivery started after cancellation was settled: %v", err)
			}
			var stored model.TaskRun
			var stat model.TaskRunStat
			if err := db.First(&stored, run.ID).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.First(&stat).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Status != tt.status || stored.FinishedAt == nil || stored.Attempt != 1 || stat.TotalCount != 1 {
				t.Fatalf("run=%+v stats=%+v", stored, stat)
			}
			var event model.TaskRunEvent
			if err := db.Where("run_id = ?", run.ID).Order("id DESC").First(&event).Error; err != nil {
				t.Fatal(err)
			}
			var meta struct {
				Attempt    int  `json:"attempt"`
				CanceledBy uint `json:"canceled_by"`
			}
			if err := json.Unmarshal([]byte(event.Meta), &meta); err != nil {
				t.Fatal(err)
			}
			if event.EventType != tt.event || meta.Attempt != 1 ||
				(tt.status == model.TaskRunStatusCanceled && (meta.CanceledBy != 17 || stat.CanceledCount != 1)) {
				t.Fatalf("event=%+v meta=%+v stats=%+v", event, meta, stat)
			}
		})
	}
}

func TestFailureCallbackRetriesDeadlockWithoutDuplicateAccounting(t *testing.T) {
	db := newFinalizationDB(t)
	ctx := context.Background()
	input := taskcenter.RunStart{TaskCode: "test:callback", SourceID: "failed-task", Attempt: 1}
	run, err := taskcenter.NewRecorderWithDB(db).Start(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	lookups := 0
	if err := db.Callback().Query().Before("gorm:query").Register("inject_run_deadlock", func(tx *gorm.DB) {
		if tx.Statement.Table == "task_runs" {
			lookups++
			if lookups == 1 {
				_ = tx.AddError(&mysql.MySQLError{Number: 1213})
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	finish := taskcenter.RunFinish{Status: model.TaskRunStatusFailed, Error: errors.New("task failed")}
	if err := finishActiveAsynqTask(ctx, db, input.TaskCode, input.SourceID, input.Attempt, finish); err != nil {
		t.Fatal(err)
	}
	if lookups != 2 {
		t.Fatalf("run lookups=%d, want 2", lookups)
	}
	var stat model.TaskRunStat
	if err := db.Where("task_code = ?", run.TaskCode).First(&stat).Error; err != nil {
		t.Fatal(err)
	}
	if stat.TotalCount != 1 || stat.FailedCount != 1 {
		t.Fatalf("unexpected counters: %+v", stat)
	}
}

// TestTaskHandlerFinishRetriesRolledBackDetailCleanup 验证删除明细后统计写入失败仍会整笔回滚，正常收尾重试只记一次成功。
func TestTaskHandlerFinishRetriesRolledBackDetailCleanup(t *testing.T) {
	db := newFinalizationDB(t)
	if err := db.Create(&model.TaskDefinition{
		Code: jobs.AuditLogTaskType, RecordSuccessMode: model.TaskRecordSuccessNone,
	}).Error; err != nil {
		t.Fatal(err)
	}
	r := taskcenter.NewRecorderWithDB(db)
	defer taskcenter.SetRecorderForTesting(r)()
	ctx := context.Background()
	run, err := r.Start(ctx, taskcenter.RunStart{TaskCode: jobs.AuditLogTaskType, SourceID: "audit-task", Attempt: 1})
	if err != nil {
		t.Fatal(err)
	}
	var recordDeadline time.Time
	statsWrites := 0
	if err := db.Callback().Create().Before("gorm:create").Register("inject_stats_deadlock", func(tx *gorm.DB) {
		if tx.Statement.Table != "task_run_stats" {
			return
		}
		statsWrites++
		deadline, ok := tx.Statement.Context.Deadline()
		if !ok {
			t.Fatal("stats write lacks a recording deadline")
		}
		if statsWrites == 1 {
			recordDeadline = deadline
			_ = tx.AddError(&mysql.MySQLError{Number: 1213})
		} else if !deadline.Equal(recordDeadline) {
			t.Fatalf("stats retry changed recording deadline: %v != %v", deadline, recordDeadline)
		}
	}); err != nil {
		t.Fatal(err)
	}
	handlerCalls := 0
	workerErr, finishErr := processAsynqTaskHandler(ctx, run, func(context.Context, []byte) error {
		handlerCalls++
		return nil
	}, nil)
	if workerErr != nil || finishErr != nil || handlerCalls != 1 || statsWrites != 2 {
		t.Fatalf("workerErr=%v finishErr=%v handlerCalls=%d statsWrites=%d", workerErr, finishErr, handlerCalls, statsWrites)
	}
	var stat model.TaskRunStat
	if err := db.First(&stat).Error; err != nil {
		t.Fatal(err)
	}
	if stat.TotalCount != 1 || stat.SuccessCount != 1 || stat.SampledSuccessCount != 0 {
		t.Fatalf("unexpected accounting: %+v", stat)
	}
	for _, target := range []any{&model.TaskRun{}, &model.TaskRunEvent{}} {
		var count int64
		if err := db.Model(target).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("task details still exist: %T count=%d err=%v", target, count, err)
		}
	}
}

func TestTimeoutCallbackFinalizesAndFencesLateHandler(t *testing.T) {
	for _, claimed := range []bool{true, false} {
		t.Run(map[bool]string{true: "claimed", false: "before claim"}[claimed], func(t *testing.T) {
			db := newFinalizationDB(t)
			r := taskcenter.NewRecorderWithDB(db)
			s := service.NewExportCenterServiceWithDeps(service.ExportCenterServiceDeps{DB: db})
			first, err := r.Start(context.Background(), taskcenter.RunStart{TaskCode: jobs.TypeExportFileList, SourceID: "timeout-task", Attempt: 1})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.CreateRecord(context.Background(), service.ExportRecordCreateInput{Scene: model.ExportSceneFileList, TaskRunID: first.ID}); err != nil {
				t.Fatal(err)
			}
			if claimed {
				if _, ok, err := s.ClaimExecution(context.Background(), first.ID, "timeout-task:attempt:1"); err != nil || !ok {
					t.Fatalf("claim=%v err=%v", ok, err)
				}
			}
			ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			defer cancel()
			finish := taskcenter.RunFinish{Status: model.TaskRunStatusRetrying, Error: context.DeadlineExceeded}
			if err := finishActiveAsynqTask(ctx, db, jobs.TypeExportFileList, "timeout-task", 1, finish); err != nil {
				t.Fatal(err)
			}
			var stored model.TaskRun
			if err := db.First(&stored, first.ID).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Status != model.TaskRunStatusRetrying {
				t.Fatalf("status=%d", stored.Status)
			}
			var export model.SysExportRecord
			if err := db.Where("task_run_id = ?", first.ID).First(&export).Error; err != nil {
				t.Fatal(err)
			}
			if export.Status != model.TaskRunStatusRetrying || resources.NewMyExportRecordResource(&export).Stage != model.ExportStageRetrying {
				t.Fatalf("export status=%d", export.Status)
			}
			assertStaleWriterRejected := func() {
				t.Helper()
				file := model.NewUploadFiles()
				file.ID = 13
				input := service.ExportRecordSuccessInput{File: file, ExecutionToken: "timeout-task:attempt:1"}
				if _, ok, err := s.ClaimExecution(context.Background(), first.ID, input.ExecutionToken); err != nil || ok {
					t.Fatalf("late claim reopened timed out attempt: claimed=%v err=%v", ok, err)
				}
				if err := s.MarkFailed(context.Background(), first.ID, model.TaskRunStatusFailed, errors.New("late failure"), input.ExecutionToken); err != nil {
					t.Fatal(err)
				}
				if _, committed, err := s.CommitSuccess(context.Background(), first.ID, input); committed || !errors.Is(err, service.ErrExportRecordFinalized) {
					t.Fatalf("stale worker committed output: committed=%v err=%v", committed, err)
				}
				if err := s.MarkRunningWithTotal(context.Background(), first.ID, 10, input.ExecutionToken); !errors.Is(err, service.ErrExportRecordFinalized) {
					t.Fatalf("stale worker restarted export: %v", err)
				}
				if err := s.UpdateProgress(context.Background(), first.ID, 5, 10, input.ExecutionToken); !errors.Is(err, service.ErrExportRecordFinalized) {
					t.Fatalf("stale worker updated progress: %v", err)
				}
			}
			assertStaleWriterRejected()
			second, err := r.Start(context.Background(), taskcenter.RunStart{TaskCode: jobs.TypeExportFileList, SourceID: "timeout-task", Attempt: 2})
			if err != nil || second.ID != first.ID {
				t.Fatalf("retry=%+v err=%v", second, err)
			}
			if _, ok, err := s.ClaimExecution(context.Background(), second.ID, "timeout-task:attempt:2", "timeout-task:attempt:1"); err != nil || !ok {
				t.Fatalf("claim=%v err=%v", ok, err)
			}
			assertStaleWriterRejected()
			for _, lateErr := range []error{nil, context.DeadlineExceeded} {
				if err := r.Finish(ctx, first, taskcenter.RunFinish{Error: lateErr}); !errors.Is(err, taskcenter.ErrTaskRunStatusChanged) {
					t.Fatalf("old handler must be fenced: %v", err)
				}
			}
			if err := s.MarkRetrying(ctx, first.ID, context.DeadlineExceeded, "timeout-task:attempt:1"); err != nil {
				t.Fatal(err)
			}
			if err := s.MarkFailed(ctx, first.ID, model.TaskRunStatusTimeout, context.DeadlineExceeded, "timeout-task:attempt:1"); err != nil {
				t.Fatal(err)
			}
			if err := finishActiveAsynqTask(ctx, db, jobs.TypeExportFileList, "timeout-task", 1, finish); err != nil {
				t.Fatal(err)
			}
			if err := db.First(&stored, first.ID).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.First(&export, export.ID).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Status != model.TaskRunStatusRunning || stored.DetailRecordMode != model.TaskDetailRecordUndecided || stored.Attempt != 2 || export.Status != model.TaskRunStatusRunning || export.ExecutionToken != "timeout-task:attempt:2" {
				t.Fatalf("late handler changed new attempt: run=%+v export=%+v", stored, export)
			}
			if err := r.Finish(context.Background(), second, taskcenter.RunFinish{}); err != nil {
				t.Fatal(err)
			}
			file := model.NewUploadFiles()
			file.ID = 9
			if err := s.MarkSuccess(context.Background(), second.ID, service.ExportRecordSuccessInput{File: file, ExecutionToken: "timeout-task:attempt:2"}); err != nil {
				t.Fatal(err)
			}
			if err := finishActiveAsynqTask(ctx, db, jobs.TypeExportFileList, "timeout-task", 2, taskcenter.RunFinish{Error: context.DeadlineExceeded}); err != nil {
				t.Fatal(err)
			}
			var stats model.TaskRunStat
			if err := db.First(&stats).Error; err != nil {
				t.Fatal(err)
			}
			if stats.TotalCount != 1 || stats.SuccessCount != 1 {
				t.Fatalf("duplicate statistics: %+v", stats)
			}
		})
	}
}

func TestCommittedExportWinsLateQueueDeadline(t *testing.T) {
	for _, finish := range []taskcenter.RunFinish{
		{Status: model.TaskRunStatusRetrying, Error: context.DeadlineExceeded},
		{Error: context.DeadlineExceeded},
	} {
		t.Run(map[bool]string{true: "queue retries", false: "last attempt"}[finish.Status == model.TaskRunStatusRetrying], func(t *testing.T) {
			db := newFinalizationDB(t)
			ctx := context.Background()
			r := taskcenter.NewRecorderWithDB(db)
			s := service.NewExportCenterServiceWithDeps(service.ExportCenterServiceDeps{DB: db})
			input := taskcenter.RunStart{TaskCode: jobs.TypeExportFileList, SourceID: "done-file", Attempt: 1}
			run, err := r.Start(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.CreateRecord(ctx, service.ExportRecordCreateInput{Scene: model.ExportSceneFileList, TaskRunID: run.ID}); err != nil {
				t.Fatal(err)
			}
			token := "done-file:attempt:1"
			if _, claimed, err := s.ClaimExecution(ctx, run.ID, token); err != nil || !claimed {
				t.Fatalf("claimed=%v err=%v", claimed, err)
			}
			file := model.NewUploadFiles()
			file.ID = 75
			if err := s.MarkSuccess(ctx, run.ID, service.ExportRecordSuccessInput{File: file, ExecutionToken: token}); err != nil {
				t.Fatal(err)
			}
			if err := finishActiveAsynqTask(ctx, db, run.TaskCode, run.SourceID, 1, finish); err != nil {
				t.Fatal(err)
			}
			var stored model.TaskRun
			if err := db.First(&stored, run.ID).Error; err != nil || stored.Status != model.TaskRunStatusSuccess {
				t.Fatalf("task status=%d err=%v", stored.Status, err)
			}
			input.Attempt++
			replayed, err := r.Start(ctx, input)
			if err != nil || replayed.ID != run.ID || replayed.Status != model.TaskRunStatusSuccess {
				t.Fatalf("redelivery created a new execution: run=%+v err=%v", replayed, err)
			}
			var stat model.TaskRunStat
			if err := db.First(&stat).Error; err != nil || stat.TotalCount != 1 || stat.SuccessCount != 1 {
				t.Fatalf("stats=%+v err=%v", stat, err)
			}
		})
	}
}

func TestFailureCallbackFinalizesLastAttempt(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cause  error
		status uint8
	}{
		{"timeout", context.DeadlineExceeded, model.TaskRunStatusTimeout},
		{"interrupted", context.Canceled, model.TaskRunStatusInterrupted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newFinalizationDB(t)
			if err := db.AutoMigrate(&struct {
				model.SysMessage
				ID        uint `gorm:"primaryKey;autoIncrement"`
				DeletedAt uint `gorm:"default:0"`
			}{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("CREATE UNIQUE INDEX message_recipient_batch ON sys_messages(user_id, batch_id)").Error; err != nil {
				t.Fatal(err)
			}
			r := taskcenter.NewRecorderWithDB(db)
			s := service.NewExportCenterServiceWithDeps(service.ExportCenterServiceDeps{DB: db})
			run, err := r.Start(context.Background(), taskcenter.RunStart{TaskCode: jobs.TypeExportFileList, SourceID: "final-task", Attempt: 3})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.CreateRecord(context.Background(), service.ExportRecordCreateInput{Scene: model.ExportSceneFileList, TaskRunID: run.ID, TriggerUserID: 17}); err != nil {
				t.Fatal(err)
			}
			if _, ok, err := s.ClaimExecution(context.Background(), run.ID, "final-task:attempt:3"); err != nil || !ok {
				t.Fatalf("claim=%v err=%v", ok, err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			if tc.cause == context.DeadlineExceeded {
				cancel()
				ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			}
			cancel()
			finish := resolveAsynqRunFinish(ctx, nil)
			if !errors.Is(finish.Error, tc.cause) {
				t.Fatalf("expired execution cannot succeed: %+v", finish)
			}
			for range 2 {
				if err := finishActiveAsynqTask(ctx, db, jobs.TypeExportFileList, "final-task", 3, finish); err != nil {
					t.Fatal(err)
				}
			}
			var messages []model.SysMessage
			if err := db.Where("user_id = ?", 17).Find(&messages).Error; err != nil || len(messages) != 1 {
				t.Fatalf("terminal notifications=%d err=%v", len(messages), err)
			}
			var payload struct {
				Status uint8 `json:"status"`
			}
			if err := json.Unmarshal([]byte(messages[0].Payload), &payload); err != nil || payload.Status != tc.status {
				t.Fatalf("notification status=%d want=%d err=%v", payload.Status, tc.status, err)
			}
			var stored model.TaskRun
			if err := db.First(&stored, run.ID).Error; err != nil {
				t.Fatal(err)
			}
			var export model.SysExportRecord
			if err := db.Where("task_run_id = ?", run.ID).First(&export).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Status != tc.status || export.Status != tc.status {
				t.Fatalf("unfinished timeout: %d / %d", stored.Status, export.Status)
			}
			if err := db.Exec("INSERT INTO task_definitions (code, status, allow_retry, deleted_at) VALUES (?, ?, ?, 0)", run.TaskCode, model.TaskStatusEnabled, model.TaskRetryAllowed).Error; err != nil {
				t.Fatal(err)
			}
			result, err := s.Detail(export.ID)
			if err != nil {
				t.Fatal(err)
			}
			detail := result.(*resources.ExportRecordResources)
			if !detail.CanRetry || detail.Stage != tc.status {
				t.Fatalf("failed export stage or retry eligibility: %+v", detail)
			}
			var stats model.TaskRunStat
			if err := db.First(&stats).Error; err != nil {
				t.Fatal(err)
			}
			if stats.TotalCount != 1 || (tc.status == model.TaskRunStatusTimeout && stats.TimeoutCount != 1) || (tc.status == model.TaskRunStatusInterrupted && stats.InterruptedCount != 1) {
				t.Fatalf("wrong timeout statistics: %+v", stats)
			}
		})
	}
}

func TestDeliveryFailureBeforeStartMovesBothRecords(t *testing.T) {
	db := newFinalizationDB(t)
	ctx := context.Background()
	r := taskcenter.NewRecorderWithDB(db)
	s := service.NewExportCenterServiceWithDeps(service.ExportCenterServiceDeps{DB: db})
	run, err := r.Enqueue(ctx, taskcenter.RunStart{TaskCode: jobs.TypeExportRequestLog, SourceID: "not-started"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRecord(ctx, service.ExportRecordCreateInput{Scene: model.ExportSceneRequestLog, TaskRunID: run.ID}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		attempt int
		finish  taskcenter.RunFinish
		want    uint8
	}{
		{1, taskcenter.RunFinish{Status: model.TaskRunStatusRetrying, Error: context.DeadlineExceeded}, model.TaskRunStatusRetrying},
		{2, taskcenter.RunFinish{Error: context.DeadlineExceeded}, model.TaskRunStatusTimeout},
	} {
		if err := finishActiveAsynqTask(ctx, db, run.TaskCode, run.SourceID, tc.attempt, tc.finish); err != nil {
			t.Fatal(err)
		}
		var stored model.TaskRun
		var export model.SysExportRecord
		if err := db.First(&stored, run.ID).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Where("task_run_id = ?", run.ID).First(&export).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := r.Start(ctx, taskcenter.RunStart{TaskCode: run.TaskCode, SourceID: run.SourceID, Attempt: tc.attempt}); !errors.Is(err, taskcenter.ErrTaskRunStatusChanged) {
			t.Fatalf("late start reopened closed attempt: %v", err)
		}
		if stored.Attempt != tc.attempt || stored.Status != tc.want || export.Status != tc.want {
			t.Fatalf("attempt=%d run=%d export=%d want=%d", stored.Attempt, stored.Status, export.Status, tc.want)
		}
	}
}

// TestRetryFailureBeforeStartExcludesPreviousAttempt 验证新投递未登记启动时，终态及统计不计入上一轮执行和退避耗时。
func TestRetryFailureBeforeStartExcludesPreviousAttempt(t *testing.T) {
	db := newFinalizationDB(t)
	ctx := t.Context()
	r := taskcenter.NewRecorderWithDB(db)
	run, err := r.Start(ctx, taskcenter.RunStart{TaskCode: jobs.TypeExportRequestLog, SourceID: "before-start", Attempt: 1})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 5, 10, 12, 0, 0, 0, time.Local)
	if err := db.Model(run).UpdateColumn("started_at", start).Error; err != nil {
		t.Fatal(err)
	}
	s := service.NewExportCenterServiceWithDeps(service.ExportCenterServiceDeps{DB: db})
	if _, err := s.CreateRecord(ctx, service.ExportRecordCreateInput{Scene: model.ExportSceneRequestLog, TaskRunID: run.ID}); err != nil {
		t.Fatal(err)
	}
	first := taskcenter.RunFinish{Status: model.TaskRunStatusRetrying, Error: context.DeadlineExceeded, FinishedAt: start.Add(time.Second)}
	if err := finishActiveAsynqTask(ctx, db, run.TaskCode, run.SourceID, 1, first); err != nil {
		t.Fatal(err)
	}
	next := taskcenter.RunFinish{Error: context.DeadlineExceeded, FinishedAt: start.Add(30 * time.Minute)}
	if err := finishActiveAsynqTask(ctx, db, run.TaskCode, run.SourceID, 2, next); err != nil {
		t.Fatal(err)
	}
	var stored model.TaskRun
	if err := db.First(&stored, run.ID).Error; err != nil {
		t.Fatal(err)
	}
	var stats model.TaskRunStat
	if err := db.First(&stats).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.TaskRunStatusTimeout || stored.Attempt != 2 || stored.StartedAt != nil || stored.DurationMS != 0 ||
		stats.TotalCount != 1 || stats.DurationTotalMS != 0 || stats.DurationMaxMS != 0 {
		t.Fatalf("run=%+v stats=%+v", stored, stats)
	}
}

func TestFailureCallbackClosesUnclaimedExport(t *testing.T) {
	for _, wrapperFinished := range []bool{false, true} {
		t.Run(map[bool]string{false: "timeout before claim", true: "claim error after wrapper finish"}[wrapperFinished], func(t *testing.T) {
			db := newFinalizationDB(t)
			r := taskcenter.NewRecorderWithDB(db)
			s := service.NewExportCenterServiceWithDeps(service.ExportCenterServiceDeps{DB: db})
			run, err := r.Start(context.Background(), taskcenter.RunStart{TaskCode: jobs.TypeExportFileList, SourceID: "unclaimed-task", Attempt: 3})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.CreateRecord(context.Background(), service.ExportRecordCreateInput{Scene: model.ExportSceneFileList, TaskRunID: run.ID}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			defer cancel()
			finish := taskcenter.RunFinish{Error: context.DeadlineExceeded}
			if wrapperFinished {
				finish.Error = errors.New("claim failed")
				if err := r.Finish(ctx, run, finish); err != nil {
					t.Fatal(err)
				}
			}
			for i := 0; i < 2; i++ {
				if err := finishActiveAsynqTask(ctx, db, jobs.TypeExportFileList, "unclaimed-task", 3, finish); err != nil {
					t.Fatal(err)
				}
			}
			var export model.SysExportRecord
			if err := db.Where("task_run_id = ?", run.ID).First(&export).Error; err != nil {
				t.Fatal(err)
			}
			if export.Status != model.TaskResultStatus(finish.Error) || export.FinishedAt == nil {
				t.Fatalf("unclaimed export left active: %+v", export)
			}
			var stats []model.TaskRunStat
			if err := db.Find(&stats).Error; err != nil {
				t.Fatal(err)
			}
			if len(stats) == 0 {
				t.Fatal("missing final statistics")
			}
			for _, stat := range stats {
				if stat.TotalCount != 1 {
					t.Fatalf("callback duplicated statistics: %+v", stat)
				}
			}
		})
	}
}

func TestFailureCallbackPreservesCanceledTask(t *testing.T) {
	db := newFinalizationDB(t)
	r := taskcenter.NewRecorderWithDB(db)
	s := service.NewExportCenterServiceWithDeps(service.ExportCenterServiceDeps{DB: db})
	run, err := r.Start(context.Background(), taskcenter.RunStart{TaskCode: jobs.TypeExportFileList, SourceID: "canceled-task", Attempt: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRecord(context.Background(), service.ExportRecordCreateInput{Scene: model.ExportSceneFileList, TaskRunID: run.ID}); err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(context.Background(), run, taskcenter.RunFinish{Status: model.TaskRunStatusCanceled}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := finishActiveAsynqTask(ctx, db, jobs.TypeExportFileList, "canceled-task", 1, taskcenter.RunFinish{Error: context.Canceled}); err != nil {
		t.Fatal(err)
	}
	var export model.SysExportRecord
	if err := db.Where("task_run_id = ?", run.ID).First(&export).Error; err != nil {
		t.Fatal(err)
	}
	if export.Status != model.TaskRunStatusCanceled {
		t.Fatalf("canceled export overwritten: %+v", export)
	}
	var stat model.TaskRunStat
	if err := db.First(&stat).Error; err != nil {
		t.Fatal(err)
	}
	if stat.TotalCount != 1 || stat.CanceledCount != 1 {
		t.Fatalf("canceled statistics overwritten: %+v", stat)
	}
}
