package cron

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robfig/cron/v3"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

func TestRuntimeCronStateTracksActualNextRun(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.Exec(`CREATE TABLE cron_task_states (
		id INTEGER PRIMARY KEY, task_code TEXT UNIQUE, cron_spec TEXT, active_status INTEGER,
		active_cron_spec TEXT, last_sync_at DATETIME, last_sync_status INTEGER, last_sync_error TEXT,
		scheduler_instance TEXT, next_run_at DATETIME, last_run_id INTEGER, last_status INTEGER,
		last_started_at DATETIME, last_finished_at DATETIME, last_success_at DATETIME,
		last_failed_at DATETIME, last_stats_window_start DATETIME, last_error TEXT,
		created_at DATETIME, updated_at DATETIME
	)`).Error; err != nil {
		t.Fatal(err)
	}

	crontab := cron.New(cron.WithSeconds())
	crontab.Start()
	t.Cleanup(func() { <-crontab.Stop().Done() })
	registry := newRuntimeCronRegistry(t.Context(), crontab, &cronLogger{})
	registry.stateDB = func() (*gorm.DB, error) { return db, nil }
	now := time.Now()
	firstSpec := fmt.Sprintf("0 0 %d * * *", now.Add(2*time.Hour).Hour())
	replacementSpec := fmt.Sprintf("0 0 %d * * *", now.Add(3*time.Hour).Hour())
	definition := cronTaskDefinition{
		TaskCode: "cron:demo", TaskName: "demo", Handler: "cron.demo",
		CronSpec: firstSpec, Status: model.TaskStatusEnabled,
	}
	originalLoad := loadCronTaskDefinitions
	loadCronTaskDefinitions = func(context.Context) ([]cronTaskDefinition, error) {
		return []cronTaskDefinition{definition}, nil
	}
	t.Cleanup(func() { loadCronTaskDefinitions = originalLoad })
	loadState := func() model.CronTaskState {
		t.Helper()
		registry.reconcileOnce(t.Context())
		var state model.CronTaskState
		if err := db.Where("task_code = ?", definition.TaskCode).First(&state).Error; err != nil {
			t.Fatal(err)
		}
		return state
	}
	assertCurrentSchedule := func(state model.CronTaskState, spec string) {
		t.Helper()
		entry := crontab.Entry(registry.tasks[definition.TaskCode].entryID)
		if state.ActiveCronSpec != spec || state.ActiveStatus != model.TaskStatusEnabled ||
			state.NextRunAt == nil || !state.NextRunAt.Equal(entry.Next) || !entry.Next.After(time.Now()) {
			t.Fatalf("state does not match the active entry: state=%+v, next=%v", state, entry.Next)
		}
	}
	initial := loadState()
	assertCurrentSchedule(initial, definition.CronSpec)

	definition.CronSpec = replacementSpec
	updated := loadState()
	assertCurrentSchedule(updated, definition.CronSpec)
	if updated.NextRunAt.Equal(initial.NextRunAt.Time) {
		t.Fatal("replaced entry did not change its next run time")
	}

	definition.CronSpec = "invalid"
	failed := loadState()
	assertCurrentSchedule(failed, replacementSpec)
	if failed.CronSpec != definition.CronSpec || failed.LastSyncStatus != cronRuntimeSyncFailed {
		t.Fatalf("failed registration state is incomplete: %+v", failed)
	}

	definition.Status = model.TaskStatusDisabled
	disabled := loadState()
	if disabled.ActiveStatus != model.TaskStatusDisabled || disabled.ActiveCronSpec != "" || disabled.NextRunAt != nil {
		t.Fatalf("disabled task kept an active schedule: %+v", disabled)
	}
}

func TestRuntimeCronRegistryReconcilesDefinitionChanges(t *testing.T) {
	crontab := cron.New(cron.WithSeconds())
	registry := newRuntimeCronRegistry(context.Background(), crontab, &cronLogger{})

	restoreDefinitions := setCronTaskDefinitionsForTest(t, []cronTaskDefinition{
		{
			TaskCode: "cron:demo",
			TaskName: "demo",
			CronSpec: "0 0 4 * * *",
			Handler:  "cron.demo",
			Status:   model.TaskStatusEnabled,
		},
	})
	registry.reconcileOnce(context.Background())

	if len(registry.tasks) != 1 || len(crontab.Entries()) != 1 {
		t.Fatalf("expected one runtime task, got tasks=%d entries=%d", len(registry.tasks), len(crontab.Entries()))
	}
	firstEntry := registry.tasks["cron:demo"].entryID

	restoreDefinitions()
	restoreDefinitions = setCronTaskDefinitionsForTest(t, []cronTaskDefinition{
		{
			TaskCode: "cron:demo",
			TaskName: "demo",
			CronSpec: "0 0 5 * * *",
			Handler:  "cron.demo",
			Status:   model.TaskStatusEnabled,
		},
	})
	registry.reconcileOnce(context.Background())

	if len(registry.tasks) != 1 || registry.tasks["cron:demo"].definition.CronSpec != "0 0 5 * * *" {
		t.Fatalf("expected runtime task spec to be replaced, got %#v", registry.tasks["cron:demo"])
	}
	if registry.tasks["cron:demo"].entryID == firstEntry {
		t.Fatal("expected cron entry to be replaced when cron spec changes")
	}

	restoreDefinitions()
	restoreDefinitions = setCronTaskDefinitionsForTest(t, []cronTaskDefinition{
		{
			TaskCode: "cron:demo",
			TaskName: "demo",
			CronSpec: "0 0 5 * * *",
			Handler:  "cron.demo",
			Status:   model.TaskStatusDisabled,
		},
	})
	registry.reconcileOnce(context.Background())

	if len(registry.tasks) != 0 || len(crontab.Entries()) != 0 {
		t.Fatalf("expected disabled task to be removed, got tasks=%d entries=%d", len(registry.tasks), len(crontab.Entries()))
	}
	restoreDefinitions()
}

