package admin_test

import (
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

func TestConcurrentMenuMovesUseCommittedParentChain(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	makeMenu := func(label string) model.Menu {
		name := uniqueCompactTestName(label)
		menu := model.Menu{Code: name, Name: name, Path: name, FullPath: "/" + name, Pids: "0", Level: 1, Type: model.MENU, Status: 1}
		require.NoError(t, db.Create(&menu).Error)
		t.Cleanup(func() {
			require.NoError(t, db.Where("menu_id = ?", menu.ID).Delete(&model.MenuI18n{}).Error)
			require.NoError(t, db.Unscoped().Delete(&menu).Error)
		})
		return menu
	}
	a, b := makeMenu("menufirst"), makeMenu("menusecond")
	body := func(menu, parent model.Menu) string {
		return mustJSONBody(t, map[string]any{
			"id": menu.ID, "pid": parent.ID, "type": menu.Type, "code": menu.Code, "name": menu.Name,
			"path": menu.Path, "status": menu.Status, "title_i18n": map[string]string{"zh-CN": menu.Name},
		})
	}
	first, second := body(a, b), body(b, a)
	reached, release := make(chan struct{}), make(chan struct{})
	var paused atomic.Bool
	var resumeOnce sync.Once
	resume := func() { resumeOnce.Do(func() { close(release) }) }
	callback := uniqueTestName("pause_menu_lock")
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table != "permission_policy_versions" {
			return
		}
		lock, ok := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
		if ok && lock.Strength == "UPDATE" && paused.CompareAndSwap(false, true) {
			close(reached)
			<-release
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Query().Remove(callback)) })
	defer resume()

	const route = "/admin/v1/menu/update"
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- postRequest(route, &first) }()
	awaitFileQuery(t, reached)
	committed := decodeResult(t, postRequest(route, &second))
	require.Equal(t, e.SUCCESS, committed.Code, committed.Msg)
	resume()
	select {
	case response := <-done:
		result := decodeResult(t, response)
		require.Equal(t, e.ParentMenuInvalid, result.Code, result.Msg)
	case <-time.After(5 * time.Second):
		t.Fatal("menu update did not finish")
	}

	var parent, child model.Menu
	require.NoError(t, db.First(&parent, a.ID).Error)
	require.NoError(t, db.First(&child, b.ID).Error)
	require.Zero(t, parent.Pid)
	require.EqualValues(t, 1, parent.ChildrenNum)
	require.Equal(t, parent.ID, child.Pid)
	require.Equal(t, parent.FullPath+"/"+child.Path, child.FullPath)
}
