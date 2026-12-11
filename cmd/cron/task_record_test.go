package cron

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-sql-driver/mysql"
	"github.com/robfig/cron/v3"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/service/taskcenter"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func TestRecordedJobRecordsCallEFailure(t *testing.T) {
	fake := &fakeCronRunRecorder{}
	restore := taskcenter.SetRecorderForTesting(fake)
	defer restore()

	expectedErr := errors.New("cron failed")
	schedule := NewSchedule(&cronLogger{})
	builder := schedule.CallE("demo", func() error {
		return expectedErr
	}).EveryFiveSeconds()

	startAt := time.Now()
	schedule.recordedJob(builder.task).Run()

	if len(fake.starts) != 1 {
		t.Fatalf("expected 1 start call, got %d", len(fake.starts))
	}
	start := fake.starts[0]
	if start.TaskCode != "cron:demo" || start.Kind != model.TaskKindCron || start.Source != model.TaskSourceCron {
		t.Fatalf("unexpected start input: %#v", start)
	}
	if start.CronSpec != "0/5 * * * * *" {
		t.Fatalf("unexpected cron spec: %s", start.CronSpec)
	}
	if len(fake.finishes) != 1 {
		t.Fatalf("expected 1 finish call, got %d", len(fake.finishes))
	}
	if !errors.Is(fake.finishes[0].Error, expectedErr) {
		t.Fatalf("unexpected finish error: %v", fake.finishes[0].Error)
	}
	if fake.finishes[0].NextRunAt == nil {
		t.Fatal("expected finish next run at to be set")
	}
	if !fake.finishes[0].NextRunAt.After(startAt) {
		t.Fatalf("expected next run at after start time, got %s", fake.finishes[0].NextRunAt.Format(time.DateTime))
	}
}

func TestRecordedJobRetriesBookkeepingWithoutRerunningHandler(t *testing.T) {
	deadlock := &mysql.MySQLError{Number: 1213, Message: "start transaction deadlock"}
	startFailure := errors.New("start write rejected")
	finishFailure := errors.New("finish write unavailable")
	handlerError := errors.New("handler returned an error")
	tests := []struct {
		name          string
		startErrors   []error
		finishErrors  []error
		handlerCalls  int
		startAttempts int
		finishCalls   int
		alert         string
		cause         error
	}{
		{
			name: "start deadlock and finish write recover", startErrors: []error{deadlock},
			finishErrors: []error{finishFailure}, handlerCalls: 1, startAttempts: 2, finishCalls: 2,
		},
		{
			name: "start retries exhausted", startErrors: []error{deadlock, deadlock, deadlock},
			startAttempts: 3, alert: "记录定时任务开始失败，跳过本轮", cause: deadlock,
		},
		{
			name: "start write status unknown", startErrors: []error{startFailure},
			startAttempts: 1, alert: "记录定时任务开始失败，跳过本轮", cause: startFailure,
		},
		{
			name: "finish retries exhausted", finishErrors: []error{finishFailure, finishFailure, finishFailure},
			handlerCalls: 1, startAttempts: 1, finishCalls: 3,
			alert: "记录定时任务结束失败，统计结果待确认", cause: finishFailure,
		},
		{
			name: "finish status already changed", finishErrors: []error{finishFailure, taskcenter.ErrTaskRunStatusChanged},
			handlerCalls: 1, startAttempts: 1, finishCalls: 2,
			alert: "记录定时任务结束失败，统计结果待确认", cause: finishFailure,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeCronRunRecorder{startErrors: tt.startErrors, finishErrors: tt.finishErrors}
			t.Cleanup(taskcenter.SetRecorderForTesting(fake))
			core, observed := observer.New(zap.ErrorLevel)
			t.Cleanup(log.ReplaceLoggerForTesting(zap.New(core)))
			calls := 0
			schedule := NewSchedule(&cronLogger{})
			builder := schedule.CallE("demo", func() error {
				calls++
				return handlerError
			}).EveryFiveSeconds()

			schedule.recordedJob(builder.task).Run()

			if calls != tt.handlerCalls || len(fake.starts) != tt.startAttempts || len(fake.finishes) != tt.finishCalls {
				t.Fatalf("got handler/start/finish calls %d/%d/%d, want %d/%d/%d",
					calls, len(fake.starts), len(fake.finishes), tt.handlerCalls, tt.startAttempts, tt.finishCalls)
			}
			for i, finish := range fake.finishes {
				if fake.finishedRunIDs[i] != uint(tt.startAttempts) || !errors.Is(finish.Error, handlerError) ||
					finish.FinishedAt.IsZero() || !finish.FinishedAt.Equal(fake.finishes[0].FinishedAt) {
					t.Fatalf("unexpected finish attempt %d for run %d: %+v", i+1, fake.finishedRunIDs[i], finish)
				}
			}
			if tt.alert == "" {
				return
			}
			entries := observed.FilterMessage(tt.alert).All()
			if len(entries) != 1 {
				t.Fatalf("expected a single bookkeeping alert, got %v", entries)
			}
			fields := entries[0].ContextMap()
			reason, _ := fields["error"].(string)
			if !strings.Contains(reason, tt.cause.Error()) || fields["task_code"] != "cron:demo" {
				t.Fatalf("expected original error and task code, got %v", fields)
			}
			if tt.finishCalls > 0 {
				if fields["run_id"] != uint64(tt.startAttempts) || fields["execution_error"] != handlerError.Error() ||
					fields["attempts"] != int64(tt.finishCalls) || fields["finished_at"] == nil {
					t.Fatalf("missing finish alert context: %v", fields)
				}
			} else if fields["attempts"] != int64(tt.startAttempts) || fields["triggered_at"] == nil {
				t.Fatalf("missing start alert context: %v", fields)
			}
		})
	}
}

