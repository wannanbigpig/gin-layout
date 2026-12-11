package notification

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestServiceCreateListReadAndReadAll 验证消息创建、列表、逐条已读和全部已读操作同步更新未读数。
func TestServiceCreateListReadAndReadAll(t *testing.T) {
	db := newMessageTestDB(t)
	var broadcasted []Event
	var published []Event
	var captureMu sync.Mutex

	svc := NewServiceWithDeps(ServiceDeps{
		DB: db,
		BroadcastFn: func(event Event) {
			captureMu.Lock()
			broadcasted = append(broadcasted, event)
			captureMu.Unlock()
		},
		PublishFn: func(_ context.Context, event Event) error {
			captureMu.Lock()
			published = append(published, event)
			captureMu.Unlock()
			return nil
		},
	})

	if _, err := svc.Create(context.Background(), CreateMessageInput{
		UserID:   7,
		Category: model.MessageCategoryExport,
		Topic:    model.MessageTopicExportFinished,
		Title:    "请求日志导出完成",
		Content:  "可下载",
		Payload:  map[string]any{"user_id": uint(7), "task_run_id": uint(101)},
	}); err != nil {
		t.Fatalf("create first message failed: %v", err)
	}
	if _, err := svc.Create(context.Background(), CreateMessageInput{
		UserID:   7,
		Category: model.MessageCategoryExport,
		Topic:    model.MessageTopicExportFinished,
		Title:    "文件资源导出失败",
		Content:  "失败",
		Payload:  map[string]any{"user_id": uint(7), "task_run_id": uint(102)},
	}); err != nil {
		t.Fatalf("create second message failed: %v", err)
	}
	if _, err := svc.Create(context.Background(), CreateMessageInput{
		UserID:   8,
		Category: model.MessageCategoryExport,
		Topic:    model.MessageTopicExportFinished,
		Title:    "其他用户消息",
		Content:  "ignore",
		Payload:  map[string]any{"user_id": uint(8)},
	}); err != nil {
		t.Fatalf("create third message failed: %v", err)
	}

	list, err := svc.List(context.Background(), 7, &form.SysMessageList{Paginate: form.Paginate{Page: 1, PerPage: 10}})
	if err != nil {
		t.Fatalf("list messages failed: %v", err)
	}
	if list.Total != 2 || len(list.Data) != 2 {
		t.Fatalf("unexpected list result: %#v", list)
	}

	unreadCount, err := svc.UnreadCount(context.Background(), 7)
	if err != nil {
		t.Fatalf("unread count failed: %v", err)
	}
	if unreadCount != 2 {
		t.Fatalf("unexpected unread count: got=%d want=2", unreadCount)
	}

	firstItem, ok := list.Data[0].(*resources.SysMessageListResources)
	if !ok {
		t.Fatalf("unexpected list item type: %T", list.Data[0])
	}
	updated, unreadCount, err := svc.MarkRead(context.Background(), 7, firstItem.ID)
	if err != nil {
		t.Fatalf("mark read failed: %v", err)
	}
	if !updated || unreadCount != 1 {
		t.Fatalf("unexpected mark read result: updated=%v unread=%d", updated, unreadCount)
	}

	affected, unreadCount, err := svc.MarkAllRead(context.Background(), 7, model.MessageCategoryExport)
	if err != nil {
		t.Fatalf("mark all read failed: %v", err)
	}
	if affected != 1 || unreadCount != 0 {
		t.Fatalf("unexpected mark all read result: affected=%d unread=%d", affected, unreadCount)
	}

	captureMu.Lock()
	bcLen := len(broadcasted)
	pubLen := len(published)
	captureMu.Unlock()
	if bcLen != 5 || pubLen != 5 {
		t.Fatalf("expected create/read/read-all events to dispatch, got broadcast=%d publish=%d", bcLen, pubLen)
	}
}

