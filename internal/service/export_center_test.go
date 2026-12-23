package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestMyExportRecordsAreOwnerScopedAndHideDiagnostics 个人导出列表和详情按发起人隔离，只展示公开标识和用户可见字段。
func TestMyExportRecordsAreOwnerScopedAndHideDiagnostics(t *testing.T) {
	db := newExportCenterTestDB(t)
	svc := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db})
	first, err := svc.CreateRecord(context.Background(), ExportRecordCreateInput{Scene: model.ExportSceneRequestLog, TaskRunID: 101, TriggerUserID: 9, Queue: "export", Format: model.ExportFormatCSV})
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.CreateRecord(context.Background(), ExportRecordCreateInput{Scene: model.ExportSceneFileList, TaskRunID: 102, TriggerUserID: 10, Queue: "export", Format: model.ExportFormatCSV})
	if err != nil {
		t.Fatal(err)
	}
	if first.PublicID == "" || second.PublicID == "" || first.PublicID == second.PublicID {
		t.Fatalf("public identifiers must be unique: %q %q", first.PublicID, second.PublicID)
	}
	otherUserID := uint(10)
	params := &form.ExportRecordList{Paginate: form.Paginate{Page: 1, PerPage: 10}, TriggerUserID: &otherUserID}
	list, err := svc.MyList(context.Background(), 9, params)
	if err != nil || list.Total != 1 || len(list.Data) != 1 {
		t.Fatalf("owner list mismatch: %#v, %v", list, err)
	}
	encoded, err := json.Marshal(list.Data[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"\"task_run_id\"", "\"trigger_user_id\"", "\"queue\"", "\"error_message\"", "\"file_id\"", "\"id\""} {
		if strings.Contains(string(encoded), field) {
			t.Errorf("user export response exposes %s: %s", field, encoded)
		}
	}
	if !strings.Contains(string(encoded), first.PublicID) {
		t.Fatalf("public id missing: %s", encoded)
	}
	if _, err := svc.MyDetail(context.Background(), 9, second.PublicID); err == nil {
		t.Fatal("cross-user detail must not be returned")
	}
	if detail, err := svc.MyDetail(context.Background(), 9, first.PublicID); err != nil || detail.PublicID != first.PublicID {
		t.Fatalf("own detail mismatch: %#v, %v", detail, err)
	} else if detailJSON, err := json.Marshal(detail); err != nil {
		t.Fatal(err)
	} else if strings.Contains(string(detailJSON), "task_run_id") || strings.Contains(string(detailJSON), "error_message") {
		t.Fatalf("own detail exposed diagnostics: %s", detailJSON)
	}
}

