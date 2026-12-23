package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/todo"
)

func TestPersonalTodoWriteFlowWithConfiguredMySQL(t *testing.T) {
	requireWritableDB(t)

	db, err := model.GetDB()
	if err != nil {
		t.Fatalf("获取数据库连接失败: %v", err)
	}
	sourceKey := uniqueCompactTestName("todo")
	defer func() {
		if err := db.Unscoped().Where("assignee_id = ? AND source_type = ? AND source_key = ?", 1, model.TodoSourceManual, sourceKey).
			Delete(&model.UserTodo{}).Error; err != nil {
			t.Errorf("清理个人待办测试数据失败: %v", err)
		}
	}()

	dueAt := time.Now().Add(24 * time.Hour).Format(time.DateTime)
	createPayload := mustJSONBody(t, map[string]any{
		"source_key": sourceKey,
		"title":      "接口测试待办",
		"priority":   model.TodoPriorityHigh,
		"due_at":     dueAt,
	})
	createResp := postRequest("/admin/v1/todo/create", &createPayload)
	assert.Equal(t, http.StatusOK, createResp.Code)
	assert.Equal(t, e.SUCCESS, decodeResult(t, createResp).Code)

	item := model.NewUserTodo()
	if err := db.Where("assignee_id = ? AND source_type = ? AND source_key = ?", 1, model.TodoSourceManual, sourceKey).
		First(item).Error; err != nil {
		t.Fatalf("查询已创建个人待办失败: %v", err)
	}
	assert.Equal(t, uint(1), item.CreatorID)

	listResp := getRequest("/admin/v1/todo/list", &url.Values{
		"keyword":  {"接口测试待办"},
		"priority": {strconv.Itoa(int(model.TodoPriorityHigh))},
		"page":     {"1"},
		"per_page": {"20"},
	})
	assert.Equal(t, http.StatusOK, listResp.Code)
	assert.Equal(t, e.SUCCESS, decodeResult(t, listResp).Code)

	updatedTitle := "接口测试待办-已更新"
	updatePayload := mustJSONBody(t, map[string]any{"id": item.ID, "title": updatedTitle})
	updateResp := postRequest("/admin/v1/todo/update", &updatePayload)
	assert.Equal(t, http.StatusOK, updateResp.Code)
	assert.Equal(t, e.SUCCESS, decodeResult(t, updateResp).Code)

	// 部分更新省略截止时间时保留原值，表单显式提交空串才清除。
	require.NoError(t, db.First(item, item.ID).Error)
	require.NotNil(t, item.DueAt)
	assert.Equal(t, dueAt, item.DueAt.String())
	clearPayload := mustJSONBody(t, map[string]any{"id": item.ID, "due_at": ""})
	clearResp := postRequest("/admin/v1/todo/update", &clearPayload)
	require.Equal(t, e.SUCCESS, decodeResult(t, clearResp).Code)
	var cleared model.UserTodo
	require.NoError(t, db.First(&cleared, item.ID).Error)
	assert.Nil(t, cleared.DueAt)

	statusPayload := mustJSONBody(t, map[string]any{"id": item.ID, "status": model.TodoStatusCompleted})
	statusResp := postRequest("/admin/v1/todo/status", &statusPayload)
	assert.Equal(t, http.StatusOK, statusResp.Code)
	assert.Equal(t, e.SUCCESS, decodeResult(t, statusResp).Code)

	if err := db.First(item, item.ID).Error; err != nil {
		t.Fatalf("查询已更新个人待办失败: %v", err)
	}
	assert.Equal(t, updatedTitle, item.Title)
	assert.Equal(t, model.TodoStatusCompleted, item.Status)
	assert.NotNil(t, item.CompletedAt)

	summaryResp := getRequest("/admin/v1/todo/summary", nil)
	assert.Equal(t, http.StatusOK, summaryResp.Code)
	assert.Equal(t, e.SUCCESS, decodeResult(t, summaryResp).Code)

	deletePayload := mustJSONBody(t, map[string]any{"id": item.ID})
	deleteResp := postRequest("/admin/v1/todo/delete", &deletePayload)
	assert.Equal(t, http.StatusOK, deleteResp.Code)
	assert.Equal(t, e.SUCCESS, decodeResult(t, deleteResp).Code)

	var activeCount int64
	if err := db.Model(&model.UserTodo{}).Where("id = ?", item.ID).Count(&activeCount).Error; err != nil {
		t.Fatalf("验证个人待办删除状态失败: %v", err)
	}
	assert.Zero(t, activeCount)
}

