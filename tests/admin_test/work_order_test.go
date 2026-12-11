package admin_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/workgrant"
)

type orderAccount struct {
	id     uint
	bearer string
}

// TestWorkOrderPoolAcquisitionPaths 验证有审批候选却没有真实领取路径时的阻塞和恢复。
func TestWorkOrderPoolAcquisitionPaths(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	f := orderFixture{t, db}
	dept, unrelated := f.dept(), f.dept()
	applicant := orderUser(t, db, dept)
	worker := orderUser(t, db, dept, unrelated)
	manager := orderUser(t, db, dept, unrelated)
	claimOnly := orderUser(t, db, dept)
	submit := f.position("list", "submit")
	approve := f.position("list", "approve")
	claim := f.position("list", "claim")
	dispatch := f.position("assign")
	queueView := f.position("department")
	f.bind(applicant, dept, submit)
	f.bind(worker, dept, approve)
	f.bind(worker, unrelated, claim)
	f.bind(manager, unrelated, dispatch, queueView)
	f.bind(claimOnly, dept, claim)
	def := model.WorkflowDefinition{DepartmentIDs: []uint{dept}, Nodes: []model.WorkflowNode{
		{Name: "指定人初审", DeptMode: "applicant", AssigneeMode: "person", UserID: worker.id},
		{Name: "岗位复核", DeptMode: "fixed", DeptID: dept, AssigneeMode: "position", PositionID: approve},
	}}
	tpl := model.Workflow{Code: uniqueCompactTestName("wo_path"), Name: "复核申请", Enabled: true, Version: 1, Draft: def}
	require.NoError(t, db.Create(&tpl).Error)
	version := model.WorkflowVersion{WorkflowID: tpl.ID, Number: 1, Name: tpl.Name, Definition: def}
	require.NoError(t, db.Create(&version).Error)
	require.NoError(t, db.Model(&tpl).Update("published_version_id", version.ID).Error)
	t.Cleanup(func() { assert.NoError(t, db.Delete(&version).Error); assert.NoError(t, db.Delete(&tpl).Error) })
	const base = "/admin/v1/work-order/"
	application := map[string]any{"template_id": tpl.ID, "dept_id": dept, "title": "审批配置校验"}
	options := f.call("GET", base+"options", applicant.bearer, nil, 0)
	require.Contains(t, options, "departments")
	require.Contains(t, options, "templates")
	f.call("GET", fmt.Sprintf("%soptions?template_id=%d", base, tpl.ID), applicant.bearer, nil, e.InvalidParameter)
	preflight := fmt.Sprintf("%soptions?template_id=%d&dept_id=%d", base, tpl.ID, dept)
	// 同部门只有审批资格，其他部门的认领/指派和本部门非候选人的认领均不能形成办理路径。
	blocked := f.call("GET", preflight, applicant.bearer, nil, 0)
	require.Equal(t, false, blocked["ready"])
	require.Contains(t, blocked["reason"], "岗位复核")
	f.call("POST", base+"submit", applicant.bearer, application, e.InvalidParameter)
	f.bind(manager, dept, dispatch)
	f.call("POST", base+"submit", applicant.bearer, application, e.InvalidParameter) // 查看权限仅来自另一部门。
	f.bind(manager, dept, dispatch, queueView)
	require.Equal(t, true, f.call("GET", preflight, applicant.bearer, nil, 0)["ready"])
	start := func() (uint, float64) {
		t.Helper()
		res := f.call("POST", base+"submit", applicant.bearer, application, 0)
		id := uint(res["id"].(float64))
		f.cleanupOrder(id)
		return id, res["version"].(float64)
	}
	action := func(w orderAccount, id uint, v float64, name string, target uint, code int) map[string]any {
		t.Helper()
		return f.call("POST", base+name, w.bearer, map[string]any{"id": id, "version": v, "reason": "审批配置校验", "assignee_id": target}, code)
	}
	checkBlocked := func(id uint, want bool) {
		t.Helper()
		detail := f.call("GET", fmt.Sprintf("%sdetail?id=%d", base, id), applicant.bearer, nil, 0)
		require.Equal(t, want, detail["blocked"])
		// 列表、动作判断使用的 Go 判定要与驱动无人提醒的 SQL 子查询保持一致。
		var reachable bool
		exists := db.Table("work_order o").Joins("JOIN work_order_step s ON s.id=o.current_step_id").Where("o.id=?", id)
		require.NoError(t, exists.Select("EXISTS (?)", workgrant.CurrentReachableCandidates(db)).Scan(&reachable).Error)
		require.Equal(t, !want, reachable)
	}
	id, v := start()
	f.bind(manager, dept, dispatch)
	checkBlocked(id, false) // 已自动指给固定人员，不要求其有认领权限。
	advanced := action(worker, id, v, "approve", 0, 0)
	v = advanced["version"].(float64)
	checkBlocked(id, true)
	var notices int64
	require.NoError(t, db.Model(&model.SysMessage{}).Where("user_id=? AND action_url=?", manager.id, fmt.Sprintf("/work/orders?id=%d", id)).Count(&notices).Error)
	require.Zero(t, notices) // 阻塞提醒只发给能从本部门队列指派的主管。
	action(worker, id, v, "claim", 0, e.AuthorizationErr)
	queue := base + "department-list?keyword=" + url.QueryEscape(application["title"].(string))
	require.Zero(t, f.call("GET", queue, manager.bearer, nil, 0)["total"])
	f.bind(manager, dept, queueView)
	action(manager, id, v, "assign", worker.id, e.AuthorizationErr) // 另一部门的指派权不能用于本队列。
	checkBlocked(id, true)
	f.bind(manager, dept, dispatch, queueView)
	checkBlocked(id, false)
	rows := f.call("GET", queue, manager.bearer, nil, 0)["data"].([]any)
	require.Len(t, rows, 1)
	row := rows[0].(map[string]any)
	require.EqualValues(t, id, row["id"])
	require.Contains(t, row["allowed_actions"], "assign")
	assigned := action(manager, uint(row["id"].(float64)), row["version"].(float64), "assign", worker.id, 0)
	f.bind(manager, dept)
	checkBlocked(id, false) // 已指派人员即使无认领权限也能完成。
	action(worker, id, assigned["version"].(float64), "approve", 0, 0)
	f.bind(worker, dept, approve, claim)
	id, v = start()
	advanced = action(worker, id, v, "approve", 0, 0)
	taken := action(worker, id, advanced["version"].(float64), "claim", 0, 0)
	f.bind(worker, dept, approve)
	checkBlocked(id, false) // 认领成功后只收回 claim，不中断仍有审批权的经办人。
	action(worker, id, taken["version"].(float64), "approve", 0, 0)
}

