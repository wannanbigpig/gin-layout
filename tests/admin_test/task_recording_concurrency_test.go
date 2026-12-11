package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/service/taskcenter"
)

func TestQueueClaimRechecksCandidateAfterSourceLookup(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	input := taskcenter.RunStart{
		TaskCode: uniqueTestName("claim_recheck"), Queue: "audit", SourceID: uniqueTestName("delivery"), Attempt: 1,
	}
	recorder := taskcenter.NewRecorderWithDB(db)
	older, err := recorder.Enqueue(t.Context(), input)
	require.NoError(t, err)
	t.Cleanup(func() {
		runs := db.Model(&model.TaskRun{}).Select("id").Where("task_code = ?", input.TaskCode)
		require.NoError(t, db.Where("run_id IN (?)", runs).Delete(&model.TaskRunEvent{}).Error)
		require.NoError(t, db.Where("task_code = ?", input.TaskCode).Delete(&model.TaskRun{}).Error)
	})

	pool, err := db.DB()
	require.NoError(t, err)
	observedDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	require.NoError(t, err)
	var newest *model.TaskRun
	require.NoError(t, observedDB.Callback().Query().Before("gorm:query").Register("commit_new_delivery_before_recheck", func(tx *gorm.DB) {
		if _, collectingIDs := tx.Statement.Dest.(*[]uint); tx.Statement.Table != "task_runs" || !collectingIDs || newest != nil {
			return
		}
		// 此时来源索引查询已提交，模拟两阶段之间提交了一条更新的排队记录。
		var insertErr error
		newest, insertErr = recorder.Enqueue(tx.Statement.Context, input)
		if insertErr != nil {
			_ = tx.AddError(insertErr)
		}
	}))

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	claimed, err := taskcenter.NewRecorderWithDB(observedDB).Start(ctx, input)
	require.NoError(t, err)
	require.NotNil(t, newest)
	require.Greater(t, newest.ID, older.ID)
	require.Equal(t, newest.ID, claimed.ID)
	require.Equal(t, model.TaskRunStatusRunning, claimed.Status)
	var previous model.TaskRun
	require.NoError(t, db.Take(&previous, older.ID).Error)
	require.Equal(t, model.TaskRunStatusPending, previous.Status)
}

