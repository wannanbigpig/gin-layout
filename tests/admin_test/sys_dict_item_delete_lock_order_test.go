package admin_test

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	sysdict "github.com/wannanbigpig/gin-layout/internal/service/sys_dict"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func assertDictResponseWaits(t *testing.T, finished <-chan *httptest.ResponseRecorder) {
	t.Helper()
	select {
	case result := <-finished:
		t.Fatalf("字典操作提前结束，未等待预期记录锁: %s", result.Body.String())
	case <-time.After(100 * time.Millisecond):
	}
}

func requireDictResponseCode(t *testing.T, finished <-chan *httptest.ResponseRecorder, code int) {
	t.Helper()
	select {
	case result := <-finished:
		require.Equal(t, code, decodeResult(t, result).Code, result.Body.String())
	case <-time.After(5 * time.Second):
		t.Fatal("字典接口等待超时")
	}
}

func watchDictDefaultReset(t *testing.T, db *gorm.DB, hook string, observe func()) {
	t.Helper()
	require.NoError(t, db.Callback().Raw().Before("gorm:raw").Register(hook, func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "SET sibling.is_default = 0") {
			observe()
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Raw().Remove(hook)) })
}

func TestDictDefaultChangeAndItemDeletionShareParentLock(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	for _, first := range []string{"delete", "set_default"} {
		t.Run(first, func(t *testing.T) {
			prefix := uniqueCompactTestName("dict_default_delete")
			t.Cleanup(func() { cleanupSysDictByTypeCodePrefix(t, prefix) })
			kind := dictLockType(t, db, prefix+"_type")
			oldValue, nextValue := "old", "next"
			old := model.SysDictItem{TypeCode: kind.TypeCode, TextValue: &oldValue, Status: 1, IsDefault: 1}
			next := model.SysDictItem{TypeCode: kind.TypeCode, TextValue: &nextValue, Status: 1}
			require.NoError(t, db.Create(&old).Error)
			require.NoError(t, db.Create(&next).Error)
			require.NoError(t, model.NewSysDictItemI18n().UpsertLabels(old.ID, map[string]string{"zh-CN": "旧默认"}, db))

			reached, pause, resume := dictLockPause()
			var workers sync.WaitGroup
			defer func() { resume(); workers.Wait() }()
			armed := make(chan struct{})
			attempted := watchDictTypeLockAttempt(t, db, armed)
			const hook = "test:pause_dict_default_or_delete"
			if first == "delete" {
				require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register(hook, func(tx *gorm.DB) {
					if tx.Statement.Table == "sys_dict_item" {
						pause()
					}
				}))
				t.Cleanup(func() { require.NoError(t, db.Callback().Delete().Remove(hook)) })
			} else {
				watchDictDefaultReset(t, db, hook, pause)
			}

			deleteBody := mustJSONBody(t, map[string]any{"id": old.ID})
			defaultBody := mustJSONBody(t, map[string]any{
				"id": next.ID, "type_code": kind.TypeCode, "value": nextValue,
				"is_default": 1, "label_i18n": map[string]string{"zh-CN": "新默认"},
			})
			deleted, changed := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
			deleteItem := func() { deleted <- postRequest("/admin/v1/system/dict/item/delete", &deleteBody) }
			setDefault := func() { changed <- postRequest("/admin/v1/system/dict/item/update", &defaultBody) }
			if first == "delete" {
				workers.Go(deleteItem)
			} else {
				workers.Go(setDefault)
			}
			awaitFileQuery(t, reached)
			close(armed)
			if first == "delete" {
				workers.Go(setDefault)
				awaitFileQuery(t, attempted)
				assertDictResponseWaits(t, changed)
			} else {
				workers.Go(deleteItem)
				awaitFileQuery(t, attempted)
				assertDictResponseWaits(t, deleted)
			}
			resume()
			requireDictResponseCode(t, deleted, e.SUCCESS)
			requireDictResponseCode(t, changed, e.SUCCESS)

			var active []model.SysDictItem
			require.NoError(t, db.Where("type_code = ?", kind.TypeCode).Find(&active).Error)
			require.Len(t, active, 1)
			require.Equal(t, next.ID, active[0].ID)
			require.EqualValues(t, 1, active[0].IsDefault)
			oldLabels, err := model.NewSysDictItemI18n().LocaleLabelMapByItemID(old.ID)
			require.NoError(t, err)
			require.Empty(t, oldLabels)
			newLabels, err := model.NewSysDictItemI18n().LocaleLabelMapByItemID(next.ID)
			require.NoError(t, err)
			require.Equal(t, map[string]string{"zh-CN": "新默认"}, newLabels)
		})
	}
}

