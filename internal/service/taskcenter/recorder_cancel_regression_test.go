package taskcenter

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	baseservice "github.com/wannanbigpig/gin-layout/internal/service"
)

// TestCancelRunningTaskRecordsIntentBeforeSignaling 验证信号发送失败时仍保留唯一取消意图，队列重投不能再执行。
func TestCancelRunningTaskRecordsIntentBeforeSignaling(t *testing.T) {
	db := newTaskCenterTestDB(t)
	recorder := NewRecorderWithDB(db)
	ctx := context.Background()
	input := RunStart{TaskCode: "retry:active-cancel", SourceID: "active-cancel", Queue: "default", Attempt: 1}
	run, err := recorder.Start(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	inspector := &stubInspector{cancelErr: errors.New("signal temporarily unavailable")}
	defer queue.SetInspectorForTesting(inspector)()
	service := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
	result, err := service.CancelTask(ctx, run.ID, 1, "requester", "manual cancel")
	if err == nil || result["status"] != model.TaskRunStatusCanceling || result["canceled_by"] != uint(1) {
		t.Fatalf("must report signal failure and preserve committed metadata for audit: result=%+v err=%v", result, err)
	}
	var stored model.TaskRun
	if err := db.First(&stored, run.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.TaskRunStatusCanceling || stored.CancelRequestedAt == nil || stored.FinishedAt != nil {
		t.Fatalf("cancel request cannot be lost or treated as worker completion: %+v", stored)
	}
	input.Attempt++
	if _, err := recorder.Start(ctx, input); !errors.Is(err, ErrTaskCanceled) {
		t.Fatalf("cancel requested run must block queue retry: %v", err)
	}
	inspector.cancelErr = nil
	result, err = service.CancelTask(ctx, run.ID, 2, "retrying requester", "retry")
	if err != nil || result["status"] != model.TaskRunStatusCanceling || result["canceled_by"] != uint(1) {
		t.Fatalf("retry must reuse the first cancellation request: result=%+v err=%v", result, err)
	}
	var requests, finalizations int64
	if err := db.Model(&model.TaskRunEvent{}).Where("run_id = ? AND event_type = ?", run.ID, model.TaskEventCancelRequest).Count(&requests).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.TaskRunStat{}).Count(&finalizations).Error; err != nil {
		t.Fatal(err)
	}
	if requests != 1 || finalizations != 0 || len(inspector.canceled) != 2 {
		t.Fatalf("requests=%d finalized=%d signals=%d", requests, finalizations, len(inspector.canceled))
	}
}

// TestCancelTaskReturnsAlreadySettledWorkerStatus 验证发送信号期间工作完成时返回已记录结果及原申请人。
func TestCancelTaskReturnsAlreadySettledWorkerStatus(t *testing.T) {
	for _, signalErr := range []error{nil, errors.New("signal connection lost")} {
		t.Run(map[bool]string{true: "successful publish", false: "failed publish"}[signalErr == nil], func(t *testing.T) {
			db := newTaskCenterTestDB(t)
			r := NewRecorderWithDB(db)
			ctx := context.Background()
			run, err := r.Start(ctx, RunStart{TaskCode: "test:complete", SourceID: "active-complete", Attempt: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer queue.SetInspectorForTesting(&stubInspector{cancelFunc: func() error {
				if err := r.Finish(ctx, run, RunFinish{QueueHandler: &QueueHandlerResult{}}); err != nil {
					t.Fatal(err)
				}
				return signalErr
			}})()
			svc := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
			result, err := svc.CancelTask(ctx, run.ID, 5, "administrator", "cancel")
			if err != nil || result["status"] != model.TaskRunStatusSuccess || result["canceled_by"] != uint(5) {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}
}

// TestCancelQueueClaimRaceWaitsOnlyForClaimedHandler 验证队列正在领取时按数据库执行权决定是否等待实际处理器。
func TestCancelQueueClaimRaceWaitsOnlyForClaimedHandler(t *testing.T) {
	for _, tt := range []struct {
		name            string
		active, claimed bool
	}{
		{name: "active before DB claim", active: true},
		{name: "active after DB claim", active: true, claimed: true},
		{name: "unconfirmed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := newTaskCenterTestDB(t)
			r := NewRecorderWithDB(db)
			ctx := context.Background()
			input := RunStart{TaskCode: "test:claim", SourceID: "queue-claim", Queue: "default"}
			run, err := r.Enqueue(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			inspector := &stubInspector{deleteTaskErr: errors.New("active task cannot be deleted")}
			if tt.active {
				inspector.activeAttempt = 1
			}
			var working *model.TaskRun
			if tt.claimed {
				inspector.deleteFunc = func() error {
					input.Attempt = 1
					var err error
					working, err = r.Start(ctx, input)
					if err != nil {
						t.Fatal(err)
					}
					return inspector.deleteTaskErr
				}
			}
			defer queue.SetInspectorForTesting(inspector)()
			result, err := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db}).
				CancelTask(ctx, run.ID, 18, "administrator", "cancel")
			var stored model.TaskRun
			if loadErr := db.First(&stored, run.ID).Error; loadErr != nil {
				t.Fatal(loadErr)
			}
			if !tt.active {
				if err == nil || stored.Status != model.TaskRunStatusPending {
					t.Fatalf("result=%+v err=%v stored=%+v", result, err, stored)
				}
				return
			}
			want := model.TaskRunStatusCanceled
			if tt.claimed {
				want = model.TaskRunStatusCanceling
			}
			if err != nil || result["status"] != want || stored.Status != want ||
				stored.Attempt != 1 || (stored.StartedAt != nil) != tt.claimed {
				t.Fatalf("result=%+v err=%v stored=%+v", result, err, stored)
			}
			if tt.claimed {
				if err := r.Finish(ctx, working, RunFinish{QueueHandler: &QueueHandlerResult{Err: context.Canceled}}); err != nil {
					t.Fatal(err)
				}
			}
			input.Attempt = 1
			if _, err := r.Start(ctx, input); !errors.Is(err, ErrTaskCanceled) {
				t.Fatalf("canceled task could claim execution: %v", err)
			}
			var count int64
			if err := db.Model(&model.TaskRunEvent{}).Where("run_id = ? AND event_type IN ?", run.ID,
				[]any{model.TaskEventCancelRequest, model.TaskEventCancel}).Count(&count).Error; err != nil || count != 2 {
				t.Fatalf("cancel events=%d err=%v", count, err)
			}
		})
	}
}

// TestCancelManualRetryBeforeStart 验证人工重试首投已领取可取消，已结束轮次的同序号消息不能取消下一轮。
func TestCancelManualRetryBeforeStart(t *testing.T) {
	for _, tc := range []struct {
		name     string
		retrying bool
	}{
		{name: "first claim"},
		{name: "stale claim after first attempt", retrying: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTaskCenterTestDB(t)
			ctx := t.Context()
			root := &model.TaskRun{TaskCode: "test:ordinary", Kind: model.TaskKindAsync, Source: model.TaskSourceQueue,
				SourceID: "original", Queue: "default", Status: model.TaskRunStatusFailed, MaxRetry: 2}
			if err := db.Create(root).Error; err != nil {
				t.Fatal(err)
			}
			s := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
			def := &model.TaskDefinition{Code: root.TaskCode, Kind: root.Kind, Status: model.TaskStatusEnabled, AllowRetry: model.TaskRetryAllowed}
			retry, _, taskID, err := s.enqueueRetryRunWithChainGuard(ctx, root, def, root.ID, root.Queue, []byte("{}"), 5, "operator")
			if err != nil {
				t.Fatal(err)
			}
			r := NewRecorderWithDB(db)
			input := RunStart{TaskCode: root.TaskCode, SourceID: taskID, Queue: root.Queue, Attempt: 1}
			if tc.retrying {
				working, err := r.Start(ctx, input)
				if err != nil {
					t.Fatal(err)
				}
				if err := r.Finish(ctx, working, RunFinish{Status: model.TaskRunStatusRetrying, Error: context.DeadlineExceeded}); err != nil {
					t.Fatal(err)
				}
			}
			inspector := &stubInspector{deleteTaskErr: errors.New("task already active"), activeAttempt: 1}
			defer queue.SetInspectorForTesting(inspector)()
			result, err := s.CancelTask(ctx, retry.ID, 5, "operator", "cancel retry")
			var stored model.TaskRun
			if loadErr := db.First(&stored, retry.ID).Error; loadErr != nil {
				t.Fatal(loadErr)
			}
			if tc.retrying {
				var businessErr *e.BusinessError
				if !errors.As(err, &businessErr) || businessErr.GetCode() != e.InvalidParameter ||
					stored.Status != model.TaskRunStatusRetrying || stored.CancelRequestedAt != nil {
					t.Fatalf("stale claim: err=%v stored=%+v", err, stored)
				}
				return
			}
			if err != nil || result["status"] != model.TaskRunStatusCanceled || stored.Status != model.TaskRunStatusCanceled ||
				stored.Attempt != 1 || stored.StartedAt != nil {
				t.Fatalf("first claim: result=%+v err=%v stored=%+v", result, err, stored)
			}
			if _, err := r.Start(ctx, input); !errors.Is(err, ErrTaskCanceled) {
				t.Fatalf("late start after cancel: %v", err)
			}
		})
	}
}

// TestRecorderCancelsRetryingAndProtectsTerminalStates 验证重试中的执行可取消一次，重复取消不会重复记入统计。
func TestRecorderCancelsRetryingAndProtectsTerminalStates(t *testing.T) {
	db := newTaskCenterTestDB(t)
	r := NewRecorderWithDB(db)
	ctx := context.Background()
	run, err := r.Start(ctx, RunStart{TaskCode: "retry:test", Kind: model.TaskKindAsync, Source: model.TaskSourceQueue, SourceID: "retry-task", Queue: "default"})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(ctx, run, RunFinish{Status: model.TaskRunStatusRetrying}); err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(ctx, run, RunFinish{Status: model.TaskRunStatusSuccess}); !errors.Is(err, ErrTaskRunStatusChanged) {
		t.Fatalf("retrying must not become successful without Start: %v", err)
	}
	if err := r.Finish(ctx, run, RunFinish{Status: model.TaskRunStatusCanceled, CancelReason: "user canceled"}); err != nil {
		t.Fatal(err)
	}
	var stored model.TaskRun
	if err := db.First(&stored, run.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.TaskRunStatusCanceled {
		t.Fatal(stored.Status)
	}
	if err := r.Finish(ctx, run, RunFinish{Status: model.TaskRunStatusCanceled}); !errors.Is(err, ErrTaskRunStatusChanged) {
		t.Fatalf("double cancel must fail: %v", err)
	}
	var stat model.TaskRunStat
	if err := db.Where("task_code = ?", "retry:test").First(&stat).Error; err != nil {
		t.Fatal(err)
	}
	if stat.TotalCount != 1 || stat.CanceledCount != 1 {
		t.Fatalf("unexpected cancellation stats: %+v", stat)
	}
}

// TestCancelRetryingTaskUpdatesQueueAndStoredRun 验证取消重试中的任务会移除队列项，同时写入取消状态和事件。
func TestCancelRetryingTaskUpdatesQueueAndStoredRun(t *testing.T) {
	db := newTaskCenterTestDB(t)
	recorder := NewRecorderWithDB(db)
	ctx := context.Background()
	run, err := recorder.Start(ctx, RunStart{TaskCode: "retry:cancel", Kind: model.TaskKindAsync, Source: model.TaskSourceQueue, SourceID: "retry-id", Queue: "default"})
	if err != nil {
		t.Fatal(err)
	}
	run.StartedAt.Time = time.Now().Add(-30 * time.Minute).Truncate(time.Second)
	if err := db.Model(run).UpdateColumn("started_at", run.StartedAt).Error; err != nil {
		t.Fatal(err)
	}
	if err := recorder.Finish(ctx, run, RunFinish{Status: model.TaskRunStatusRetrying, FinishedAt: run.StartedAt.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	defer setTaskRunLoaderForTest(func(id uint) (*model.TaskRun, error) {
		var stored model.TaskRun
		err := db.First(&stored, id).Error
		return &stored, err
	})()
	defer SetRecorderForTesting(recorder)()
	inspector := &stubInspector{}
	defer queue.SetInspectorForTesting(inspector)()
	defer setExportTaskServiceForTesting(&stubExportTaskService{})()
	if _, err := NewTaskCenterService().CancelTask(ctx, run.ID, 1, "tester", "manual cancel"); err != nil {
		t.Fatal(err)
	}
	if len(inspector.deleted) != 1 || inspector.deleted[0].taskID != "retry-id" {
		t.Fatalf("queue task was not removed: %+v", inspector.deleted)
	}
	var stored model.TaskRun
	if err := db.First(&stored, run.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.TaskRunStatusCanceled {
		t.Fatal(stored.Status)
	}
	var stat model.TaskRunStat
	if err := db.Where("task_code = ?", run.TaskCode).First(&stat).Error; err != nil {
		t.Fatal(err)
	}
	if stored.DurationMS != 1000 || stat.CanceledCount != 1 || stat.DurationTotalMS != 1000 || stat.DurationMaxMS != 1000 {
		t.Fatalf("retry delay counted as execution: duration=%v stat=%+v", stored.DurationMS, stat)
	}
	var event model.TaskRunEvent
	if err := db.Where("run_id = ? AND event_type = ?", run.ID, model.TaskEventCancel).First(&event).Error; err != nil {
		t.Fatal(err)
	}
}

// TestCanceledRunCannotBeStartedByQueuedRedelivery 验证队列重复投递无法重启已取消记录，另一队列的任务仍可启动。
func TestCanceledRunCannotBeStartedByQueuedRedelivery(t *testing.T) {
	db := newTaskCenterTestDB(t)
	r := NewRecorderWithDB(db)
	ctx := context.Background()
	input := RunStart{
		TaskCode: "test:redelivery",
		Source:   model.TaskSourceQueue,
		SourceID: "same-id",
		Queue:    "first",
		Attempt:  1,
	}
	run, err := r.Enqueue(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(ctx, run, RunFinish{Status: model.TaskRunStatusCanceled}); err != nil {
		t.Fatal(err)
	}
	input.Attempt++
	if _, err := r.Start(ctx, input); !errors.Is(err, ErrTaskCanceled) {
		t.Fatalf("redelivery: %v", err)
	}
	var rows []model.TaskRun
	if err := db.Where("source_id = ?", input.SourceID).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Status != model.TaskRunStatusCanceled {
		t.Fatalf("redelivery changed canceled history: %+v", rows)
	}
	input.Queue = "second"
	if _, err := r.Start(ctx, input); err != nil {
		t.Fatalf("independent queue blocked: %v", err)
	}
}

// TestLargePayloadRetainedAcrossEnqueueAndStart 验证较大的任务载荷从入队到开始执行后仍完整保留。
func TestLargePayloadRetainedAcrossEnqueueAndStart(t *testing.T) {
	db := newTaskCenterTestDB(t)
	r := NewRecorderWithDB(db)
	payload := `{"body":"` + strings.Repeat("中", 24000) + `"}`
	input := RunStart{
		TaskCode: "test:payload",
		Source:   model.TaskSourceQueue,
		SourceID: "large",
		Payload:  []byte(payload),
	}
	run, err := r.Enqueue(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	for _, start := range []bool{false, true} {
		if start {
			if _, err := r.Start(context.Background(), input); err != nil {
				t.Fatal(err)
			}
		}
		var stored model.TaskRun
		if err := db.First(&stored, run.ID).Error; err != nil {
			t.Fatal(err)
		}
		if stored.Payload != payload {
			t.Fatalf("payload bytes=%d", len(stored.Payload))
		}
	}
}

// TestCancelTaskAndExportPreserveFirstTerminalResult 验证导出成功与取消先后发生时，执行记录、导出文件和统计均保留先完成的结果。
func TestCancelTaskAndExportPreserveFirstTerminalResult(t *testing.T) {
	for _, successFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "file committed before cancel", false: "cancel accepted before commit"}[successFirst], func(t *testing.T) {
			db := newTaskCenterTestDB(t)
			if err := db.AutoMigrate(&struct {
				model.SysExportRecord
				ID uint `gorm:"primaryKey;autoIncrement"`
			}{}); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			r := NewRecorderWithDB(db)
			exporter := baseservice.NewExportCenterServiceWithDeps(baseservice.ExportCenterServiceDeps{DB: db})
			run, err := r.Start(ctx, RunStart{TaskCode: "export:file-list", SourceID: "cancel-export", Attempt: 1})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := exporter.CreateRecord(ctx, baseservice.ExportRecordCreateInput{TaskRunID: run.ID, Scene: model.ExportSceneFileList}); err != nil {
				t.Fatal(err)
			}
			token := "cancel-export:attempt:1"
			if _, ok, err := exporter.ClaimExecution(ctx, run.ID, token); err != nil || !ok {
				t.Fatalf("claim=%v err=%v", ok, err)
			}
			file := model.NewUploadFiles()
			file.ID = 94
			input := baseservice.ExportRecordSuccessInput{File: file, ExecutionToken: token}
			if successFirst {
				if err := exporter.MarkSuccess(ctx, run.ID, input); err != nil {
					t.Fatal(err)
				}
			}
			defer queue.SetInspectorForTesting(&stubInspector{})()
			center := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
			result, cancelErr := center.CancelTask(ctx, run.ID, 1, "tester", "用户取消")
			want := model.TaskRunStatusCanceled
			if successFirst {
				want = model.TaskRunStatusSuccess
				var businessErr *e.BusinessError
				if !errors.As(cancelErr, &businessErr) || businessErr.GetCode() != e.InvalidParameter {
					t.Fatalf("completed file was canceled: %v", cancelErr)
				}
				if err := r.Finish(ctx, run, RunFinish{}); err != nil {
					t.Fatal(err)
				}
			} else {
				if cancelErr != nil || result["status"] != model.TaskRunStatusCanceling {
					t.Fatalf("cancellation request=%+v err=%v", result, cancelErr)
				}
				if err := exporter.MarkSuccess(ctx, run.ID, input); !errors.Is(err, baseservice.ErrExportRecordFinalized) {
					t.Fatalf("canceled file was committed: %v", err)
				}
				if err := r.Finish(ctx, run, RunFinish{QueueHandler: &QueueHandlerResult{Err: context.Canceled, CancelOnly: true}}); err != nil {
					t.Fatal(err)
				}
				result, err = center.CancelTask(ctx, run.ID, 2, "second caller", "")
				if err != nil || result["status"] != model.TaskRunStatusCanceled || result["canceled_by"] != uint(1) {
					t.Fatalf("repeated completed cancellation=%+v err=%v", result, err)
				}
			}
			var stored model.TaskRun
			var export model.SysExportRecord
			var stats model.TaskRunStat
			if err := db.First(&stored, run.ID).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Where("task_run_id = ?", run.ID).First(&export).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.First(&stats).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Status != want || export.Status != want || stats.TotalCount != 1 {
				t.Fatalf("run=%d export=%d stats=%+v", stored.Status, export.Status, stats)
			}
			if successFirst && (stats.SuccessCount != 1 || export.FileID != file.ID) || !successFirst && (stats.CanceledCount != 1 || export.FileID != 0 || export.ErrorMessage != "用户取消") {
				t.Fatalf("export=%+v stats=%+v", export, stats)
			}
		})
	}
}