func TestRuntimeCronRegistryKeepsLowRiskTaskRunningWhenDefinitionLoadFails(t *testing.T) {
	registry := newRuntimeRegistryWithTask(t, cronTaskDefinition{
		TaskCode: "cron:demo",
		TaskName: "demo",
		CronSpec: "0 0 4 * * *",
		Handler:  "cron.demo",
		Status:   model.TaskStatusEnabled,
	})
	restoreDefinitions := setCronTaskDefinitionsErrorForTest(t, errors.New("db down"))
	registry.reconcileOnce(context.Background())
	restoreDefinitions()

	if len(registry.tasks) != 1 {
		t.Fatalf("expected existing task to be kept, got %d", len(registry.tasks))
	}
	if !registry.taskCanRun("cron:demo", "0 0 4 * * *") {
		t.Fatal("expected low-risk task to keep running from cache")
	}
}

func TestRuntimeCronRegistryFailClosesHighRiskTaskWhenDefinitionLoadFails(t *testing.T) {
	registry := newRuntimeRegistryWithTask(t, cronTaskDefinition{
		TaskCode:   "cron:reset-system-data",
		TaskName:   "reset-system-data",
		CronSpec:   "0 0 4 * * *",
		Handler:    "cron.reset-system-data",
		Status:     model.TaskStatusEnabled,
		IsHighRisk: model.TaskHighRisk,
	})
	restoreDefinitions := setCronTaskDefinitionsErrorForTest(t, errors.New("db down"))
	registry.reconcileOnce(context.Background())
	restoreDefinitions()

	if registry.taskCanRun("cron:reset-system-data", "0 0 4 * * *") {
		t.Fatal("expected high-risk task to fail closed when sync failed")
	}
}

func TestRuntimeCronRegistryFailClosesHighRiskTaskWhenCacheIsStale(t *testing.T) {
	registry := newRuntimeRegistryWithTask(t, cronTaskDefinition{
		TaskCode:   "cron:reset-system-data",
		TaskName:   "reset-system-data",
		CronSpec:   "0 0 4 * * *",
		Handler:    "cron.reset-system-data",
		Status:     model.TaskStatusEnabled,
		IsHighRisk: model.TaskHighRisk,
	})
	registry.mu.Lock()
	current := registry.tasks["cron:reset-system-data"]
	current.loadedAt = time.Now().Add(-cronRuntimeCacheMaxAge - time.Second)
	registry.tasks["cron:reset-system-data"] = current
	registry.mu.Unlock()

	if registry.taskCanRun("cron:reset-system-data", "0 0 4 * * *") {
		t.Fatal("expected high-risk task to fail closed when cache is stale")
	}
}

func TestRuntimeCronRegistryRejectsInvalidSpec(t *testing.T) {
	crontab := cron.New(cron.WithSeconds())
	registry := newRuntimeCronRegistry(context.Background(), crontab, &cronLogger{})
	restoreDefinitions := setCronTaskDefinitionsForTest(t, []cronTaskDefinition{
		{
			TaskCode: "cron:demo",
			TaskName: "demo",
			CronSpec: "bad spec",
			Handler:  "cron.demo",
			Status:   model.TaskStatusEnabled,
		},
	})
	registry.reconcileOnce(context.Background())
	restoreDefinitions()

	if len(registry.tasks) != 0 || len(crontab.Entries()) != 0 {
		t.Fatalf("expected invalid task not to be registered, got tasks=%d entries=%d", len(registry.tasks), len(crontab.Entries()))
	}
}