func TestDictItemDeletionRechecksParentAfterCandidateChanges(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	for _, change := range []string{"move_item", "recreate_type"} {
		t.Run(change, func(t *testing.T) {
			prefix := uniqueCompactTestName("dict_delete_replan")
			t.Cleanup(func() { cleanupSysDictByTypeCodePrefix(t, prefix) })
			oldType := dictLockType(t, db, prefix+"_old")
			value := "old"
			item := model.SysDictItem{TypeCode: oldType.TypeCode, TextValue: &value, Status: 1}
			require.NoError(t, db.Create(&item).Error)
			require.NoError(t, model.NewSysDictItemI18n().UpsertLabels(item.ID, map[string]string{"zh-CN": "待删除"}, db))

			oldSnapshot := db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
			require.NoError(t, oldSnapshot.Error)
			defer oldSnapshot.Rollback()
			require.NoError(t, oldSnapshot.First(&model.SysDictItem{}, item.ID).Error)
			reached, pause, resume := dictLockPause()
			var workers sync.WaitGroup
			defer func() { resume(); workers.Wait() }()
			var intercepted, armed atomic.Bool
			var parentAttempts atomic.Uint32
			attemptedNewParent := make(chan struct{})
			const hook = "test:replan_dict_delete_parent"
			require.NoError(t, db.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
				if tx.Statement.Table == "sys_dict_type" && len(tx.Statement.Selects) == 1 && tx.Statement.Selects[0] == "id" && intercepted.CompareAndSwap(false, true) {
					pause()
				}
			}))
			require.NoError(t, db.Callback().Query().Before("gorm:query").Register(hook+"_lock", func(tx *gorm.DB) {
				if _, locking := tx.Statement.Clauses["FOR"]; locking && tx.Statement.Table == "sys_dict_type" && armed.Load() && parentAttempts.Add(1) == 2 {
					close(attemptedNewParent)
				}
			}))
			t.Cleanup(func() {
				require.NoError(t, db.Callback().Query().Remove(hook))
				require.NoError(t, db.Callback().Query().Remove(hook+"_lock"))
			})
			body := mustJSONBody(t, map[string]any{"id": item.ID})
			deleted := make(chan *httptest.ResponseRecorder, 1)
			workers.Go(func() { deleted <- postRequest("/admin/v1/system/dict/item/delete", &body) })
			awaitFileQuery(t, reached)

			var newType model.SysDictType
			if change == "move_item" {
				newType = dictLockType(t, db, prefix+"_new")
				payload := dictLockPayload(t, newType.TypeCode, value, "已移动")
				require.NoError(t, sysdict.NewSysDictService().UpdateItem(&form.UpdateSysDictItem{Id: item.ID, SysDictItemPayload: payload}))
				var stale model.SysDictItem
				require.NoError(t, oldSnapshot.First(&stale, item.ID).Error)
				require.Equal(t, oldType.TypeCode, stale.TypeCode)
			} else {
				// 模拟同码类型被外部替换，删除请求仍持有替换前查到的主键。
				require.NoError(t, db.Delete(&oldType).Error)
				newType = dictLockType(t, db, oldType.TypeCode)
				require.ErrorIs(t, oldSnapshot.First(&model.SysDictType{}, newType.ID).Error, gorm.ErrRecordNotFound)
			}
			blocker := db.Begin()
			require.NoError(t, blocker.Error)
			defer blocker.Rollback()
			require.NoError(t, blocker.Exec("UPDATE sys_dict_type SET id = id WHERE id = ?", newType.ID).Error)
			armed.Store(true)
			resume()
			awaitFileQuery(t, attemptedNewParent)
			assertDictResponseWaits(t, deleted)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			// 重查必须在旧事务回滚之后，等待新类型时旧主键仍可写入。
			require.NoError(t, db.WithContext(ctx).Exec("UPDATE sys_dict_type SET id = id WHERE id = ?", oldType.ID).Error)
			require.NoError(t, blocker.Commit().Error)
			requireDictResponseCode(t, deleted, e.SUCCESS)
			require.ErrorIs(t, db.First(&model.SysDictItem{}, item.ID).Error, gorm.ErrRecordNotFound)
			labels, err := model.NewSysDictItemI18n().LocaleLabelMapByItemID(item.ID)
			require.NoError(t, err)
			require.Empty(t, labels)
		})
	}
}