func TestRecordedJobPublishesOnlyFinalRecordingFailures(t *testing.T) {
	server := miniredis.RunT(t)
	host, port, err := net.SplitHostPort(server.Addr())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Conf{}
	cfg.Redis.Enable, cfg.Redis.Host, cfg.Redis.Port = true, host, port
	if err := data.ReloadRedis(&cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.CloseRedis() })

	ctx := context.Background()
	deadlock := &mysql.MySQLError{Number: 1213, Message: "sensitive details must stay in cron logs"}
	failures := []error{deadlock, deadlock, deadlock}
	for _, phase := range []string{taskcenter.CronIncidentStart, taskcenter.CronIncidentFinish} {
		fake := &fakeCronRunRecorder{}
		if phase == taskcenter.CronIncidentStart {
			fake.startErrors = failures
		} else {
			fake.finishErrors = failures
		}
		restore := taskcenter.SetRecorderForTesting(fake)
		builder := NewSchedule(&cronLogger{}).Call(phase, func() {}).EveryFiveSeconds()
		recordedJob(ctx, builder.task).Run()
		restore()

		result, err := taskcenter.NewTaskCenterService().ListCronRecordIncidents(ctx, &form.CronRecordIncidentQuery{Phase: phase})
		if err != nil || !result.Available || result.Incidents.Total != 1 {
			t.Fatalf("expected one %s incident, got %+v, %v", phase, result, err)
		}
		incident := result.Incidents.Items[0]
		if incident.Phase != phase || incident.TaskCode != "cron:"+phase || incident.Reason != "deadlock" || incident.MySQLCode != 1213 || incident.Attempts != 3 {
			t.Fatalf("unexpected incident: %+v", incident)
		}
		if (phase == taskcenter.CronIncidentFinish) != (incident.RunID > 0) {
			t.Fatalf("unexpected run ID: %+v", incident)
		}
	}
	server.Close()
	result, err := taskcenter.NewTaskCenterService().ListCronRecordIncidents(ctx, &form.CronRecordIncidentQuery{})
	if err != nil || result.Available || result.Incidents != nil {
		t.Fatalf("Redis failure must omit counts: %+v, %v", result, err)
	}
}

func TestRecordedJobPassesSchedulerContext(t *testing.T) {
	fake := &fakeCronRunRecorder{}
	restore := taskcenter.SetRecorderForTesting(fake)
	defer restore()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var observed context.Context
	schedule := NewScheduleWithContext(ctx, &cronLogger{})
	builder := schedule.CallContextE("demo", func(runCtx context.Context) error {
		observed = runCtx
		return runCtx.Err()
	}).EveryFiveSeconds()

	schedule.recordedJob(builder.task).Run()

	if observed != ctx {
		t.Fatal("expected job to receive scheduler context")
	}
	if len(fake.finishes) != 1 || !errors.Is(fake.finishes[0].Error, context.Canceled) {
		t.Fatalf("expected context canceled finish error, got %#v", fake.finishes)
	}
}

func TestRecordedJobReleasesHighRiskLockAfterSchedulerContextCanceled(t *testing.T) {
	releaseErr := errors.New("redis release failed")
	lock := &fakeCronTaskLock{releaseErr: releaseErr, released: make(chan observedReleaseContext, 1)}
	previousAcquire := acquireCronTaskLock
	acquireCronTaskLock = func(context.Context, string) (cronTaskLock, error) {
		return lock, nil
	}
	defer func() { acquireCronTaskLock = previousAcquire }()

	core, observed := observer.New(zap.ErrorLevel)
	restoreLogger := log.ReplaceLoggerForTesting(zap.New(core))
	defer restoreLogger()

	ctx, cancel := context.WithCancel(context.Background())
	schedule := NewScheduleWithContext(ctx, &cronLogger{})
	builder := schedule.Call("high-risk", func() {}).EveryFiveSeconds()
	builder.task.isHighRisk = true
	cancel()

	schedule.recordedJob(builder.task).Run()

	select {
	case releaseCtx := <-lock.released:
		if err := releaseCtx.err; err != nil {
			t.Fatalf("expected release context to ignore scheduler cancellation, got %v", err)
		}
		if !releaseCtx.hasDeadline || time.Until(releaseCtx.deadline) <= 0 || time.Until(releaseCtx.deadline) > taskLockReleaseTimeout {
			t.Fatalf("expected bounded release deadline, got %v, %v", releaseCtx.deadline, releaseCtx.hasDeadline)
		}
	case <-time.After(time.Second):
		t.Fatal("expected high-risk task lock release to be attempted")
	}

	entries := observed.FilterMessage("高危定时任务释放分布式锁失败").All()
	if len(entries) != 1 {
		t.Fatalf("expected observable release failure log, got %#v", entries)
	}
	if entries[0].ContextMap()["task_code"] != "cron:high-risk" {
		t.Fatalf("expected task_code log field, got %#v", entries[0].ContextMap())
	}
}

