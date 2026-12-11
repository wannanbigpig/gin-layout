package admin_test

import (
	"fmt"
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
	"github.com/wannanbigpig/gin-layout/internal/service/admin"
	"github.com/wannanbigpig/gin-layout/internal/service/todo"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestWorkOrderCrossApprovalWaitsOnlyForCurrentTodo 验证两张工单方向相反地交接时都能完成审批并生成下一步待办。
func TestWorkOrderCrossApprovalWaitsOnlyForCurrentTodo(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	fixture := orderFixture{t, db}
	dept := fixture.dept()
	applicant, a, b := orderUser(t, db, dept), orderUser(t, db, dept), orderUser(t, db, dept)
	// 准备岗位使用实际服务，避免占用其他接口用例的任岗请求额度。
	users := admin.NewAdminUserService()
	users.SetAdminUserId(global.SuperAdminId)
	bind := func(user, position uint) {
		t.Helper()
		_, err := users.BindPosition(&form.UserBindPosition{
			UserPositions: form.UserPositions{UserID: user}, DeptID: dept,
			PositionIDs: []uint{position},
		})
		require.NoError(t, err)
	}
	bind(applicant.id, fixture.position("list", "submit"))
	handler := fixture.position("list", "approve")
	bind(a.id, handler)
	bind(b.id, handler)
	const base = "/admin/v1/work-order/"
	submit := func(first, second orderAccount) model.WorkOrder {
		t.Helper()
		definition := model.WorkflowDefinition{DepartmentIDs: []uint{dept}, Nodes: []model.WorkflowNode{
			{Name: "初审", DeptMode: "applicant", AssigneeMode: "person", UserID: first.id},
			{Name: "复审", DeptMode: "applicant", AssigneeMode: "person", UserID: second.id},
		}}
		template := model.Workflow{Code: uniqueCompactTestName("wo_lock"), Name: "并发审批", Enabled: true, Version: 1, Draft: definition}
		require.NoError(t, db.Create(&template).Error)
		version := model.WorkflowVersion{WorkflowID: template.ID, Number: 1, Name: template.Name, Definition: definition}
		require.NoError(t, db.Create(&version).Error)
		require.NoError(t, db.Model(&template).Update("published_version_id", version.ID).Error)
		t.Cleanup(func() {
			require.NoError(t, db.Delete(&version).Error)
			require.NoError(t, db.Delete(&template).Error)
		})
		result := fixture.call(http.MethodPost, base+"submit", applicant.bearer,
			map[string]any{"template_id": template.ID, "dept_id": dept, "title": template.Name}, e.SUCCESS)
		id := uint(result["id"].(float64))
		fixture.cleanupOrder(id)
		var order model.WorkOrder
		require.NoError(t, db.First(&order, id).Error)
		return order
	}
	one, two := submit(a, b), submit(b, a)
	// 让旧的部分键查询按真实数据分布选择二级索引。
	fillerKey := uniqueCompactTestName("wo_lock_fill")
	fillers := make([]model.UserTodo, 500)
	for i := range fillers {
		fillers[i] = model.UserTodo{AssigneeID: a.id + uint(i%80), Title: fillerKey,
			SourceType: model.TodoSourceManual, SourceKey: fmt.Sprintf("%s_%d", fillerKey, i), Status: model.TodoStatusPending}
	}
	require.NoError(t, db.CreateInBatches(&fillers, 100).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("title = ?", fillerKey).Delete(&model.UserTodo{}).Error)
	})
	require.NoError(t, db.Exec("ANALYZE TABLE user_todos").Error)

	// 两个审批都锁住旧待办后再放行，随后会各自写入对方名下的新待办。
	locked, release := make(chan struct{}, 2), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	const hook = "test:work_order_approval_locks_old_todo"
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
		lock, ok := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
		if ok && lock.Strength == "UPDATE" && tx.Statement.Table == "user_todos" && tx.Error == nil {
			locked <- struct{}{}
			<-release
		}
	}))
	var requests sync.WaitGroup
	defer func() {
		resume()
		requests.Wait()
		require.NoError(t, db.Callback().Query().Remove(hook))
	}()
	approve := func(order model.WorkOrder, actor orderAccount) <-chan *httptest.ResponseRecorder {
		t.Helper()
		body := mustJSONBody(t, map[string]any{"id": order.ID, "version": order.Version})
		result := make(chan *httptest.ResponseRecorder, 1)
		requests.Go(func() { result <- performRequest(http.MethodPost, base+"approve", &body, actor.bearer) })
		return result
	}
	first := approve(one, a)
	awaitFileQuery(t, locked)
	second := approve(two, b)
	awaitFileQuery(t, locked)
	resume()
	for _, result := range []<-chan *httptest.ResponseRecorder{first, second} {
		select {
		case rec := <-result:
			require.Equal(t, e.SUCCESS, decodeResult(t, rec).Code, rec.Body.String())
		case <-time.After(5 * time.Second):
			t.Fatal("工单交叉审批未完成")
		}
	}
	for _, entry := range []struct {
		order model.WorkOrder
		from  uint
		to    uint
	}{{one, a.id, b.id}, {two, b.id, a.id}} {
		var stored model.WorkOrder
		require.NoError(t, db.First(&stored, entry.order.ID).Error)
		require.NotEqual(t, entry.order.CurrentStepID, stored.CurrentStepID)
		var todos []model.UserTodo
		require.NoError(t, db.Where("source_type = ? AND action_url = ?", "work_order", fmt.Sprintf("/work/orders?id=%d", stored.ID)).Order("id").Find(&todos).Error)
		require.Len(t, todos, 2)
		require.Equal(t, entry.from, todos[0].AssigneeID)
		require.Equal(t, model.TodoStatusCompleted, todos[0].Status)
		require.Equal(t, entry.to, todos[1].AssigneeID)
		require.Equal(t, model.TodoStatusPending, todos[1].Status)
	}
}

