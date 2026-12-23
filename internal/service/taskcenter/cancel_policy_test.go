package taskcenter

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	baseservice "github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
	"github.com/wannanbigpig/gin-layout/internal/taskoutbox"
)

func newCancellationDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newTaskCenterTestDB(t)
	if err := db.AutoMigrate(&struct {
		model.TaskOutbox
		ID uint `gorm:"primaryKey;autoIncrement"`
	}{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestManagedExportCancelBeforeRetryClaim(t *testing.T) {
	db := newCancellationDB(t)
	if err := db.AutoMigrate(&struct {
		model.SysExportRecord
		ID uint `gorm:"primaryKey;autoIncrement"`
	}{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	r := NewRecorderWithDB(db)
	start := RunStart{TaskCode: "export:file-list", SourceID: taskkit.NewTaskID(), Queue: "default", Source: model.TaskSourceManual, Attempt: 1, RetryOfRunID: 12}
	run, err := r.Enqueue(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	exporter := baseservice.NewExportCenterServiceWithDeps(baseservice.ExportCenterServiceDeps{DB: db})
	if _, err := exporter.CreateRecord(ctx, baseservice.ExportRecordCreateInput{TaskRunID: run.ID, Scene: model.ExportSceneFileList}); err != nil {
		t.Fatal(err)
	}
	publish := model.TaskOutbox{RunID: run.ID, Kind: taskoutbox.Publish, DedupeKey: run.SourceID}
	if _, err := taskoutbox.Put(db, &publish); err != nil {
		t.Fatal(err)
	}
	inspector := &stubInspector{activeAttempt: 1, deleteFunc: func() error {
		var stored model.TaskRun
		var export model.SysExportRecord
		if err := db.First(&stored, run.ID).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Where("task_run_id = ?", run.ID).First(&export).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.First(&publish, publish.ID).Error; err != nil {
			t.Fatal(err)
		}
		if stored.Status != model.TaskRunStatusCanceled || stored.Attempt != 1 || stored.StartedAt != nil || export.Status != model.TaskRunStatusCanceled || publish.Status != taskoutbox.Stopped {
			t.Errorf("queue cleanup before commit: run=%d attempt=%d export=%d publish=%s", stored.Status, stored.Attempt, export.Status, publish.Status)
		}
		return errors.New("active task")
	}}
	defer queue.SetInspectorForTesting(inspector)()
	svc := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
	for _, id := range []uint{1, 2} {
		result, err := svc.CancelTask(ctx, run.ID, id, "requester", "stop")
		if err != nil || result["status"] != model.TaskRunStatusCanceled || result["canceled_by"] != uint(1) {
			t.Fatalf("cancel=%+v error=%v", result, err)
		}
	}
	if len(inspector.deleted) != 1 || len(inspector.canceled) != 0 {
		t.Fatalf("inspector=%+v", inspector)
	}
	start.Source = model.TaskSourceQueue
	if _, err := r.Start(ctx, start); !errors.Is(err, ErrTaskCanceled) {
		t.Fatalf("late claim=%v", err)
	}
}

func registerCancelRun(t *testing.T, db *gorm.DB, p taskkit.CancelPolicy) (*model.TaskRun, RunStart) {
	t.Helper()
	const code = "test:cancel-policy"
	restore, err := taskkit.RegisterAsyncForTesting(taskkit.AsyncSpec{
		Definition: model.TaskDefinition{Code: code, Queue: "default"},
		Handle:     func(context.Context, []byte) error { return nil },
		Cancel:     p,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	start := RunStart{TaskCode: code, Queue: "default", SourceID: taskkit.NewTaskID()}
	run, err := NewRecorderWithDB(db).Enqueue(t.Context(), start)
	if err != nil {
		t.Fatal(err)
	}
	start.Attempt = 1
	return run, start
}

func TestManagedCancelBusinessEntryAndRollback(t *testing.T) {
	ctx := t.Context()
	db := newCancellationDB(t)
	inspector := &stubInspector{}
	defer queue.SetInspectorForTesting(inspector)()
	svc := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
	rejected := errors.New("already committed")
	var reqs []taskkit.CancelRequest
	run, start := registerCancelRun(t, db, taskkit.CancelPolicy{
		BusinessOnly: true,
		OnRequestTx: func(_ context.Context, tx *gorm.DB, r taskkit.CancelRequest) error {
			reqs = append(reqs, r)
			if err := tx.Exec("INSERT INTO admin_user (username) VALUES (?)", r.CanceledByAccount).Error; err != nil {
				return err
			}
			if r.CanceledBy == 10 {
				return rejected
			}
			return nil
		},
		OnResolved: func(context.Context, taskkit.CancelResult) error {
			t.Error("notification executed in cancellation transaction")
			return nil
		},
	})
	publish := model.TaskOutbox{RunID: run.ID, Kind: taskoutbox.Publish, DedupeKey: run.SourceID}
	if _, err := taskoutbox.Put(db, &publish); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CancelTask(ctx, run.ID, 10, "blocked", ""); err == nil || len(reqs) != 0 {
		t.Fatalf("entry not blocked: %v", err)
	}
	if _, err := svc.CancelBusinessTask(ctx, run.ID, 10, "rejected", ""); !errors.Is(err, rejected) {
		t.Fatalf("business rejection: %v", err)
	}
	if err := db.Exec("CREATE TRIGGER fail_notice BEFORE INSERT ON task_outbox WHEN NEW.kind = 'resolved' BEGIN SELECT RAISE(ABORT,'write failed'); END").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CancelBusinessTask(ctx, run.ID, 11, "retry", ""); err == nil {
		t.Fatal("missing notice did not roll back cancellation")
	}
	var count int64
	if err := db.Table("admin_user").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("business changes survived failure: %d %v", count, err)
	}
	if err := db.First(&publish, publish.ID).Error; err != nil || publish.Status != taskoutbox.Pending {
		t.Fatalf("publish=%+v err=%v", publish, err)
	}
	if err := db.First(run, run.ID).Error; err != nil || run.Status != model.TaskRunStatusPending || len(inspector.deleted)+len(inspector.canceled) != 0 {
		t.Fatalf("rollback: run=%+v inspector=%+v err=%v", run, inspector, err)
	}
	if err := db.Exec("DROP TRIGGER fail_notice").Error; err != nil {
		t.Fatal(err)
	}
	result, err := svc.CancelBusinessTask(ctx, run.ID, 12, "owner", " stop ")
	if err != nil || result["status"] != model.TaskRunStatusCanceled || len(inspector.deleted) != 1 || len(reqs) != 3 {
		t.Fatalf("cancel=%v hooks=%+v err=%v", result, reqs, err)
	}
	if want := (taskkit.CancelRequest{RunID: run.ID, TaskCode: start.TaskCode, Queue: start.Queue, SourceID: start.SourceID, Status: model.TaskRunStatusPending, BusinessEntry: true, CanceledBy: 12, CanceledByAccount: "owner", Reason: "stop"}); reqs[2] != want {
		t.Fatalf("request=%+v want=%+v", reqs[2], want)
	}
	assertCancelNotice(t, db, reqs[2], model.TaskRunStatusCanceled)
}

func assertCancelNotice(t *testing.T, db *gorm.DB, req taskkit.CancelRequest, status uint8) {
	t.Helper()
	var rows []model.TaskOutbox
	if err := db.Where("run_id = ? AND kind = ?", req.RunID, taskoutbox.Resolved).Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].Status != taskoutbox.Pending {
		t.Fatalf("pending cancellation notice: rows=%+v err=%v", rows, err)
	}
	var notice cancelNotice
	if err := json.Unmarshal([]byte(rows[0].Payload), &notice); err != nil {
		t.Fatal(err)
	}
	var terminal model.TaskRunEvent
	if err := db.Where("run_id = ?", req.RunID).Order("id DESC").First(&terminal).Error; err != nil {
		t.Fatal(err)
	}
	eventType, _ := resolveFinishEvent(status)
	if notice.Name != "default" || notice.Result.CancelRequest != req || notice.Result.FinalStatus != status ||
		notice.Result.EventID != terminal.ID || terminal.EventType != eventType || notice.Result.FinishedAt.IsZero() {
		t.Fatalf("notice=%+v terminal=%+v request=%+v", notice, terminal, req)
	}
}

func TestManagedCancelRunningOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		handlerErr error
		want       uint8
	}{
		{"cooperative success", "", nil, model.TaskRunStatusSuccess},
		{"cooperative failure", "", errors.New("handler failed"), model.TaskRunStatusFailed},
		{"cooperative stopped", "", context.Canceled, model.TaskRunStatusCanceled},
		{"cooperative timeout", "", context.DeadlineExceeded, model.TaskRunStatusTimeout},
		{"revoked before success", taskkit.RevokeOnAccept, nil, model.TaskRunStatusCanceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := newCancellationDB(t)
			r := NewRecorderWithDB(db)
			var reqs []taskkit.CancelRequest
			_, start := registerCancelRun(t, db, taskkit.CancelPolicy{
				Mode: tc.mode, OnRequestTx: func(_ context.Context, tx *gorm.DB, req taskkit.CancelRequest) error {
					reqs = append(reqs, req)
					return tx.Exec("INSERT INTO admin_user (username) VALUES (?)", req.CanceledByAccount).Error
				},
				OnResolved: func(context.Context, taskkit.CancelResult) error { t.Fatal("notification in transaction"); return nil },
			})
			run, err := r.Start(ctx, start)
			if err != nil {
				t.Fatal(err)
			}
			inspector := &stubInspector{cancelFunc: func() error {
				var count int64
				if err := db.Table("admin_user").Count(&count).Error; err != nil || count != 1 {
					t.Fatalf("signal before commit: count=%d err=%v", count, err)
				}
				return errors.New("signal unavailable")
			}}
			defer queue.SetInspectorForTesting(inspector)()
			svc := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
			result, err := svc.CancelTask(ctx, run.ID, 1, "owner", "stop")
			if err == nil || result["status"] != model.TaskRunStatusCanceling || len(reqs) != 1 {
				t.Fatalf("request=%+v err=%v", result, err)
			}
			inspector.cancelFunc = nil
			result, err = svc.CancelTask(ctx, run.ID, 2, "other", "second")
			if err != nil || result["canceled_by"] != uint(1) || len(reqs) != 1 || len(inspector.canceled) != 2 {
				t.Fatalf("repeat=%+v err=%v", result, err)
			}
			want := taskkit.CancelRequest{RunID: run.ID, TaskCode: start.TaskCode, SourceID: start.SourceID, Queue: start.Queue, Status: model.TaskRunStatusRunning, Attempt: 1, CanceledBy: 1, CanceledByAccount: "owner", Reason: "stop"}
			if reqs[0] != want {
				t.Fatalf("request=%+v want=%+v", reqs, want)
			}
			finish := RunFinish{QueueHandler: &QueueHandlerResult{Err: tc.handlerErr}}
			if err := r.Finish(ctx, run, finish); err != nil {
				t.Fatal(err)
			}
			if err := r.Finish(ctx, run, finish); !errors.Is(err, ErrTaskRunStatusChanged) {
				t.Fatalf("duplicate finish: %v", err)
			}
			result, err = svc.CancelTask(ctx, run.ID, 3, "third", "")
			if err != nil || result["status"] != tc.want || result["canceled_by"] != uint(1) || len(reqs) != 1 || len(inspector.canceled) != 2 {
				t.Fatalf("settled=%+v err=%v", result, err)
			}
			assertCancelNotice(t, db, want, tc.want)
		})
	}
}

func TestManagedCancelRetryingPreservesExecutionTime(t *testing.T) {
	ctx := t.Context()
	db := newCancellationDB(t)
	r := NewRecorderWithDB(db)
	var req taskkit.CancelRequest
	_, start := registerCancelRun(t, db, taskkit.CancelPolicy{OnRequestTx: func(_ context.Context, _ *gorm.DB, v taskkit.CancelRequest) error { req = v; return nil }})
	run, err := r.Start(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(ctx, run, RunFinish{Status: model.TaskRunStatusRetrying, FinishedAt: run.StartedAt.Add(2 * time.Second)}); err != nil {
		t.Fatal(err)
	}
	defer queue.SetInspectorForTesting(nil)()
	result, err := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db}).CancelTask(ctx, run.ID, 2, "operator", "stop")
	if err != nil || result["status"] != model.TaskRunStatusCanceled || req.Attempt != 1 || req.Status != model.TaskRunStatusRetrying {
		t.Fatalf("result=%+v req=%+v err=%v", result, req, err)
	}
	var stat model.TaskRunStat
	if err := db.First(&stat).Error; err != nil || stat.DurationTotalMS != 2000 || stat.CanceledCount != 1 {
		t.Fatalf("stat=%+v err=%v", stat, err)
	}
}

// TestCancelFinishUsesPersistedPolicy 模拟受理进程和收尾进程使用不同声明，也覆盖旧版导出在途请求。
func TestCancelFinishUsesPersistedPolicy(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{true: "legacy export", false: "managed subscription changed"}[legacy], func(t *testing.T) {
			ctx := t.Context()
			db := newCancellationDB(t)
			r := NewRecorderWithDB(db)
			start := RunStart{TaskCode: "export:file-list", Queue: "default", SourceID: "legacy-export", Attempt: 1}
			if !legacy {
				_, start = registerCancelRun(t, db, taskkit.CancelPolicy{Subscribers: map[string]taskkit.ResultHandler{"new": func(context.Context, taskkit.CancelResult) error { return nil }}})
			}
			run, err := r.Start(ctx, start)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&model.TaskRun{}).Where("id = ?", run.ID).Updates(map[string]any{"status": model.TaskRunStatusCanceling, "cancel_requested_at": time.Now()}).Error; err != nil {
				t.Fatal(err)
			}
			meta := map[string]any{"canceled_by": 7, "cancel_reason": "first", "attempt": 1}
			if !legacy {
				meta["cancel_policy"] = map[string]any{"mode": "revoke", "business_entry": true, "status": model.TaskRunStatusRunning, "subscribers": []string{"default"}}
			}
			if err := db.Create(newEvent(run.ID, model.TaskEventCancelRequest, "task cancellation requested", meta)).Error; err != nil {
				t.Fatal(err)
			}
			if err := r.Finish(ctx, run, RunFinish{QueueHandler: &QueueHandlerResult{}}); err != nil || run.Status != model.TaskRunStatusCanceled {
				t.Fatalf("finish=%v status=%d", err, run.Status)
			}
			if !legacy {
				assertCancelNotice(t, db, taskkit.CancelRequest{RunID: run.ID, TaskCode: start.TaskCode, SourceID: start.SourceID, Queue: start.Queue, Status: model.TaskRunStatusRunning, Attempt: 1, CanceledBy: 7, Reason: "first", BusinessEntry: true}, model.TaskRunStatusCanceled)
			}
		})
	}
}

