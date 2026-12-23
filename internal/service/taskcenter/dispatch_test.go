package taskcenter

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	taskcron "github.com/wannanbigpig/gin-layout/internal/cron"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
	"github.com/wannanbigpig/gin-layout/internal/taskoutbox"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func setupDispatch(t *testing.T) (*gorm.DB, *TaskCenterService, *stubPublisher) {
	t.Helper()
	db := newCancellationDB(t)
	pub := &stubPublisher{}
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Queue.Enable = true
		cfg.Queue.Queues = map[string]int{"default": 1, "export": 1}
	}))
	t.Cleanup(queue.SetPublisherForTesting(pub))
	t.Cleanup(queue.SetInspectorForTesting(&stubInspector{}))
	return db, NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db}), pub
}

// TestScheduledReport 示例演示扫描同一预约、取消、重新预约和迟到消息。
func TestScheduledReport(t *testing.T) {
	db, svc, pub := setupDispatch(t)
	ctx := t.Context()
	const code = "report:generate"
	insertTaskDefinition(t, db, code, model.TaskRecordSuccessAll)
	require.NoError(t, db.Exec("CREATE TABLE reports (id TEXT PRIMARY KEY, revision TEXT, run_id INTEGER, status TEXT)").Error)
	require.NoError(t, db.Exec("INSERT INTO reports VALUES ('shop:10/report:1','v1',0,'scheduled')").Error)
	update := func(result *gorm.DB) error {
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("预约已变更")
		}
		return nil
	}
	var notified []uint
	spec := taskkit.AsyncSpec{
		Definition: model.TaskDefinition{Code: code, Queue: "default", Status: model.TaskStatusEnabled},
		BindTx: func(ctx context.Context, tx *gorm.DB, b taskkit.Binding) error {
			return update(tx.Exec("UPDATE reports SET run_id=?, status='pending' WHERE id=? AND revision=? AND status='scheduled'", b.RunID, b.BusinessKey, b.Generation))
		},
		Handle: func(ctx context.Context, raw []byte) error {
			return update(db.WithContext(ctx).Exec("UPDATE reports SET status='ready' WHERE run_id=? AND status='pending'", taskkit.RunID(ctx)))
		},
		Cancel: taskkit.CancelPolicy{
			Mode: taskkit.RevokeOnAccept,
			OnRequestTx: func(ctx context.Context, tx *gorm.DB, r taskkit.CancelRequest) error {
				return update(tx.Exec("UPDATE reports SET status='canceled' WHERE run_id=? AND status='pending'", r.RunID))
			},
			OnResolved: taskkit.OnCanceled(func(ctx context.Context, r taskkit.CancelResult) error {
				notified = append(notified, r.EventID)
				return nil
			}),
		},
	}
	restore, err := taskkit.RegisterAsyncForTesting(spec)
	require.NoError(t, err)
	t.Cleanup(restore)
	req := taskkit.SubmitRequest{TaskCode: code, BusinessKey: "shop:10/report:1", Generation: "v1", Payload: map[string]int{"id": 1}}
	// 同一预约被扫描两次，只绑定、投递一次。
	receipt, err := svc.Submit(ctx, req)
	require.NoError(t, err)
	require.Equal(t, taskoutbox.Sent, receipt.DispatchStatus)
	require.NotNil(t, pub.job)
	pub.job = nil
	_, err = svc.CancelTask(ctx, receipt.RunID, 11, "admin", "取消预约")
	require.NoError(t, err)
	again, err := svc.Submit(ctx, req)
	require.NoError(t, err)
	require.True(t, again.Reused)
	require.Equal(t, receipt.RunID, again.RunID)
	require.Nil(t, pub.job)
	start := RunStart{TaskCode: code, SourceID: receipt.TaskID, Queue: "default", Attempt: 1, Source: model.TaskSourceQueue}
	recorder := NewRecorderWithDB(db)
	_, err = recorder.Start(ctx, start)
	require.ErrorIs(t, err, ErrTaskCanceled)
	require.Error(t, spec.Handle(taskkit.WithRunID(ctx, receipt.RunID), nil))
	req.Generation = "v2"
	_, err = svc.Submit(ctx, req)
	require.ErrorContains(t, err, "预约已变更")
	var count int64
	require.NoError(t, db.Model(&model.TaskRun{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	require.NoError(t, db.Exec("UPDATE reports SET revision='v2', status='scheduled' WHERE status='canceled'").Error)
	next, err := svc.Submit(ctx, req)
	require.NoError(t, err)
	require.NotEqual(t, receipt.RunID, next.RunID)
	for range 2 {
		require.NoError(t, svc.RecoverDeliveries(ctx))
	}
	require.Len(t, notified, 1)
	require.NotZero(t, notified[0])
	start.SourceID = next.TaskID
	run, err := recorder.Start(ctx, start)
	require.NoError(t, err)
	_, err = recorder.Start(ctx, start)
	require.ErrorIs(t, err, ErrTaskRunStatusChanged)
	require.NoError(t, spec.Handle(taskkit.WithRunID(ctx, run.ID), nil))
	require.NoError(t, recorder.Finish(ctx, run, RunFinish{}))
	_, err = recorder.Start(ctx, start)
	require.ErrorIs(t, err, ErrTaskRunStatusChanged)
	require.NoError(t, db.Delete(&model.TaskRun{}, run.ID).Error)
	_, err = recorder.Start(ctx, start)
	require.ErrorIs(t, err, ErrTaskRunStatusChanged)
}

func TestDispatchCronRecovery(t *testing.T) {
	db, svc, pub := setupDispatch(t)
	ctx := t.Context()
	const code = "report:collect"
	const handler = "report.scan"
	const scan = "cron:report-scan"
	insertTaskDefinition(t, db, code, model.TaskRecordSuccessAll)
	restore, err := taskkit.RegisterAsyncForTesting(taskkit.AsyncSpec{Definition: model.TaskDefinition{Code: code, Queue: "default"}, Handle: func(context.Context, []byte) error { return nil }})
	require.NoError(t, err)
	t.Cleanup(restore)
	if !taskkit.IsDispatchCron(scan) {
		require.NoError(t, taskkit.RegisterDispatchCron(taskkit.CronSpec{
			Definition: model.TaskDefinition{Code: scan, CronSpec: "0 * * * * *", Handler: handler, Status: model.TaskStatusEnabled},
			Handle: func(ctx context.Context, _ map[string]any, s taskkit.Submitter) error {
				_, err := s.Submit(ctx, taskkit.SubmitRequest{TaskCode: code, BusinessKey: "shop:1", Generation: "1", Payload: map[string]int{"id": 1}})
				return err
			},
		}))
	}
	parent := &model.TaskRun{TaskCode: scan}
	parent.ID = 42
	invoke := func(ctx context.Context) error { return taskcron.ExecuteHandler(ctx, handler, nil) }
	disable := config.UpdateConfigForTesting(func(cfg *config.Conf) { cfg.Queue.Enable = false })
	_, err = svc.RunCron(ctx, parent, invoke)
	disable()
	require.ErrorIs(t, err, queue.ErrPublisherUnavailable)
	pub.err = errors.New("redis offline")
	stats, err := svc.RunCron(ctx, parent, invoke)
	require.NoError(t, err)
	require.Equal(t, &DispatchStats{Scanned: 1, Registered: 1, Pending: 1}, stats)
	var event model.TaskRunEvent
	require.NoError(t, db.First(&event).Error)
	require.JSONEq(t, "42", parentID(t, event.Meta))
	require.NotNil(t, pub.job)
	opts := pub.job.Options()
	pub.err = nil
	pub.job = nil
	stats, err = svc.RunCron(ctx, parent, invoke)
	require.NoError(t, err)
	require.Equal(t, 1, stats.Reused)
	require.Nil(t, pub.job)
	require.NoError(t, db.Exec("UPDATE task_outbox SET next_attempt_at=NULL").Error)
	require.NoError(t, svc.RecoverDeliveries(ctx))
	require.NotNil(t, pub.job)
	require.Equal(t, opts, pub.job.Options())
	var item model.TaskOutbox
	require.NoError(t, db.First(&item).Error)
	require.Equal(t, taskoutbox.Sent, item.Status)
	require.Equal(t, 2, item.Attempts)
	// 手动触发和人工重试复用已提交的业务版本，父运行仍分别记账。
	originalDefinition, originalRun := loadTaskDefinitionByCode, loadTaskRunByID
	t.Cleanup(func() { loadTaskDefinitionByCode, loadTaskRunByID = originalDefinition, originalRun })
	t.Cleanup(SetRecorderForTesting(NewRecorderWithDB(db)))
	def, _ := taskkit.DispatchCron(handler)
	def.Definition.AllowManual = model.TaskManualAllowed
	def.Definition.AllowRetry = model.TaskRetryAllowed
	loadTaskDefinitionByCode = func(string) (*model.TaskDefinition, error) { return &def.Definition, nil }
	loadTaskRunByID = func(id uint) (*model.TaskRun, error) {
		var run model.TaskRun
		return &run, db.First(&run, id).Error
	}
	pub.job = nil
	trigger := &form.TaskTriggerForm{TaskCode: scan}
	off := config.UpdateConfigForTesting(func(cfg *config.Conf) { cfg.Queue.Enable = false })
	_, err = svc.TriggerTask(ctx, trigger, 7, "admin")
	off()
	require.Error(t, err)
	var failed model.TaskRun
	require.NoError(t, db.Where("task_code = ? AND status = ?", scan, model.TaskRunStatusFailed).First(&failed).Error)
	_, err = svc.RetryTask(ctx, failed.ID, 7, "admin")
	require.NoError(t, err)
	_, err = svc.TriggerTask(ctx, trigger, 7, "admin")
	require.NoError(t, err)
	require.Nil(t, pub.job)
	var successes int64
	require.NoError(t, db.Model(&model.TaskRun{}).Where("task_code = ? AND status = ?", scan, model.TaskRunStatusSuccess).Count(&successes).Error)
	require.EqualValues(t, 2, successes)
	// task_id 只标识手动来源，前次结束后同一标识仍能再次扫描。业务键负责子任务去重。
	trigger.TaskID = "manual-scan-id"
	firstRun, err := svc.TriggerTask(ctx, trigger, 7, "admin")
	require.NoError(t, err)
	secondRun, err := svc.TriggerTask(ctx, trigger, 7, "admin")
	require.NoError(t, err)
	require.NotEqual(t, firstRun["run_id"], secondRun["run_id"])
	require.Nil(t, pub.job)
	registry := queue.NewRegistry()
	taskcron.RegisterQueueFallbackHandlers(registry, config.GetConfig())
	for _, entry := range registry.Entries() {
		require.NotEqual(t, scan, entry.TaskType)
	}
}

func parentID(t *testing.T, meta string) string {
	t.Helper()
	var data map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(meta), &data))
	return string(data["parent_run_id"])
}

