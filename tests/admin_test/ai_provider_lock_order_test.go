package admin_test

import (
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// TestAIProviderDeleteAndSwitchUseDefaultPrimary 验证两种先后顺序及删除事务读到旧默认指向时的处理。
func TestAIProviderDeleteAndSwitchUseDefaultPrimary(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	const base = "/admin/v1/system/ai-provider/"
	for _, stage := range []string{"switch_holds_slot", "delete_holds_slot", "switch_wrote_before_snapshot"} {
		t.Run(stage, func(t *testing.T) {
			old, next := aiProviderLockFixture(t, db)
			locked, waiting, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			pause := sync.OnceFunc(func() { close(locked); <-release })
			signalWait := sync.OnceFunc(func() { close(waiting) })
			const switchSQL = "INSERT INTO ai_provider_default"
			const clearSQL = "DELETE ai_provider_default FROM ai_provider_default"
			const before, after = "test:ai_provider_before_default_write", "test:ai_provider_after_default_write"
			require.NoError(t, db.Callback().Raw().Before("gorm:raw").Register(before, func(tx *gorm.DB) {
				sql := tx.Statement.SQL.String()
				if stage != "delete_holds_slot" && strings.HasPrefix(sql, clearSQL) {
					// 走到条件删除时，删除事务的旧快照仍把 old 视为默认。
					signalWait()
				}
				if !strings.HasPrefix(sql, switchSQL) {
					return
				}
				switch stage {
				case "switch_holds_slot":
					// 固定在切换拿到主键、还没维护外键索引的时点。
					var id uint
					if err := tx.Session(&gorm.Session{NewDB: true}).
						Raw("SELECT id FROM ai_provider_default WHERE id = 1 FOR UPDATE").Scan(&id).Error; err != nil {
						_ = tx.AddError(err)
						return
					}
					pause()
				case "delete_holds_slot":
					signalWait()
				}
			}))
			require.NoError(t, db.Callback().Raw().After("gorm:raw").Register(after, func(tx *gorm.DB) {
				sql := tx.Statement.SQL.String()
				if tx.Error == nil && ((stage == "delete_holds_slot" && strings.HasPrefix(sql, clearSQL)) ||
					(stage == "switch_wrote_before_snapshot" && strings.HasPrefix(sql, switchSQL))) {
					pause()
				}
			}))
			var requests sync.WaitGroup
			defer func() {
				resume()
				requests.Wait()
				require.NoError(t, db.Callback().Raw().Remove(before))
				require.NoError(t, db.Callback().Raw().Remove(after))
			}()

			deleted, switched := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
			deleteBody := mustJSONBody(t, map[string]uint{"id": old.ID})
			switchBody := mustJSONBody(t, map[string]uint{"id": next.ID})
			remove := func() { deleted <- postRequest(base+"delete", &deleteBody) }
			setDefault := func() { switched <- postRequest(base+"set-default", &switchBody) }
			if stage == "delete_holds_slot" {
				requests.Go(remove)
				awaitFileQuery(t, locked)
				requests.Go(setDefault)
			} else {
				requests.Go(setDefault)
				awaitFileQuery(t, locked)
				requests.Go(remove)
			}
			awaitFileQuery(t, waiting)
			select {
			case rec := <-deleted:
				t.Fatalf("删除提前返回：%s", rec.Body.String())
			case rec := <-switched:
				t.Fatalf("切换提前返回：%s", rec.Body.String())
			case <-time.After(60 * time.Millisecond):
			}
			resume()
			for _, done := range []<-chan *httptest.ResponseRecorder{deleted, switched} {
				select {
				case rec := <-done:
					result := decodeResult(t, rec)
					require.Equal(t, e.SUCCESS, result.Code, result.Msg)
				case <-time.After(5 * time.Second):
					t.Fatal("默认供应商切换和删除未完成")
				}
			}
			var defaultID uint
			require.NoError(t, db.Raw("SELECT provider_id FROM ai_provider_default WHERE id = 1").Scan(&defaultID).Error)
			require.Equal(t, next.ID, defaultID)
			require.ErrorIs(t, db.First(&model.AIProvider{}, old.ID).Error, gorm.ErrRecordNotFound)
		})
	}
}

// TestAIProviderDeleteNonDefaultDoesNotWaitForSlot 验证删除非默认供应商不请求默认记录的主键锁。
func TestAIProviderDeleteNonDefaultDoesNotWaitForSlot(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	current, other := aiProviderLockFixture(t, db)
	slot := db.Begin()
	require.NoError(t, slot.Error)
	done := make(chan *httptest.ResponseRecorder, 1)
	var requests sync.WaitGroup
	defer func() {
		_ = slot.Rollback().Error
		requests.Wait()
	}()
	var lockedID uint
	require.NoError(t, slot.Raw("SELECT provider_id FROM ai_provider_default WHERE id = 1 FOR UPDATE").Scan(&lockedID).Error)
	require.Equal(t, current.ID, lockedID)
	const deleteRoute = "/admin/v1/system/ai-provider/delete"
	body := mustJSONBody(t, map[string]uint{"id": other.ID})
	requests.Go(func() { done <- postRequest(deleteRoute, &body) })
	select {
	case rec := <-done:
		require.Equal(t, e.SUCCESS, decodeResult(t, rec).Code, rec.Body.String())
	case <-time.After(3 * time.Second):
		t.Fatal("删除非默认供应商在等待默认记录")
	}
	require.NoError(t, slot.Commit().Error)
	var defaultID uint
	require.NoError(t, db.Raw("SELECT provider_id FROM ai_provider_default WHERE id = 1").Scan(&defaultID).Error)
	require.Equal(t, current.ID, defaultID)
	rec := postRequest(deleteRoute, &body)
	require.Equal(t, e.NotFound, decodeResult(t, rec).Code, rec.Body.String())
}

func aiProviderLockFixture(t *testing.T, db *gorm.DB) (model.AIProvider, model.AIProvider) {
	t.Helper()
	first := model.AIProvider{Name: "原默认", Protocol: 1, BaseURL: "https://fixture.invalid/v1", Model: "writer", Enabled: 1}
	next := first
	next.Name = "新默认"
	require.NoError(t, db.Create(&first).Error)
	require.NoError(t, db.Create(&next).Error)
	t.Cleanup(func() { require.NoError(t, db.Delete(&model.AIProvider{}, []uint{first.ID, next.ID}).Error) })
	require.NoError(t, db.Exec("INSERT INTO ai_provider_default (id, provider_id) VALUES (1, ?) ON DUPLICATE KEY UPDATE provider_id = ?", first.ID, first.ID).Error)
	return first, next
}
