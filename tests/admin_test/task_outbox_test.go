package admin_test

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/service/taskcenter"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
	"github.com/wannanbigpig/gin-layout/internal/taskoutbox"
)

// outboxTestPublisher 仅记录本用例产生的消息，防止重发被队列自身去重掩盖。
type outboxTestPublisher struct {
	code string
	mu   sync.Mutex
	jobs []queue.Job
}

func (p *outboxTestPublisher) Enqueue(_ context.Context, job queue.Job) (queue.JobInfo, error) {
	if job.Type() == p.code {
		p.mu.Lock()
		p.jobs = append(p.jobs, job)
		p.mu.Unlock()
	}
	return queue.JobInfo{Type: job.Type(), Queue: job.Queue()}, nil
}

// TestConcurrentSubmitKeepsOneTaskRun 验证 MySQL 唯一键竞争时，重复提交回滚临时运行和事件并返回原凭据。
func TestConcurrentSubmitKeepsOneTaskRun(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	code := uniqueTestName("outbox")
	definition := model.TaskDefinition{
		Code: code, Name: code, Handler: code, Kind: model.TaskKindAsync,
		Status: model.TaskStatusEnabled, Queue: queue.DefaultQueue,
	}
	var notifications []taskkit.CancelResult
	restore, err := taskkit.RegisterAsyncForTesting(taskkit.AsyncSpec{
		Definition: definition,
		Handle:     func(context.Context, []byte) error { return nil },
		Cancel: taskkit.CancelPolicy{OnResolved: taskkit.OnCanceled(func(_ context.Context, result taskkit.CancelResult) error {
			notifications = append(notifications, result)
			return nil
		})},
	})
	require.NoError(t, err)
	t.Cleanup(restore)
	require.NoError(t, db.Create(&definition).Error)
	t.Cleanup(func() {
		ids := db.Model(&model.TaskRun{}).Select("id").Where("task_code = ?", code)
		assert.NoError(t, db.Where("run_id IN (?)", ids).Delete(&model.TaskOutbox{}).Error)
		assert.NoError(t, db.Where("run_id IN (?)", ids).Delete(&model.TaskRunEvent{}).Error)
		assert.NoError(t, db.Where("task_code = ?", code).Delete(&model.TaskRunStat{}).Error)
		assert.NoError(t, db.Where("task_code = ?", code).Delete(&model.TaskRun{}).Error)
		assert.NoError(t, db.Unscoped().Delete(&definition).Error)
	})
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Queue.Enable = true
		cfg.Queue.Queues[queue.DefaultQueue] = 1
	}))
	publisher := &outboxTestPublisher{code: code}
	t.Cleanup(queue.SetPublisherForTesting(publisher))
	service := taskcenter.NewTaskCenterServiceWithDeps(taskcenter.TaskCenterServiceDeps{DB: db})
	req := taskkit.SubmitRequest{
		TaskCode: code, BusinessKey: "tenant:12:report:9", Generation: "reservation:1",
		Payload: map[string]any{"report_id": 9},
	}
	const submissions = 8
	var receipts [submissions]taskkit.Receipt
	var errs [submissions]error
	var workers sync.WaitGroup
	start := make(chan struct{})
	for i := range submissions {
		workers.Go(func() {
			<-start
			receipts[i], errs[i] = service.Submit(t.Context(), req)
		})
	}
	close(start)
	workers.Wait()

	created := 0
	for i, receipt := range receipts {
		require.NoError(t, errs[i])
		require.NotZero(t, receipt.RunID)
		require.True(t, taskkit.Managed(receipt.TaskID))
		require.Equal(t, receipts[0].RunID, receipt.RunID)
		require.Equal(t, receipts[0].TaskID, receipt.TaskID)
		if !receipt.Reused {
			created++
			require.Equal(t, taskoutbox.Sent, receipt.DispatchStatus)
		}
	}
	require.Equal(t, 1, created)
	require.Len(t, publisher.jobs, 1)
	require.Contains(t, publisher.jobs[0].Options(), queue.WithTaskID(receipts[0].TaskID))
	var runs []model.TaskRun
	require.NoError(t, db.Where("task_code = ?", code).Find(&runs).Error)
	require.Len(t, runs, 1)
	require.Equal(t, receipts[0].RunID, runs[0].ID)
	require.Equal(t, receipts[0].TaskID, runs[0].SourceID)
	var events []model.TaskRunEvent
	require.NoError(t, db.Where("run_id = ?", runs[0].ID).Find(&events).Error)
	require.Len(t, events, 1)
	require.Equal(t, model.TaskEventEnqueue, events[0].EventType)
	var deliveries []model.TaskOutbox
	require.NoError(t, db.Where("run_id = ?", runs[0].ID).Find(&deliveries).Error)
	require.Len(t, deliveries, 1)
	require.Equal(t, taskoutbox.Publish, deliveries[0].Kind)
	require.Equal(t, taskoutbox.Sent, deliveries[0].Status)
	require.Equal(t, 1, deliveries[0].Attempts)

	// 走原管理接口，验证重复取消、结果通知和重新扫描始终指向同一次运行。
	detail := func() map[string]any {
		resp := getRequest("/admin/v1/task/run/detail", &url.Values{"id": {strconv.FormatUint(uint64(runs[0].ID), 10)}})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		return decodeResult(t, resp).Data.(map[string]any)
	}
	before := detail()
	require.Equal(t, true, before["can_cancel"])
	require.Equal(t, taskoutbox.Sent, before["dispatch_status"])
	for _, reason := range []string{"停止预约", "重复请求"} {
		body := mustJSONBody(t, map[string]any{"run_id": runs[0].ID, "reason": reason})
		response := postRequest("/admin/v1/task/run/cancel", &body)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	}
	after := detail()
	require.Equal(t, false, after["can_cancel"])
	require.Equal(t, taskoutbox.Pending, after["cancel_sync_status"])
	require.NoError(t, service.RecoverDeliveries(t.Context()))
	require.Equal(t, taskoutbox.Sent, detail()["cancel_sync_status"])
	require.Len(t, notifications, 1)
	require.Equal(t, "停止预约", notifications[0].Reason)
	require.Equal(t, runs[0].ID, notifications[0].RunID)
	reused, err := service.Submit(t.Context(), req)
	require.NoError(t, err)
	require.True(t, reused.Reused)
	require.Equal(t, runs[0].ID, reused.RunID)
	require.Len(t, publisher.jobs, 1)
}