func TestAtomicExportAndRetry(t *testing.T) {
	for _, code := range []string{"export:file-list", "export:request-log"} {
		t.Run(code, func(t *testing.T) {
			db, svc, pub := setupDispatch(t)
			ctx := t.Context()
			insertTaskDefinition(t, db, code, model.TaskRecordSuccessAll)
			require.NoError(t, db.AutoMigrate(&struct {
				model.SysExportRecord
				ID uint `gorm:"primaryKey;autoIncrement"`
			}{}))
			in := RunStart{TaskCode: code, Queue: "export", TriggerUserID: 7, Payload: []byte(`{"trigger_user_id":7,"large":9007199254740993}`)}
			record, err := svc.SubmitExport(ctx, in)
			require.NoError(t, err)
			require.NotNil(t, pub.job)
			raw, err := pub.job.Payload()
			require.NoError(t, err)
			require.Contains(t, string(raw), record.PublicID)
			require.Contains(t, string(raw), "9007199254740993")
			var original model.TaskRun
			require.NoError(t, db.First(&original, record.TaskRunID).Error)
			require.True(t, strings.HasPrefix(original.SourceID, "managed:"))
			require.NoError(t, db.Exec("UPDATE task_runs SET status=4 WHERE id=?", original.ID).Error)
			require.NoError(t, db.Model(&model.SysExportRecord{}).Where("task_run_id=?", original.ID).Update("status", model.TaskRunStatusFailed).Error)
			original.Status = model.TaskRunStatusFailed
			def := &model.TaskDefinition{Code: code, Kind: model.TaskKindAsync, Status: model.TaskStatusEnabled, AllowRetry: model.TaskRetryAllowed}
			retry := func() (*model.TaskRun, error) {
				next, _, _, err := svc.enqueueRetryRunWithChainGuard(ctx, &original, def, original.ID, "export", raw, 7, "admin")
				return next, err
			}
			require.NoError(t, db.Exec("CREATE TRIGGER fail_publish BEFORE INSERT ON task_outbox BEGIN SELECT RAISE(ABORT,'failed to register'); END").Error)
			pub.job = nil
			_, err = retry()
			require.ErrorContains(t, err, "failed to register")
			require.Nil(t, pub.job)
			require.NoError(t, db.First(record, record.ID).Error)
			require.Equal(t, original.ID, record.TaskRunID)
			require.NoError(t, db.Exec("DROP TRIGGER fail_publish").Error)
			next, err := retry()
			require.NoError(t, err)
			require.Equal(t, taskoutbox.Sent, next.DispatchStatus)
			require.NoError(t, db.First(record, record.ID).Error)
			require.Equal(t, next.ID, record.TaskRunID)
			require.Equal(t, 1, next.RetrySeq)
			raw, err = pub.job.Payload()
			require.NoError(t, err)
			var msg struct {
				TaskRunID uint `json:"task_run_id"`
			}
			require.NoError(t, json.Unmarshal(raw, &msg))
			require.Equal(t, next.ID, msg.TaskRunID)
		})
	}
}