// TestMyExportSummaryCountsAllStatusesForOwner 按发起人分别统计八种导出状态，无导出记录时计数为零。
func TestMyExportSummaryCountsAllStatusesForOwner(t *testing.T) {
	db := newExportCenterTestDB(t)
	svc := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db})
	statuses := []uint8{
		model.TaskRunStatusPending, model.TaskRunStatusRunning, model.TaskRunStatusRetrying,
		model.TaskRunStatusSuccess, model.TaskRunStatusFailed, model.TaskRunStatusCanceled, model.TaskRunStatusTimeout, model.TaskRunStatusInterrupted,
	}
	for index, status := range statuses {
		record, err := svc.CreateRecord(context.Background(), ExportRecordCreateInput{
			Scene: model.ExportSceneRequestLog, TaskRunID: uint(index + 1), TriggerUserID: 9, Queue: "export", Format: model.ExportFormatCSV,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&model.SysExportRecord{}).Where("id = ?", record.ID).Update("status", status).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.CreateRecord(context.Background(), ExportRecordCreateInput{
		Scene: model.ExportSceneFileList, TaskRunID: 100, TriggerUserID: 10, Queue: "export", Format: model.ExportFormatCSV,
	}); err != nil {
		t.Fatal(err)
	}
	summary, err := svc.MySummary(context.Background(), 9)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Total != 8 || summary.Timeout != 1 || summary.Interrupted != 1 || summary.Pending != 1 || summary.Running != 1 || summary.Retrying != 1 || summary.Success != 1 || summary.Failed != 1 || summary.Canceled != 1 {
		t.Fatalf("unexpected owner summary: %#v", summary)
	}
	empty, err := svc.MySummary(context.Background(), 11)
	if err != nil || empty.Total != 0 || empty.Pending != 0 {
		t.Fatalf("unexpected empty summary: %#v, %v", empty, err)
	}
}

// TestMyExportListSortsAcrossPagesAndKeepsOwnerScope 在本人可见记录中排序后再分页，其他用户的记录不影响结果。
func TestMyExportListSortsAcrossPagesAndKeepsOwnerScope(t *testing.T) {
	db := newExportCenterTestDB(t)
	svc := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db})
	ctx := context.Background()
	base := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	type entry struct {
		id       string
		created  time.Time
		finished *time.Time
		size     uint64
		owner    uint
	}
	finishedA, finishedC := base.Add(72*time.Hour), base.Add(48*time.Hour)
	entries := []entry{
		{id: "a", created: base, finished: &finishedA, size: 100, owner: 9},
		{id: "b", created: base.Add(24 * time.Hour), owner: 9},
		{id: "c", created: base.Add(48 * time.Hour), finished: &finishedC, size: 200, owner: 9},
		{id: "other", created: base.Add(96 * time.Hour), size: 999, owner: 10},
	}
	publicIDs := make(map[string]string, len(entries))
	for index, item := range entries {
		record, err := svc.CreateRecord(ctx, ExportRecordCreateInput{
			Scene: model.ExportSceneRequestLog, TaskRunID: uint(index + 1), TriggerUserID: item.owner, Queue: "export", Format: model.ExportFormatCSV,
		})
		if err != nil {
			t.Fatal(err)
		}
		publicIDs[item.id] = record.PublicID
		fileName := item.id + ".csv"
		if item.id == "b" {
			fileName = ""
		}
		if err := db.Model(&model.SysExportRecord{}).Where("id = ?", record.ID).Updates(map[string]any{
			"created_at": item.created, "finished_at": item.finished, "file_size": item.size, "file_name": fileName,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	checks := []struct {
		name              string
		sortBy, sortOrder uint8
		page              int
		want              []string
	}{
		{name: "default", page: 1, want: []string{"c", "b"}},
		{name: "created ascending", sortBy: form.ExportSortCreatedAt, sortOrder: query_builder.SortAscending, page: 1, want: []string{"a", "b"}},
		{name: "finished ascending keeps empty last", sortBy: form.ExportSortFinishedAt, sortOrder: query_builder.SortAscending, page: 1, want: []string{"c", "a"}},
		{name: "finished descending", sortBy: form.ExportSortFinishedAt, sortOrder: query_builder.SortDescending, page: 1, want: []string{"a", "c"}},
		{name: "size ascending keeps missing file last", sortBy: form.ExportSortFileSize, sortOrder: query_builder.SortAscending, page: 1, want: []string{"a", "c"}},
		{name: "size descending", sortBy: form.ExportSortFileSize, sortOrder: query_builder.SortDescending, page: 1, want: []string{"c", "a"}},
		{name: "size second page", sortBy: form.ExportSortFileSize, sortOrder: query_builder.SortAscending, page: 2, want: []string{"b"}},
		{name: "unsupported field falls back", sortBy: 99, sortOrder: query_builder.SortAscending, page: 1, want: []string{"a", "b"}},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			list, err := svc.MyList(ctx, 9, &form.ExportRecordList{
				Paginate: form.Paginate{Page: check.page, PerPage: 2}, SortBy: check.sortBy, SortOrder: check.sortOrder,
			})
			if err != nil {
				t.Fatal(err)
			}
			if list.Total != 3 || len(list.Data) != len(check.want) {
				t.Fatalf("total=%d rows=%d want=%d", list.Total, len(list.Data), len(check.want))
			}
			for i, name := range check.want {
				item := list.Data[i].(*resources.MyExportRecordResources)
				if item.PublicID != publicIDs[name] {
					t.Fatalf("row %d id=%s want=%s", i, item.PublicID, publicIDs[name])
				}
			}
		})
	}
}

