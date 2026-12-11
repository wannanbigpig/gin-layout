package admin_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/admin"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestOpenWorkOrderResponsibilityTransfer 验证删账号保护、转移授权、申请人不变及补充待办跟随现责任人。
func TestOpenWorkOrderResponsibilityTransfer(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	f := orderFixture{t, db}
	dept, otherDept := f.dept(), f.dept()
	applicant := orderUser(t, db, dept)
	nextApplicant := orderUser(t, db, dept)
	worker := orderUser(t, db, dept)
	manager := orderUser(t, db, dept)
	outsider := orderUser(t, db, otherDept)
	// 岗位初始化复用真实权限同步，避免消耗本包共用管理员的任岗接口额度。
	adminService := admin.NewAdminUserService()
	adminService.SetAdminUserId(global.SuperAdminId)
	bind := func(user orderAccount, deptID uint, positions ...uint) {
		t.Helper()
		_, err := adminService.BindPosition(&form.UserBindPosition{
			UserPositions: form.UserPositions{UserID: user.id}, DeptID: deptID, PositionIDs: positions,
		})
		require.NoError(t, err)
	}
	requester := f.position("list", "submit")
	bind(applicant, dept, requester)
	bind(nextApplicant, dept, requester)
	bind(worker, dept, f.position("list", "approve", "return"), requester)
	transfer := f.position("department", "transfer")
	bind(manager, dept, transfer)
	bind(outsider, otherDept, transfer, requester)
	definition := model.WorkflowDefinition{DepartmentIDs: []uint{dept}, Nodes: []model.WorkflowNode{
		{Name: "指定审批", DeptMode: "applicant", AssigneeMode: "person", UserID: worker.id},
	}}
	template := model.Workflow{Code: uniqueCompactTestName("wotransfer"), Name: "移交审批", Enabled: true, Version: 1, Draft: definition}
	require.NoError(t, db.Create(&template).Error)
	version := model.WorkflowVersion{WorkflowID: template.ID, Number: 1, Name: template.Name, Definition: definition}
	require.NoError(t, db.Create(&version).Error)
	require.NoError(t, db.Model(&template).Update("published_version_id", version.ID).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Delete(&version).Error)
		require.NoError(t, db.Delete(&template).Error)
	})

	const base = "/admin/v1/work-order/"
	const deleteUser = "/admin/v1/admin-user/delete"
	title := uniqueCompactTestName("申请责任移交")
	files := make([]model.UploadFiles, 2)
	for i := range files {
		files[i] = model.UploadFiles{
			UID: applicant.id, UUID: strings.ReplaceAll(uuid.NewString(), "-", ""), OriginName: fmt.Sprintf("处理凭证%d.pdf", i),
			UploadStatus: model.UploadStatusUploaded, StorageStatus: model.StorageStatusStored,
		}
	}
	require.NoError(t, db.Create(&files).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Delete(&files).Error)
	})
	order := f.call(http.MethodPost, base+"submit", applicant.bearer, map[string]any{
		"template_id": template.ID, "dept_id": dept, "title": title,
		"attachment_uuids": []string{files[0].UUID},
	}, e.SUCCESS)
	id := uint(order["id"].(float64))
	f.cleanupOrder(id)
	f.call(http.MethodPost, deleteUser, authorization, map[string]any{"id": worker.id}, e.UserHasOpenWorkOrders)
	f.call(http.MethodPost, deleteUser, authorization, map[string]any{"id": applicant.id}, e.UserHasOpenWorkOrders)

	returned := f.call(http.MethodPost, base+"return", worker.bearer, map[string]any{
		"id": id, "version": order["version"], "reason": "请补充资料",
	}, e.SUCCESS)
	optPath := fmt.Sprintf("%stransfer-options?id=%d", base, id)
	f.call(http.MethodGet, optPath, outsider.bearer, nil, e.NotFound)
	options := f.call(http.MethodGet, optPath, manager.bearer, nil, e.SUCCESS)["users"].([]any)
	require.Len(t, options, 1)
	require.EqualValues(t, nextApplicant.id, options[0].(map[string]any)["id"])

	transferForm := map[string]any{"id": id, "version": returned["version"], "responsible_id": worker.id, "reason": "原申请人即将离岗"}
	f.call(http.MethodPost, base+"transfer", manager.bearer, transferForm, e.InvalidParameter)
	transferForm["responsible_id"] = nextApplicant.id
	f.call(http.MethodPost, base+"transfer", outsider.bearer, transferForm, e.AuthorizationErr)
	transferred := transferWhileDeletingRecipient(t, db, manager.bearer, id, nextApplicant.id, transferForm)
	f.call(http.MethodPost, base+"transfer", manager.bearer, transferForm, e.InvalidParameter)
	path := fmt.Sprintf("%sdetail?id=%d", base, id)
	f.call(http.MethodGet, path, applicant.bearer, nil, e.NotFound)
	detail := f.call(http.MethodGet, path, nextApplicant.bearer, nil, e.SUCCESS)
	require.EqualValues(t, applicant.id, detail["applicant_id"])
	require.EqualValues(t, nextApplicant.id, detail["responsible_id"])
	require.Contains(t, detail["allowed_actions"], "resubmit")
	history := detail["history"].([]any)
	last := history[len(history)-1].(map[string]any)
	require.Equal(t, "transfer", last["action"])
	require.EqualValues(t, nextApplicant.id, last["assignee_id"])
	require.EqualValues(t, applicant.id, history[0].(map[string]any)["actor_id"])

	var pending, canceled model.UserTodo
	key := fmt.Sprintf("supplement:%d", id)
	require.NoError(t, db.Where("source_type = ? AND source_key = ? AND assignee_id = ?", "work_order", key, nextApplicant.id).Take(&pending).Error)
	require.Equal(t, model.TodoStatusPending, pending.Status)
	require.NoError(t, db.Where("source_type = ? AND source_key = ? AND assignee_id = ?", "work_order", key, applicant.id).Take(&canceled).Error)
	require.Equal(t, model.TodoStatusCanceled, canceled.Status)

	f.call(http.MethodPost, deleteUser, authorization, map[string]any{"id": applicant.id}, e.SUCCESS)
	f.call(http.MethodPost, deleteUser, authorization, map[string]any{"id": nextApplicant.id}, e.UserHasOpenWorkOrders)
	resubmit := map[string]any{"id": id, "version": transferred["version"], "title": title, "attachment_uuids": []string{files[1].UUID}}
	f.call(http.MethodPost, base+"resubmit", nextApplicant.bearer, resubmit, e.InvalidParameter)
	resubmit["attachment_uuids"] = []string{files[0].UUID}
	f.call(http.MethodPost, base+"resubmit", nextApplicant.bearer, resubmit, e.SUCCESS)
	attachments := f.call(http.MethodGet, path, nextApplicant.bearer, nil, e.SUCCESS)["attachments"].([]any)
	require.Len(t, attachments, 1)
	require.Equal(t, files[0].UUID, attachments[0].(map[string]any)["uuid"])
	require.NoError(t, db.First(&pending, pending.ID).Error)
	require.Equal(t, model.TodoStatusCompleted, pending.Status)
}

