package admin_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/todo"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestTodoGroupDeletionAndMoveUseSameLockOrder 验证实际移组与删除接口的锁序及软删除待办清理。
func TestTodoGroupDeletionAndMoveUseSameLockOrder(t *testing.T) {
	db := schemaReviewDB(t)
	groups, key := todoGroupLockFixture(t, db)
	uid := global.SuperAdminId
	// 准备足够多的非成员待办，使旧的范围更新选择分组索引而不是碰巧使用主键。
	items := make([]model.UserTodo, 1001)
	for i := range items {
		items[i] = model.UserTodo{AssigneeID: uid, Title: key, SourceType: model.TodoSourceManual, SourceKey: fmt.Sprintf("%s_%d", key, i)}
	}
	for i := range items[:3] {
		items[i].GroupID = groups[0].ID
	}
	require.NoError(t, db.CreateInBatches(&items, 100).Error)
	require.NoError(t, db.Delete(&items[2]).Error)
	require.NoError(t, db.Exec("ANALYZE TABLE user_todos").Error)

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	moverLocked, deleteStarted, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	pauseMover := sync.OnceFunc(func() {
		close(moverLocked)
		select {
		case <-release:
		case <-ctx.Done():
		}
	})
	signalDelete := sync.OnceFunc(func() { close(deleteStarted) })
	const moveHook, deleteHook = "test:todo_move_holds_primary", "test:todo_group_begins_cleanup"
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(moveHook, func(tx *gorm.DB) {
		if _, locking := tx.Statement.Clauses["FOR"]; locking && tx.Statement.Table == "user_todos" && tx.Error == nil {
			pauseMover()
		}
	}))
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(deleteHook, func(tx *gorm.DB) {
		if tx.Statement.Table == "user_todos" {
			signalDelete()
		}
	}))
	var workers sync.WaitGroup
	defer func() {
		resume()
		workers.Wait()
		require.NoError(t, db.Callback().Query().Remove(moveHook))
		require.NoError(t, db.Callback().Update().Remove(deleteHook))
	}()
	moved, deleted := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	moveBody := mustJSONBody(t, map[string]any{"id": items[0].ID, "group_id": groups[1].ID})
	deleteBody := mustJSONBody(t, map[string]any{"id": groups[0].ID})
	workers.Go(func() { moved <- postRequest("/admin/v1/todo/group/move", &moveBody) })
	awaitFileQuery(t, moverLocked)
	workers.Go(func() { deleted <- postRequest("/admin/v1/todo/group/delete", &deleteBody) })
	awaitFileQuery(t, deleteStarted)
	select {
	case response := <-deleted:
		t.Fatalf("删除分组未等待移组释放待办主键：%s", response.Body.String())
	case <-time.After(100 * time.Millisecond):
	}
	resume()
	for _, response := range []<-chan *httptest.ResponseRecorder{moved, deleted} {
		select {
		case rec := <-response:
			result := decodeResult(t, rec)
			require.Equal(t, e.SUCCESS, result.Code, result.Msg)
		case <-ctx.Done():
			t.Fatal("移组与删除分组未在放锁后完成")
		}
	}
	var stored []model.UserTodo
	require.NoError(t, db.Unscoped().Where("id IN ?", []uint{items[0].ID, items[1].ID, items[2].ID}).Order("id ASC").Find(&stored).Error)
	require.Len(t, stored, 3)
	require.Equal(t, groups[1].ID, stored[0].GroupID)
	require.Zero(t, stored[1].GroupID)
	require.Zero(t, stored[2].GroupID)
	require.Equal(t, items[2].DeletedAt, stored[2].DeletedAt)
	require.ErrorIs(t, db.First(&model.UserTodoGroup{}, groups[0].ID).Error, gorm.ErrRecordNotFound)
}