// TestExportCenterServiceCreateListDetailAndSuccess 从创建、执行到成功完成，导出列表与详情反映进度、文件信息和下载状态。
func TestExportCenterServiceCreateListDetailAndSuccess(t *testing.T) {
	db := newExportCenterTestDB(t)
	svc := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db})

	record, err := svc.CreateRecord(context.Background(), ExportRecordCreateInput{
		Scene:         model.ExportSceneRequestLog,
		TaskRunID:     101,
		TriggerUserID: 9,
		Queue:         "export",
		Format:        model.ExportFormatCSV,
	})
	if err != nil {
		t.Fatalf("create record failed: %v", err)
	}
	if record.Status != model.TaskRunStatusPending || record.Progress != exportProgressPending {
		t.Fatalf("unexpected initial record: %#v", record)
	}

	if err := svc.MarkRunningWithTotal(context.Background(), 101, 4, ""); err != nil {
		t.Fatalf("mark running failed: %v", err)
	}
	if err := svc.UpdateProgress(context.Background(), 101, 2, 4, ""); err != nil {
		t.Fatalf("update progress failed: %v", err)
	}

	file := &model.UploadFiles{
		DisplayName: "request_logs_20260518.csv",
		UUID:        "file-uuid",
		Size:        2048,
	}
	file.ID = 7
	if err := svc.MarkSuccess(context.Background(), 101, ExportRecordSuccessInput{File: file}); err != nil {
		t.Fatalf("mark success failed: %v", err)
	}
	completed, err := svc.CompletedRecordForTaskRun(context.Background(), 101)
	if err != nil {
		t.Fatalf("query completed record failed: %v", err)
	}
	if completed == nil || completed.FileID != file.ID || completed.FileUUID != file.UUID {
		t.Fatalf("completed record should be reusable for redelivery: %#v", completed)
	}
	missing, err := svc.CompletedRecordForTaskRun(context.Background(), 999)
	if err != nil || missing != nil {
		t.Fatalf("missing completed record mismatch: record=%#v err=%v", missing, err)
	}

	// 验证无属主调用 listInternal 会被安全拦截
	if _, err := svc.listInternal(&form.ExportRecordList{
		Paginate: form.Paginate{Page: 1, PerPage: 10},
	}); err == nil {
		t.Fatal("expected error when listing export records without owner trigger_user_id, got nil")
	}
	internal, err := svc.listInternal(&form.ExportRecordList{
		Paginate:      form.Paginate{Page: 1, PerPage: 10},
		TriggerUserID: &record.TriggerUserID,
		Status:        model.TaskRunStatusSuccess,
	})
	if err != nil || internal.Total != 1 || len(internal.Data) != 1 {
		t.Fatalf("unexpected internal export list: %+v, err=%v", internal, err)
	}

	list, err := svc.MyList(context.Background(), record.TriggerUserID, &form.ExportRecordList{
		Paginate: form.Paginate{Page: 1, PerPage: 10},
		Scene:    model.ExportSceneRequestLog,
		Status:   model.TaskRunStatusSuccess,
	})
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if list.Total != 1 || len(list.Data) != 1 {
		t.Fatalf("unexpected list result: %#v", list)
	}

	detailAny, err := svc.Detail(record.ID)
	if err != nil {
		t.Fatalf("detail failed: %v", err)
	}
	detail, ok := detailAny.(*resources.ExportRecordResources)
	if !ok {
		t.Fatalf("unexpected detail type: %T", detailAny)
	}
	if detail.FileID != 7 || detail.FileUUID != "file-uuid" || detail.FileSize != 2048 {
		t.Fatalf("unexpected detail payload: %#v", detail)
	}
	if detail.Status != model.TaskRunStatusSuccess || detail.Progress != exportProgressDone {
		t.Fatalf("unexpected detail status: %#v", detail)
	}
	if detail.TotalCount != 4 || detail.ProcessedCount != 4 {
		t.Fatalf("unexpected progress counts: %#v", detail)
	}
	if detail.ExportName != "请求日志" || detail.SceneName != "请求日志" {
		t.Fatalf("unexpected export naming: %#v", detail)
	}
	if detail.TaskCode != exportTaskCodeRequestLog {
		t.Fatalf("unexpected task code: got=%s want=%s", detail.TaskCode, exportTaskCodeRequestLog)
	}
	if detail.StatusName != "导出成功" || detail.Stage != model.ExportStageDownloadReady || detail.StageName != "可下载" {
		t.Fatalf("unexpected status semantics: %#v", detail)
	}
	if !detail.HasFile || !detail.DownloadReady {
		t.Fatalf("expected file to be downloadable: %#v", detail)
	}
	if detail.DownloadURL == "" || detail.FileURL != detail.DownloadURL {
		t.Fatalf("unexpected download fields: %#v", detail)
	}
	if detail.FailReason != "" {
		t.Fatalf("expected empty fail reason on success: %#v", detail)
	}
}