func orderUser(t *testing.T, db *gorm.DB, depts ...uint) orderAccount {
	t.Helper()
	name := uniqueCompactTestName("wo_user")
	u := model.AdminUser{Username: name, Nickname: name, CountryCode: "86", Status: 1}
	require.NoError(t, db.Create(&u).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Where("uid=?", u.ID).Delete(&model.AdminUserPositionMap{}).Error)
		assert.NoError(t, db.Where("uid=?", u.ID).Delete(&model.AdminUserDeptMap{}).Error)
		assert.NoError(t, access.NewPermissionSyncCoordinator().ClearUser(u.ID))
		assert.NoError(t, db.Unscoped().Delete(&u).Error)
	})
	for _, dept := range depts {
		require.NoError(t, db.Create(&model.AdminUserDeptMap{Uid: u.ID, DeptId: dept}).Error)
	}
	claims := token.NewAdminCustomClaims(&u)
	jwt, err := token.Generate(claims)
	require.NoError(t, err)
	session := model.AdminLoginLogs{UID: u.ID, Username: name, JwtID: claims.ID, LoginStatus: model.LoginStatusSuccess, Type: model.LoginTypeLogin, TokenExpires: &utils.FormatDate{Time: claims.ExpiresAt.Time}}
	require.NoError(t, db.Create(&session).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(&session).Error) })
	return orderAccount{u.ID, "Bearer " + jwt}
}

type orderFixture struct {
	t  *testing.T
	db *gorm.DB
}

func (f orderFixture) dept() uint {
	t, db := f.t, f.db
	t.Helper()
	n := uniqueCompactTestName("wo_dept")
	d := model.Department{Code: n, Name: n, Level: 1, Pids: "0"}
	require.NoError(t, db.Create(&d).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(&d).Error) })
	return d.ID
}

