package admin_test

import (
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
	sysdict "github.com/wannanbigpig/gin-layout/internal/service/sys_dict"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestDictTypeEditWithoutStatusKeepsConcurrentDisable 验证省略状态的字典编辑保留同时提交的停用状态。
func TestDictTypeEditWithoutStatusKeepsConcurrentDisable(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	kind := dictLockType(t, db, uniqueCompactTestName("dictstatus"))
	translations := model.NewSysDictTypeI18n()
	t.Cleanup(func() {
		require.NoError(t, translations.DeleteByTypeIDs([]uint{kind.ID}, db))
		require.NoError(t, db.Unscoped().Delete(&kind).Error)
	})

	reached, pause, resume := dictLockPause()
	var paused atomic.Bool
	const hook = "test:pause_dict_type_before_status_lock"
	require.NoError(t, db.Callback().Raw().Before("gorm:raw").Register(hook, func(tx *gorm.DB) {
		if strings.HasPrefix(tx.Statement.SQL.String(), "UPDATE sys_dict_type SET id = id WHERE id = ") && !paused.Swap(true) {
			pause()
		}
	}))
	var requests sync.WaitGroup
	defer func() {
		resume()
		requests.Wait()
		require.NoError(t, db.Callback().Raw().Remove(hook))
	}()
	const route = "/admin/v1/system/dict/type/update"
	edit := mustJSONBody(t, map[string]any{"id": kind.ID, "type_name_i18n": map[string]string{"zh-CN": "新名称"}})
	edited := make(chan *httptest.ResponseRecorder, 1)
	requests.Go(func() { edited <- postRequest(route, &edit) })
	awaitFileQuery(t, reached)
	disable := mustJSONBody(t, map[string]any{"id": kind.ID, "status": 0, "type_name_i18n": map[string]string{"en-US": "Disabled name"}})
	disabled := postRequest(route, &disable)
	require.Equal(t, e.SUCCESS, decodeResult(t, disabled).Code, disabled.Body.String())
	resume()
	select {
	case result := <-edited:
		require.Equal(t, e.SUCCESS, decodeResult(t, result).Code, result.Body.String())
	case <-time.After(3 * time.Second):
		t.Fatal("字典类型编辑未完成")
	}
	require.NoError(t, db.First(&kind, kind.ID).Error)
	require.Zero(t, kind.Status)
	labels, err := translations.LocalizedNameMapByTypeIDs([]uint{kind.ID}, []string{"zh-CN"})
	require.NoError(t, err)
	require.Equal(t, "新名称", labels[kind.ID])
	labels, err = translations.LocalizedNameMapByTypeIDs([]uint{kind.ID}, []string{"en-US"})
	require.NoError(t, err)
	require.Equal(t, "Disabled name", labels[kind.ID])
}

func dictLockType(t *testing.T, db *gorm.DB, code string) model.SysDictType {
	t.Helper()
	kind := model.SysDictType{TypeCode: code, Status: 1}
	require.NoError(t, db.Create(&kind).Error)
	return kind
}

func dictLockPayload(t *testing.T, code, value, label string) form.SysDictItemPayload {
	t.Helper()
	var parsed form.DictItemValue
	require.NoError(t, parsed.UnmarshalParam(value))
	isDefault := uint8(1)
	return form.SysDictItemPayload{
		TypeCode: code, Value: &parsed, IsDefault: &isDefault,
		LabelI18n: map[string]string{"zh-CN": label},
	}
}

func dictLockPause() (<-chan struct{}, func(), func()) {
	reached, release := make(chan struct{}), make(chan struct{})
	return reached, sync.OnceFunc(func() { close(reached); <-release }), sync.OnceFunc(func() { close(release) })
}

func watchDictTypeLockAttempt(t *testing.T, db *gorm.DB, armed <-chan struct{}) <-chan struct{} {
	t.Helper()
	started := make(chan struct{})
	notifyOnce := sync.OnceFunc(func() { close(started) })
	notify := func() {
		select {
		case <-armed:
			notifyOnce()
		default:
		}
	}
	const hook = "test:observe_dict_type_lock_attempt"
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
		if _, locking := tx.Statement.Clauses["FOR"]; locking && tx.Statement.Table == "sys_dict_type" {
			notify()
		}
	}))
	require.NoError(t, db.Callback().Raw().Before("gorm:raw").Register(hook, func(tx *gorm.DB) {
		if strings.HasPrefix(tx.Statement.SQL.String(), "UPDATE sys_dict_type SET id = id ") {
			notify()
		}
	}))
	t.Cleanup(func() {
		require.NoError(t, db.Callback().Query().Remove(hook))
		require.NoError(t, db.Callback().Raw().Remove(hook))
	})
	return started
}