// TestExportCenterDetailPreservesDatabaseFailure 查询导出详情遇到数据库故障时向上返回技术错误。
func TestExportCenterDetailPreservesDatabaseFailure(t *testing.T) {
	db := newExportCenterTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db}).Detail(1)
	if err == nil {
		t.Fatal("expected database error")
	}
	var businessErr *e.BusinessError
	if errors.As(err, &businessErr) && businessErr.GetCode() == e.NotFound {
		t.Fatalf("database failure must not be reported as NotFound: %v", err)
	}
}

// TestExportCenterServiceMarkFailed 导出失败后记录原因和结束时间，详情反映失败进度并关闭下载。
func TestExportCenterServiceMarkFailed(t *testing.T) {
	db := newExportCenterTestDB(t)
	svc := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db})

	if _, err := svc.CreateRecord(context.Background(), ExportRecordCreateInput{
		Scene:         model.ExportSceneRequestLog,
		TaskRunID:     202,
		TriggerUserID: 8,
		Queue:         "export",
		Format:        model.ExportFormatCSV,
	}); err != nil {
		t.Fatalf("create record failed: %v", err)
	}

	if err := svc.MarkFailed(context.Background(), 202, model.TaskRunStatusFailed, errors.New("publish failed")); err != nil {
		t.Fatalf("mark failed failed: %v", err)
	}

	var stored model.SysExportRecord
	if err := db.Where("task_run_id = ?", 202).First(&stored).Error; err != nil {
		t.Fatalf("query stored record failed: %v", err)
	}
	if stored.Status != model.TaskRunStatusFailed || stored.ErrorMessage != "publish failed" {
		t.Fatalf("unexpected failed record: %#v", stored)
	}
	if stored.FinishedAt == nil || stored.FinishedAt.IsZero() {
		t.Fatalf("expected finished_at to be set: %#v", stored)
	}

	detailAny, err := svc.Detail(stored.ID)
	if err != nil {
		t.Fatalf("detail failed: %v", err)
	}
	detail, ok := detailAny.(*resources.ExportRecordResources)
	if !ok {
		t.Fatalf("unexpected detail type: %T", detailAny)
	}
	if detail.StatusName != "导出失败" || detail.Stage != model.ExportStageFailed || detail.StageName != "失败" {
		t.Fatalf("unexpected failed semantics: %#v", detail)
	}
	if detail.FailReason != "publish failed" || detail.ErrorMessage != "publish failed" {
		t.Fatalf("unexpected fail reason fields: %#v", detail)
	}
	if detail.Progress != exportProgressPending || detail.TotalCount != 0 || detail.ProcessedCount != 0 {
		t.Fatalf("unexpected failed progress fields: %#v", detail)
	}
	if detail.HasFile || detail.DownloadReady || detail.DownloadURL != "" || detail.FileURL != "" {
		t.Fatalf("failed record should not expose download fields: %#v", detail)
	}
}

// TestExportCenterServiceExpiredFileIsNotDownloadable 成功导出的文件过期后，详情关闭下载并隐藏个人下载标识。
func TestExportCenterServiceExpiredFileIsNotDownloadable(t *testing.T) {
	db := newExportCenterTestDB(t)
	svc := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db})

	if _, err := svc.CreateRecord(context.Background(), ExportRecordCreateInput{
		Scene: model.ExportSceneRequestLog, TaskRunID: 210, Queue: "export", Format: model.ExportFormatCSV,
	}); err != nil {
		t.Fatalf("create record failed: %v", err)
	}
	file := &model.UploadFiles{UUID: "expired-file", Size: 128, ExpiresAt: utils.FormatDate{Time: time.Now().Add(-time.Minute)}}
	file.ID = 30
	if err := svc.MarkSuccess(context.Background(), 210, ExportRecordSuccessInput{File: file, FileName: "expired.csv"}); err != nil {
		t.Fatalf("mark success failed: %v", err)
	}

	detailAny, err := svc.Detail(1)
	if err != nil {
		t.Fatalf("detail failed: %v", err)
	}
	detail := detailAny.(*resources.ExportRecordResources)
	if !detail.FileExpired || detail.DownloadReady || detail.DownloadURL != "" {
		t.Fatalf("expired file must not be downloadable: %#v", detail)
	}
	if detail.Stage != model.ExportStageExpired || detail.StageName != "已过期" || detail.FileExpiresAt == nil {
		t.Fatalf("unexpected expired file semantics: %#v", detail)
	}
	personal := resources.NewMyExportRecordResource(&model.SysExportRecord{
		Status:        detail.Status,
		FileUUID:      detail.FileUUID,
		FileExpiresAt: *detail.FileExpiresAt,
	})
	if personal.FileUUID != "" || personal.DownloadReady {
		t.Fatalf("expired personal export must not expose a download identifier: %#v", personal)
	}
}

