package admin_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/jobs"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/service/taskcenter"
)

type exportTestPublisher struct {
	jobs []queue.Job
}

func (p *exportTestPublisher) Enqueue(_ context.Context, job queue.Job) (queue.JobInfo, error) {
	if job.Type() == jobs.TypeExportFileList {
		p.jobs = append(p.jobs, job)
	}
	return queue.JobInfo{Type: job.Type()}, nil
}

func TestDisabledExportRejectsNewSubmissionAndKeepsQueuedRun(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	var definition model.TaskDefinition
	require.NoError(t, db.Where("code = ? AND deleted_at = 0", jobs.TypeExportFileList).Take(&definition).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Model(&definition).Updates(map[string]any{
			"status": definition.Status, "allow_manual": definition.AllowManual, "allow_retry": definition.AllowRetry,
		}).Error)
	})
	setStatus := func(status uint8) {
		t.Helper()
		body := mustJSONBody(t, map[string]any{
			"task_code": definition.Code, "status": status, "allow_manual": 0, "allow_retry": definition.AllowRetry,
		})
		resp := postRequest("/admin/v1/task/operation-config", &body)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	}
	setStatus(model.TaskStatusEnabled)
	// 模拟启用导出队列的部署，消息由当前用例的发布器接收。
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Queue.Enable = true
		if cfg.Queue.Queues == nil {
			cfg.Queue.Queues = map[string]int{}
		}
		cfg.Queue.Queues[jobs.ExportQueueName] = 1
	}))
	publisher := &exportTestPublisher{}
	t.Cleanup(queue.SetPublisherForTesting(publisher))
	folder := createRestoreTestFolder(t, db, uniqueTestName("export-stop"), uniqueTestName("export-stop"), 0, false)
	file := createRestoreTestFile(t, db, folder, "export.csv", "export.csv", false)
	body := mustJSONBody(t, map[string]any{"uuid": file.UUID})
	const route = "/admin/v1/system/file/export"
	resp := postRequest(route, &body)
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	require.Len(t, publisher.jobs, 1)
	var record model.SysExportRecord
	publicID := decodeResult(t, resp).Data.(map[string]any)["public_id"]
	require.NoError(t, db.Where("public_id = ?", publicID).Take(&record).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Where("run_id = ?", record.TaskRunID).Delete(&model.TaskOutbox{}).Error)
		assert.NoError(t, db.Delete(&record).Error)
		assert.NoError(t, db.Where("run_id = ?", record.TaskRunID).Delete(&model.TaskRunEvent{}).Error)
		assert.NoError(t, db.Delete(&model.TaskRun{}, record.TaskRunID).Error)
	})
	var pending model.TaskRun
	require.NoError(t, db.Take(&pending, record.TaskRunID).Error)
	require.Equal(t, model.TaskRunStatusPending, pending.Status)
	var delivery model.TaskOutbox
	require.NoError(t, db.Where("run_id = ?", record.TaskRunID).Take(&delivery).Error)
	require.Equal(t, "sent", delivery.Status)

	setStatus(model.TaskStatusDisabled)
	resp = postRequest(route, &body)
	require.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())
	require.Equal(t, e.ExportTaskDisabled, decodeResult(t, resp).Code)
	require.Len(t, publisher.jobs, 1)

	claimed, err := taskcenter.NewRecorder().Start(context.Background(), taskcenter.RunStart{
		TaskCode: pending.TaskCode, SourceID: pending.SourceID, Queue: pending.Queue,
		Kind: model.TaskKindAsync, Source: model.TaskSourceQueue,
	})
	require.NoError(t, err)
	assert.Equal(t, pending.ID, claimed.ID)
	assert.Equal(t, model.TaskRunStatusRunning, claimed.Status)
}

func TestTaskCenterListRoutesWithAuthorization(t *testing.T) {
	requireMySQL(t)

	testCases := []struct {
		name  string
		route string
		query *url.Values
	}{
		{
			name:  "任务定义列表",
			route: "/admin/v1/task/list",
			query: &url.Values{"page": {"1"}, "per_page": {"5"}},
		},
		{
			name:  "任务执行记录列表",
			route: "/admin/v1/task/run/list",
			query: &url.Values{"page": {"1"}, "per_page": {"5"}},
		},
		{
			name:  "任务执行统计",
			route: "/admin/v1/task/run/stats",
			query: nil,
		},
		{
			name:  "任务执行统计趋势",
			route: "/admin/v1/task/run/stats/trend",
			query: nil,
		},
		{
			name:  "定时任务最近状态列表",
			route: "/admin/v1/task/cron/state",
			query: &url.Values{"page": {"1"}, "per_page": {"5"}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resp := getRequest(tc.route, tc.query)
			assert.Equal(t, http.StatusOK, resp.Code)
			result := decodeResult(t, resp)
			assert.Equal(t, e.SUCCESS, result.Code)
		})
	}
}

