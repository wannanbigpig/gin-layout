package admin_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/response"
	"github.com/wannanbigpig/gin-layout/internal/service/todo"
)

// TestTodoGroupSameNameCreateWaitsForDeletion 验证两个等删除提交的同名创建不会在插入时互相阻塞。
func TestTodoGroupSameNameCreateWaitsForDeletion(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	const create = "/admin/v1/todo/group/create"
	prefix := uniqueCompactTestName("group_name")
	original := model.UserTodoGroup{UserID: global.SuperAdminId, Name: prefix + "-café"}
	equalName, neighbor := prefix+"-CAFE", prefix+"-next"
	require.NoError(t, db.Create(&original).Error)
	another := orderUser(t, db)
	t.Cleanup(func() {
		require.NoError(t, db.Where("user_id IN ? AND name IN ?", []uint{original.UserID, another.id}, []string{original.Name, neighbor}).
			Delete(&model.UserTodoGroup{}).Error)
	})
	deleteWritten, release := make(chan struct{}), make(chan struct{})
	nameReads := make(chan struct{}, 2)
	resume := sync.OnceFunc(func() { close(release) })
	pause := sync.OnceFunc(func() {
		close(deleteWritten)
		<-release
	})
	const deleteHook, queryHook = "test:todo_group_delete_name", "test:todo_group_read_name"
	require.NoError(t, db.Callback().Delete().After("gorm:delete").Register(deleteHook, func(tx *gorm.DB) {
		if tx.Statement.Table == "user_todo_groups" && tx.Error == nil {
			pause()
		}
	}))
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(queryHook, func(tx *gorm.DB) {
		lock, _ := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
		if tx.Statement.Table == "user_todo_groups" && lock.Strength == "SHARE" {
			nameReads <- struct{}{}
		}
	}))
	var requests sync.WaitGroup
	defer func() {
		resume()
		requests.Wait()
		require.NoError(t, db.Callback().Delete().Remove(deleteHook))
		require.NoError(t, db.Callback().Query().Remove(queryHook))
	}()

	deleted := make(chan *httptest.ResponseRecorder, 1)
	created := make(chan *httptest.ResponseRecorder, 2)
	deleteBody := mustJSONBody(t, map[string]uint{"id": original.ID})
	requests.Go(func() { deleted <- postRequest("/admin/v1/todo/group/delete", &deleteBody) })
	awaitFileQuery(t, deleteWritten)
	for _, name := range []string{original.Name, " " + equalName + " "} {
		body := mustJSONBody(t, map[string]string{"name": name})
		requests.Go(func() { created <- postRequest(create, &body) })
	}
	awaitFileQuery(t, nameReads)
	awaitFileQuery(t, nameReads)
	for _, request := range []struct {
		name   string
		bearer string
	}{{neighbor, authorization}, {original.Name, another.bearer}} {
		body := mustJSONBody(t, map[string]string{"name": request.name})
		done := make(chan *httptest.ResponseRecorder, 1)
		requests.Go(func() { done <- performRequest(http.MethodPost, create, &body, request.bearer) })
		result := awaitTodoGroupNameResult(t, done)
		require.Equal(t, e.SUCCESS, result.Code, result.Msg)
	}
	select {
	case rec := <-created:
		t.Fatalf("同名分组未等待原分组删除: %s", rec.Body.String())
	default:
	}

	resume()
	removed := awaitTodoGroupNameResult(t, deleted)
	require.Equal(t, e.SUCCESS, removed.Code, removed.Msg)
	var codes []int
	for range 2 {
		result := awaitTodoGroupNameResult(t, created)
		codes = append(codes, result.Code)
		if result.Code == e.InvalidParameter {
			require.Equal(t, "分组名称已存在", result.Msg)
		}
	}
	require.ElementsMatch(t, []int{e.SUCCESS, e.InvalidParameter}, codes)
	var groups []model.UserTodoGroup
	require.NoError(t, db.Where("user_id = ? AND name = ?", original.UserID, equalName).Find(&groups).Error)
	require.Len(t, groups, 1)
	require.NotEqual(t, original.ID, groups[0].ID)
	require.Contains(t, []string{original.Name, equalName}, groups[0].Name)
}