// TestExportCenterServiceCommitSuccessOnlyFirstFileWins 多次提交导出结果时，仅第一次提交的文件成为最终产物。
func TestExportCenterServiceCommitSuccessOnlyFirstFileWins(t *testing.T) {
	db := newExportCenterTestDB(t)
	svc := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db})

	if _, err := svc.CreateRecord(context.Background(), ExportRecordCreateInput{
		Scene:     model.ExportSceneRequestLog,
		TaskRunID: 211,
		Queue:     "export",
		Format:    model.ExportFormatCSV,
	}); err != nil {
		t.Fatalf("create record failed: %v", err)
	}
	first := &model.UploadFiles{UUID: "winner", Size: 128}
	first.ID = 31
	second := &model.UploadFiles{UUID: "loser", Size: 256}
	second.ID = 32

	winner, committed, err := svc.CommitSuccess(context.Background(), 211, ExportRecordSuccessInput{File: first, FileName: "first.csv"})
	if err != nil || !committed {
		t.Fatalf("first commit failed: committed=%v record=%#v err=%v", committed, winner, err)
	}
	winner, committed, err = svc.CommitSuccess(context.Background(), 211, ExportRecordSuccessInput{File: second, FileName: "second.csv"})
	if err != nil || committed {
		t.Fatalf("second commit should reuse winner: committed=%v record=%#v err=%v", committed, winner, err)
	}
	if winner == nil || winner.FileID != first.ID || winner.FileUUID != first.UUID || winner.FileName != "first.csv" {
		t.Fatalf("unexpected winning export record: %#v", winner)
	}
}

// TestExportCenterServiceClaimExecutionPreventsConcurrentOwners 同一导出任务只允许一个执行者占用，重试可按任务状态重新认领。
func TestExportCenterServiceClaimExecutionPreventsConcurrentOwners(t *testing.T) {
	db := newExportCenterTestDB(t)
	svc := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db})

	if _, err := svc.CreateRecord(context.Background(), ExportRecordCreateInput{
		Scene:     model.ExportSceneRequestLog,
		TaskRunID: 213,
		Queue:     "export",
		Format:    model.ExportFormatCSV,
	}); err != nil {
		t.Fatalf("create record failed: %v", err)
	}
	claimedRecord, claimed, err := svc.ClaimExecution(context.Background(), 213, "task-a")
	if err != nil || !claimed || claimedRecord == nil || claimedRecord.Status != model.TaskRunStatusRunning {
		t.Fatalf("first claim failed: claimed=%v record=%#v err=%v", claimed, claimedRecord, err)
	}
	claimedRecord, claimed, err = svc.ClaimExecution(context.Background(), 213, "task-b")
	if err != nil || claimed || claimedRecord == nil || claimedRecord.Status != model.TaskRunStatusRunning {
		t.Fatalf("concurrent claim should observe active owner: claimed=%v record=%#v err=%v", claimed, claimedRecord, err)
	}
	_, claimed, err = svc.ClaimExecution(context.Background(), 213, "task-a")
	if err != nil || !claimed {
		t.Fatalf("Asynq retry should take over running state: claimed=%v err=%v", claimed, err)
	}
	if err := svc.MarkRetrying(context.Background(), 213, errors.New("temporary failure")); err != nil {
		t.Fatalf("release for retry failed: %v", err)
	}
	_, claimed, err = svc.ClaimExecution(context.Background(), 213, "task-b")
	if err != nil || !claimed {
		t.Fatalf("pending retry should be claimable: claimed=%v err=%v", claimed, err)
	}
}