// TestTodoGroupDeletionSeesCurrentMembership 验证并发移入以及调用方已有旧快照时的分组清理。
func TestTodoGroupDeletionSeesCurrentMembership(t *testing.T) {
	db := schemaReviewDB(t)
	uid := global.SuperAdminId
	svc := todo.NewService()
	t.Run("waits_for_pending_move", func(t *testing.T) {
		groups, key := todoGroupLockFixture(t, db)
		item := model.UserTodo{AssigneeID: uid, Title: key, SourceType: model.TodoSourceManual, SourceKey: key}
		require.NoError(t, db.Create(&item).Error)

		writer := db.Begin()
		require.NoError(t, writer.Error)
		defer writer.Rollback()
		_, err := todo.NewServiceWithDB(writer).MoveToGroup(t.Context(), uid, item.ID, groups[0].ID)
		require.NoError(t, err)
		var snapshot model.UserTodo
		require.NoError(t, db.First(&snapshot, item.ID).Error)
		require.Zero(t, snapshot.GroupID)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		started := make(chan struct{})
		const hook = "test:todo_group_waits_for_incoming_move"
		require.NoError(t, db.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
			if _, locking := tx.Statement.Clauses["FOR"]; locking && tx.Statement.Table == "user_todo_groups" {
				close(started)
			}
		}))
		var worker sync.WaitGroup
		defer func() {
			_ = writer.Rollback().Error
			worker.Wait()
			require.NoError(t, db.Callback().Query().Remove(hook))
		}()
		deleted := make(chan error, 1)
		worker.Go(func() { deleted <- svc.DeleteGroup(ctx, uid, groups[0].ID) })
		awaitFileQuery(t, started)
		assertFileMutationWaits(t, deleted)
		require.NoError(t, writer.Commit().Error)
		awaitFileMutation(t, deleted)
		var actual model.UserTodo
		require.NoError(t, db.First(&actual, item.ID).Error)
		require.Zero(t, actual.GroupID)
		require.ErrorIs(t, db.First(&model.UserTodoGroup{}, groups[0].ID).Error, gorm.ErrRecordNotFound)
	})
	t.Run("outer_transaction_with_old_snapshot", func(t *testing.T) {
		groups, key := todoGroupLockFixture(t, db)
		leaving := model.UserTodo{AssigneeID: uid, Title: key, SourceType: model.TodoSourceManual, SourceKey: key + "_leaving", GroupID: groups[0].ID}
		require.NoError(t, db.Create(&leaving).Error)
		outer := db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		require.NoError(t, outer.Error)
		defer outer.Rollback()
		var candidateIDs []uint
		require.NoError(t, outer.Unscoped().Model(&model.UserTodo{}).Where("assignee_id = ? AND group_id = ?", uid, groups[0].ID).Pluck("id", &candidateIDs).Error)
		require.Equal(t, []uint{leaving.ID}, candidateIDs)
		_, err := svc.MoveToGroup(t.Context(), uid, leaving.ID, groups[1].ID)
		require.NoError(t, err)
		incoming, err := svc.CreateManual(t.Context(), uid, &form.UserTodoCreate{Title: key, SourceKey: key + "_new", GroupID: groups[0].ID})
		require.NoError(t, err)
		require.NoError(t, db.Delete(incoming).Error)
		require.NoError(t, todo.NewServiceWithDB(outer).DeleteGroup(t.Context(), uid, groups[0].ID))
		require.NoError(t, outer.Commit().Error)
		var old, late model.UserTodo
		require.NoError(t, db.First(&old, leaving.ID).Error)
		require.Equal(t, groups[1].ID, old.GroupID)
		require.NoError(t, db.Unscoped().First(&late, incoming.ID).Error)
		require.Equal(t, incoming.DeletedAt, late.DeletedAt)
		require.Zero(t, late.GroupID)
		var businessErr *e.BusinessError
		require.ErrorAs(t, svc.DeleteGroup(t.Context(), uid, groups[0].ID), &businessErr)
		require.Equal(t, e.NotFound, businessErr.GetCode())
	})
}

// todoGroupLockFixture 为分组锁序用例创建两个可独立清理的真实分组。
func todoGroupLockFixture(t *testing.T, db *gorm.DB) ([]model.UserTodoGroup, string) {
	t.Helper()
	groups := []model.UserTodoGroup{
		{UserID: global.SuperAdminId, Name: uniqueCompactTestName("todo_source")},
		{UserID: global.SuperAdminId, Name: uniqueCompactTestName("todo_target")},
	}
	require.NoError(t, db.Create(&groups).Error)
	key := uniqueCompactTestName("todo_lock_item")
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("assignee_id = ? AND title = ?", global.SuperAdminId, key).Delete(&model.UserTodo{}).Error)
		require.NoError(t, db.Delete(&groups).Error)
	})
	return groups, key
}
