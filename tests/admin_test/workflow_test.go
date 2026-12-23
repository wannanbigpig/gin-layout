package admin_test

import (
	"database/sql"
	"fmt"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/workflow"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestWorkflowDraftPublicationAndDisable 从真实路由编辑并发布两版，在关闭入口后回读旧版本。
func TestWorkflowDraftPublicationAndDisable(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	const endpoint = "/admin/v1/workflow/"
	code := uniqueCompactTestName("flow")
	post := func(route string, p map[string]any, want int) map[string]any {
		t.Helper()
		body := mustJSONBody(t, p)
		r := postRequest(endpoint+route, &body)
		out := decodeResult(t, r)
		require.Equal(t, want, out.Code, "%s: %s", route, r.Body.String())
		return out.Data.(map[string]any)
	}
	get := func(route string, query url.Values) map[string]any {
		t.Helper()
		r := getRequest(endpoint+route, &query)
		out := decodeResult(t, r)
		require.Equal(t, e.SUCCESS, out.Code, "%s: %s", route, r.Body.String())
		return out.Data.(map[string]any)
	}
	// 不依赖组织名称；默认管理员是部门 1 的有效成员，模拟固定人员节点。
	initial := model.WorkflowDefinition{DepartmentIDs: []uint{1}, Fields: []model.WorkflowField{{Key: "amount", Label: "金额", Type: "money", Required: true}}, Nodes: []model.WorkflowNode{{Name: "部门主管", DeptMode: "applicant", AssigneeMode: "position"}}}
	created := post("save", map[string]any{"code": code, "name": "测试报销", "draft": initial}, e.SUCCESS)
	id := uint(created["id"].(float64))
	t.Cleanup(func() {
		require.NoError(t, db.Where("workflow_id=?", id).Delete(&model.WorkflowVersion{}).Error)
		require.NoError(t, db.Delete(&model.Workflow{}, id).Error)
	})
	q := url.Values{"id": {strconv.Itoa(int(id))}}
	require.Equal(t, false, created["enabled"])
	require.Equal(t, float64(0), created["published_version_id"])
	require.Equal(t, float64(1), get("list", url.Values{"keyword": {code}})["total"])
	require.Equal(t, code, get("detail", q)["code"])
	require.Empty(t, get("versions", q)["versions"])
	previewQ := url.Values{"id": q["id"], "dept_id": {"1"}}
	require.Equal(t, false, get("preview", previewQ)["ready"])
	post("publish", map[string]any{"id": id, "version": 1}, e.InvalidParameter)
	options := get("options", url.Values{"dept_id": {"1"}})
	require.NotEmpty(t, options["departments"])
	require.NotEmpty(t, options["users"])
	for _, u := range options["users"].([]any) {
		require.Equal(t, float64(1), u.(map[string]any)["dept_id"])
	}

	initial.Nodes = []model.WorkflowNode{{Name: "主管确认", DeptMode: "applicant", AssigneeMode: "department"}, {Name: "指定财务审核", DeptMode: "fixed", DeptID: 1, AssigneeMode: "person", UserID: 1}}
	save := func(version int, name string, d model.WorkflowDefinition, want int) map[string]any {
		return post("save", map[string]any{"id": id, "version": version, "code": code, "name": name, "draft": d}, want)
	}
	save(1, "第一版", initial, e.SUCCESS)
	preview := get("preview", previewQ)
	require.Equal(t, true, preview["ready"])
	require.Len(t, preview["nodes"], 2)
	published := post("publish", map[string]any{"id": id, "version": 2}, e.SUCCESS)
	oldID := uint(published["published_version_id"].(float64))
	require.True(t, published["enabled"].(bool))
	second := initial
	second.Nodes = []model.WorkflowNode{{Name: "更新后的节点", DeptMode: "fixed", DeptID: 1, AssigneeMode: "person", UserID: 1}}
	save(2, "过期编辑", second, e.InvalidParameter)
	save(3, "第二版", second, e.SUCCESS)
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		v, e1 := workflow.LoadPublished(tx, id, 1)
		if e1 != nil {
			return e1
		}
		require.Equal(t, oldID, v.ID)
		require.Equal(t, "第一版", v.Name)
		require.Len(t, v.Definition.Nodes, 2)
		return nil
	}))
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		// 工单查完发起资格后已有一致读快照，期间的新发布应仍能从当前指针读取。
		var before model.Workflow
		require.NoError(t, tx.First(&before, id).Error)
		require.Equal(t, oldID, before.PublishedVersionID)
		published := post("publish", map[string]any{"id": id, "version": 4}, e.SUCCESS)
		v, err := workflow.LoadPublished(tx, id, 1)
		if err != nil {
			return err
		}
		require.Equal(t, uint(published["published_version_id"].(float64)), v.ID)
		require.Equal(t, "第二版", v.Name)
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}))
	history := get("versions", q)["versions"].([]any)
	require.Len(t, history, 2)
	require.Equal(t, "第二版", history[0].(map[string]any)["name"])
	require.Equal(t, "第一版", history[1].(map[string]any)["name"])
	post("disable", map[string]any{"id": id, "version": 5}, e.SUCCESS)
	require.Error(t, db.Transaction(func(tx *gorm.DB) error { _, err := workflow.LoadPublished(tx, id, 1); return err }))
	oldVersion, err := workflow.LoadVersion(db, oldID)
	require.NoError(t, err)
	require.Equal(t, "第一版", oldVersion.Name)
}