// TestManagedCancelFollowsWorkerClaim 在取消入口读到排队状态之后、事务加锁之前，先由 Worker 认领运行。
func TestManagedCancelFollowsWorkerClaim(t *testing.T) {
	ctx := t.Context()
	db := newCancellationDB(t)
	r := NewRecorderWithDB(db)
	var requests []taskkit.CancelRequest
	pending, start := registerCancelRun(t, db, taskkit.CancelPolicy{OnRequestTx: func(_ context.Context, _ *gorm.DB, req taskkit.CancelRequest) error {
		requests = append(requests, req)
		return nil
	}})
	var worker *model.TaskRun
	var claimed bool
	if err := db.Callback().Query().After("gorm:query").Register("claim_before_cancel_lock", func(tx *gorm.DB) {
		if claimed || tx.Statement.Table != "task_runs" {
			return
		}
		claimed = true
		var err error
		worker, err = r.Start(ctx, start)
		if err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	inspector := &stubInspector{}
	defer queue.SetInspectorForTesting(inspector)()
	result, err := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db}).CancelTask(ctx, pending.ID, 3, "owner", "stop")
	if err != nil || result["status"] != model.TaskRunStatusCanceling || len(inspector.deleted) != 0 || len(inspector.canceled) != 1 || len(requests) != 1 ||
		requests[0].Status != model.TaskRunStatusRunning || requests[0].Attempt != 1 {
		t.Fatalf("claim race: result=%+v requests=%+v inspector=%+v err=%v", result, requests, inspector, err)
	}
	if err := r.Finish(ctx, worker, RunFinish{QueueHandler: &QueueHandlerResult{Err: context.Canceled}}); err != nil || worker.Status != model.TaskRunStatusCanceled || len(requests) != 1 {
		t.Fatalf("finish=%+v requests=%+v err=%v", worker, requests, err)
	}
}