func (f orderFixture) position(codes ...string) uint {
	t, db := f.t, f.db
	name := uniqueCompactTestName("wo_job")
	r := model.Role{Code: name, Name: name, Status: 1, DataScope: access.DataScopeAll}
	p := model.Position{Code: name, Name: name, Status: 1}
	require.NoError(t, db.Create(&r).Error)
	require.NoError(t, db.Create(&p).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Where("position_id=?", p.ID).Delete(&model.AdminUserPositionMap{}).Error)
		assert.NoError(t, db.Where("position_id=?", p.ID).Delete(&model.PositionRoleMap{}).Error)
		assert.NoError(t, db.Where("role_id=?", r.ID).Delete(&model.RoleMenuMap{}).Error)
		assert.NoError(t, db.Unscoped().Delete(&p).Error)
		assert.NoError(t, db.Unscoped().Delete(&r).Error)
	})
	require.NoError(t, db.Create(&model.PositionRoleMap{RoleID: r.ID, PositionID: p.ID}).Error)
	for _, code := range codes {
		require.NoError(t, db.Create(&model.RoleMenuMap{RoleId: r.ID, MenuId: findMenuByCode(t, "workOrder:"+code).ID}).Error)
	}
	return p.ID
}

func (f orderFixture) call(method, path, bearer string, body any, want int) map[string]any {
	t := f.t
	t.Helper()
	var data *string
	if body != nil {
		b := mustJSONBody(t, body)
		data = &b
	}
	rec := performRequest(method, path, data, bearer)
	res := decodeResult(t, rec)
	require.Equal(t, want, res.Code, "%s %s: %s", method, path, rec.Body.String())
	return res.Data.(map[string]any)
}

func (f orderFixture) bind(w orderAccount, d uint, p ...uint) {
	t := f.t
	t.Helper()
	if p == nil {
		p = []uint{}
	}
	f.call("POST", "/admin/v1/admin-user/bind-position", authorization, map[string]any{"user_id": w.id, "dept_id": d, "position_ids": p}, 0)
}

func (f orderFixture) cleanupOrder(id uint) {
	t, db := f.t, f.db
	t.Cleanup(func() {
		assert.NoError(t, db.Exec("DELETE FROM upload_file_references WHERE owner_type='work_order_submission' AND owner_id IN (SELECT id FROM work_order_event WHERE order_id=?)", id).Error)
		assert.NoError(t, db.Unscoped().Where("action_url=? AND source_type='work_order'", fmt.Sprintf("/work/orders?id=%d", id)).Delete(&model.UserTodo{}).Error)
		assert.NoError(t, db.Unscoped().Where("action_url=? AND batch_id LIKE ?", fmt.Sprintf("/work/orders?id=%d", id), "work-order:%").Delete(&model.SysMessage{}).Error)
		assert.NoError(t, db.Where("order_id=?", id).Delete(&model.WorkOrderEvent{}).Error)
		assert.NoError(t, db.Where("order_id=?", id).Delete(&model.WorkOrderStep{}).Error)
		assert.NoError(t, db.Delete(&model.WorkOrder{}, id).Error)
	})
}