// TestExportCenterServiceLateFailureAndProgressDoNotDowngradeSuccess 导出成功后，迟到的失败通知与进度更新不能覆盖已完成的结果。
func TestExportCenterServiceLateFailureAndProgressDoNotDowngradeSuccess(t *testing.T) {
	db := newExportCenterTestDB(t)
	svc := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db})

	if _, err := svc.CreateRecord(context.Background(), ExportRecordCreateInput{
		Scene:     model.ExportSceneRequestLog,
		TaskRunID: 212,
		Queue:     "export",
		Format:    model.ExportFormatCSV,
	}); err != nil {
		t.Fatalf("create record failed: %v", err)
	}
	file := &model.UploadFiles{UUID: "winner", Size: 128}
	file.ID = 41
	if _, committed, err := svc.CommitSuccess(context.Background(), 212, ExportRecordSuccessInput{File: file, FileName: "winner.csv"}); err != nil || !committed {
		t.Fatalf("commit success failed: committed=%v err=%v", committed, err)
	}
	if err := svc.MarkFailed(context.Background(), 212, model.TaskRunStatusFailed, errors.New("late worker failure")); err != nil {
		t.Fatalf("late failure should be ignored: %v", err)
	}
	if err := svc.UpdateProgress(context.Background(), 212, 1, 10, ""); !errors.Is(err, ErrExportRecordFinalized) {
		t.Fatalf("late progress should stop with finalized error, got %v", err)
	}

	var stored model.SysExportRecord
	if err := db.Where("task_run_id = ?", 212).First(&stored).Error; err != nil {
		t.Fatalf("query stored record failed: %v", err)
	}
	if stored.Status != model.TaskRunStatusSuccess || stored.Progress != exportProgressDone || stored.FileID != file.ID {
		t.Fatalf("completed export was downgraded: %#v", stored)
	}
}

// TestExportCenterServiceCreateRecordForTaskAndCancel 请求日志导出任务可创建导出记录，取消后保存取消状态及原因。
func TestExportCenterServiceCreateRecordForTaskAndCancel(t *testing.T) {
	db := newExportCenterTestDB(t)
	svc := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db})

	record, matched, err := svc.CreateRecordForTask(context.Background(), ExportTaskBootstrapInput{
		TaskCode:      "export:request-log",
		TaskRunID:     303,
		TriggerUserID: 6,
		Queue:         "export",
	})
	if err != nil {
		t.Fatalf("create record for task failed: %v", err)
	}
	if !matched || record == nil {
		t.Fatalf("expected request-log task to create export record")
	}

	if err := svc.MarkCanceledIfExists(context.Background(), 303, "manual cancel"); err != nil {
		t.Fatalf("mark canceled failed: %v", err)
	}

	var stored model.SysExportRecord
	if err := db.Where("task_run_id = ?", 303).First(&stored).Error; err != nil {
		t.Fatalf("query canceled record failed: %v", err)
	}
	if stored.Status != model.TaskRunStatusCanceled || stored.ErrorMessage != "manual cancel" {
		t.Fatalf("unexpected canceled record: %#v", stored)
	}
}

// TestResolveExportSceneFileList 文件列表导出任务映射到文件资源场景和 CSV 格式。
func TestResolveExportSceneFileList(t *testing.T) {
	scene, format, ok := resolveExportScene("export:file-list")
	if !ok {
		t.Fatalf("expected export:file-list task code to resolve")
	}
	if scene != model.ExportSceneFileList {
		t.Fatalf("unexpected scene: got=%d want=%d", scene, model.ExportSceneFileList)
	}
	if format != model.ExportFormatCSV {
		t.Fatalf("unexpected format: got=%d want=%d", format, model.ExportFormatCSV)
	}
}

// TestResolveExportSceneNameMap 核对请求日志、文件资源以及未知导出场景的展示名称。
func TestResolveExportSceneNameMap(t *testing.T) {
	cases := map[uint8]string{
		model.ExportSceneRequestLog: "请求日志",
		model.ExportSceneFileList:   "文件资源",
		0:                           "",
		255:                         "",
	}
	for scene, expected := range cases {
		if got := resolveExportSceneName(scene); got != expected {
			t.Fatalf("scene=%q expected name=%q got=%q", scene, expected, got)
		}
	}
}

