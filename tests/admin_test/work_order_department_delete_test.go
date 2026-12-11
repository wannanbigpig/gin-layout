package admin_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// TestDepartmentDeletePreservesUnfinishedWorkOrders 覆盖真实发起、退回、重提与部门删除。
func TestDepartmentDeletePreservesUnfinishedWorkOrders(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	f := orderFixture{t, db}
	applicantDept, currentDept, futureDept, unusedDept := f.dept(), f.dept(), f.dept(), f.dept()
	applicant := orderUser(t, db, applicantDept)
	handler := orderUser(t, db, currentDept, futureDept)
	f.bind(applicant, applicantDept, f.position("list", "submit"))
	handling := f.position("list", "approve", "return")
	f.bind(handler, currentDept, handling)
	f.bind(handler, futureDept, handling)
	draft := model.WorkflowDefinition{DepartmentIDs: []uint{applicantDept}, Nodes: []model.WorkflowNode{
		{Name: "初审", DeptMode: "fixed", DeptID: currentDept, AssigneeMode: "person", UserID: handler.id},
		{Name: "复审", DeptMode: "fixed", DeptID: futureDept, AssigneeMode: "person", UserID: handler.id},
	}}
	tpl := model.Workflow{Code: uniqueCompactTestName("wo_dept_guard"), Name: "部门引用校验", Enabled: true, Version: 1, Draft: draft}
	require.NoError(t, db.Create(&tpl).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Where("workflow_id = ?", tpl.ID).Delete(&model.WorkflowVersion{}).Error)
		assert.NoError(t, db.Delete(&tpl).Error)
	})
	version := model.WorkflowVersion{WorkflowID: tpl.ID, Number: 1, Name: tpl.Name, Definition: draft}
	require.NoError(t, db.Create(&version).Error)
	require.NoError(t, db.Model(&tpl).Update("published_version_id", version.ID).Error)

	const base = "/admin/v1/work-order/"
	row := f.call("POST", base+"submit", applicant.bearer, map[string]any{"template_id": tpl.ID, "dept_id": applicantDept, "title": "部门删除校验"}, 0)
	id := uint(row["id"].(float64))
	f.cleanupOrder(id)
	remove := func(deptID uint, want int) {
		t.Helper()
		f.call("POST", "/admin/v1/department/delete", authorization, map[string]any{"id": deptID}, want)
	}
	act := func(action string, bearer string, last map[string]any) map[string]any {
		t.Helper()
		return f.call("POST", base+action, bearer, map[string]any{"id": id, "version": last["version"], "title": "补充后的申请", "reason": "需要补充材料"}, 0)
	}

	// 发布指针改指新版本，现有工单仍固定在发起时采用的两步流程。
	next := model.WorkflowVersion{WorkflowID: tpl.ID, Number: 2, Name: tpl.Name, Definition: model.WorkflowDefinition{Nodes: draft.Nodes[:1]}}
	require.NoError(t, db.Create(&next).Error)
	tpl.PublishedVersionID, tpl.Draft = next.ID, next.Definition
	require.NoError(t, db.Model(&tpl).Select("published_version_id", "draft").Updates(&tpl).Error)
	remove(unusedDept, e.SUCCESS)
	remove(applicantDept, e.DepartmentCannotDelete)
	remove(currentDept, e.DepartmentCannotDelete)
	remove(futureDept, e.DepartmentCannotDelete)

	row = act("return", handler.bearer, row)
	remove(applicantDept, e.DepartmentCannotDelete)
	remove(currentDept, e.DepartmentCannotDelete)
	remove(futureDept, e.DepartmentCannotDelete)
	row = act("resubmit", applicant.bearer, row)
	row = act("approve", handler.bearer, row)
	remove(currentDept, e.DepartmentCannotDelete) // 若复审退回，重提仍需首步。
	act("approve", handler.bearer, row)
	remove(futureDept, e.SUCCESS)
}