func TestRuntimeCronRegistryKeepsExistingTaskWhenReplacementRegistrationFails(t *testing.T) {
	registry := newRuntimeRegistryWithTask(t, cronTaskDefinition{
		TaskCode: "cron:demo",
		TaskName: "demo",
		CronSpec: "0 0 4 * * *",
		Handler:  "cron.demo",
		Status:   model.TaskStatusEnabled,
	})
	oldTask := registry.tasks["cron:demo"]

	restoreDefinitions := setCronTaskDefinitionsForTest(t, []cronTaskDefinition{
		{
			TaskCode: "cron:demo",
			TaskName: "demo",
			CronSpec: "bad spec",
			Handler:  "cron.demo",
			Status:   model.TaskStatusEnabled,
		},
	})
	registry.reconcileOnce(context.Background())
	restoreDefinitions()

	current := registry.tasks["cron:demo"]
	if current.entryID != oldTask.entryID || current.definition.CronSpec != oldTask.definition.CronSpec {
		t.Fatalf("expected old task to be kept, got %#v", current)
	}
	if current.syncErr == "" {
		t.Fatal("expected replacement failure to be recorded on existing task")
	}
	if !registry.taskCanRun("cron:demo", oldTask.definition.CronSpec) {
		t.Fatal("expected old low-risk task to keep running")
	}
}

func TestRuntimeCronRegistryRuntimeStateUpdatesOnlyWhenChanged(t *testing.T) {
	registry := newRuntimeCronRegistry(context.Background(), cron.New(cron.WithSeconds()), &cronLogger{})
	definition := cronTaskDefinition{
		TaskCode: "cron:demo",
		TaskName: "demo",
		CronSpec: "0 0 4 * * *",
		Handler:  "cron.demo",
		Status:   model.TaskStatusEnabled,
	}

	updates := registry.appendRuntimeStateUpdateIfChanged(nil, definition, model.TaskStatusEnabled, cronRuntimeSyncSuccess, nil)
	if len(updates) != 1 {
		t.Fatalf("expected first state update, got %d", len(updates))
	}
	registry.markRuntimeStatesRecorded(updates)

	updates = registry.appendRuntimeStateUpdateIfChanged(nil, definition, model.TaskStatusEnabled, cronRuntimeSyncSuccess, nil)
	if len(updates) != 0 {
		t.Fatalf("expected unchanged state to skip update, got %d", len(updates))
	}

	updates = registry.appendRuntimeStateUpdateIfChanged(nil, definition, model.TaskStatusDisabled, cronRuntimeSyncSuccess, nil)
	if len(updates) != 1 {
		t.Fatalf("expected active status change to record update, got %d", len(updates))
	}
}

func newRuntimeRegistryWithTask(t *testing.T, definition cronTaskDefinition) *runtimeCronRegistry {
	t.Helper()
	crontab := cron.New(cron.WithSeconds())
	registry := newRuntimeCronRegistry(context.Background(), crontab, &cronLogger{})
	restoreDefinitions := setCronTaskDefinitionsForTest(t, []cronTaskDefinition{definition})
	registry.reconcileOnce(context.Background())
	restoreDefinitions()
	if len(registry.tasks) != 1 {
		t.Fatalf("expected one runtime task, got %d", len(registry.tasks))
	}
	return registry
}

func setCronTaskDefinitionsForTest(t *testing.T, definitions []cronTaskDefinition) func() {
	t.Helper()
	previous := loadCronTaskDefinitions
	loadCronTaskDefinitions = func(context.Context) ([]cronTaskDefinition, error) {
		return definitions, nil
	}
	return func() {
		loadCronTaskDefinitions = previous
	}
}

func setCronTaskDefinitionsErrorForTest(t *testing.T, err error) func() {
	t.Helper()
	previous := loadCronTaskDefinitions
	loadCronTaskDefinitions = func(context.Context) ([]cronTaskDefinition, error) {
		return nil, err
	}
	return func() {
		loadCronTaskDefinitions = previous
	}
}

func TestOverlappingReconcilesApplyLatestDefinitionLast(t *testing.T) {
	registry := newRuntimeCronRegistry(context.Background(), cron.New(cron.WithSeconds()), &cronLogger{})
	previous := loadCronTaskDefinitions
	defer func() { loadCronTaskDefinitions = previous }()
	firstStarted, releaseFirst, secondStarted := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var loads atomic.Int32
	loadCronTaskDefinitions = func(context.Context) ([]cronTaskDefinition, error) {
		def := cronTaskDefinition{
			TaskCode: "cron:demo",
			TaskName: "demo",
			Handler:  "cron.demo",
			CronSpec: "0 0 4 * * *",
			Status:   model.TaskStatusDisabled,
		}
		if loads.Add(1) == 1 {
			close(firstStarted)
			<-releaseFirst
			def.Status = model.TaskStatusEnabled
		} else {
			close(secondStarted)
		}
		return []cronTaskDefinition{def}, nil
	}
	done := make(chan struct{}, 2)
	reconcile := func() {
		registry.reconcileOnce(context.Background())
		done <- struct{}{}
	}
	go reconcile()
	<-firstStarted
	go reconcile()
	select {
	case <-secondStarted:
	case <-time.After(40 * time.Millisecond):
	}
	close(releaseFirst)
	<-done
	<-done
	if len(registry.tasks) != 0 || len(registry.crontab.Entries()) != 0 {
		t.Fatal("stale result re-enabled the disabled schedule")
	}
}