// TestWorkflowPresetSeeds 校验安装生成的业务模板与各自预设的节点顺序。
func TestWorkflowPresetSeeds(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	// 生产可以编辑这些模板，集成测试只读核对初始化时的固定标识与可回放快照。
	for _, code := range []string{"leave", "expense", "purchase", "collaboration"} {
		var row model.Workflow
		require.NoError(t, db.Where("code=?", code).First(&row).Error)
		if row.Version == 1 {
			require.False(t, row.Enabled)
			require.Zero(t, row.PublishedVersionID)
			require.NotEmpty(t, row.Draft.Fields)
			require.NotEmpty(t, row.Draft.Nodes)
		}
	}
}

// TestWorkflowFixedPersonBackupPreview 验证备用规则只在固定人员节点有效，发布前校验同部门的真实资格。
func TestWorkflowFixedPersonBackupPreview(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	code := uniqueCompactTestName("standby")
	job := model.Position{Code: code, Name: code, Status: 1}
	require.NoError(t, db.Create(&job).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Where("position_id=?", job.ID).Delete(&model.AdminUserPositionMap{}).Error)
		require.NoError(t, db.Unscoped().Delete(&job).Error)
	})
	role := model.Role{Code: code, Name: code, DataScope: 1, Status: 1}
	require.NoError(t, db.Create(&role).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Where("role_id=?", role.ID).Delete(&model.RoleMenuMap{}).Error)
		require.NoError(t, db.Where("role_id=?", role.ID).Delete(&model.PositionRoleMap{}).Error)
		require.NoError(t, db.Unscoped().Delete(&role).Error)
	})
	require.NoError(t, db.Create(&model.PositionRoleMap{PositionID: job.ID, RoleID: role.ID}).Error)
	require.NoError(t, db.Create(&model.RoleMenuMap{RoleId: role.ID, MenuId: findMenuByCode(t, "workOrder:approve").ID}).Error)
	require.NoError(t, db.Create(&model.RoleMenuMap{RoleId: role.ID, MenuId: findMenuByCode(t, "workOrder:claim").ID}).Error)
	backup := orderUser(t, db, 1)
	node := model.WorkflowNode{Name: "财务主管确认", DeptMode: "fixed", DeptID: 1, AssigneeMode: "person", UserID: 1, BackupPositionID: job.ID}
	p := form.WorkflowSave{Code: code, Name: code, Draft: model.WorkflowDefinition{DepartmentIDs: []uint{1}, Nodes: []model.WorkflowNode{node}}}
	svc := workflow.NewService()
	saved, err := svc.Save(t.Context(), access.DataScopeInput{UID: 1, IsSuperAdmin: true}, &p)
	require.NoError(t, err)
	id := saved.ID
	t.Cleanup(func() {
		require.NoError(t, db.Where("workflow_id=?", id).Delete(&model.WorkflowVersion{}).Error)
		require.NoError(t, db.Delete(&model.Workflow{}, id).Error)
	})
	action := form.WorkflowAction{ID: id, Version: saved.Version}
	// 相同岗位尚无人任职时，主审仍然合格，发布校验会点名空缺的备用岗。
	pr, err := svc.Preview(t.Context(), id, 1)
	require.NoError(t, err)
	require.False(t, pr.Ready)
	require.Len(t, pr.Nodes[0].Candidates, 1)
	_, err = svc.Publish(t.Context(), access.DataScopeInput{UID: 1, IsSuperAdmin: true}, &action)
	require.Error(t, err)
	require.NoError(t, db.Create(&model.AdminUserPositionMap{UID: backup.id, DeptID: 1, PositionID: job.ID}).Error)
	pr, err = svc.Preview(t.Context(), id, 1)
	require.NoError(t, err)
	require.True(t, pr.Ready)
	require.Len(t, pr.Nodes[0].Candidates, 1)
	require.Equal(t, uint(1), pr.Nodes[0].Candidates[0].ID)
	require.Len(t, pr.Nodes[0].BackupCandidates, 1)
	require.Equal(t, backup.id, pr.Nodes[0].BackupCandidates[0].ID)
	pub, err := svc.Publish(t.Context(), access.DataScopeInput{UID: 1, IsSuperAdmin: true}, &action)
	require.NoError(t, err)
	snapshot, err := workflow.LoadVersion(db, pub.PublishedVersionID)
	require.NoError(t, err)
	require.Equal(t, uint(1), snapshot.Definition.Nodes[0].UserID)
	require.Equal(t, job.ID, snapshot.Definition.Nodes[0].BackupPositionID)
	// 模板草稿允许修正主审，不能把固定人的备用设置挪用成普通部门或岗位节点的授权。
	p.ID, p.Version = id, pub.Version
	p.Draft.Nodes[0].AssigneeMode = "department"
	p.Draft.Nodes[0].UserID = 0
	_, err = svc.Save(t.Context(), access.DataScopeInput{UID: 1, IsSuperAdmin: true}, &p)
	require.Error(t, err)
}