// TestServiceDeleteOnlyOwnMessageAndKeepsDeliveryDedupe 验证用户仅能删除自己的消息，删除后仍保留投递去重记录。
func TestServiceDeleteOnlyOwnMessageAndKeepsDeliveryDedupe(t *testing.T) {
	db := newMessageTestDB(t)
	ctx := context.Background()
	var events []Event
	svc := NewServiceWithDeps(ServiceDeps{
		DB:          db,
		BroadcastFn: func(event Event) { events = append(events, event) },
		PublishFn:   func(context.Context, Event) error { return nil },
	})
	first, err := svc.Create(ctx, CreateMessageInput{UserID: 7, BatchID: "batch-7", Title: "自己的消息"})
	if err != nil {
		t.Fatalf("create own message: %v", err)
	}
	other, err := svc.Create(ctx, CreateMessageInput{UserID: 8, BatchID: "batch-8", Title: "其他用户消息"})
	if err != nil {
		t.Fatalf("create other message: %v", err)
	}

	deleted, unread, err := svc.Delete(ctx, 7, other.ID)
	if err != nil || deleted || unread != 1 {
		t.Fatalf("cross-user delete: deleted=%v unread=%d err=%v", deleted, unread, err)
	}
	deleted, unread, err = svc.Delete(ctx, 7, first.ID)
	if err != nil || !deleted || unread != 0 {
		t.Fatalf("delete own message: deleted=%v unread=%d err=%v", deleted, unread, err)
	}
	list, err := svc.List(ctx, 7, &form.SysMessageList{})
	if err != nil || list.Total != 0 {
		t.Fatalf("deleted message still listed: total=%d err=%v", list.Total, err)
	}
	deleted, unread, err = svc.Delete(ctx, 7, first.ID)
	if err != nil || deleted || unread != 0 {
		t.Fatalf("repeat delete: deleted=%v unread=%d err=%v", deleted, unread, err)
	}
	if updated, _, err := svc.MarkRead(ctx, 7, first.ID); err != nil || updated {
		t.Fatalf("deleted message should not be marked read: updated=%v err=%v", updated, err)
	}
	reused, created, err := svc.Persist(ctx, CreateMessageInput{UserID: 7, BatchID: "batch-7", Title: "重试投递"})
	if err != nil || created || reused.ID != first.ID {
		t.Fatalf("retry resurrected deleted notification: reused=%#v created=%v err=%v", reused, created, err)
	}
	var stored model.SysMessage
	if err := db.Unscoped().First(&stored, first.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.DeletedAt == 0 {
		t.Fatalf("deleted marker missing: deleted_at=%v", stored.DeletedAt)
	}
	if len(events) != 3 || events[2].Event != "message_deleted" || events[2].MessageID != first.ID || events[2].UnreadCount == nil || *events[2].UnreadCount != 0 {
		t.Fatalf("unexpected realtime delete events: %#v", events)
	}
}

// TestMessageSoftDeleteKeepsIntegerTombstoneAndSupportsPhysicalCleanup 验证软删除写入整数时间戳，普通查询隐藏该消息，清理时仍可物理删除。
func TestMessageSoftDeleteKeepsIntegerTombstoneAndSupportsPhysicalCleanup(t *testing.T) {
	db := newMessageTestDB(t)
	svc := NewServiceWithDeps(ServiceDeps{DB: db})
	message, _, err := svc.Persist(context.Background(), CreateMessageInput{
		UserID:  7,
		BatchID: "integer-delete",
		Title:   "整数软删除",
	})
	if err != nil {
		t.Fatalf("create notification: %v", err)
	}
	before := time.Now().Unix()
	if err := db.Delete(message).Error; err != nil {
		t.Fatalf("soft delete notification: %v", err)
	}
	var remaining int64
	if err := db.Table("sys_messages").
		Where("id = ?", message.ID).
		Count(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if remaining != 1 {
		t.Fatalf("soft delete must retain the row: count=%d", remaining)
	}
	var deletedAt int64
	if err := db.Table("sys_messages").
		Select("deleted_at").
		Where("id = ?", message.ID).
		Scan(&deletedAt).Error; err != nil {
		t.Fatal(err)
	}
	if deletedAt < before || deletedAt > time.Now().Unix() {
		t.Fatalf("expected an integer Unix deletion timestamp: deleted_at=%d", deletedAt)
	}
	var hidden model.SysMessage
	if err := db.First(&hidden, message.ID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("default model queries must hide deleted notifications: %v", err)
	}
	reused, created, err := svc.Persist(context.Background(), CreateMessageInput{
		UserID:  7,
		BatchID: "integer-delete",
		Title:   "重复投递",
	})
	if err != nil {
		t.Fatal(err)
	}
	if created || reused.ID != message.ID {
		t.Fatalf("deleted notification must keep its delivery key: reused=%+v created=%v", reused, created)
	}
	if err := db.Unscoped().Where("id = ?", message.ID).Delete(&model.SysMessage{}).Error; err != nil {
		t.Fatalf("physical cleanup: %v", err)
	}
	if err := db.Table("sys_messages").
		Where("id = ?", message.ID).
		Count(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("physical cleanup must remove the tombstone: count=%d", remaining)
	}
}

// TestServiceNotifyExportResultBuildsMessage 验证导出成功和失败分别生成相应通知，用户可见内容隐藏内部诊断信息。
func TestServiceNotifyExportResultBuildsMessage(t *testing.T) {
	db := newMessageTestDB(t)
	svc := NewServiceWithDeps(ServiceDeps{
		DB:          db,
		BroadcastFn: func(Event) {},
		PublishFn:   func(context.Context, Event) error { return nil },
	})

	successMsg, err := svc.NotifyExportResult(context.Background(), ExportResultInput{
		UserID:    9,
		PublicID:  "export-501",
		Scene:     model.ExportSceneRequestLog,
		Status:    model.TaskRunStatusSuccess,
		TaskRunID: 501,
		FileID:    11,
		FileUUID:  "file-uuid",
		FileName:  "request_logs.csv",
	})
	if err != nil {
		t.Fatalf("notify success failed: %v", err)
	}
	if successMsg.Title != "请求日志导出完成" {
		t.Fatalf("unexpected success title: %s", successMsg.Title)
	}
	if successMsg.ActionURL != "/my-exports" || strings.Contains(successMsg.Payload, "task_run_id") || strings.Contains(successMsg.Payload, "file_id") {
		t.Fatalf("export notification exposed diagnostics: %#v", successMsg)
	}

	failedMsg, err := svc.NotifyExportResult(context.Background(), ExportResultInput{
		UserID:       9,
		Scene:        model.ExportSceneFileList,
		Status:       model.TaskRunStatusFailed,
		TaskRunID:    502,
		ErrorMessage: "生成失败",
	})
	if err != nil {
		t.Fatalf("notify failed failed: %v", err)
	}
	if failedMsg.Title != "文件资源导出失败" {
		t.Fatalf("unexpected failure title: %s", failedMsg.Title)
	}
	if strings.Contains(failedMsg.Content, "生成失败") || strings.Contains(failedMsg.Payload, "生成失败") {
		t.Fatalf("raw execution error leaked to user notification: %#v", failedMsg)
	}

	var stored []model.SysMessage
	if err := db.Order("id asc").Find(&stored).Error; err != nil {
		t.Fatalf("load stored messages failed: %v", err)
	}
	if len(stored) != 2 {
		t.Fatalf("unexpected stored messages count: %d", len(stored))
	}
	if stored[0].Payload == "" || stored[1].Payload == "" {
		t.Fatalf("expected payload to be stored: %#v", stored)
	}
}

// TestServicePublishExportProgressDispatchesEphemeralEvent 验证导出进度通过实时事件投递，并保留本次执行的进度信息。
func TestServicePublishExportProgressDispatchesEphemeralEvent(t *testing.T) {
	var broadcasted []Event
	var published []Event
	svc := NewServiceWithDeps(ServiceDeps{
		BroadcastFn: func(event Event) { broadcasted = append(broadcasted, event) },
		PublishFn: func(_ context.Context, event Event) error {
			published = append(published, event)
			return nil
		},
	})

	svc.PublishExportProgress(context.Background(), ExportProgressInput{
		UserID:         7,
		Scene:          model.ExportSceneRequestLog,
		PublicID:       "export-101",
		Status:         model.TaskRunStatusRunning,
		Progress:       40,
		ProcessedCount: 20,
		TotalCount:     50,
	})

	if len(broadcasted) != 1 || len(published) != 1 {
		t.Fatalf("expected one realtime event, got broadcast=%d publish=%d", len(broadcasted), len(published))
	}
	event := broadcasted[0]
	if event.Event != "export_progress" || event.Topic != model.MessageTopicExportProgress || event.UserID != 7 {
		t.Fatalf("unexpected export progress event: %#v", event)
	}
	if event.Data["public_id"] != "export-101" || event.Data["progress"] != uint8(40) || event.Data["scene"] != model.ExportSceneRequestLog || event.Data["status"] != model.TaskRunStatusRunning || event.Data["stage"] != model.ExportStageProcessing {
		t.Fatalf("unexpected export progress payload: %#v", event.Data)
	}
	svc.PublishExportProgress(context.Background(), ExportProgressInput{UserID: 7, Scene: model.ExportSceneRequestLog, PublicID: "export-101", Status: model.TaskRunStatusRetrying})
	if len(broadcasted) != 2 || broadcasted[1].Data["stage"] != model.ExportStageRetrying || broadcasted[1].Data["status"] != model.TaskRunStatusRetrying {
		t.Fatalf("incorrect retry progress: %+v", broadcasted)
	}
}

// TestNotifyExportResultIsIdempotentPerTaskStatus 验证同一任务同一状态重复通知只创建一条消息并投递一次。
func TestNotifyExportResultIsIdempotentPerTaskStatus(t *testing.T) {
	db := newMessageTestDB(t)
	dispatched := 0
	svc := NewServiceWithDeps(ServiceDeps{
		DB: db,
		BroadcastFn: func(Event) {
			dispatched++
		},
	})
	input := ExportResultInput{
		UserID:    7,
		Scene:     model.ExportSceneRequestLog,
		Status:    model.TaskRunStatusSuccess,
		TaskRunID: 101,
		FileID:    9,
		FileUUID:  "file-9",
		FileName:  "request_logs.csv",
	}
	first, err := svc.NotifyExportResult(context.Background(), input)
	if err != nil {
		t.Fatalf("first export notification failed: %v", err)
	}
	second, err := svc.NotifyExportResult(context.Background(), input)
	if err != nil {
		t.Fatalf("duplicate export notification failed: %v", err)
	}
	if first.ID == 0 || second.ID != first.ID {
		t.Fatalf("duplicate notification should reuse one row: first=%d second=%d", first.ID, second.ID)
	}
	var count int64
	if err := db.Model(&model.SysMessage{}).Count(&count).Error; err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if count != 1 || dispatched != 1 {
		t.Fatalf("expected one row and one dispatch, rows=%d dispatched=%d", count, dispatched)
	}
}

// TestNotificationActionURLMustBeInternalPath 验证通知仅接受站内跳转路径。
func TestNotificationActionURLMustBeInternalPath(t *testing.T) {
	db := newMessageTestDB(t)
	svc := NewServiceWithDeps(ServiceDeps{DB: db, BroadcastFn: func(Event) {}})
	for _, actionURL := range []string{"https://example.com", "//example.com", `\\example.com`, "javascript:alert(1)", "/safe\npath"} {
		if _, err := svc.Create(context.Background(), CreateMessageInput{UserID: 7, Title: "unsafe", ActionURL: actionURL}); err == nil {
			t.Fatalf("expected unsafe action URL %q to fail", actionURL)
		}
	}
	if _, err := svc.Create(context.Background(), CreateMessageInput{UserID: 7, Title: "safe", ActionURL: "/todo/list?scope=overdue"}); err != nil {
		t.Fatalf("expected internal action URL to pass: %v", err)
	}
}

// TestManualNotificationCannotForgeTodoReminderCategory 验证手动发送通知时不能使用系统保留的待办提醒类别。
func TestManualNotificationCannotForgeTodoReminderCategory(t *testing.T) {
	db := newMessageTestDB(t)
	svc := NewServiceWithDeps(ServiceDeps{DB: db, BroadcastFn: func(Event) {}})
	if _, err := svc.Send(context.Background(), SendInput{
		Title: "manual", Content: "manual", Category: model.MessageCategoryTodo, AudienceType: model.MessageRecipientTypeUser, UserIDs: []uint{7},
	}); err == nil {
		t.Fatal("manual notification must not use the reserved todo category")
	}
}

// TestServiceSendUsesInjectedDBForRecipients 验证使用注入的数据库筛选启用的收件人，写入并推送给对应用户。
func TestServiceSendUsesInjectedDBForRecipients(t *testing.T) {
	db := newMessageTestDB(t)
	if err := db.Exec(`INSERT INTO admin_user (id, username, status, deleted_at) VALUES
		(7, 'enabled', 1, 0),
		(8, 'disabled', 0, 0)`).Error; err != nil {
		t.Fatalf("seed admin_user failed: %v", err)
	}

	var broadcasted []Event
	svc := NewServiceWithDeps(ServiceDeps{
		DB: db,
		BroadcastFn: func(event Event) {
			broadcasted = append(broadcasted, event)
		},
		PublishFn: func(context.Context, Event) error { return nil },
	})

	result, err := svc.Send(context.Background(), SendInput{
		Title:        "系统通知",
		Content:      "请查看",
		AudienceType: model.MessageRecipientTypeUser,
		UserIDs:      []uint{7, 8, 7},
		SenderID:     1,
	})
	if err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if result.Total != 1 || result.Success != 1 {
		t.Fatalf("unexpected send result: %#v", result)
	}

	var messages []model.SysMessage
	if err := db.Find(&messages).Error; err != nil {
		t.Fatalf("query sys_messages failed: %v", err)
	}
	if len(messages) != 1 || messages[0].UserID != 7 {
		t.Fatalf("expected one message for enabled user 7, got %#v", messages)
	}
	if len(broadcasted) != 1 || broadcasted[0].UserID != 7 {
		t.Fatalf("expected one broadcast for user 7, got %#v", broadcasted)
	}
}

// TestDecodeRealtimePayload 验证实时通知能解码出来源节点、目标用户和未读数。
func TestDecodeRealtimePayload(t *testing.T) {
	payload, ok := decodeRealtimePayload(`{"source":"node-1","event":{"event":"message_created","user_id":7,"unread_count":2}}`)
	if !ok {
		t.Fatal("expected payload to decode")
	}
	if payload.Source != "node-1" || payload.Event.UserID != 7 || payload.Event.UnreadCount == nil || *payload.Event.UnreadCount != 2 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

// TestDecodeRealtimePayloadRejectsInvalidJSON 验证实时通知载荷不是合法 JSON 时被拒绝。
func TestDecodeRealtimePayloadRejectsInvalidJSON(t *testing.T) {
	if _, ok := decodeRealtimePayload("{invalid"); ok {
		t.Fatal("expected invalid payload to be rejected")
	}
}

func newMessageTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sys_messages (
		id integer primary key autoincrement,
		user_id integer,
		sender_id integer,
		batch_id text not null,
		category text,
		topic integer,
		title text,
		content text,
		payload text,
		action_url text,
		action_label text,
		recipient_type integer,
		recipient_ids text,
		send_immediately integer,
		send_at datetime,
		sent_at datetime,
		is_read integer,
		read_at datetime,
		deleted_at integer NOT NULL DEFAULT 0,
		created_at datetime,
		updated_at datetime,
		unique(user_id, batch_id)
	)`).Error; err != nil {
		t.Fatalf("create sys_messages table failed: %v", err)
	}
	if err := db.Exec(`CREATE TABLE admin_user (
		id integer primary key autoincrement,
		username text NOT NULL DEFAULT '',
		status integer NOT NULL DEFAULT 1,
		deleted_at integer NOT NULL DEFAULT 0
	)`).Error; err != nil {
		t.Fatalf("create admin_user table failed: %v", err)
	}
	return db
}

// TestServiceListWithCanceledContext 验证请求上下文取消后消息列表查询返回错误。
func TestServiceListWithCanceledContext(t *testing.T) {
	db := newMessageTestDB(t)
	svc := NewServiceWithDeps(ServiceDeps{DB: db})
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 预先取消

	_, err := svc.List(ctx, 1, &form.SysMessageList{})
	if err == nil {
		t.Fatal("expected error on canceled context, got nil")
	}
}

// TestSendRollsBackAllRecipientsOnBatchFailure 验证后续批次投递失败时已写入的收件人消息全部回滚。
func TestSendRollsBackAllRecipientsOnBatchFailure(t *testing.T) {
	db := newMessageTestDB(t).Session(&gorm.Session{SkipDefaultTransaction: true})
	for id := 1; id <= 201; id++ {
		if err := db.Exec("INSERT INTO admin_user(id) VALUES(?)", id).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec("CREATE TRIGGER reject_second_batch BEFORE INSERT ON sys_messages WHEN (SELECT COUNT(*) FROM sys_messages) = 200 BEGIN SELECT RAISE(ABORT, 'second batch failed'); END").Error; err != nil {
		t.Fatal(err)
	}
	svc := NewServiceWithDeps(ServiceDeps{DB: db})
	if _, err := svc.Send(context.Background(), SendInput{
		Title:        "群发",
		Content:      "请查看",
		AudienceType: model.MessageRecipientTypeAll,
	}); err == nil {
		t.Fatal("expected second batch failure")
	}
	var delivered int64
	if err := db.Model(&model.SysMessage{}).Count(&delivered).Error; err != nil {
		t.Fatal(err)
	}
	if delivered != 0 {
		t.Fatalf("failed send delivered %d messages", delivered)
	}
}

func TestSendOmitsUnknownUnreadCountAfterCommit(t *testing.T) {
	db := newMessageTestDB(t)
	if err := db.Exec("INSERT INTO admin_user (id, username, status, deleted_at) VALUES (7, 'enabled', 1, 0)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().Before("gorm:row").Register("test:fail_unread_counts", func(tx *gorm.DB) {
		if tx.Statement.Table == "sys_messages" && len(tx.Statement.Selects) > 0 && strings.Contains(tx.Statement.Selects[0], "COUNT(*)") {
			tx.AddError(errors.New("unread count unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	var events []Event
	svc := NewServiceWithDeps(ServiceDeps{DB: db, BroadcastFn: func(ev Event) { events = append(events, ev) }, PublishFn: func(context.Context, Event) error { return nil }})
	result, err := svc.Send(context.Background(), SendInput{Title: "test", Content: "content", AudienceType: model.MessageRecipientTypeUser, UserIDs: []uint{7}, SenderID: 1})
	if err != nil || result.Success != 1 || len(events) != 1 {
		t.Fatalf("send result=%+v, events=%v, err=%v", result, events, err)
	}
	encoded, err := json.Marshal(events[0])
	if err != nil || bytes.Contains(encoded, []byte("unread_count")) {
		t.Fatalf("unexpected event: %s (%v)", encoded, err)
	}
}

func TestSendPreservesKnownZeroUnreadCount(t *testing.T) {
	db := newMessageTestDB(t)
	if err := db.Exec("INSERT INTO admin_user (id, username, status, deleted_at) VALUES (7, 'enabled', 1, 0)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER mark_new_read AFTER INSERT ON sys_messages BEGIN UPDATE sys_messages SET is_read=1 WHERE id=NEW.id; END").Error; err != nil {
		t.Fatal(err)
	}
	var event Event
	svc := NewServiceWithDeps(ServiceDeps{DB: db, BroadcastFn: func(ev Event) { event = ev }, PublishFn: func(context.Context, Event) error { return nil }})
	if _, err := svc.Send(context.Background(), SendInput{Title: "test", Content: "content", AudienceType: model.MessageRecipientTypeUser, UserIDs: []uint{7}}); err != nil {
		t.Fatal(err)
	}
	if event.UnreadCount == nil || *event.UnreadCount != 0 {
		t.Fatalf("missing confirmed zero: %+v", event)
	}
}