func TestRecordedJobSkipsWhenRuntimeDisabled(t *testing.T) {
	fake := &fakeCronRunRecorder{}
	restore := taskcenter.SetRecorderForTesting(fake)
	defer restore()

	called := false
	schedule := NewSchedule(&cronLogger{})
	builder := schedule.Call("demo", func() {
		called = true
	}).EnabledWhen(func(context.Context) bool {
		return false
	}).EveryFiveSeconds()

	schedule.recordedJob(builder.task).Run()

	if called {
		t.Fatal("expected disabled task not to run")
	}
	if len(fake.starts) != 0 || len(fake.finishes) != 0 {
		t.Fatalf("expected disabled task not to be recorded, got starts=%d finishes=%d", len(fake.starts), len(fake.finishes))
	}
}

func TestCalculateNextRunAtInvalidSpec(t *testing.T) {
	nextRunAt, err := calculateNextRunAt("bad spec", time.Now())
	if err == nil {
		t.Fatal("expected parse error for invalid cron spec")
	}
	if nextRunAt != nil {
		t.Fatalf("expected nil next run at on parse error, got %v", nextRunAt)
	}
}

type fakeCronRunRecorder struct {
	starts         []taskcenter.RunStart
	finishes       []taskcenter.RunFinish
	finishedRunIDs []uint
	startErrors    []error
	finishErrors   []error
}

type fakeCronTaskLock struct {
	releaseErr error
	released   chan observedReleaseContext
}

func (f *fakeCronTaskLock) Release(ctx context.Context) error {
	deadline, hasDeadline := ctx.Deadline()
	f.released <- observedReleaseContext{err: ctx.Err(), deadline: deadline, hasDeadline: hasDeadline}
	return f.releaseErr
}

type observedReleaseContext struct {
	err         error
	deadline    time.Time
	hasDeadline bool
}

func (f *fakeCronRunRecorder) Enqueue(ctx context.Context, input taskcenter.RunStart) (*model.TaskRun, error) {
	_ = ctx
	f.starts = append(f.starts, input)
	return &model.TaskRun{BaseModel: model.BaseModel{ID: uint(len(f.starts))}, TaskCode: input.TaskCode, Source: input.Source}, nil
}

func (f *fakeCronRunRecorder) Start(ctx context.Context, input taskcenter.RunStart) (*model.TaskRun, error) {
	_ = ctx
	f.starts = append(f.starts, input)
	if i := len(f.starts) - 1; i < len(f.startErrors) && f.startErrors[i] != nil {
		return nil, f.startErrors[i]
	}
	return &model.TaskRun{BaseModel: model.BaseModel{ID: uint(len(f.starts))}, TaskCode: input.TaskCode, Source: input.Source}, nil
}

func (f *fakeCronRunRecorder) Finish(ctx context.Context, run *model.TaskRun, input taskcenter.RunFinish) error {
	_ = ctx
	f.finishedRunIDs = append(f.finishedRunIDs, run.ID)
	f.finishes = append(f.finishes, input)
	if i := len(f.finishes) - 1; i < len(f.finishErrors) {
		return f.finishErrors[i]
	}
	return nil
}

func TestScheduledPanicFinishesRun(t *testing.T) {
	fake := &fakeCronRunRecorder{}
	defer taskcenter.SetRecorderForTesting(fake)()
	schedule := NewSchedule(&cronLogger{})
	schedule.Call("panics", func() { panic("job failure") }).EveryFiveSeconds()
	crontab := cron.New(cron.WithSeconds())
	if err := schedule.Register(crontab); err != nil {
		t.Fatal(err)
	}
	crontab.Entries()[0].WrappedJob.Run()
	if len(fake.starts) != 1 || len(fake.finishes) != 1 {
		t.Fatalf("unexpected run records: starts=%d, finishes=%+v", len(fake.starts), fake.finishes)
	}
	if err := fake.finishes[0].Error; err == nil || !strings.Contains(err.Error(), "job failure") {
		t.Fatalf("unexpected recorded panic: %v", err)
	}
}