// TestExportCenterServiceListExposesQueuedStageAndTaskCode 个人列表展示排队阶段、公开标识和零进度，内部资源保留任务代码。
func TestExportCenterServiceListExposesQueuedStageAndTaskCode(t *testing.T) {
	db := newExportCenterTestDB(t)
	svc := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db})

	record, err := svc.CreateRecord(context.Background(), ExportRecordCreateInput{
		Scene:         model.ExportSceneFileList,
		TaskRunID:     404,
		TriggerUserID: 3,
		Queue:         "export",
		Format:        model.ExportFormatCSV,
	})
	if err != nil {
		t.Fatalf("create record failed: %v", err)
	}

	userID := uint(3)
	list, err := svc.MyList(context.Background(), userID, &form.ExportRecordList{
		Paginate: form.Paginate{Page: 1, PerPage: 10},
		Scene:    model.ExportSceneFileList,
	})
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if list.Total != 1 || len(list.Data) != 1 {
		t.Fatalf("unexpected list result: %#v", list)
	}

	item, ok := list.Data[0].(*resources.MyExportRecordResources)
	if !ok {
		t.Fatalf("unexpected list item type: %T", list.Data[0])
	}
	if item.PublicID == "" || item.PublicID != record.PublicID {
		t.Fatalf("queued list must expose the stable public identifier: %#v", item)
	}
	if item.ExportName != "文件资源" || item.Scene != model.ExportSceneFileList {
		t.Fatalf("unexpected export naming: %#v", item)
	}
	if item.Status != model.TaskRunStatusPending {
		t.Fatalf("unexpected queued status: %#v", item)
	}
	if item.Stage != model.ExportStageQueued {
		t.Fatalf("unexpected queued stage: %#v", item)
	}
	if item.TotalCount != 0 || item.ProcessedCount != 0 {
		t.Fatalf("expected queued counts to be zero: %#v", item)
	}
	if item.DownloadReady || item.FileUUID != "" || item.FileName != "" {
		t.Fatalf("queued record should not expose download fields: %#v", item)
	}
	encoded, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(encoded, &payload); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"id", "task_code", "task_run_id", "trigger_user_id", "queue", "error_message", "file_id", "download_url", "file_url"} {
		if _, exposed := payload[field]; exposed {
			t.Errorf("personal queued record exposes internal field %s: %s", field, encoded)
		}
	}
	// 内部任务标识与完整展示文案仍由内部资源保留，不属于个人列表契约。
	internal := resources.NewExportRecordTransformer().ToStruct(record)
	if internal.TaskCode != exportTaskCodeFileList || internal.SceneName != "文件资源" {
		t.Fatalf("unexpected internal task metadata: %#v", internal)
	}
	if internal.StatusName != "等待执行" || internal.StageName != "排队中" {
		t.Fatalf("unexpected internal queued semantics: %#v", internal)
	}
	if internal.HasFile || internal.DownloadReady || internal.DownloadURL != "" || internal.FileURL != "" {
		t.Fatalf("internal queued record should not be downloadable: %#v", internal)
	}
}