// transferWhileDeletingRecipient 验证删除等待移交事务提交后才判断是否仍有未办结工单。
func transferWhileDeletingRecipient(t *testing.T, db *gorm.DB, bearer string, id, recipientID uint, transferForm map[string]any) map[string]any {
	t.Helper()
	orderLocked, release := make(chan struct{}), make(chan struct{})
	deleteStarted := make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	pause := sync.OnceFunc(func() { close(orderLocked); <-release })
	startDelete := sync.OnceFunc(func() { close(deleteStarted) })
	const updateHook, queryHook = "test:hold_transferred_order", "test:deletion_waits_for_order_transfer"
	require.NoError(t, db.Callback().Update().After("gorm:update").Register(updateHook, func(tx *gorm.DB) {
		if order, ok := tx.Statement.Dest.(*model.WorkOrder); ok && order.ID == id && order.ResponsibleID == recipientID && tx.Error == nil {
			pause()
		}
	}))
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(queryHook, func(tx *gorm.DB) {
		if lock, ok := tx.Statement.Clauses["FOR"].Expression.(clause.Locking); ok && lock.Strength == "UPDATE" && tx.Statement.Table == "permission_policy_versions" {
			startDelete()
		}
	}))
	var requests sync.WaitGroup
	defer func() {
		resume()
		requests.Wait()
		require.NoError(t, db.Callback().Update().Remove(updateHook))
		require.NoError(t, db.Callback().Query().Remove(queryHook))
	}()
	transferBody := mustJSONBody(t, transferForm)
	deleteBody := mustJSONBody(t, map[string]any{"id": recipientID})
	transferResult, deleteResult := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	requests.Go(func() {
		transferResult <- performRequest(http.MethodPost, "/admin/v1/work-order/transfer", &transferBody, bearer)
	})
	awaitFileQuery(t, orderLocked)
	requests.Go(func() { deleteResult <- postRequest("/admin/v1/admin-user/delete", &deleteBody) })
	awaitFileQuery(t, deleteStarted)
	select {
	case deleted := <-deleteResult:
		t.Fatalf("删除账号在工单移交提交前返回: %s", deleted.Body.String())
	case <-time.After(60 * time.Millisecond):
	}
	resume()
	transferred := awaitArticleTagResult(t, transferResult)
	require.Equal(t, e.SUCCESS, transferred.Code, transferred.Msg)
	deleted := awaitArticleTagResult(t, deleteResult)
	require.Equal(t, e.UserHasOpenWorkOrders, deleted.Code, deleted.Msg)
	return transferred.Data.(map[string]any)
}