func TestTodoDeleteChecksExactSourceAndSerializes(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	manual := model.UserTodo{AssigneeID: 1, SourceType: model.TodoSourceManual, SourceKey: uniqueCompactTestName("todo-manual"), Title: "允许删除"}
	legacy := model.UserTodo{AssigneeID: 1, SourceType: "MANUAL", SourceKey: uniqueCompactTestName("todo-legacy"), Title: "不允许删除"}
	require.NoError(t, db.Create(&manual).Error)
	require.NoError(t, db.Create(&legacy).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Unscoped().Delete(&model.UserTodo{}, []uint{manual.ID, legacy.ID}).Error)
	})
	legacyPayload := mustJSONBody(t, map[string]any{"id": legacy.ID})
	require.Equal(t, e.InvalidParameter, decodeResult(t, postRequest("/admin/v1/todo/delete", &legacyPayload)).Code)
	require.NoError(t, db.First(&legacy, legacy.ID).Error)

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	first := db.WithContext(ctx).Begin()
	require.NoError(t, first.Error)
	defer first.Rollback()
	require.NoError(t, todo.NewServiceWithDB(first).DeleteManual(ctx, 1, manual.ID))

	checked := make(chan struct{}, 1)
	const callback = "test:observe_todo_delete"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "user_todos" {
			select {
			case checked <- struct{}{}:
			default:
			}
		}
	}))
	t.Cleanup(func() { assert.NoError(t, db.Callback().Update().Remove(callback)) })
	done := make(chan error, 1)
	go func() { done <- todo.NewServiceWithDB(db).DeleteManual(ctx, 1, manual.ID) }()
	select {
	case <-checked:
	case <-ctx.Done():
		t.Fatal("并发请求未进入待办删除")
	}
	select {
	case err := <-done:
		t.Fatalf("首次删除尚未提交时，并发请求已返回: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	require.NoError(t, first.Commit().Error)
	select {
	case err := <-done:
		var businessErr *e.BusinessError
		require.ErrorAs(t, err, &businessErr)
		require.Equal(t, e.NotFound, businessErr.GetCode())
	case <-ctx.Done():
		t.Fatal("首次删除提交后，并发请求未返回")
	}
	require.ErrorIs(t, db.First(&manual, manual.ID).Error, gorm.ErrRecordNotFound)
}

func TestTodoReminderPreferenceFlowWithConfiguredMySQL(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatalf("获取数据库连接失败: %v", err)
	}
	cleanup := func() {
		if err := db.Where("user_id = ? AND scene = ?", 1, model.NotificationSceneTodoDue).
			Delete(&model.NotificationPreference{}).Error; err != nil {
			t.Errorf("清理待办提醒偏好失败: %v", err)
		}
	}
	cleanup()
	defer cleanup()

	getResp := getRequest("/admin/v1/todo/reminder-preference", nil)
	assert.Equal(t, http.StatusOK, getResp.Code)
	assert.Equal(t, e.SUCCESS, decodeResult(t, getResp).Code)

	payload := mustJSONBody(t, map[string]any{"in_app_enabled": false, "sms_enabled": false, "lead_minutes": 10080})
	updateResp := postRequest("/admin/v1/todo/reminder-preference", &payload)
	assert.Equal(t, http.StatusOK, updateResp.Code)
	assert.Equal(t, e.SUCCESS, decodeResult(t, updateResp).Code)

	var preference model.NotificationPreference
	if err := db.Where("user_id = ? AND scene = ?", 1, model.NotificationSceneTodoDue).First(&preference).Error; err != nil {
		t.Fatalf("回读待办提醒偏好失败: %v", err)
	}
	assert.Equal(t, uint8(0), preference.InAppEnabled)
	assert.Equal(t, uint8(0), preference.SMSEnabled)
	assert.Equal(t, uint16(10080), preference.LeadMinutes)
}

func TestTodoGroupFlowWithConfiguredMySQL(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatalf("获取数据库连接失败: %v", err)
	}
	name := uniqueCompactTestName("todo-group")
	sourceKey := uniqueCompactTestName("todo-group-item")
	defer func() {
		_ = db.Unscoped().Where("assignee_id = ? AND source_key = ?", 1, sourceKey).Delete(&model.UserTodo{}).Error
		_ = db.Where("user_id = ? AND name IN ?", 1, []string{name, name + "-renamed"}).Delete(&model.UserTodoGroup{}).Error
	}()

	createGroupBody := mustJSONBody(t, map[string]any{"name": name})
	assert.Equal(t, e.SUCCESS, decodeResult(t, postRequest("/admin/v1/todo/group/create", &createGroupBody)).Code)
	group := model.NewUserTodoGroup()
	if err := db.Where("user_id = ? AND name = ?", 1, name).First(group).Error; err != nil {
		t.Fatalf("回读待办分组失败: %v", err)
	}
	assert.Equal(t, e.SUCCESS, decodeResult(t, getRequest("/admin/v1/todo/groups", nil)).Code)

	createTodoBody := mustJSONBody(t, map[string]any{"source_key": sourceKey, "title": "分组接口待办", "group_id": group.ID})
	assert.Equal(t, e.SUCCESS, decodeResult(t, postRequest("/admin/v1/todo/create", &createTodoBody)).Code)
	item := model.NewUserTodo()
	if err := db.Where("assignee_id = ? AND source_key = ?", 1, sourceKey).First(item).Error; err != nil {
		t.Fatalf("回读分组待办失败: %v", err)
	}
	assert.Equal(t, group.ID, item.GroupID)
	listResp := getRequest("/admin/v1/todo/list", &url.Values{"group_id": {fmt.Sprint(group.ID)}})
	assert.Equal(t, e.SUCCESS, decodeResult(t, listResp).Code)

	renameBody := mustJSONBody(t, map[string]any{"id": group.ID, "name": name + "-renamed"})
	assert.Equal(t, e.SUCCESS, decodeResult(t, postRequest("/admin/v1/todo/group/rename", &renameBody)).Code)
	moveBody := mustJSONBody(t, map[string]any{"id": item.ID, "group_id": 0})
	assert.Equal(t, e.SUCCESS, decodeResult(t, postRequest("/admin/v1/todo/group/move", &moveBody)).Code)
	if err := db.First(item, item.ID).Error; err != nil || item.GroupID != 0 {
		t.Fatalf("调整待办分组失败: %#v err=%v", item, err)
	}
	deleteBody := mustJSONBody(t, map[string]any{"id": group.ID})
	assert.Equal(t, e.SUCCESS, decodeResult(t, postRequest("/admin/v1/todo/group/delete", &deleteBody)).Code)
}