// TestWorkflowPublishingRevokedWithPosition 验证任岗授予的全局模板权限会在原登录会话中收回。
func TestWorkflowPublishingRevokedWithPosition(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	operator := orderUser(t, db, 1)
	code := uniqueCompactTestName("workflowadmin")
	job := model.Position{Code: code, Name: code, Status: 1}
	role := model.Role{Code: code, Name: code, Status: 1, DataScope: 1}
	require.NoError(t, db.Create(&job).Error)
	require.NoError(t, db.Create(&role).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Where("position_id=?", job.ID).Delete(&model.AdminUserPositionMap{}).Error)
		require.NoError(t, db.Where("position_id=?", job.ID).Delete(&model.PositionRoleMap{}).Error)
		require.NoError(t, db.Where("role_id=?", role.ID).Delete(&model.RoleMenuMap{}).Error)
		require.NoError(t, db.Unscoped().Delete(&job).Error)
		require.NoError(t, db.Unscoped().Delete(&role).Error)
	})
	require.NoError(t, db.Create(&model.PositionRoleMap{PositionID: job.ID, RoleID: role.ID}).Error)
	for _, menu := range []string{"workFlow:save", "workFlow:publish", "workFlow:disable", "workFlow:delete"} {
		require.NoError(t, db.Create(&model.RoleMenuMap{RoleId: role.ID, MenuId: findMenuByCode(t, menu).ID}).Error)
	}
	post := func(path, bearer string, body any, want int) map[string]any {
		t.Helper()
		b := mustJSONBody(t, body)
		r := performRequest("POST", "/admin/v1/"+path, &b, bearer)
		res := decodeResult(t, r)
		require.Equal(t, want, res.Code, "%s: %s", path, r.Body.String())
		return res.Data.(map[string]any)
	}
	bind := func(ids []uint) {
		post("admin-user/bind-position", authorization, map[string]any{"user_id": operator.id, "dept_id": 1, "position_ids": ids}, e.SUCCESS)
	}
	bind([]uint{job.ID})
	config := model.WorkflowDefinition{DepartmentIDs: []uint{1}, Nodes: []model.WorkflowNode{{Name: "主管", DeptMode: "fixed", DeptID: 1, AssigneeMode: "person", UserID: 1}}}
	created := post("workflow/save", operator.bearer, form.WorkflowSave{Code: code, Name: code, Draft: config}, e.SUCCESS)
	id := uint(created["id"].(float64))
	t.Cleanup(func() {
		require.NoError(t, db.Where("workflow_id=?", id).Delete(&model.WorkflowVersion{}).Error)
		require.NoError(t, db.Delete(&model.Workflow{}, id).Error)
	})
	post("workflow/publish", operator.bearer, form.WorkflowAction{ID: id, Version: 1}, e.SUCCESS)
	before, err := casbinx.PermissionVersionInTx(db)
	require.NoError(t, err)
	bind([]uint{})
	// 同一 token 后续访问被拒绝；另外重放撤岗前已通过中间件的请求上下文，校验提交时也不会越过版本检查。
	for _, action := range []string{"save", "publish", "disable", "delete"} {
		params := form.WorkflowAction{ID: id, Version: 2}
		ctx := access.WithVerifiedPermission(t.Context(), "POST", "/admin/v1/workflow/"+action, before)
		svc := workflow.NewService()
		switch action {
		case "save":
			save := form.WorkflowSave{ID: id, Version: 2, Code: code, Name: "被撤权的修改", Draft: config}
			post("workflow/save", operator.bearer, save, e.AuthorizationErr)
			_, err = svc.Save(ctx, access.DataScopeInput{UID: operator.id}, &save)
		case "publish":
			post("workflow/publish", operator.bearer, params, e.AuthorizationErr)
			_, err = svc.Publish(ctx, access.DataScopeInput{UID: operator.id}, &params)
		case "delete":
			post("workflow/delete", operator.bearer, params, e.AuthorizationErr)
			err = svc.Delete(ctx, access.DataScopeInput{UID: operator.id}, &params)
		case "disable":
			post("workflow/disable", operator.bearer, params, e.AuthorizationErr)
			_, err = svc.Disable(ctx, access.DataScopeInput{UID: operator.id}, &params)
		}
		var denied *e.BusinessError
		require.ErrorAs(t, err, &denied)
		require.Equal(t, e.AuthorizationErr, denied.GetCode())
	}
	detail, err := workflow.NewService().Detail(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, code, detail.Name)
	require.True(t, detail.Enabled)
	require.Equal(t, uint(2), detail.Version)
}