func TestTaskRunEventsValidatesRequiredRunID(t *testing.T) {
	requireMySQL(t)

	resp := getRequest("/admin/v1/task/run/events", nil)
	assert.Equal(t, http.StatusBadRequest, resp.Code)
	assert.Equal(t, e.InvalidParameter, decodeResult(t, resp).Code)
}

func TestCronRecordIncidentRoutes(t *testing.T) {
	requireMySQL(t)
	const route = "/admin/v1/task/cron/incidents"
	assert.Equal(t, http.StatusUnauthorized, anonymousGetRequest(route, nil).Code)
	assert.Equal(t, http.StatusBadRequest, getRequest(route, &url.Values{"phase": {"failed"}}).Code)

	original := config.GetConfig()
	isolated := *original
	cache := miniredis.RunT(t)
	host, port, err := net.SplitHostPort(cache.Addr())
	require.NoError(t, err)
	isolated.Redis.Enable, isolated.Redis.Host, isolated.Redis.Port = true, host, port
	isolated.Redis.Password, isolated.Redis.Database = "", 0
	require.NoError(t, data.ReloadRedis(&isolated))
	t.Cleanup(func() { assert.NoError(t, data.ReloadRedis(original)) })

	ctx := context.Background()
	taskCode := "cron:incident-test:" + uuid.NewString()
	database, err := model.GetDB()
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.NoError(t, database.Exec("DELETE FROM task_run_events WHERE run_id IN (SELECT id FROM task_runs WHERE task_code = ?)", taskCode).Error)
		assert.NoError(t, database.Where("task_code = ?", taskCode).Delete(&model.TaskRunStat{}).Error)
		assert.NoError(t, database.Where("task_code = ?", taskCode).Delete(&model.CronTaskState{}).Error)
		assert.NoError(t, database.Where("task_code = ?", taskCode).Delete(&model.TaskRun{}).Error)
	})
	input := taskcenter.RunStart{TaskCode: taskCode, Kind: model.TaskKindCron, Source: model.TaskSourceCron}
	recorder := taskcenter.NewRecorder()
	businessFailure, err := recorder.Start(ctx, input)
	require.NoError(t, err)
	require.NoError(t, recorder.Finish(ctx, businessFailure, taskcenter.RunFinish{Error: errors.New("business failure")}))
	unfinished, err := recorder.Start(ctx, input)
	require.NoError(t, err)
	cause := &mysql.MySQLError{Number: 1213, Message: "private-recording-error"}
	startID, err := taskcenter.ReportCronRecordIncident(ctx, taskcenter.CronIncidentStart, taskCode, 0, 3, cause)
	require.NoError(t, err)
	finishID, err := taskcenter.ReportCronRecordIncident(ctx, taskcenter.CronIncidentFinish, taskCode, unfinished.ID, 3, cause)
	require.NoError(t, err)

	for phase, expectedID := range map[string]string{"start": startID, "finish": finishID} {
		resp := getRequest(route, &url.Values{"task_code": {taskCode}, "phase": {phase}})
		require.Equal(t, http.StatusOK, resp.Code)
		incidents := decodeResult(t, resp).Data.(map[string]any)["incidents"].(map[string]any)
		assert.Equal(t, float64(1), incidents["start_count"])
		assert.Equal(t, float64(1), incidents["finish_count"])
		require.Equal(t, float64(1), incidents["total"])
		item := incidents["items"].([]any)[0].(map[string]any)
		assert.Equal(t, expectedID, item["id"])
		assert.Equal(t, "deadlock", item["reason"])
		assert.Equal(t, float64(1213), item["mysql_code"])
		assert.False(t, strings.Contains(resp.Body.String(), cause.Message))
		if phase == "finish" {
			assert.Equal(t, float64(unfinished.ID), item["run_id"])
		} else {
			assert.NotContains(t, item, "run_id")
		}
	}
	detail := getRequest("/admin/v1/task/run/detail", &url.Values{"id": {strconv.FormatUint(uint64(unfinished.ID), 10)}})
	require.Equal(t, http.StatusOK, detail.Code)
	assert.Equal(t, finishID, decodeResult(t, detail).Data.(map[string]any)["record_incident"].(map[string]any)["id"])

	stats := decodeResult(t, getRequest("/admin/v1/task/run/stats", &url.Values{"task_code": {taskCode}})).Data.(map[string]any)
	assert.Equal(t, float64(1), stats["total_count"])
	assert.Equal(t, float64(1), stats["failed_count"])
	failed := getRequest("/admin/v1/task/run/list", &url.Values{"task_code": {taskCode}, "status": {"4"}})
	require.Equal(t, http.StatusOK, failed.Code)
	assert.Equal(t, float64(1), decodeResult(t, failed).Data.(map[string]any)["total"])

	cache.Close()
	unavailable := getRequest(route, &url.Values{"task_code": {taskCode}})
	require.Equal(t, http.StatusOK, unavailable.Code)
	assert.Equal(t, map[string]any{"available": false}, decodeResult(t, unavailable).Data)
}