// TestCloseBusinessTodoUsesCurrentActiveKey 验证外层事务旧快照中只有历史待办时，关闭操作仍处理最新活动待办，终态结果沿用原语义。
func TestCloseBusinessTodoUsesCurrentActiveKey(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	input := todo.BusinessTodoCloseInput{AssigneeID: 1, SourceType: "work_order", SourceKey: uniqueCompactTestName("wo_close"), Status: model.TodoStatusCompleted}
	old := model.UserTodo{AssigneeID: input.AssigneeID, SourceType: input.SourceType, SourceKey: input.SourceKey, Title: "上轮待办", Status: model.TodoStatusCanceled}
	require.NoError(t, db.Create(&old).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("source_type = ? AND source_key = ?", input.SourceType, input.SourceKey).Delete(&model.UserTodo{}).Error)
	})

	tx := db.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	var snapshot []model.UserTodo
	require.NoError(t, tx.Where("source_type = ? AND source_key = ?", input.SourceType, input.SourceKey).Find(&snapshot).Error)
	require.Len(t, snapshot, 1)
	require.Equal(t, old.ID, snapshot[0].ID)

	active := model.UserTodo{AssigneeID: input.AssigneeID, SourceType: input.SourceType, SourceKey: input.SourceKey, Title: "活动待办", Status: model.TodoStatusProcessing}
	require.NoError(t, db.Create(&active).Error)
	closed, err := todo.NewServiceWithDB(tx).CloseBusinessTodo(t.Context(), input)
	require.NoError(t, err)
	require.Equal(t, active.ID, closed.ID)
	require.Equal(t, model.TodoStatusCompleted, closed.Status)
	require.NotNil(t, closed.CompletedAt)
	require.NoError(t, tx.Commit().Error)

	svc := todo.NewServiceWithDB(db)
	again, err := svc.CloseBusinessTodo(t.Context(), input)
	require.NoError(t, err)
	require.Equal(t, active.ID, again.ID)
	input.Status = model.TodoStatusCanceled
	_, err = svc.CloseBusinessTodo(t.Context(), input)
	var business *e.BusinessError
	require.ErrorAs(t, err, &business)
	require.Equal(t, e.InvalidParameter, business.GetCode())
	require.Equal(t, "已关闭待办不允许切换终态", business.GetMessage())
	missing := input
	missing.SourceKey += "-missing"
	_, err = svc.CloseBusinessTodo(t.Context(), missing)
	require.ErrorAs(t, err, &business)
	require.Equal(t, e.NotFound, business.GetCode())
}