// TestExportCenterServiceReassignTaskRunKeepsSameRecord 导出重试关联新的任务运行 ID，复用原导出记录并重置执行状态。
func TestExportCenterServiceReassignTaskRunKeepsSameRecord(t *testing.T) {
	db := newExportCenterTestDB(t)
	svc := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: db})

	record, err := svc.CreateRecord(context.Background(), ExportRecordCreateInput{
		Scene:         model.ExportSceneRequestLog,
		TaskRunID:     101,
		TriggerUserID: 9,
		Queue:         "export",
		Format:        model.ExportFormatCSV,
	})
	if err != nil {
		t.Fatalf("create record failed: %v", err)
	}
	// 模拟首次 run 失败，写入失败态。
	if err := svc.MarkRunningWithTotal(context.Background(), 101, 4, ""); err != nil {
		t.Fatalf("mark running: %v", err)
	}
	if err := svc.UpdateProgress(context.Background(), 101, 2, 4, ""); err != nil {
		t.Fatalf("update progress: %v", err)
	}
	if err := svc.MarkFailed(context.Background(), 101, model.TaskRunStatusFailed, errors.New("boom")); err != nil {
		t.Fatalf("mark failed: %v", err)
	}

	reassigned, err := svc.ReassignTaskRun(context.Background(), 101, 202, "export-retry")
	if err != nil {
		t.Fatalf("reassign retry record failed: %v", err)
	}
	if !reassigned {
		t.Fatal("expected retry export task to reassign existing export record")
	}

	var oldCount int64
	if err := db.Model(&model.SysExportRecord{}).Where("task_run_id = ?", 101).Count(&oldCount).Error; err != nil {
		t.Fatalf("query old task failed: %v", err)
	}
	if oldCount != 0 {
		t.Fatalf("expected old task_run_id 101 to have no export record after reassign, got %d", oldCount)
	}

	var rows []model.SysExportRecord
	if err := db.Where("task_run_id = ?", 202).Find(&rows).Error; err != nil {
		t.Fatalf("query reassigned task failed: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected one record on new task_run_id 202, got %#v", rows)
	}
	item := &rows[0]
	if item.ID != record.ID {
		t.Fatalf("expected retry to keep same record id %d, got %d", record.ID, item.ID)
	}
	if item.TaskRunID != 202 {
		t.Fatalf("expected task_run_id=202, got %d", item.TaskRunID)
	}
	if item.Status != model.TaskRunStatusPending || item.Progress != exportProgressPending {
		t.Fatalf("expected status reset to pending, got %#v", item)
	}
	if item.TotalCount != 0 || item.ProcessedCount != 0 {
		t.Fatalf("expected counts reset to zero, got %#v", item)
	}
	if item.Queue != "export-retry" {
		t.Fatalf("expected queue updated to export-retry, got %s", item.Queue)
	}
	if item.PublicID != record.PublicID || item.ErrorMessage != "" || item.StartedAt != nil || item.FinishedAt != nil {
		t.Fatalf("retry should retain public identity and reset prior attempt diagnostics: %#v", item)
	}
	listNew, err := svc.MyList(context.Background(), record.TriggerUserID, &form.ExportRecordList{
		Paginate: form.Paginate{Page: 1, PerPage: 10},
		PublicID: record.PublicID,
	})
	if err != nil {
		t.Fatalf("list retried public record failed: %v", err)
	}
	if listNew.Total != 1 || len(listNew.Data) != 1 {
		t.Fatalf("expected one stable public record, got %#v", listNew)
	}
	personal, ok := listNew.Data[0].(*resources.MyExportRecordResources)
	if !ok {
		t.Fatalf("unexpected personal list item type: %T", listNew.Data[0])
	}
	if personal.PublicID != record.PublicID || personal.Status != model.TaskRunStatusPending || personal.Stage != model.ExportStageQueued || personal.Progress != exportProgressPending || personal.TotalCount != 0 || personal.ProcessedCount != 0 {
		t.Fatalf("unexpected personal retry state: %#v", personal)
	}
}

func newExportCenterTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	statements := []string{
		`CREATE TABLE sys_export_records (
			id integer primary key autoincrement,
			public_id text unique,
			scene integer,
			task_run_id integer,
			trigger_user_id integer,
			status integer,
			queue text,
			execution_token text,
			progress integer,
			total_count integer,
			processed_count integer,
			file_id integer,
			file_uuid text,
			file_name text,
			file_size integer,
			file_expires_at datetime,
			format integer,
			error_message text,
			started_at datetime,
			finished_at datetime,
			created_at datetime,
			updated_at datetime
		)`,
	}
	for _, statement := range statements {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("create export center test table failed: %v", err)
		}
	}
	return db
}

// TestExportCenterDatabaseFailureDoesNotPoisonAnotherDatabase 一个数据库缺少导出表时返回错误，切换到表结构完整的数据库后仍能创建记录。
func TestExportCenterDatabaseFailureDoesNotPoisonAnotherDatabase(t *testing.T) {
	broken := newExportCenterTestDB(t)
	if err := broken.Migrator().DropTable(&model.SysExportRecord{}); err != nil {
		t.Fatal(err)
	}
	input := ExportRecordCreateInput{
		Scene:         model.ExportSceneRequestLog,
		TaskRunID:     99,
		TriggerUserID: 1,
		Format:        model.ExportFormatCSV,
	}
	if _, err := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: broken}).CreateRecord(context.Background(), input); err == nil {
		t.Fatal("missing export table must return a database error")
	}
	healthy := newExportCenterTestDB(t)
	if _, err := NewExportCenterServiceWithDeps(ExportCenterServiceDeps{DB: healthy}).CreateRecord(context.Background(), input); err != nil {
		t.Fatalf("a failed database must not poison a later database: %v", err)
	}
}