func TestStaleGenerationAndIndependentNotifications(t *testing.T) {
	db, svc, pub := setupDispatch(t)
	ctx := t.Context()
	const code = "report:verify"
	insertTaskDefinition(t, db, code, model.TaskRecordSuccessAll)
	active := true
	sent, attempts := 0, 0
	spec := taskkit.AsyncSpec{
		Definition: model.TaskDefinition{Code: code, Queue: "default"},
		Handle:     func(context.Context, []byte) error { return nil },
		CanPublish: func(_ context.Context, _ *gorm.DB, b taskkit.Binding) (bool, error) {
			return active && b.BusinessKey == "shop/1" && b.RunID != 0, nil
		},
		Cancel: taskkit.CancelPolicy{
			OnResolved: func(context.Context, taskkit.CancelResult) error { sent++; return nil },
			Subscribers: map[string]taskkit.ResultHandler{
				"audit": func(context.Context, taskkit.CancelResult) error {
					attempts++
					if attempts == 1 {
						return errors.New("temporary failure")
					}
					return nil
				},
			},
		},
	}
	restore, err := taskkit.RegisterAsyncForTesting(spec)
	require.NoError(t, err)
	t.Cleanup(restore)
	req := taskkit.SubmitRequest{TaskCode: code, BusinessKey: "shop/1", Generation: "v1", Payload: map[string]int{}}
	pub.err = errors.New("broker offline")
	first, err := svc.Submit(ctx, req)
	require.NoError(t, err)
	require.Equal(t, taskoutbox.Pending, first.DispatchStatus)
	pub.err = nil
	pub.job = nil
	_, err = svc.CancelTask(ctx, first.RunID, 7, "admin", "stop")
	require.NoError(t, err)
	require.Error(t, svc.RecoverDeliveries(ctx))
	require.Equal(t, 1, sent)
	require.NoError(t, db.Exec("UPDATE task_outbox SET next_attempt_at=NULL").Error)
	require.NoError(t, svc.RecoverDeliveries(ctx))
	require.Nil(t, pub.job)
	require.Equal(t, 1, sent)
	require.Equal(t, 2, attempts)
	req.Generation = "v2"
	second, err := svc.Submit(ctx, req)
	require.NoError(t, err)
	require.Equal(t, taskoutbox.Sent, second.DispatchStatus)
	var run model.TaskRun
	require.NoError(t, db.First(&run, second.RunID).Error)
	require.NoError(t, svc.CheckExecution(ctx, &run))
	active = false
	require.ErrorIs(t, svc.CheckExecution(ctx, &run), queue.ErrSkipRetry)
	req.Generation = "v3"
	pub.job = nil
	stale, err := svc.Submit(ctx, req)
	require.NoError(t, err)
	require.Equal(t, taskoutbox.Stopped, stale.DispatchStatus)
	var expired model.TaskRun
	require.NoError(t, db.First(&expired, stale.RunID).Error)
	require.Equal(t, model.TaskRunStatusFailed, expired.Status)
	require.Nil(t, pub.job)
}