// TestTodoGroupCreateDoesNotWaitForMove 验证同名判重只读名称索引，移组持有分组主键时不会阻塞。
func TestTodoGroupCreateDoesNotWaitForMove(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	name := uniqueCompactTestName("group_move_name")
	group := model.UserTodoGroup{UserID: global.SuperAdminId, Name: name}
	require.NoError(t, db.Create(&group).Error)
	item := model.UserTodo{AssigneeID: group.UserID, Title: name, SourceType: model.TodoSourceManual, SourceKey: name}
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Delete(&item).Error)
		require.NoError(t, db.Delete(&group).Error)
	})
	require.NoError(t, db.Create(&item).Error)
	moveLocked, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	pause := sync.OnceFunc(func() { close(moveLocked); <-release })
	const hook = "test:todo_move_holds_group_primary"
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
		lock, _ := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
		if tx.Statement.Table == "user_todo_groups" && lock.Strength == "UPDATE" && tx.Error == nil {
			pause()
		}
	}))
	var requests sync.WaitGroup
	defer func() {
		resume()
		requests.Wait()
		require.NoError(t, db.Callback().Query().Remove(hook))
	}()
	moveBody := mustJSONBody(t, map[string]uint{"id": item.ID, "group_id": group.ID})
	moved := make(chan *httptest.ResponseRecorder, 1)
	requests.Go(func() { moved <- postRequest("/admin/v1/todo/group/move", &moveBody) })
	awaitFileQuery(t, moveLocked)
	createBody := mustJSONBody(t, map[string]string{"name": name})
	created := make(chan *httptest.ResponseRecorder, 1)
	requests.Go(func() { created <- postRequest("/admin/v1/todo/group/create", &createBody) })
	duplicate := awaitTodoGroupNameResult(t, created)
	require.Equal(t, e.InvalidParameter, duplicate.Code)
	require.Equal(t, "分组名称已存在", duplicate.Msg)
	resume()
	result := awaitTodoGroupNameResult(t, moved)
	require.Equal(t, e.SUCCESS, result.Code, result.Msg)
	require.NoError(t, db.First(&item, item.ID).Error)
	require.Equal(t, group.ID, item.GroupID)
}

// TestTodoGroupCreateWithOlderSnapshotUsesUniqueKey 验证外层事务仍由原唯一键判断提交在旧快照之后的重名。
func TestTodoGroupCreateWithOlderSnapshotUsesUniqueKey(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	name := uniqueCompactTestName("group_snapshot")
	tx := db.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	var snapshot []model.UserTodoGroup
	require.NoError(t, tx.Where("user_id = ? AND name = ?", global.SuperAdminId, name).Find(&snapshot).Error)
	require.Empty(t, snapshot)

	group := model.UserTodoGroup{UserID: global.SuperAdminId, Name: name}
	require.NoError(t, db.Create(&group).Error)
	t.Cleanup(func() { require.NoError(t, db.Delete(&group).Error) })
	_, err := todo.NewServiceWithDB(tx).CreateGroup(t.Context(), group.UserID, name)
	var business *e.BusinessError
	require.ErrorAs(t, err, &business)
	require.Equal(t, e.InvalidParameter, business.GetCode())
	require.Equal(t, "分组名称已存在", business.GetMessage())
	require.NoError(t, tx.Commit().Error)
}

func awaitTodoGroupNameResult(t *testing.T, done <-chan *httptest.ResponseRecorder) *response.Result {
	t.Helper()
	select {
	case rec := <-done:
		return decodeResult(t, rec)
	case <-time.After(4 * time.Second):
		t.Fatal("等待待办分组响应超时")
		return nil
	}
}
