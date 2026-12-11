package admin_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/notification"
)

// TestNotificationReadAllKeepsPendingDelivery 验证批量已读等待未提交消息、提交后计入命中数，同时可处理其他人的已有消息。
func TestNotificationReadAllKeepsPendingDelivery(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	other := orderUser(t, db)
	category := uniqueCompactTestName("notify_pending_read")
	unrelated := model.SysMessage{UserID: other.id, BatchID: category, Category: category, Title: "其他收件人"}
	require.NoError(t, db.Create(&unrelated).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("category = ?", category).Delete(&model.SysMessage{}).Error)
	})

	sender := db.Begin()
	require.NoError(t, sender.Error)
	var requests sync.WaitGroup
	const hook = "test:notification_batch_read_wait"
	defer func() {
		_ = sender.Rollback().Error
		requests.Wait()
		require.NoError(t, db.Callback().Update().Remove(hook))
	}()
	pending := model.SysMessage{UserID: global.SuperAdminId, BatchID: category, Category: category, Title: "等待发送提交"}
	require.NoError(t, sender.Create(&pending).Error)
	started := make(chan struct{})
	signal := sync.OnceFunc(func() { close(started) })
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Table == "sys_messages" {
			signal()
		}
	}))

	batch, single := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	batchBody := mustJSONBody(t, map[string]string{"category": category})
	singleBody := mustJSONBody(t, map[string]uint{"id": unrelated.ID})
	requests.Go(func() { batch <- postRequest("/admin/v1/system/notification/read-all", &batchBody) })
	awaitFileQuery(t, started)
	requests.Go(func() {
		single <- performRequest(http.MethodPost, "/admin/v1/system/notification/read", &singleBody, other.bearer)
	})
	select {
	case rec := <-single:
		result := decodeResult(t, rec)
		require.Equal(t, e.SUCCESS, result.Code, result.Msg)
		require.Equal(t, true, result.Data.(map[string]any)["updated"])
	case <-time.After(3 * time.Second):
		t.Fatal("其他收件人的单条已读被阻塞")
	}
	select {
	case rec := <-batch:
		t.Fatalf("发送提交前批量已读提前完成：%s", rec.Body)
	case <-time.After(60 * time.Millisecond):
	}
	require.NoError(t, sender.Commit().Error)
	select {
	case rec := <-batch:
		result := decodeResult(t, rec)
		require.Equal(t, e.SUCCESS, result.Code, result.Msg)
		require.EqualValues(t, 1, result.Data.(map[string]any)["affected"])
	case <-time.After(5 * time.Second):
		t.Fatal("发送提交后批量已读未完成")
	}
	var stored model.SysMessage
	require.NoError(t, db.First(&stored, pending.ID).Error)
	require.EqualValues(t, model.MessageRead, stored.IsRead)
	require.NotNil(t, stored.ReadAt)
}

// TestNotificationReadAndDeleteQueueByRecipient 验证三条真实接口都在接收人主键上排队，再按实际行数返回。
func TestNotificationReadAndDeleteQueueByRecipient(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	const base = "/admin/v1/system/notification/"
	for _, action := range []string{"read", "delete"} {
		t.Run(action, func(t *testing.T) {
			category := uniqueCompactTestName("notify_same_recipient")
			message := model.SysMessage{UserID: global.SuperAdminId, BatchID: category, Category: category, Title: "验证同收件人排队"}
			require.NoError(t, db.Create(&message).Error)
			t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&message).Error) })

			account := db.Begin()
			require.NoError(t, account.Error)
			var id uint
			require.NoError(t, account.Raw("SELECT id FROM admin_user WHERE id = ? FOR UPDATE", message.UserID).Scan(&id).Error)
			require.Equal(t, message.UserID, id)
			const hook = "test:notification_waits_for_recipient"
			var attempts atomic.Int32
			reached := make(chan struct{})
			require.NoError(t, db.Callback().Raw().Before("gorm:raw").Register(hook, func(tx *gorm.DB) {
				if tx.Statement.SQL.String() == "UPDATE admin_user SET id = id WHERE id = ?" && attempts.Add(1) == 2 {
					close(reached)
				}
			}))
			var requests sync.WaitGroup
			defer func() {
				_ = account.Rollback().Error
				requests.Wait()
				require.NoError(t, db.Callback().Raw().Remove(hook))
			}()
			single, batch := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
			singleBody := mustJSONBody(t, map[string]uint{"id": message.ID})
			batchBody := mustJSONBody(t, map[string]string{"category": category})
			requests.Go(func() { single <- postRequest(base+action, &singleBody) })
			requests.Go(func() { batch <- postRequest(base+"read-all", &batchBody) })
			awaitFileQuery(t, reached)
			select {
			case rec := <-single:
				t.Fatalf("单条操作未等待收件人主键：%s", rec.Body)
			case rec := <-batch:
				t.Fatalf("批量操作未等待收件人主键：%s", rec.Body)
			case <-time.After(60 * time.Millisecond):
			}
			require.NoError(t, account.Commit().Error)

			var resultData []map[string]any
			for _, done := range []<-chan *httptest.ResponseRecorder{single, batch} {
				select {
				case rec := <-done:
					result := decodeResult(t, rec)
					require.Equal(t, e.SUCCESS, result.Code, result.Msg)
					resultData = append(resultData, result.Data.(map[string]any))
				case <-time.After(5 * time.Second):
					t.Fatal("收件人解锁后通知写入未完成")
				}
			}
			if action == "read" {
				singleAffected := 0
				if resultData[0]["updated"] == true {
					singleAffected = 1
				}
				require.Equal(t, 1, singleAffected+int(resultData[1]["affected"].(float64)))
				return
			}
			require.Equal(t, true, resultData[0]["deleted"])
			require.ErrorIs(t, db.First(&model.SysMessage{}, message.ID).Error, gorm.ErrRecordNotFound)
		})
	}
}

// TestNotificationReadAllUsesCurrentRowsWithinOldSnapshot 验证外层 RR 事务已经读过旧快照时仍能标读新提交的通知。
func TestNotificationReadAllUsesCurrentRowsWithinOldSnapshot(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	category := uniqueCompactTestName("notify_old_read")
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("category = ?", category).Delete(&model.SysMessage{}).Error)
	})
	old := db.Begin()
	require.NoError(t, old.Error)
	defer old.Rollback()
	var count int64
	require.NoError(t, old.Model(&model.SysMessage{}).Where("category = ?", category).Count(&count).Error)
	require.Zero(t, count)
	delivered := model.SysMessage{UserID: global.SuperAdminId, BatchID: category, Category: category, Title: "旧快照之后提交"}
	require.NoError(t, db.Create(&delivered).Error)
	require.NoError(t, old.Model(&model.SysMessage{}).Where("id = ?", delivered.ID).Count(&count).Error)
	require.Zero(t, count)
	changed, _, err := notification.NewServiceWithDeps(notification.ServiceDeps{DB: old}).MarkAllRead(t.Context(), delivered.UserID, category)
	require.NoError(t, err)
	require.EqualValues(t, 1, changed)
	require.NoError(t, old.Commit().Error)
	var stored model.SysMessage
	require.NoError(t, db.First(&stored, delivered.ID).Error)
	require.EqualValues(t, model.MessageRead, stored.IsRead)
	require.NotNil(t, stored.ReadAt)
}