func dictMutationResult(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("字典操作等待超时")
		return nil
	}
}

func requireDictMutationCode(t *testing.T, err error, code int) {
	t.Helper()
	var business *e.BusinessError
	require.ErrorAs(t, err, &business)
	require.Equal(t, code, business.GetCode())
}

func TestDictTypeDeletionAndItemCreationUseSameLockOrder(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	for _, first := range []string{"delete", "create"} {
		t.Run(first, func(t *testing.T) {
			prefix := uniqueCompactTestName("dict_lock")
			t.Cleanup(func() { cleanupSysDictByTypeCodePrefix(t, prefix) })
			kind := dictLockType(t, db, prefix+"_type")
			reached, pause, resume := dictLockPause()
			defer resume()
			armed := make(chan struct{})
			started := watchDictTypeLockAttempt(t, db, armed)
			const hook = "test:pause_first_dict_write"
			if first == "delete" {
				require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register(hook, func(tx *gorm.DB) {
					if tx.Statement.Table == "sys_dict_type" {
						pause()
					}
				}))
				t.Cleanup(func() { require.NoError(t, db.Callback().Delete().Remove(hook)) })
			} else {
				require.NoError(t, db.Callback().Create().Before("gorm:create").Register(hook, func(tx *gorm.DB) {
					if tx.Statement.Table == "sys_dict_item" {
						pause()
					}
				}))
				t.Cleanup(func() { require.NoError(t, db.Callback().Create().Remove(hook)) })
			}

			payload := dictLockPayload(t, kind.TypeCode, "one", "一")
			deleted, created := make(chan error, 1), make(chan error, 1)
			deleteType := func() { deleted <- sysdict.NewSysDictService().DeleteType(kind.ID) }
			createItem := func() {
				created <- sysdict.NewSysDictService().CreateItem(&form.CreateSysDictItem{SysDictItemPayload: payload})
			}
			if first == "delete" {
				go deleteType()
			} else {
				go createItem()
			}
			awaitFileQuery(t, reached)
			close(armed)
			if first == "delete" {
				go createItem()
			} else {
				go deleteType()
			}
			awaitFileQuery(t, started)
			if first == "delete" {
				assertFileMutationWaits(t, created)
			} else {
				assertFileMutationWaits(t, deleted)
			}
			resume()

			var counts int64
			if first == "delete" {
				require.NoError(t, dictMutationResult(t, deleted))
				requireDictMutationCode(t, dictMutationResult(t, created), e.InvalidParameter)
				require.ErrorIs(t, db.First(&model.SysDictType{}, kind.ID).Error, gorm.ErrRecordNotFound)
				require.NoError(t, db.Model(&model.SysDictItem{}).Where("type_code = ?", kind.TypeCode).Count(&counts).Error)
				require.Zero(t, counts)
			} else {
				require.NoError(t, dictMutationResult(t, created))
				requireDictMutationCode(t, dictMutationResult(t, deleted), e.InvalidParameter)
				require.NoError(t, db.First(&model.SysDictType{}, kind.ID).Error)
				item := findSysDictItemByTypeAndValue(t, kind.TypeCode, "one")
				require.EqualValues(t, 1, item.IsDefault)
				labels, err := model.NewSysDictItemI18n().LocaleLabelMapByItemID(item.ID)
				require.NoError(t, err)
				require.Equal(t, map[string]string{"zh-CN": "一"}, labels)
			}
		})
	}
}