// TestExportDispatchExhaustionKeepsExecutionPending 验证投递耗尽后按属主提示，仍可取消并拦截迟到消息。
func TestExportDispatchExhaustionKeepsExecutionPending(t *testing.T) {
	db, svc, pub := setupDispatch(t)
	ctx := t.Context()
	const code = "export:file-list"
	insertTaskDefinition(t, db, code, model.TaskRecordSuccessAll)
	require.NoError(t, db.AutoMigrate(&struct {
		model.SysExportRecord
		ID uint `gorm:"primaryKey;autoIncrement"`
	}{}))
	pub.err = errors.New("broker offline")
	in := RunStart{TaskCode: code, Queue: "export", TriggerUserID: 7, Payload: []byte(`{"trigger_user_id":7}`)}
	record, err := svc.SubmitExport(ctx, in)
	require.NoError(t, err)
	exports := service.NewExportCenterServiceWithDeps(service.ExportCenterServiceDeps{DB: db})
	check := func(wantStatus uint8, unresolved bool) {
		t.Helper()
		detail, err := exports.MyDetail(ctx, 7, record.PublicID)
		require.NoError(t, err)
		require.Equal(t, wantStatus, detail.Status)
		result, err := exports.MyList(ctx, 7, &form.ExportRecordList{Paginate: form.Paginate{Page: 1, PerPage: 10}})
		require.NoError(t, err)
		require.Len(t, result.Data, 1)
		for _, v := range []any{detail, result.Data[0]} {
			data, err := json.Marshal(v)
			require.NoError(t, err)
			require.NotContains(t, string(data), "task_run_id")
			require.NotContains(t, string(data), "broker offline")
			if unresolved {
				require.Contains(t, string(data), `"dispatch_status":"failed"`)
			} else {
				require.NotContains(t, string(data), "dispatch_status")
			}
		}
	}
	check(model.TaskRunStatusPending, false)
	for range 4 {
		require.NoError(t, db.Exec("UPDATE task_outbox SET next_attempt_at=NULL").Error)
		require.ErrorIs(t, svc.RecoverDeliveries(ctx), pub.err)
	}
	check(model.TaskRunStatusPending, true)
	// 投递提示是附加信息，读取失败时仍能查看本人的导出记录。
	require.NoError(t, db.Callback().Row().Before("gorm:row").Register("test:outbox_lookup", func(tx *gorm.DB) {
		tx.AddError(errors.New("metadata unavailable"))
	}))
	check(model.TaskRunStatusPending, false)
	require.NoError(t, db.Callback().Row().Remove("test:outbox_lookup"))
	_, err = exports.MyDetail(ctx, 8, record.PublicID)
	require.Error(t, err)
	pub.err = nil
	pub.job = nil
	require.NoError(t, svc.RecoverDeliveries(ctx))
	require.Nil(t, pub.job)
	_, err = svc.CancelTask(ctx, record.TaskRunID, 7, "owner", "人工核对后取消")
	require.NoError(t, err)
	check(model.TaskRunStatusCanceled, false)
	var run model.TaskRun
	require.NoError(t, db.First(&run, record.TaskRunID).Error)
	in.SourceID, in.Source = run.SourceID, model.TaskSourceQueue
	_, err = NewRecorderWithDB(db).Start(ctx, in)
	require.ErrorIs(t, err, ErrTaskCanceled)
}
