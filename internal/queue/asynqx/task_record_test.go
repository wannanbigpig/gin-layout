package asynqx

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/hibiken/asynq"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/service/taskcenter"
)

func TestRecordAsynqTaskStartAndFinish(t *testing.T) {
	fake := &fakeRunRecorder{}
	restore := taskcenter.SetRecorderForTesting(fake)
	defer restore()

	task := asynq.NewTask("demo:send", []byte(`{"name":"codex"}`))
	run, err := recordAsynqTaskStart(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	if run == nil {
		t.Fatal("expected run to be returned")
	}
	recordAsynqTaskFinish(context.Background(), run, errors.New("boom"))

	if len(fake.starts) != 1 {
		t.Fatalf("expected 1 start call, got %d", len(fake.starts))
	}
	start := fake.starts[0]
	if start.TaskCode != "demo:send" || start.Kind != model.TaskKindAsync || start.Source != model.TaskSourceQueue {
		t.Fatalf("unexpected start input: %#v", start)
	}
	if string(start.Payload) != `{"name":"codex"}` {
		t.Fatalf("unexpected payload: %s", string(start.Payload))
	}
	if len(fake.finishes) != 1 {
		t.Fatalf("expected 1 finish call, got %d", len(fake.finishes))
	}
	if fake.finishes[0].Error == nil || fake.finishes[0].Error.Error() != "boom" {
		t.Fatalf("unexpected finish input: %#v", fake.finishes[0])
	}
}

type fakeRunRecorder struct {
	startErr    error
	startErrors []error
	finishErr   error
	finish      func(context.Context, *model.TaskRun, taskcenter.RunFinish) error
	starts      []taskcenter.RunStart
	finishes    []taskcenter.RunFinish
}

func (f *fakeRunRecorder) Enqueue(ctx context.Context, input taskcenter.RunStart) (*model.TaskRun, error) {
	_ = ctx
	f.starts = append(f.starts, input)
	return &model.TaskRun{BaseModel: model.BaseModel{ID: uint(len(f.starts))}, TaskCode: input.TaskCode, Source: input.Source, SourceID: input.SourceID}, nil
}

func (f *fakeRunRecorder) Start(ctx context.Context, input taskcenter.RunStart) (*model.TaskRun, error) {
	f.starts = append(f.starts, input)
	if index := len(f.starts) - 1; index < len(f.startErrors) {
		return nil, f.startErrors[index]
	}
	if f.startErr != nil {
		return nil, f.startErr
	}
	return &model.TaskRun{BaseModel: model.BaseModel{ID: uint(len(f.starts))}, TaskCode: input.TaskCode, Source: input.Source, SourceID: input.SourceID}, nil
}

func TestRecordAsynqTaskStartRetriesOnlyDeadlocks(t *testing.T) {
	deadlock := &mysql.MySQLError{Number: 1213}
	lockTimeout := &mysql.MySQLError{Number: 1205}
	for _, tc := range []struct {
		name      string
		failures  []error
		wantCalls int
		wantErr   error
	}{
		{"recover", []error{deadlock}, 2, nil},
		{"exhausted", []error{deadlock, deadlock, deadlock}, 3, deadlock},
		{"lock timeout", []error{lockTimeout}, 1, lockTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeRunRecorder{startErrors: tc.failures}
			defer taskcenter.SetRecorderForTesting(fake)()
			run, err := recordAsynqTaskStart(context.Background(), asynq.NewTask("test:record", nil))
			if !errors.Is(err, tc.wantErr) || len(fake.starts) != tc.wantCalls || (run != nil) != (tc.wantErr == nil) {
				t.Fatalf("run=%v err=%v, start calls=%d", run, err, len(fake.starts))
			}
		})
	}
}

func (f *fakeRunRecorder) Finish(ctx context.Context, run *model.TaskRun, input taskcenter.RunFinish) error {
	f.finishes = append(f.finishes, input)
	if f.finish != nil {
		return f.finish(ctx, run, input)
	}
	return f.finishErr
}