// TestWorkflowRechecksSecondarySuperAdmin 让身份声明早于降权的会话保持有效，复核写入时取当前身份。
func TestWorkflowRechecksSecondarySuperAdmin(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	code := uniqueCompactTestName("flowsecondary")
	account := model.AdminUser{Username: code, Nickname: code, CountryCode: "86", Status: 1, IsSuperAdmin: 1}
	require.NoError(t, db.Create(&account).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&account).Error) })
	claims := token.NewAdminCustomClaims(&account)
	bearer, err := token.Generate(claims)
	require.NoError(t, err)
	session := model.AdminLoginLogs{UID: account.ID, Username: account.Username, JwtID: claims.ID, LoginStatus: model.LoginStatusSuccess, Type: model.LoginTypeLogin, TokenExpires: &utils.FormatDate{Time: claims.ExpiresAt.Time}}
	require.NoError(t, db.Create(&session).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&session).Error) })
	post := func(action string, p any, want int) map[string]any {
		t.Helper()
		body := mustJSONBody(t, p)
		r := performRequest("POST", "/admin/v1/workflow/"+action, &body, "Bearer "+bearer)
		res := decodeResult(t, r)
		require.Equal(t, want, res.Code, "%s: %s", action, r.Body.String())
		return res.Data.(map[string]any)
	}
	save := form.WorkflowSave{Code: code, Name: code, Draft: model.WorkflowDefinition{Nodes: []model.WorkflowNode{{Name: "主管审批", DeptMode: "fixed", DeptID: 1, AssigneeMode: "person", UserID: 1}}}}
	created := post("save", save, e.SUCCESS)
	id := uint(created["id"].(float64))
	t.Cleanup(func() {
		require.NoError(t, db.Where("workflow_id=?", id).Delete(&model.WorkflowVersion{}).Error)
		require.NoError(t, db.Delete(&model.Workflow{}, id).Error)
	})
	post("publish", form.WorkflowAction{ID: id, Version: 1}, e.SUCCESS)
	// 保持会话记录不变，单独检验旧 claims 的特权已不能用于写事务。
	require.NoError(t, db.Model(&account).Update("is_super_admin", 0).Error)
	save.ID, save.Version, save.Name = id, 2, "已降权的修改"
	action := form.WorkflowAction{ID: id, Version: 2}
	post("save", save, e.AuthorizationErr)
	post("disable", action, e.AuthorizationErr)
	post("publish", action, e.AuthorizationErr)
	result, err := workflow.NewService().Detail(t.Context(), id)
	require.NoError(t, err)
	require.True(t, result.Enabled)
	require.Equal(t, code, result.Name)
	require.Equal(t, uint(2), result.Version)
}