func TestAsyncFinishDoesNotLockStatsBeforeDeletingDetail(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	code := uniqueTestName("finish_lock_order")
	definition := model.TaskDefinition{
		Code: code, Name: code, Kind: model.TaskKindAsync,
		RecordSuccessMode: model.TaskRecordSuccessNone,
	}
	if err := db.Create(&definition).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		runs := db.Model(&model.TaskRun{}).Select("id").Where("task_code = ?", code)
		for _, cleanupErr := range []error{
			db.Where("run_id IN (?)", runs).Delete(&model.TaskRunEvent{}).Error,
			db.Where("task_code = ?", code).Delete(&model.TaskRun{}).Error,
			db.Where("task_code = ?", code).Delete(&model.TaskRunStat{}).Error,
			db.Unscoped().Delete(&definition).Error,
		} {
			if cleanupErr != nil {
				t.Error(cleanupErr)
			}
		}
	})

	input := taskcenter.RunStart{
		TaskCode: code, Queue: "audit", SourceID: "first", Attempt: 1,
	}
	recorder := taskcenter.NewRecorderWithDB(db)
	first, err := recorder.Start(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	input.SourceID = "second"
	second, err := recorder.Start(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	finish := taskcenter.RunFinish{
		FinishedAt: time.Now(), QueueHandler: &taskcenter.QueueHandlerResult{},
	}
	if err := recorder.Finish(t.Context(), first, finish); err != nil {
		t.Fatal(err)
	}
	var stat model.TaskRunStat
	if err := db.Where("task_code = ?", code).First(&stat).Error; err != nil {
		t.Fatal(err)
	}

	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	observedDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	var lockedRunReads int
	if err := observedDB.Callback().Query().Before("gorm:query").Register("observe_finish_run_lock", func(tx *gorm.DB) {
		if _, locked := tx.Statement.Clauses["FOR"]; tx.Statement.Table == "task_runs" && locked {
			lockedRunReads++
		}
	}); err != nil {
		t.Fatal(err)
	}
	var probed bool
	if err := observedDB.Callback().Delete().Before("gorm:delete").Register("probe_stats_lock", func(tx *gorm.DB) {
		if tx.Statement.Table != "task_runs" {
			return
		}
		probed = true
		// 在清理明细前由另一笔 MySQL 事务抢占统计行，验证收尾尚未持有这把锁。
		probeErr := db.WithContext(tx.Statement.Context).Transaction(func(other *gorm.DB) error {
			var locked model.TaskRunStat
			return other.Clauses(clause.Locking{Strength: "UPDATE", Options: "NOWAIT"}).First(&locked, stat.ID).Error
		})
		if probeErr != nil {
			_ = tx.AddError(fmt.Errorf("statistics row locked before deleting task detail: %w", probeErr))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := taskcenter.NewRecorderWithDB(observedDB).Finish(t.Context(), second, finish); err != nil {
		t.Fatal(err)
	}
	if !probed {
		t.Fatal("expected success detail cleanup to probe the statistics lock")
	}
	if lockedRunReads != 0 {
		t.Fatalf("ordinary finish used %d locking reads of task_runs before its conditional update", lockedRunReads)
	}
	if err := db.First(&stat, stat.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stat.TotalCount != 2 || stat.SuccessCount != 2 || stat.SampledSuccessCount != 0 {
		t.Fatalf("unexpected task statistics after two finishes: %#v", stat)
	}
}

type taskRecordingCancelInspector struct{ queue.Inspector }

func (taskRecordingCancelInspector) CancelProcessing(context.Context, string) error { return nil }

func TestAsyncFinishRechecksCancellationAfterConditionalUpdateMisses(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	code := uniqueTestName("finish_cancel_race")
	run, err := taskcenter.NewRecorderWithDB(db).Start(t.Context(), taskcenter.RunStart{
		TaskCode: code, SourceID: code, Queue: "audit", Attempt: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	runID := run.ID
	t.Cleanup(func() {
		for _, cleanupErr := range []error{
			db.Where("run_id = ?", runID).Delete(&model.TaskRunEvent{}).Error,
			db.Where("task_code = ?", code).Delete(&model.TaskRunStat{}).Error,
			db.Delete(&model.TaskRun{}, runID).Error,
		} {
			if cleanupErr != nil {
				t.Error(cleanupErr)
			}
		}
	})
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	observedDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	reached, release := make(chan struct{}), make(chan struct{})
	var paused atomic.Bool
	var releaseOnce sync.Once
	resume := func() { releaseOnce.Do(func() { close(release) }) }
	if err := observedDB.Callback().Update().Before("gorm:update").Register("pause_first_finish_update", func(tx *gorm.DB) {
		if tx.Statement.Table == "task_runs" && paused.CompareAndSwap(false, true) {
			close(reached)
			<-release
		}
	}); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		finished <- taskcenter.NewRecorderWithDB(observedDB).Finish(t.Context(), run, taskcenter.RunFinish{
			Error: context.Canceled, QueueHandler: &taskcenter.QueueHandlerResult{Err: context.Canceled},
		})
	}()
	defer func() {
		resume()
		<-exited
	}()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("task finish did not reach the conditional update")
	}
	// 验证写入边界前仍允许取消事务取得该行，避免退回先锁读的旧路径。
	if err := db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		return tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "NOWAIT"}).First(&model.TaskRun{}, runID).Error
	}); err != nil {
		t.Fatalf("task row was locked before the finish update: %v", err)
	}
	defer queue.SetInspectorForTesting(taskRecordingCancelInspector{})()
	cancelDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	var cancelLockReads int
	if err := cancelDB.Callback().Query().Before("gorm:query").Register("observe_cancel_run_lock", func(tx *gorm.DB) {
		if _, locked := tx.Statement.Clauses["FOR"]; tx.Statement.Table == "task_runs" && locked {
			cancelLockReads++
		}
	}); err != nil {
		t.Fatal(err)
	}
	center := taskcenter.NewTaskCenterServiceWithDeps(taskcenter.TaskCenterServiceDeps{DB: cancelDB})
	result, err := center.CancelTask(t.Context(), runID, 17, "manager", "stop")
	if err != nil || result["status"] != model.TaskRunStatusCanceling {
		t.Fatalf("cancel did not win before the finish update: result=%#v err=%v", result, err)
	}
	if cancelLockReads != 0 {
		t.Fatalf("first cancellation used %d locking reads of task_runs", cancelLockReads)
	}
	repeat, err := center.CancelTask(t.Context(), runID, 19, "another-manager", "retry cancel")
	if err != nil || repeat["canceled_by"] != uint(17) || repeat["cancel_reason"] != "stop" {
		t.Fatalf("repeat cancellation changed the original result: result=%#v err=%v", repeat, err)
	}
	resume()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("task finish did not resolve the cancellation race")
	}
	// 同一次执行再提交成功结果时，不能覆盖已提交的取消，也不能重复计入统计。
	if err := taskcenter.NewRecorderWithDB(db).Finish(t.Context(), run, taskcenter.RunFinish{
		QueueHandler: &taskcenter.QueueHandlerResult{},
	}); !errors.Is(err, taskcenter.ErrTaskRunStatusChanged) {
		t.Fatalf("late success did not preserve the canceled state: %v", err)
	}
	var stored model.TaskRun
	var stat model.TaskRunStat
	var event model.TaskRunEvent
	if err := db.First(&stored, runID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("task_code = ?", code).First(&stat).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("run_id = ? AND event_type = ?", runID, model.TaskEventCancel).First(&event).Error; err != nil {
		t.Fatal(err)
	}
	var meta struct {
		Attempt    int    `json:"attempt"`
		CanceledBy uint   `json:"canceled_by"`
		Reason     string `json:"cancel_reason"`
	}
	if err := json.Unmarshal([]byte(event.Meta), &meta); err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.TaskRunStatusCanceled || stored.Attempt != 1 || stored.CancelRequestedAt == nil ||
		run.CancelRequestedAt == nil || meta.Attempt != 1 || meta.CanceledBy != 17 || meta.Reason != "stop" ||
		stat.TotalCount != 1 || stat.CanceledCount != 1 {
		t.Fatalf("unexpected finish: run=%+v event=%+v stat=%+v", stored, meta, stat)
	}
}