func TestTaskCenterRunDetailNotFound(t *testing.T) {
	requireMySQL(t)

	resp := getRequest("/admin/v1/task/run/detail", &url.Values{"id": {"99999999"}})
	assert.Equal(t, http.StatusNotFound, resp.Code)
	result := decodeResult(t, resp)
	assert.Equal(t, e.NotFound, result.Code)
}

func TestTaskCenterRoutesRequireLogin(t *testing.T) {
	getCases := []struct {
		name  string
		route string
		query *url.Values
	}{
		{
			name:  "任务定义列表需要登录",
			route: "/admin/v1/task/list",
			query: &url.Values{"page": {"1"}, "per_page": {"5"}},
		},
		{
			name:  "任务执行记录列表需要登录",
			route: "/admin/v1/task/run/list",
			query: &url.Values{"page": {"1"}, "per_page": {"5"}},
		},
		{name: "任务执行记录详情需要登录", route: "/admin/v1/task/run/detail", query: &url.Values{"id": {"1"}}},
		{
			name:  "定时任务最近状态需要登录",
			route: "/admin/v1/task/cron/state",
			query: &url.Values{"page": {"1"}, "per_page": {"5"}},
		},
	}

	for _, tc := range getCases {
		t.Run(tc.name, func(t *testing.T) {
			resp := anonymousGetRequest(tc.route, tc.query)
			assert.Equal(t, http.StatusUnauthorized, resp.Code)
			result := decodeResult(t, resp)
			assert.Equal(t, e.NotLogin, result.Code)
		})
	}

	postCases := []struct {
		name  string
		route string
		body  string
	}{
		{name: "手动触发任务需要登录", route: "/admin/v1/task/trigger", body: `{"task_code":"demo:send"}`},
		{name: "更新任务记录策略需要登录", route: "/admin/v1/task/record-policy", body: `{"task_code":"demo:send","record_success_mode":1,"record_detail_on_manual":1,"record_detail_on_failure":1}`},
		{name: "更新任务运营配置需要登录", route: "/admin/v1/task/operation-config", body: `{"task_code":"demo:send","status":1,"allow_manual":1,"allow_retry":1}`},
		{name: "重试任务需要登录", route: "/admin/v1/task/run/retry", body: `{"run_id":1}`},
		{name: "取消任务需要登录", route: "/admin/v1/task/run/cancel", body: `{"run_id":1}`},
	}
	for _, tc := range postCases {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			resp := anonymousPostRequest(tc.route, &body)
			assert.Equal(t, http.StatusUnauthorized, resp.Code)
			result := decodeResult(t, resp)
			assert.Equal(t, e.NotLogin, result.Code)
		})
	}
}

func TestTaskCenterOperateRouteValidation(t *testing.T) {
	requireMySQL(t)

	triggerBody := `{}`
	triggerResp := postRequest("/admin/v1/task/trigger", &triggerBody)
	assert.Equal(t, http.StatusBadRequest, triggerResp.Code)
	triggerResult := decodeResult(t, triggerResp)
	assert.Equal(t, e.InvalidParameter, triggerResult.Code)

	recordPolicyBody := `{}`
	recordPolicyResp := postRequest("/admin/v1/task/record-policy", &recordPolicyBody)
	assert.Equal(t, http.StatusBadRequest, recordPolicyResp.Code)
	recordPolicyResult := decodeResult(t, recordPolicyResp)
	assert.Equal(t, e.InvalidParameter, recordPolicyResult.Code)

	operationConfigBody := `{}`
	operationConfigResp := postRequest("/admin/v1/task/operation-config", &operationConfigBody)
	assert.Equal(t, http.StatusBadRequest, operationConfigResp.Code)
	operationConfigResult := decodeResult(t, operationConfigResp)
	assert.Equal(t, e.InvalidParameter, operationConfigResult.Code)

	retryBody := `{}`
	retryResp := postRequest("/admin/v1/task/run/retry", &retryBody)
	assert.Equal(t, http.StatusBadRequest, retryResp.Code)
	retryResult := decodeResult(t, retryResp)
	assert.Equal(t, e.InvalidParameter, retryResult.Code)

	cancelBody := `{}`
	cancelResp := postRequest("/admin/v1/task/run/cancel", &cancelBody)
	assert.Equal(t, http.StatusBadRequest, cancelResp.Code)
	cancelResult := decodeResult(t, cancelResp)
	assert.Equal(t, e.InvalidParameter, cancelResult.Code)
}