// TestWorkflowApprovalQueuesRequireAHandler 从预览与发布接口验证审批、认领和指派的不同职责。
func TestWorkflowApprovalQueuesRequireAHandler(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	code := uniqueCompactTestName("reachable")
	dept := model.Department{Code: code, Name: code, Level: 1, Pids: "0"}
	job := model.Position{Code: code, Name: code, Status: 1}
	require.NoError(t, db.Create(&dept).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&dept).Error) })
	require.NoError(t, db.Create(&job).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&job).Error) })
	role := func(action string) uint {
		t.Helper()
		code := uniqueCompactTestName("reachrole")
		r := model.Role{Code: code, Name: code, Status: 1, DataScope: access.DataScopeAll}
		require.NoError(t, db.Create(&r).Error)
		t.Cleanup(func() {
			require.NoError(t, db.Where("role_id=?", r.ID).Delete(&model.AdminUserRoleMap{}).Error)
			require.NoError(t, db.Where("role_id=?", r.ID).Delete(&model.RoleMenuMap{}).Error)
			require.NoError(t, db.Unscoped().Delete(&r).Error)
		})
		require.NoError(t, db.Create(&model.RoleMenuMap{RoleId: r.ID, MenuId: findMenuByCode(t, "workOrder:"+action).ID}).Error)
		return r.ID
	}
	approveRole, assignRole, queueRole := role("approve"), role("assign"), role("department")
	primary, backup, supervisor := orderUser(t, db, dept.ID), orderUser(t, db, dept.ID), orderUser(t, db, 1)
	for _, uid := range []uint{primary.id, backup.id} {
		require.NoError(t, db.Create(&model.AdminUserRoleMap{Uid: uid, RoleId: approveRole}).Error)
	}
	require.NoError(t, db.Create(&model.AdminUserPositionMap{UID: backup.id, DeptID: dept.ID, PositionID: job.ID}).Error)
	require.NoError(t, db.Create(&model.AdminUserRoleMap{Uid: supervisor.id, RoleId: assignRole}).Error)

	check := func(n model.WorkflowNode, wantIssue string) {
		t.Helper()
		n.DeptMode, n.DeptID = "fixed", dept.ID
		code := uniqueCompactTestName("reachflow")
		save := form.WorkflowSave{Code: code, Name: code, Draft: model.WorkflowDefinition{DepartmentIDs: []uint{1}, Nodes: []model.WorkflowNode{n}}}
		savedDraft, err := workflow.NewService().Save(t.Context(), access.DataScopeInput{UID: 1, IsSuperAdmin: true}, &save)
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, db.Where("workflow_id=?", savedDraft.ID).Delete(&model.WorkflowVersion{}).Error)
			require.NoError(t, db.Delete(&model.Workflow{}, savedDraft.ID).Error)
		})
		query := url.Values{"id": {strconv.Itoa(int(savedDraft.ID))}, "dept_id": {"1"}}
		view := decodeResult(t, getRequest("/admin/v1/workflow/preview", &query))
		require.Equal(t, e.SUCCESS, view.Code)
		preview := view.Data.(map[string]any)
		require.Equal(t, wantIssue == "", preview["ready"])
		node := preview["nodes"].([]any)[0].(map[string]any)
		require.NotEmpty(t, node["candidates"])
		if n.BackupPositionID != 0 {
			require.NotEmpty(t, node["backup_candidates"])
		}
		body := mustJSONBody(t, form.WorkflowAction{ID: savedDraft.ID, Version: 1})
		published := decodeResult(t, postRequest("/admin/v1/workflow/publish", &body))
		if wantIssue == "" {
			require.Empty(t, preview["issues"])
			require.Equal(t, e.SUCCESS, published.Code, published.Msg)
			return
		}
		require.Equal(t, []any{wantIssue}, preview["issues"])
		require.Equal(t, e.InvalidParameter, published.Code)
		require.Equal(t, wantIssue, published.Msg)
		var saved model.Workflow
		require.NoError(t, db.First(&saved, savedDraft.ID).Error)
		require.False(t, saved.Enabled)
		require.Zero(t, saved.PublishedVersionID)
	}
	pool := model.WorkflowNode{Name: "部门审批", AssigneeMode: "department"}
	position := model.WorkflowNode{Name: "岗位审批", AssigneeMode: "position", PositionID: job.ID}
	person := model.WorkflowNode{Name: "固定主审", AssigneeMode: "person", UserID: primary.id}
	standby := person
	standby.BackupPositionID = job.ID
	poolIssue := func(n model.WorkflowNode) string {
		return fmt.Sprintf("“%s”在%s的候选人均无认领权限，且该部门无人同时具有部门队列查看和指派权限", n.Name, dept.Name)
	}
	for _, n := range []model.WorkflowNode{pool, position} {
		check(n, poolIssue(n))
	}
	check(person, "") // 主审自动接单，仅授审批权限即可。
	require.NoError(t, db.Create(&model.AdminUserDeptMap{Uid: supervisor.id, DeptId: dept.ID}).Error)
	check(position, poolIssue(position)) // 同部门主管仅有指派权限。
	require.NoError(t, db.Create(&model.AdminUserRoleMap{Uid: backup.id, RoleId: queueRole}).Error)
	f := orderFixture{t, db}
	f.bind(supervisor, 1, f.position("department"))
	check(position, poolIssue(position)) // 主管仅能查看其他部门的队列，本部门查看权在另一人身上。
	require.NoError(t, db.Create(&model.AdminUserRoleMap{Uid: primary.id, RoleId: assignRole}).Error)
	require.NoError(t, db.Create(&model.AdminUserRoleMap{Uid: primary.id, RoleId: queueRole}).Error)
	check(standby, fmt.Sprintf("“%s”在%s的备用岗位人员均无认领权限，除主审批人外该部门无人同时具有部门队列查看和指派权限", standby.Name, dept.Name))
	require.NoError(t, db.Create(&model.AdminUserRoleMap{Uid: supervisor.id, RoleId: queueRole}).Error)
	check(standby, "") // 主审离岗后另一位主管可将任务指派给同部门备用人员。
	check(position, "")
	require.NoError(t, db.Where("role_id=?", assignRole).Delete(&model.AdminUserRoleMap{}).Error)
	require.NoError(t, db.Create(&model.AdminUserRoleMap{Uid: backup.id, RoleId: role("claim")}).Error)
	check(standby, "")
	check(position, "")
	check(pool, "")
}