func TestDictOppositeMovesKeepOneDefaultPerType(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	prefix := uniqueCompactTestName("dict_swap")
	t.Cleanup(func() { cleanupSysDictByTypeCodePrefix(t, prefix) })
	x, y := dictLockType(t, db, prefix+"_a"), dictLockType(t, db, prefix+"_b")
	textA, textB := "from-a", "from-b"
	a := model.SysDictItem{TypeCode: x.TypeCode, TextValue: &textA, Status: 1, IsDefault: 1}
	b := model.SysDictItem{TypeCode: y.TypeCode, TextValue: &textB, Status: 1, IsDefault: 1}
	require.NoError(t, db.Create(&a).Error)
	require.NoError(t, db.Create(&b).Error)
	require.NoError(t, model.NewSysDictItemI18n().UpsertLabels(a.ID, map[string]string{"en-US": "A"}, db))
	require.NoError(t, model.NewSysDictItemI18n().UpsertLabels(b.ID, map[string]string{"en-US": "B"}, db))

	reached, pause, resume := dictLockPause()
	defer resume()
	const hook = "test:pause_dict_item_with_types_locked"
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
		if _, locking := tx.Statement.Clauses["FOR"]; locking && tx.Statement.Table == "sys_dict_item" && tx.Error == nil {
			pause()
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Query().Remove(hook)) })
	armed := make(chan struct{})
	started := watchDictTypeLockAttempt(t, db, armed)
	finishedA, finishedB := make(chan error, 1), make(chan error, 1)
	toY, toX := dictLockPayload(t, y.TypeCode, textA, "甲"), dictLockPayload(t, x.TypeCode, textB, "乙")
	go func() {
		finishedA <- sysdict.NewSysDictService().UpdateItem(&form.UpdateSysDictItem{Id: a.ID, SysDictItemPayload: toY})
	}()
	awaitFileQuery(t, reached)
	close(armed)
	go func() {
		finishedB <- sysdict.NewSysDictService().UpdateItem(&form.UpdateSysDictItem{Id: b.ID, SysDictItemPayload: toX})
	}()
	awaitFileQuery(t, started)
	assertFileMutationWaits(t, finishedB)
	resume()
	require.NoError(t, dictMutationResult(t, finishedA))
	require.NoError(t, dictMutationResult(t, finishedB))

	for _, expected := range []struct {
		id   uint
		code string
		zh   string
		en   string
	}{{a.ID, y.TypeCode, "甲", "A"}, {b.ID, x.TypeCode, "乙", "B"}} {
		var defaults []model.SysDictItem
		require.NoError(t, db.Where("type_code = ? AND is_default = 1", expected.code).Find(&defaults).Error)
		require.Len(t, defaults, 1)
		require.Equal(t, expected.id, defaults[0].ID)
		labels, err := model.NewSysDictItemI18n().LocaleLabelMapByItemID(expected.id)
		require.NoError(t, err)
		require.Equal(t, map[string]string{"zh-CN": expected.zh, "en-US": expected.en}, labels)
	}
}

func TestDictItemCreationChecksDuplicateAfterParentWait(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	prefix := uniqueCompactTestName("dict_snapshot")
	t.Cleanup(func() { cleanupSysDictByTypeCodePrefix(t, prefix) })
	kind := dictLockType(t, db, prefix+"_type")
	reached, pause, resume := dictLockPause()
	defer resume()
	const hook = "test:pause_dict_item_insert"
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "sys_dict_item" {
			pause()
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Create().Remove(hook)) })
	armed := make(chan struct{})
	started := watchDictTypeLockAttempt(t, db, armed)
	a, b := make(chan error, 1), make(chan error, 1)
	first := dictLockPayload(t, kind.TypeCode, "same", "甲")
	second := dictLockPayload(t, kind.TypeCode, "same", "乙")
	go func() {
		a <- sysdict.NewSysDictService().CreateItem(&form.CreateSysDictItem{SysDictItemPayload: first})
	}()
	awaitFileQuery(t, reached)
	close(armed)
	go func() {
		b <- sysdict.NewSysDictService().CreateItem(&form.CreateSysDictItem{SysDictItemPayload: second})
	}()
	awaitFileQuery(t, started)
	assertFileMutationWaits(t, b)
	resume()
	require.NoError(t, dictMutationResult(t, a))
	requireDictMutationCode(t, dictMutationResult(t, b), e.InvalidParameter)

	var items []model.SysDictItem
	require.NoError(t, db.Where("type_code = ?", kind.TypeCode).Find(&items).Error)
	require.Len(t, items, 1)
	require.EqualValues(t, 1, items[0].IsDefault)
	labels, err := model.NewSysDictItemI18n().LocaleLabelMapByItemID(items[0].ID)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"zh-CN": "甲"}, labels)
}

func TestDictItemCreationWaitsForUncommittedType(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	prefix := uniqueCompactTestName("dict_commit")
	t.Cleanup(func() { cleanupSysDictByTypeCodePrefix(t, prefix) })
	creation := db.Begin()
	require.NoError(t, creation.Error)
	defer creation.Rollback()
	kind := dictLockType(t, creation, prefix+"_type")
	armed := make(chan struct{})
	started := watchDictTypeLockAttempt(t, db, armed)
	close(armed)
	finished := make(chan error, 1)
	payload := dictLockPayload(t, kind.TypeCode, "ready", "已提交")
	go func() {
		finished <- sysdict.NewSysDictService().CreateItem(&form.CreateSysDictItem{SysDictItemPayload: payload})
	}()
	awaitFileQuery(t, started)
	assertFileMutationWaits(t, finished)
	require.NoError(t, creation.Commit().Error)
	require.NoError(t, dictMutationResult(t, finished))
	item := findSysDictItemByTypeAndValue(t, kind.TypeCode, "ready")
	require.EqualValues(t, 1, item.IsDefault)
}