// TestRecordAsynqTaskFinishRetriesOnlyDeadlocks 验证收尾重试复用任务结果和时限，并在取消记账失败时保留已观察到的取消请求。
func TestRecordAsynqTaskFinishRetriesOnlyDeadlocks(t *testing.T) {
	deadlock := &mysql.MySQLError{Number: 1213}
	lockTimeout := &mysql.MySQLError{Number: 1205}
	handlerErr := errors.New("handler failed")
	for _, tc := range []struct {
		name       string
		failures   []error
		wantCalls  int
		canceled   bool
		workerErr  error
		wantFinish error
	}{
		{"recover", []error{deadlock}, 2, false, handlerErr, nil},
		{"exhausted after observing cancellation", []error{deadlock, deadlock, deadlock}, 3, true, nil, deadlock},
		{"lock timeout", []error{lockTimeout}, 1, false, handlerErr, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			run := &model.TaskRun{BaseModel: model.BaseModel{ID: 41}, Attempt: 2, Status: model.TaskRunStatusRunning}
			requestedAt := &utils.FormatDate{Time: time.Now()}
			var finishedAt, deadline time.Time
			wantRecordErr := tc.workerErr
			if wantRecordErr == nil {
				wantRecordErr = context.Canceled
			}
			fake := &fakeRunRecorder{}
			fake.finish = func(ctx context.Context, candidate *model.TaskRun, input taskcenter.RunFinish) error {
				attempt := len(fake.finishes) - 1
				finishDeadline, hasDeadline := ctx.Deadline()
				if ctx.Err() != nil || !hasDeadline || !input.RecordDeadline.Equal(finishDeadline) || input.FinishedAt.IsZero() ||
					input.Error != wantRecordErr || input.QueueHandler == nil || input.QueueHandler.Err != tc.workerErr ||
					candidate.ID != 41 || candidate.Attempt != 2 || candidate.Status != model.TaskRunStatusRunning {
					t.Fatalf("unexpected candidate=%+v input=%+v ctx.Err=%v deadline=%v", candidate, input, ctx.Err(), finishDeadline)
				}
				if attempt == 0 {
					finishedAt, deadline = input.FinishedAt, finishDeadline
					if tc.canceled {
						candidate.CancelRequestedAt = requestedAt
					}
				} else if !input.FinishedAt.Equal(finishedAt) || !finishDeadline.Equal(deadline) {
					t.Fatalf("finish retry changed finish time or deadline: %+v deadline=%v", input, finishDeadline)
				}
				candidate.Status = model.TaskRunStatusFailed
				if attempt < len(tc.failures) {
					return tc.failures[attempt]
				}
				return nil
			}
			defer taskcenter.SetRecorderForTesting(fake)()
			handlerCalls := 0
			workerErr, finishErr := processAsynqTaskHandler(ctx, run, func(context.Context, []byte) error {
				handlerCalls++
				cancel()
				return tc.workerErr
			}, nil)
			if handlerCalls != 1 || len(fake.finishes) != tc.wantCalls || workerErr != tc.workerErr || !errors.Is(finishErr, tc.wantFinish) {
				t.Fatalf("handler calls=%d finish calls=%d workerErr=%v finishErr=%v", handlerCalls, len(fake.finishes), workerErr, finishErr)
			}
			if tc.canceled && run.CancelRequestedAt != requestedAt {
				t.Fatalf("cancellation was lost after recording failures: %+v", run)
			}
		})
	}
}

func TestCanceledDeliveryRevokedBeforeHandler(t *testing.T) {
	defer taskcenter.SetRecorderForTesting(&fakeRunRecorder{startErr: taskcenter.ErrTaskCanceled})()
	registry := queue.NewRegistry()
	registry.Register("test:canceled", func(context.Context, []byte) error {
		t.Fatal("canceled handler ran")
		return nil
	})
	cfg := &config.Conf{
		Redis: autoload.RedisConfig{Enable: true, Host: "127.0.0.1", Port: "6379"},
		Queue: autoload.QueueConfig{Enable: true, UseDefaultRedis: true},
	}
	server, mux, err := NewServer(cfg, registry)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Shutdown()
	if err := mux.ProcessTask(context.Background(), asynq.NewTask("test:canceled", nil)); !errors.Is(err, asynq.RevokeTask) {
		t.Fatalf("delivery error: %v", err)
	}
}

func TestCommittedExportRetriesWhenTaskAccountingFails(t *testing.T) {
	failure := errors.New("database temporarily unavailable")
	fake := &fakeRunRecorder{finishErr: failure}
	defer taskcenter.SetRecorderForTesting(fake)()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	run := &model.TaskRun{TaskCode: "export:file-list", Status: model.TaskRunStatusRunning}
	if err := recordAsynqTaskFinish(ctx, run, nil); !errors.Is(err, failure) {
		t.Fatalf("queue would acknowledge an unrecorded export: %v", err)
	}
	if len(fake.finishes) != 1 || fake.finishes[0].Error != nil {
		t.Fatalf("completed export reported a context failure: %+v", fake.finishes)
	}
}