// TestWorkflowDelete 校验预置流程保护、自建草稿乐观锁及软删除后的管理入口。
func TestWorkflowDelete(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	f := orderFixture{t, db}
	const base = "/admin/v1/workflow/"
	for _, code := range []string{"leave", "expense", "purchase", "collaboration"} {
		var preset model.Workflow
		require.NoError(t, db.Where("code=?", code).First(&preset).Error)
		row := f.call("GET", fmt.Sprintf("%sdetail?id=%d", base, preset.ID), authorization, nil, e.SUCCESS)
		require.Equal(t, true, row["is_preset"])
		f.call("POST", base+"delete", authorization, form.WorkflowAction{ID: preset.ID, Version: preset.Version}, e.InvalidParameter)
	}
	code := uniqueCompactTestName("flow_remove")
	draft := model.WorkflowDefinition{Nodes: []model.WorkflowNode{{Name: "审批", DeptMode: "applicant", AssigneeMode: "department"}}}
	saved := f.call("POST", base+"save", authorization, form.WorkflowSave{Code: code, Name: code, Draft: draft}, e.SUCCESS)
	id := uint(saved["id"].(float64))
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&model.Workflow{}, id).Error) })
	require.Equal(t, false, saved["is_preset"])
	f.call("POST", base+"delete", authorization, form.WorkflowAction{ID: id, Version: 2}, e.InvalidParameter)
	f.call("POST", base+"delete", authorization, form.WorkflowAction{ID: id, Version: 1}, e.SUCCESS)
	var deleted model.Workflow
	require.NoError(t, db.Unscoped().First(&deleted, id).Error)
	require.NotZero(t, deleted.DeletedAt)
	require.EqualValues(t, 2, deleted.Version)
	list := f.call("GET", base+"list?keyword="+code, authorization, nil, e.SUCCESS)
	require.Zero(t, list["total"])
	f.call("GET", fmt.Sprintf("%sdetail?id=%d", base, id), authorization, nil, e.NotFound)
	f.call("POST", base+"publish", authorization, form.WorkflowAction{ID: id, Version: 2}, e.NotFound)
}
