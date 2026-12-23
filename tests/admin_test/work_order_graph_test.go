package admin_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/admin"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func TestWorkOrderGraphRejection(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	f := orderFixture{t, db}
	dept := f.dept()
	owner, first, last := orderUser(t, db, dept), orderUser(t, db, dept), orderUser(t, db, dept)
	// 测试准备复用任岗服务和权限同步，避免耗尽全包共用的任岗接口额度。
	users := admin.NewAdminUserService()
	users.SetAdminUserId(global.SuperAdminId)
	bind := func(user orderAccount, position uint) {
		t.Helper()
		_, err := users.BindPosition(&form.UserBindPosition{
			UserPositions: form.UserPositions{UserID: user.id}, DeptID: dept, PositionIDs: []uint{position},
		})
		require.NoError(t, err)
	}
	bind(owner, f.position("list", "submit"))
	review := f.position("list", "approve", "reject")
	bind(first, review)
	bind(last, review)
	def := model.WorkflowDefinition{DepartmentIDs: []uint{dept}, Nodes: []model.WorkflowNode{
		{Key: "b", Name: "复核", DeptMode: "applicant", AssigneeMode: "person", UserID: last.id},
		{Key: "a", Name: "初审", DeptMode: "applicant", AssigneeMode: "person", UserID: first.id},
		{Key: "c", Name: "终审", DeptMode: "applicant", AssigneeMode: "person", UserID: last.id},
	}, Graph: &model.WorkflowGraph{Edges: []model.WorkflowEdge{
		{Source: "apply", Target: "a", Action: "approve"},
		{Source: "a", Target: "b", Action: "approve"},
		{Source: "b", Target: "c", Action: "approve"},
		{Source: "c", Target: "end", Action: "approve"},
		{Source: "c", Target: "a", Action: "reject", SourceAnchor: &model.WorkflowAnchor{Side: "left", Offset: 0.7}, TargetAnchor: &model.WorkflowAnchor{Side: "bottom", Offset: 0.3}},
		{Source: "b", Target: "end", Action: "reject"},
		{Source: "a", Target: "apply", Action: "reject"},
	}}}
	const flow = "/admin/v1/workflow/"
	const base = "/admin/v1/work-order/"
	template := f.call("POST", flow+"save", authorization, map[string]any{"name": "多次审批", "code": uniqueCompactTestName("wo_graph"), "draft": def}, 0)
	tid := uint(template["id"].(float64))
	t.Cleanup(func() {
		assert.NoError(t, db.Where("workflow_id=?", tid).Delete(&model.WorkflowVersion{}).Error)
		assert.NoError(t, db.Unscoped().Delete(&model.Workflow{}, tid).Error)
	})
	saved := template["draft"].(map[string]any)["graph"].(map[string]any)["edges"].([]any)[4].(map[string]any)
	assert.Equal(t, map[string]any{"side": "left", "offset": 0.7}, saved["source_anchor"])
	assert.Equal(t, map[string]any{"side": "bottom", "offset": 0.3}, saved["target_anchor"])
	published := f.call("POST", flow+"publish", authorization, map[string]any{"id": tid, "version": template["version"]}, 0)
	remove := func(want int) {
		f.call("POST", flow+"delete", authorization, map[string]any{"id": tid, "version": published["version"]}, want)
	}
	start := func() uint {
		res := f.call("POST", base+"submit", owner.bearer, map[string]any{"template_id": tid, "dept_id": dept, "title": "费用核对"}, 0)
		id := uint(res["id"].(float64))
		f.cleanupOrder(id)
		return id
	}
	id := start()
	remove(e.InvalidParameter)
	detail := func(user orderAccount) map[string]any {
		return f.call("GET", fmt.Sprintf("%sdetail?id=%d", base, id), user.bearer, nil, 0)
	}
	act := func(user orderAccount, action string) {
		t.Helper()
		f.call("POST", base+action, user.bearer, map[string]any{"id": id, "version": detail(user)["version"], "reason": "核对金额", "title": "已补充"}, 0)
	}
	require.Equal(t, "初审", detail(first)["step_name"])
	act(first, "approve")
	act(last, "approve")
	require.Equal(t, "初审", detail(last)["reject_to_node"])
	act(last, "reject")
	row := detail(first)
	require.EqualValues(t, 1, row["status"])
	require.EqualValues(t, 1, row["step_no"])
	require.EqualValues(t, 1, row["round"])
	require.Equal(t, true, row["reject_to_applicant"])
	var steps []model.WorkOrderStep
	require.NoError(t, db.Where("order_id=?", id).Order("id").Find(&steps).Error)
	require.Len(t, steps, 4)
	require.EqualValues(t, 3, steps[2].Status)
	require.Equal(t, first.id, steps[3].AssigneeID)
	checkTodo := func(uid uint, key string, status uint8) {
		t.Helper()
		var item model.UserTodo
		require.NoError(t, db.Where("source_type='work_order' AND source_key=? AND assignee_id=?", key, uid).First(&item).Error)
		require.Equal(t, status, item.Status)
	}
	checkTodo(first.id, fmt.Sprintf("step:%d", steps[0].ID), model.TodoStatusCompleted)
	checkTodo(first.id, fmt.Sprintf("step:%d", steps[3].ID), model.TodoStatusPending)
	act(first, "approve")
	act(last, "approve")
	act(last, "reject")
	act(first, "reject")
	require.EqualValues(t, 2, detail(owner)["status"])
	remove(e.InvalidParameter)
	key := fmt.Sprintf("supplement:%d", id)
	checkTodo(owner.id, key, model.TodoStatusPending)
	act(owner, "resubmit")
	checkTodo(owner.id, key, model.TodoStatusCompleted)
	require.EqualValues(t, 2, detail(first)["round"])
	act(first, "approve")
	act(last, "approve")
	act(last, "approve")
	row = detail(owner)
	require.EqualValues(t, 3, row["status"])
	require.Len(t, row["history"], 12)
	// 显式连接结束的复核节点应按驳回办结，不得推进至终审。
	approvedID := id
	id = start()
	act(first, "approve")
	act(last, "reject")
	require.EqualValues(t, 4, detail(owner)["status"])

	remove(e.SUCCESS)
	var deleted model.Workflow
	require.NoError(t, db.Unscoped().First(&deleted, tid).Error)
	require.False(t, deleted.Enabled)
	require.NotZero(t, deleted.DeletedAt)
	f.call("POST", base+"submit", owner.bearer, map[string]any{"template_id": tid, "dept_id": dept, "title": "删除后提交"}, e.NotFound)
	require.EqualValues(t, 4, detail(owner)["status"])
	id = approvedID
	historical := detail(owner)
	require.Equal(t, "多次审批", historical["template_name"])
	require.EqualValues(t, 3, historical["status"])
	require.Len(t, historical["history"], 12)
}