func TestDictItemDeletionPreservesOrphanAndNotFoundResults(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	prefix := uniqueCompactTestName("dict_delete_orphan")
	t.Cleanup(func() { cleanupSysDictByTypeCodePrefix(t, prefix) })
	value := "orphan"
	item := model.SysDictItem{TypeCode: prefix + "_orphan", TextValue: &value, Status: 1}
	require.NoError(t, db.Create(&item).Error)
	t.Cleanup(func() {
		require.NoError(t, model.NewSysDictItemI18n().DeleteByItemIDs([]uint{item.ID}, db))
		require.NoError(t, db.Unscoped().Delete(&item).Error)
	})
	require.NoError(t, model.NewSysDictItemI18n().UpsertLabels(item.ID, map[string]string{"zh-CN": "孤儿项"}, db))
	body := mustJSONBody(t, map[string]any{"id": item.ID})
	first := postRequest("/admin/v1/system/dict/item/delete", &body)
	require.Equal(t, e.SUCCESS, decodeResult(t, first).Code, first.Body.String())
	labels, err := model.NewSysDictItemI18n().LocaleLabelMapByItemID(item.ID)
	require.NoError(t, err)
	require.Empty(t, labels)
	second := postRequest("/admin/v1/system/dict/item/delete", &body)
	require.Equal(t, e.NotFound, decodeResult(t, second).Code, second.Body.String())
}

func TestDictOrphanDeletionAndRecreatedTypeDefaultUsePrimaryKeys(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	prefix := uniqueCompactTestName("dict_orphan_default")
	t.Cleanup(func() { cleanupSysDictByTypeCodePrefix(t, prefix) })
	code := prefix + "_type"
	oldValue, nextValue, siblingValue := "victim", "next", "sibling"
	old := model.SysDictItem{TypeCode: code, TextValue: &oldValue, Status: 1, IsDefault: 1}
	next := model.SysDictItem{TypeCode: code, TextValue: &nextValue, Status: 1}
	sibling := model.SysDictItem{TypeCode: code, TextValue: &siblingValue, Status: 1}
	sibling.UpdatedAt = utils.FormatDate{Time: time.Now().Add(-time.Hour).Truncate(time.Second)}
	previousUpdatedAt := sibling.UpdatedAt
	require.NoError(t, db.Create(&old).Error)
	require.NoError(t, db.Create(&next).Error)
	require.NoError(t, db.Create(&sibling).Error)
	t.Cleanup(func() {
		require.NoError(t, model.NewSysDictItemI18n().DeleteByItemIDs([]uint{old.ID, next.ID, sibling.ID}, db))
		require.NoError(t, db.Unscoped().Where("type_code = ?", code).Delete(&model.SysDictItem{}).Error)
	})

	reached, pause, resume := dictLockPause()
	var workers sync.WaitGroup
	defer func() { resume(); workers.Wait() }()
	const hook = "test:pause_dict_orphan_delete"
	require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "sys_dict_item" {
			pause()
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Delete().Remove(hook)) })
	resetting := make(chan struct{})
	watchDictDefaultReset(t, db, "test:observe_dict_recreated_type_default", sync.OnceFunc(func() { close(resetting) }))
	deleteBody := mustJSONBody(t, map[string]any{"id": old.ID})
	deleted := make(chan *httptest.ResponseRecorder, 1)
	workers.Go(func() { deleted <- postRequest("/admin/v1/system/dict/item/delete", &deleteBody) })
	awaitFileQuery(t, reached)

	typeBody := mustJSONBody(t, map[string]any{"type_code": code, "type_name_i18n": map[string]string{"zh-CN": "同码类型"}})
	typeResponse := postRequest("/admin/v1/system/dict/type/create", &typeBody)
	require.Equal(t, e.SUCCESS, decodeResult(t, typeResponse).Code, typeResponse.Body.String())
	defaultBody := mustJSONBody(t, map[string]any{
		"id": next.ID, "type_code": code, "value": nextValue, "is_default": 1,
		"label_i18n": map[string]string{"zh-CN": "新默认"},
	})
	changed := make(chan *httptest.ResponseRecorder, 1)
	workers.Go(func() { changed <- postRequest("/admin/v1/system/dict/item/update", &defaultBody) })
	awaitFileQuery(t, resetting)
	assertDictResponseWaits(t, changed)
	resume()
	requireDictResponseCode(t, deleted, e.SUCCESS)
	requireDictResponseCode(t, changed, e.SUCCESS)

	require.ErrorIs(t, db.First(&model.SysDictItem{}, old.ID).Error, gorm.ErrRecordNotFound)
	var defaults []model.SysDictItem
	require.NoError(t, db.Where("type_code = ? AND is_default = 1", code).Find(&defaults).Error)
	require.Len(t, defaults, 1)
	require.Equal(t, next.ID, defaults[0].ID)
	var refreshedSibling model.SysDictItem
	require.NoError(t, db.First(&refreshedSibling, sibling.ID).Error)
	require.Zero(t, refreshedSibling.IsDefault)
	require.True(t, refreshedSibling.UpdatedAt.After(previousUpdatedAt.Time), "默认清理仍应更新原先非默认兄弟项的时间戳")
}
