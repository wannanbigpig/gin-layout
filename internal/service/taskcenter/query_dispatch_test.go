package taskcenter

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
	"github.com/wannanbigpig/gin-layout/internal/taskoutbox"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func TestTaskRunCancellationEligibility(t *testing.T) {
	const businessTask = "test:query-business-only"
	restore, err := taskkit.RegisterAsyncForTesting(taskkit.AsyncSpec{
		Definition: model.TaskDefinition{Code: businessTask, Queue: "default"},
		Handle:     func(context.Context, []byte) error { return nil },
		Cancel:     taskkit.CancelPolicy{BusinessOnly: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	// 旧库没有投递表，仍能查询原有任务和滚动升级期间的受管任务。
	db := newTaskCenterTestDB(t)
	service := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
	for _, tc := range []struct {
		code, source string
		kind, status uint8
		block        string
	}{
		{"old", "queue:1", model.TaskKindAsync, model.TaskRunStatusPending, ""},
		{"old", "queue:2", model.TaskKindAsync, model.TaskRunStatusRunning, ""},
		{"old", "queue:3", model.TaskKindAsync, model.TaskRunStatusRetrying, ""},
		{"old", "queue:4", model.TaskKindAsync, model.TaskRunStatusCanceling, ""},
		{"old", "queue:5", model.TaskKindAsync, model.TaskRunStatusSuccess, "已完成"},
		{"old", "queue:6", model.TaskKindAsync, model.TaskRunStatusCanceled, "已完成"},
		{"old", "  ", model.TaskKindAsync, model.TaskRunStatusRunning, "source_id"},
		{"cron", "daily", model.TaskKindCron, model.TaskRunStatusPending, "仅异步"},
		{"unregistered", taskkit.NewTaskID(), model.TaskKindAsync, model.TaskRunStatusRunning, "未注册"},
		{businessTask, taskkit.NewTaskID(), model.TaskKindAsync, model.TaskRunStatusRunning, "业务页面"},
		{businessTask, "legacy", model.TaskKindAsync, model.TaskRunStatusRunning, ""},
		{"export:file-list", taskkit.NewTaskID(), model.TaskKindAsync, model.TaskRunStatusPending, ""},
	} {
		run := model.TaskRun{TaskCode: tc.code, SourceID: tc.source, Kind: tc.kind, Status: tc.status}
		if err := db.Create(&run).Error; err != nil {
			t.Fatal(err)
		}
		detail, err := service.TaskRunDetail(run.ID)
		if err != nil {
			t.Fatal(err)
		}
		item := detail.(*resources.TaskRunResources)
		if item.CanCancel != (tc.block == "") || !strings.Contains(item.CancelBlockReason, tc.block) {
			t.Fatalf("%+v: can_cancel=%v reason=%q", tc, item.CanCancel, item.CancelBlockReason)
		}
		data, err := json.Marshal(item)
		if err != nil || !strings.Contains(string(data), `"can_cancel":`) ||
			strings.Contains(string(data), `"cancel_block_reason":`) != (tc.block != "") ||
			strings.Contains(string(data), `"dispatch_status":`) || strings.Contains(string(data), `"cancel_sync_status":`) {
			t.Fatalf("unexpected optional fields: %s, err=%v", data, err)
		}
	}
}

func TestTaskRunListAndDetailAggregateOutboxStatus(t *testing.T) {
	db := newCancellationDB(t)
	service := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db})
	runs := []model.TaskRun{
		{TaskCode: "export:file-list", Kind: model.TaskKindAsync, SourceID: taskkit.NewTaskID(), Status: model.TaskRunStatusCanceled},
		{TaskCode: "export:file-list", Kind: model.TaskKindAsync, SourceID: taskkit.NewTaskID(), Status: model.TaskRunStatusCanceled},
		{TaskCode: "export:file-list", Kind: model.TaskKindAsync, SourceID: taskkit.NewTaskID(), Status: model.TaskRunStatusPending},
		{TaskCode: "export:file-list", Kind: model.TaskKindAsync, SourceID: "legacy", Status: model.TaskRunStatusRunning},
	}
	if err := db.Create(&runs).Error; err != nil {
		t.Fatal(err)
	}
	rows := []model.TaskOutbox{
		{RunID: runs[0].ID, Kind: taskoutbox.Publish, DedupeKey: "a", Status: taskoutbox.Stopped},
		{RunID: runs[0].ID, Kind: taskoutbox.Resolved, DedupeKey: "a-1", Status: taskoutbox.Sent},
		{RunID: runs[0].ID, Kind: taskoutbox.Resolved, DedupeKey: "a-2", Status: taskoutbox.Failed},
		{RunID: runs[0].ID, Kind: taskoutbox.Resolved, DedupeKey: "a-3", Status: taskoutbox.Pending},
		{RunID: runs[1].ID, Kind: taskoutbox.Publish, DedupeKey: "b", Status: taskoutbox.Sent},
		{RunID: runs[1].ID, Kind: taskoutbox.Resolved, DedupeKey: "b-1", Status: taskoutbox.Pending},
		{RunID: runs[1].ID, Kind: taskoutbox.Resolved, DedupeKey: "b-2", Status: taskoutbox.Sent},
		{RunID: runs[2].ID, Kind: taskoutbox.Publish, DedupeKey: "c", Status: taskoutbox.Pending},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	list, err := service.ListTaskRuns(&form.TaskRunList{Paginate: form.Paginate{Page: 1, PerPage: 10}})
	if err != nil || len(list.Data) != len(runs) {
		t.Fatalf("list=%v err=%v", list, err)
	}
	expected := map[uint][2]string{
		runs[0].ID: {"stopped", "failed"},
		runs[1].ID: {"sent", "pending"},
		runs[2].ID: {"pending", ""},
		runs[3].ID: {"", ""},
	}
	for _, record := range list.Data {
		row := record.(*resources.TaskRunListResources)
		if got := [2]string{row.DispatchStatus, row.CancelSyncStatus}; got != expected[row.ID] {
			t.Fatalf("run %d: statuses=%v want=%v", row.ID, got, expected[row.ID])
		}
		detail, err := service.TaskRunDetail(row.ID)
		if err != nil {
			t.Fatal(err)
		}
		item := detail.(*resources.TaskRunResources)
		if row.DispatchStatus != item.DispatchStatus || row.CancelSyncStatus != item.CancelSyncStatus ||
			row.CanCancel != item.CanCancel || row.CancelBlockReason != item.CancelBlockReason {
			t.Fatalf("list/detail mismatch: list=%+v detail=%+v", row, item)
		}
	}
}