// TestWorkOrderCrossDepartmentClaimAndRevocation 驱动真实 JWT、中间件、权限绑定及工单流转。
func TestWorkOrderCrossDepartmentClaimAndRevocation(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	fixture := orderFixture{t, db}
	dept, position, call, bind := fixture.dept, fixture.position, fixture.call, fixture.bind
	sales, finance, other := dept(), dept(), dept()
	applicant, lead := orderUser(t, db, sales, finance), orderUser(t, db, sales, other)
	standbySales := orderUser(t, db, sales, other)
	handlers := []orderAccount{orderUser(t, db, finance, other), orderUser(t, db, finance, other)}
	boss := orderUser(t, db, finance)
	staffPos := position("list", "submit")
	workerPos := position("list", "claim", "approve", "reject", "return")
	managerPos := position("list", "department", "assign")
	bind(applicant, sales, staffPos)
	bind(lead, sales, workerPos)
	bind(lead, other, workerPos)
	bind(standbySales, sales, workerPos)
	bind(standbySales, other, workerPos)
	bind(boss, finance, managerPos)
	bind(applicant, finance, workerPos) // 申请人兼任财务审核岗，仍不可自审。
	for _, h := range handlers {
		bind(h, finance, workerPos)
		bind(h, other, workerPos)
	}
	def := model.WorkflowDefinition{DepartmentIDs: []uint{sales}, Fields: []model.WorkflowField{{Key: "memo", Label: "摘要", Type: "text", Required: true}}, Nodes: []model.WorkflowNode{
		{Name: "销售主管", DeptMode: "applicant", AssigneeMode: "person", UserID: lead.id},
		{Name: "财务审核", DeptMode: "fixed", DeptID: finance, AssigneeMode: "position", PositionID: workerPos},
	}}
	tpl := model.Workflow{Code: uniqueCompactTestName("wo_tpl"), Name: "跨部门报销", Enabled: true, Version: 1, Draft: def}
	require.NoError(t, db.Create(&tpl).Error)
	version := model.WorkflowVersion{WorkflowID: tpl.ID, Number: 1, Name: tpl.Name, Definition: def}
	require.NoError(t, db.Create(&version).Error)
	require.NoError(t, db.Model(&tpl).Update("published_version_id", version.ID).Error)
	t.Cleanup(func() { assert.NoError(t, db.Delete(&version).Error); assert.NoError(t, db.Delete(&tpl).Error) })
	const base = "/admin/v1/work-order/"
	call("GET", base+"options", applicant.bearer, nil, 0)
	body := new(bytes.Buffer)
	mp := multipart.NewWriter(body)
	header := textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="invoice.txt"`}, "Content-Type": {"text/plain"}}
	part, err := mp.CreatePart(header)
	require.NoError(t, err)
	_, err = part.Write([]byte("private invoice"))
	require.NoError(t, err)
	require.NoError(t, mp.Close())
	req := httptest.NewRequest("POST", base+"upload", body)
	req.Header.Set("Content-Type", mp.FormDataContentType())
	req.Header.Set("Authorization", applicant.bearer)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	up := decodeResult(t, rec)
	require.Equal(t, 0, up.Code, rec.Body.String())
	uuid := up.Data.(map[string]any)["uuid"].(string)
	var f model.UploadFiles
	require.NoError(t, db.First(&f, "uuid=?", uuid).Error)
	t.Cleanup(func() { assert.NoError(t, service.NewFileResourceService().Destroy(f.ID)) })
	title := uniqueCompactTestName("wo_req")
	application := map[string]any{"template_id": tpl.ID, "dept_id": sales, "title": title, "form_data": map[string]any{"memo": "第一轮"}, "attachment_uuids": []string{uuid}}
	application["dept_id"] = finance
	call("POST", base+"submit", applicant.bearer, application, e.AuthorizationErr)
	application["dept_id"] = sales
	write := call("POST", base+"submit", applicant.bearer, application, 0)
	id := uint(write["id"].(float64))
	query := fmt.Sprintf("?id=%d", id)
	fixture.cleanupOrder(id)
	detail := func(w orderAccount) map[string]any {
		t.Helper()
		return call("GET", base+"detail"+query, w.bearer, nil, 0)
	}
	act := func(w orderAccount, action string, v float64, reason string, assignee uint, want int) map[string]any {
		t.Helper()
		return call("POST", base+action, w.bearer, map[string]any{"id": id, "version": v, "reason": reason, "assignee_id": assignee}, want)
	}
	require.Equal(t, float64(lead.id), detail(lead)["assignee_id"])
	call("GET", base+"detail"+query, handlers[0].bearer, nil, e.NotFound)
	require.Equal(t, float64(0), call("GET", base+"list?scope=pending&keyword="+url.QueryEscape(title), handlers[1].bearer, nil, 0)["total"])
	call("GET", base+"department-list", applicant.bearer, nil, e.AuthorizationErr)
	// 精确指定个人且未设替补：即使同部门另有审批岗，也不能认领。
	bind(lead, sales)
	paused := detail(applicant)
	require.True(t, paused["blocked"].(bool))
	act(standbySales, "claim", paused["version"].(float64), "", 0, e.AuthorizationErr)
	bind(lead, sales, workerPos)
	act(lead, "approve", detail(lead)["version"].(float64), "", 0, 0)
	d := detail(applicant)
	v := d["version"].(float64)
	require.Equal(t, float64(finance), d["handling_dept_id"])
	act(applicant, "claim", v, "", 0, e.AuthorizationErr)
	candidates := call("GET", base+"candidates"+query, boss.bearer, nil, 0)["users"].([]any)
	require.Len(t, candidates, 2)
	require.Equal(t, float64(1), call("GET", base+"department-list?keyword="+url.QueryEscape(title), boss.bearer, nil, 0)["total"])
	// 使用两个独立登录的经办人在同一版本同时认领，检查数据库和待办只写一次。
	type outcome struct {
		idx  int
		code int
		raw  string
	}
	results := make(chan outcome, 2)
	start := make(chan struct{})
	payload := mustJSONBody(t, map[string]any{"id": id, "version": v})
	for i, h := range handlers {
		go func(idx int, bearer string) {
			<-start
			rec := performRequest("POST", base+"claim", &payload, bearer)
			var r struct {
				Code int `json:"code"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &r)
			results <- outcome{idx, r.Code, rec.Body.String()}
		}(i, h.bearer)
	}
	close(start)
	win := -1
	for i := 0; i < 2; i++ {
		res := <-results
		if res.code == 0 {
			require.Equal(t, -1, win, res.raw)
			win = res.idx
		} else {
			require.Contains(t, []int{e.AuthorizationErr, e.InvalidParameter}, res.code, res.raw)
		}
	}
	require.NotEqual(t, -1, win)
	old, otherHandler := handlers[win], handlers[1-win]
	d = detail(old)
	require.Equal(t, float64(old.id), d["assignee_id"])
	stale := d["version"].(float64)
	require.Equal(t, "private invoice", performRequest(http.MethodGet, base+"attachment"+query+"&uuid="+uuid, nil, old.bearer).Body.String())
	// 旧令牌仍由另一部门的同一岗位授予接口权限，必须拒绝这张财务单并取消原待办。
	bind(old, finance)
	act(old, "approve", stale, "", 0, e.AuthorizationErr)
	call("GET", base+"attachment"+query+"&uuid="+uuid, old.bearer, nil, e.NotFound)
	call("GET", base+"detail"+query, old.bearer, nil, e.NotFound)
	var task model.UserTodo
	require.NoError(t, db.Where("assignee_id=? AND source_type='work_order' AND action_url=?", old.id, "/work/orders?id="+fmt.Sprint(id)).First(&task).Error)
	require.Equal(t, uint8(model.TodoStatusCanceled), task.Status)
	// 待认领期间最后一个合格人离岗，处理主管收到一次持久提醒，其他人员没有收到该提醒。
	bind(otherHandler, finance)
	var stepID uint
	require.NoError(t, db.Model(&model.WorkOrder{}).Where("id=?", id).Pluck("current_step_id", &stepID).Error)
	notice := fmt.Sprintf("work-order:blocked:%d", stepID)
	var messages []model.SysMessage
	require.NoError(t, db.Where("batch_id=?", notice).Find(&messages).Error)
	require.Len(t, messages, 1)
	require.Equal(t, boss.id, messages[0].UserID)
	require.Equal(t, fmt.Sprintf("工单 #%d", id), messages[0].Content)
	// 未改变候选资格的后续策略同步不会为相同主管重复提醒。
	require.NoError(t, access.NewPermissionSyncCoordinator().SyncUser(old.id))
	var reminderCount int64
	require.NoError(t, db.Model(&model.SysMessage{}).Where("batch_id=?", notice).Count(&reminderCount).Error)
	require.EqualValues(t, 1, reminderCount)
	bind(otherHandler, finance, workerPos)
	d = detail(otherHandler)
	require.Zero(t, d["assignee_id"])
	require.Contains(t, d["allowed_actions"], "claim")
	taken := act(otherHandler, "claim", d["version"].(float64), "", 0, 0)
	back := act(otherHandler, "return", taken["version"].(float64), "补充发票", 0, 0)
	// 退回后将模板指向新版本并停用。原工单仍按旧版从头开始审核。
	personWithBackup := def.Nodes[0]
	personWithBackup.BackupPositionID = workerPos
	replacement := model.WorkflowVersion{WorkflowID: tpl.ID, Number: 2, Name: "新版申请", Definition: model.WorkflowDefinition{Fields: def.Fields, Nodes: []model.WorkflowNode{personWithBackup}}}
	require.NoError(t, db.Create(&replacement).Error)
	t.Cleanup(func() { assert.NoError(t, db.Delete(&replacement).Error) })
	require.NoError(t, db.Model(&tpl).Updates(map[string]any{"enabled": false, "published_version_id": replacement.ID}).Error)
	resub := map[string]any{"id": id, "version": back["version"], "title": title, "form_data": map[string]any{"memo": "第二轮"}, "attachment_uuids": []string{uuid}}
	renewed := call("POST", base+"resubmit", applicant.bearer, resub, 0)
	d = detail(lead)
	require.Equal(t, float64(2), d["round"])
	require.Equal(t, float64(1), d["step_no"])
	require.Equal(t, "第二轮", d["form_data"].(map[string]any)["memo"])
	var snapshots []string
	for _, item := range d["history"].([]any) {
		event := item.(map[string]any)
		if event["action"] == "submit" || event["action"] == "resubmit" {
			snapshots = append(snapshots, event["form_data"].(map[string]any)["memo"].(string))
		}
	}
	require.Equal(t, []string{"第一轮", "第二轮"}, snapshots)
	// 单据已发出后下游岗位出现空缺，进入该节点应阻塞；申请人本身的任岗位不能填补空岗。
	bind(otherHandler, finance)
	next := act(lead, "approve", renewed["version"].(float64), "", 0, 0)
	blocked := detail(applicant)
	require.True(t, blocked["blocked"].(bool))
	require.Equal(t, float64(0), blocked["assignee_id"])
	// 新一轮进入已空岗节点也要发提醒，首轮的去重键不能吞掉第二轮。
	require.NoError(t, db.Model(&model.WorkOrder{}).Where("id=?", id).Pluck("current_step_id", &stepID).Error)
	require.NoError(t, db.Model(&model.SysMessage{}).Where("user_id=? AND batch_id=?", boss.id, fmt.Sprintf("work-order:blocked:%d", stepID)).Count(&reminderCount).Error)
	require.EqualValues(t, 1, reminderCount)
	bind(otherHandler, finance, workerPos)
	require.False(t, detail(applicant)["blocked"].(bool))
	assigned := act(boss, "assign", next["version"].(float64), "指派财务复核", otherHandler.id, 0)
	act(otherHandler, "approve", assigned["version"].(float64), "", 0, 0)
	require.Equal(t, float64(3), detail(applicant)["status"])
	historyIndex := call("GET", base+"list?scope=handled", lead.bearer, nil, 0)
	require.Equal(t, float64(1), historyIndex["total"])
	require.Equal(t, false, historyIndex["data"].([]any)[0].(map[string]any)["can_view"])
	require.Equal(t, float64(0), call("GET", base+"list?scope=handled&status=3", lead.bearer, nil, 0)["total"])
	require.Equal(t, float64(0), call("GET", base+"list?scope=handled&keyword="+url.QueryEscape(title), applicant.bearer, nil, 0)["total"]) // 发起人从未办理此申请。
	require.NoError(t, db.Model(&tpl).Update("enabled", true).Error)
	submission := call("POST", base+"submit", applicant.bearer, application, 0)
	id = uint(submission["id"].(float64))
	fixture.cleanupOrder(id)
	query = fmt.Sprintf("?id=%d", id)
	act(standbySales, "claim", submission["version"].(float64), "", 0, e.AuthorizationErr)
	bind(lead, sales)
	d = detail(standbySales)
	require.False(t, d["blocked"].(bool))
	require.Zero(t, d["assignee_id"])
	pending := call("GET", base+"list?scope=pending&keyword="+url.QueryEscape(title), standbySales.bearer, nil, 0)
	require.Equal(t, float64(1), pending["total"])
	takeover := act(standbySales, "claim", d["version"].(float64), "", 0, 0)
	bind(lead, sales, workerPos)
	act(lead, "approve", takeover["version"].(float64), "", 0, e.AuthorizationErr)
	call("GET", base+"detail"+query, lead.bearer, nil, e.NotFound)
	d = detail(standbySales)
	require.Equal(t, float64(standbySales.id), d["assignee_id"])
	act(standbySales, "reject", d["version"].(float64), "根据审批规则驳回", 0, 0)
	out := call("GET", base+"detail"+fmt.Sprintf("?id=%d", id), applicant.bearer, nil, 0)
	require.Equal(t, float64(4), out["status"])
	require.Equal(t, "新版申请", out["template_name"])

}
