package admin_test

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

// 管理端和登录阅读中心使用同一篇文章，以实际 JWT 和任岗关系验证版本切换及离岗。
func TestArticlesReleaseVisibilityAndPositionRevocation(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)

	department := func() uint {
		t.Helper()
		name := uniqueCompactTestName("artdept")
		d := &model.Department{Code: name, Name: name, Level: 1, Pids: "0"}
		require.NoError(t, db.Create(d).Error)
		t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(d).Error) })
		return d.ID
	}
	account := func(depts ...uint) (uint, string) {
		t.Helper()
		name := uniqueCompactTestName("artuser")
		user := &model.AdminUser{Username: name, Nickname: name, Status: 1, CountryCode: "86"}
		require.NoError(t, db.Create(user).Error)
		t.Cleanup(func() {
			assert.NoError(t, access.NewPermissionSyncCoordinator().ClearUser(user.ID))
			assert.NoError(t, db.Where("uid = ?", user.ID).Delete(&model.AdminUserDeptMap{}).Error)
			assert.NoError(t, db.Unscoped().Delete(user).Error)
		})
		for _, dept := range depts {
			require.NoError(t, db.Create(&model.AdminUserDeptMap{Uid: user.ID, DeptId: dept}).Error)
		}
		claims := token.NewAdminCustomClaims(user)
		jwt, err := token.Generate(claims)
		require.NoError(t, err)
		session := &model.AdminLoginLogs{UID: user.ID, Username: name, JwtID: claims.ID, LoginStatus: model.LoginStatusSuccess, Type: model.LoginTypeLogin, TokenExpires: &utils.FormatDate{Time: claims.ExpiresAt.Time}}
		require.NoError(t, db.Create(session).Error)
		t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(session).Error) })
		return user.ID, "Bearer " + jwt
	}
	request := func(method, path, bearer string, payload any, want int) map[string]any {
		t.Helper()
		var body *string
		if payload != nil {
			encoded := mustJSONBody(t, payload)
			body = &encoded
		}
		resp := performRequest(method, path, body, bearer)
		result := decodeResult(t, resp)
		require.Equal(t, want, result.Code, "%s %s: %s", method, path, resp.Body.String())
		return result.Data.(map[string]any)
	}

	a, b, c := department(), department(), department()
	editorID, editor := account(a, b)
	reviewerID, reviewer := account(a, b)
	invitedID, invited := account(b)
	_, outsider := account(c)
	_, ownerReader := account(a)
	job := func(codes ...string) uint {
		t.Helper()
		key := uniqueCompactTestName("artrole")
		role := &model.Role{Code: key, Name: key, Status: 1, DataScope: access.DataScopeAll}
		require.NoError(t, db.Create(role).Error)
		t.Cleanup(func() {
			assert.NoError(t, db.Where("role_id = ?", role.ID).Delete(&model.RoleMenuMap{}).Error)
			assert.NoError(t, db.Unscoped().Delete(role).Error)
		})
		for _, code := range codes {
			require.NoError(t, db.Create(&model.RoleMenuMap{RoleId: role.ID, MenuId: findMenuByCode(t, "article:"+code).ID}).Error)
		}
		position := &model.Position{Code: uniqueCompactTestName("artjob"), Name: key, Status: 1}
		require.NoError(t, db.Create(position).Error)
		t.Cleanup(func() {
			assert.NoError(t, db.Where("position_id = ?", position.ID).Delete(&model.AdminUserPositionMap{}).Error)
			assert.NoError(t, db.Where("position_id = ?", position.ID).Delete(&model.PositionRoleMap{}).Error)
			assert.NoError(t, db.Unscoped().Delete(position).Error)
		})
		require.NoError(t, db.Create(&model.PositionRoleMap{PositionID: position.ID, RoleID: role.ID}).Error)
		return position.ID
	}
	writerJob := job("list", "create", "update", "submit", "approve", "publish", "publishPublic", "aiAssist")
	reviewerJob := job("list", "approve", "reject")
	publicPublisher := job("publishPublic")
	departmentPublisher := job("publish")
	bind := func(uid, dept uint, ids []uint) {
		t.Helper()
		request(http.MethodPost, "/admin/v1/admin-user/bind-position", authorization, map[string]any{"user_id": uid, "dept_id": dept, "position_ids": ids}, e.SUCCESS)
	}
	assign := func(dept uint, ids []uint) {
		t.Helper()
		bind(editorID, dept, ids)
	}
	assign(a, []uint{writerJob})
	bind(reviewerID, a, []uint{reviewerJob})
	const admin, center = "/admin/v1/article/", "/admin/v1/article-center/"
	assist := map[string]any{"dept_id": a, "action": 2, "content": "需要作者确认的摘要"}
	request(http.MethodPost, admin+"ai-assist", outsider, assist, e.AuthorizationErr)
	request(http.MethodPost, admin+"ai-assist", editor, assist, e.ServiceDependencyNotReady)
	assist["dept_id"] = b
	request(http.MethodPost, admin+"ai-assist", editor, assist, e.AuthorizationErr)
	assist["dept_id"] = a
	// 文章作者可选择文章目录项；维护公共标签仍需独立管理权限。
	request(http.MethodGet, admin+"taxonomy-options", editor, nil, e.SUCCESS)
	request(http.MethodGet, "/admin/v1/tag/list", editor, nil, e.AuthorizationErr)
	opts := request(http.MethodGet, admin+"department-options", editor, nil, e.SUCCESS)
	deptIDs := func(key string) []uint {
		var ids []uint
		for _, item := range opts[key].([]any) {
			ids = append(ids, uint(item.(map[string]any)["id"].(float64)))
		}
		return ids
	}
	require.Contains(t, deptIDs("owner_departments"), a)
	require.NotContains(t, deptIDs("owner_departments"), b)
	require.Contains(t, deptIDs("reader_departments"), b)
	title := uniqueCompactTestName("article")
	upload := func(text string) string {
		t.Helper()
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		header := textproto.MIMEHeader{"Content-Disposition": {fmt.Sprintf(`form-data; name="file"; filename="%s.txt"`, uniqueCompactTestName("note"))}, "Content-Type": {"text/plain"}}
		part, err := writer.CreatePart(header)
		require.NoError(t, err)
		_, err = part.Write([]byte(text))
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		req := httptest.NewRequest(http.MethodPost, admin+"upload", &body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		req.Header.Set("Authorization", editor)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		result := decodeResult(t, rec)
		require.Equal(t, e.SUCCESS, result.Code, rec.Body.String())
		uuid := result.Data.(map[string]any)["uuid"].(string)
		var file model.UploadFiles
		require.NoError(t, db.First(&file, "uuid = ?", uuid).Error)
		t.Cleanup(func() { assert.NoError(t, service.NewFileResourceService().Destroy(file.ID)) })
		require.Zero(t, file.IsPublic)
		require.Equal(t, editorID, file.UID)
		return uuid
	}
	firstAttachment, secondAttachment := upload(title+" first attachment"), upload(title+" second attachment")
	tagName := uniqueCompactTestName("writerTag")
	request(http.MethodPost, "/admin/v1/article-tag/create", editor, map[string]any{"name": tagName}, e.AuthorizationErr)
	draft := map[string]any{"dept_id": a, "title": title, "content": "first body", "summary": "published summary", "category": "testing", "attachment_uuids": []string{firstAttachment}, "tag_names": []string{tagName}}
	created := request(http.MethodPost, admin+"create", editor, draft, e.SUCCESS)
	assist["id"] = created["id"]
	request(http.MethodPost, admin+"ai-assist", editor, assist, e.ServiceDependencyNotReady)
	delete(draft, "tag_names")
	var createdTag model.Tag
	require.NoError(t, db.Where("business_type = ? AND name = ?", model.TagBusinessTypeArticle, tagName).Take(&createdTag).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(&createdTag).Error) })
	id := uint(created["id"].(float64))
	version := uint(created["version"].(float64))
	t.Cleanup(func() {
		revs := db.Model(&model.ArticleRevision{}).Select("id").Where("article_id = ?", id)
		assert.NoError(t, db.Where("owner_type = ? AND owner_id IN (?)", "article_revision", revs).Delete(&model.UploadFileReference{}).Error)
		assert.NoError(t, db.Where("revision_id IN (?)", revs).Delete(&model.ArticleRevisionDepartment{}).Error)
		assert.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleEvent{}).Error)
		assert.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleRevision{}).Error)
		assert.NoError(t, db.Delete(&model.Article{}, id).Error)
	})
	detail := fmt.Sprintf("detail?id=%d", id)
	list := "list?keyword=" + url.QueryEscape(title)
	total := func(prefix, bearer string, want int) {
		t.Helper()
		page := request(http.MethodGet, prefix+list, bearer, nil, e.SUCCESS)
		require.EqualValues(t, want, page["total"], prefix)
	}
	flow := func(action, bearer string, reason string, want int) {
		t.Helper()
		row := request(http.MethodPost, admin+action, bearer, map[string]any{"id": id, "version": version, "reason": reason}, want)
		if want == e.SUCCESS {
			version = uint(row["version"].(float64))
		}
	}
	requireApprovalAction := func(want bool) {
		t.Helper()
		got := request(http.MethodGet, admin+detail, reviewer, nil, e.SUCCESS)
		page := request(http.MethodGet, admin+list, reviewer, nil, e.SUCCESS)
		rows := page["data"].([]any)
		require.Len(t, rows, 1)
		require.Equal(t, got["allowed_actions"], rows[0].(map[string]any)["allowed_actions"])
		if want {
			require.Contains(t, got["allowed_actions"], float64(model.ArticleActionApprove))
		} else {
			require.NotContains(t, got["allowed_actions"], float64(model.ArticleActionApprove))
		}
	}
	attachment := func(prefix, bearer, uuid, wantContent string, wantCode int) {
		t.Helper()
		rec := performRequest(http.MethodGet, fmt.Sprintf("%sattachment?id=%d&uuid=%s", prefix, id, uuid), nil, bearer)
		if wantCode != e.SUCCESS {
			require.Equal(t, wantCode, decodeResult(t, rec).Code, rec.Body.String())
			return
		}
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, wantContent, rec.Body.String())
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	}
	total(admin, editor, 1)
	total(center, outsider, 0)
	current := request(http.MethodGet, admin+detail, editor, nil, e.SUCCESS)
	require.Equal(t, float64(1), current["visibility"])
	require.Equal(t, float64(1), current["status"])
	require.Equal(t, []any{float64(2), float64(3)}, current["allowed_actions"])
	require.Equal(t, float64(1), current["history"].([]any)[0].(map[string]any)["action"])
	page := request(http.MethodGet, admin+list+"&status=1", editor, nil, e.SUCCESS)
	require.EqualValues(t, 1, page["total"])
	require.Equal(t, current["allowed_actions"], page["data"].([]any)[0].(map[string]any)["allowed_actions"])
	page = request(http.MethodGet, admin+list+"&status=2", editor, nil, e.SUCCESS)
	require.EqualValues(t, 0, page["total"])
	for _, invalid := range []string{"draft", "0", "7"} {
		request(http.MethodGet, admin+list+"&status="+invalid, editor, nil, e.InvalidParameter)
	}
	for _, invalid := range []any{"public", "1", 0, 4} {
		request(http.MethodPost, admin+"update", editor, map[string]any{
			"id": id, "version": version, "title": title, "content": "invalid scope", "visibility": invalid,
		}, e.InvalidParameter)
	}
	firstRevision := uint(current["revision_id"].(float64))
	request(http.MethodGet, center+detail, outsider, nil, e.NotFound)
	request(http.MethodGet, center+"detail", outsider, nil, e.InvalidParameter)
	request(http.MethodGet, center+"attachment?id=1&uuid=invalid", outsider, nil, e.InvalidParameter)
	attachment(admin, editor, firstAttachment, title+" first attachment", e.SUCCESS)
	attachment(center, outsider, firstAttachment, "", e.NotFound)
	flow("submit", editor, "", e.SUCCESS)
	current = request(http.MethodGet, admin+detail, editor, nil, e.SUCCESS)
	require.Equal(t, float64(2), current["status"])
	require.Zero(t, current["published_revision_id"])
	total(center, outsider, 0)
	request(http.MethodGet, center+detail, outsider, nil, e.NotFound)
	attachment(center, outsider, firstAttachment, "", e.NotFound)
	flow("approve", editor, "", e.AuthorizationErr)
	requireApprovalAction(false)
	flow("approve", reviewer, "", e.AuthorizationErr)
	// 部门发布权限，以及仅授权在另一个部门的公开发布权限，均不能用于公开发布本部门稿件。
	bind(reviewerID, a, []uint{reviewerJob, departmentPublisher})
	bind(reviewerID, b, []uint{publicPublisher})
	requireApprovalAction(false)
	flow("approve", reviewer, "", e.AuthorizationErr)
	total(center, outsider, 0)
	bind(reviewerID, a, []uint{reviewerJob, publicPublisher})
	requireApprovalAction(true)
	// 以同一个版本并发通过，只能有一个审核请求切换指针并写入两条流转事件。
	approvalVersion := version
	approval := mustJSONBody(t, map[string]any{"id": id, "version": approvalVersion})
	startApproval := make(chan struct{})
	approvalResults := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() {
			<-startApproval
			approvalResults <- performRequest(http.MethodPost, admin+"approve", &approval, reviewer)
		}()
	}
	close(startApproval)
	codes := make([]int, 0, 2)
	for range 2 {
		result := decodeResult(t, <-approvalResults)
		codes = append(codes, result.Code)
		if result.Code == e.SUCCESS {
			version = uint(result.Data.(map[string]any)["version"].(float64))
		}
	}
	require.ElementsMatch(t, []int{e.SUCCESS, e.ArticleVersionConflict}, codes)
	require.Equal(t, approvalVersion+1, version)
	current = request(http.MethodGet, admin+detail, editor, nil, e.SUCCESS)
	require.EqualValues(t, model.ArticleStatusPublished, current["status"])
	require.EqualValues(t, firstRevision, current["published_revision_id"])
	flow("publish-public", reviewer, "", e.InvalidParameter)
	listed := performRequest(http.MethodGet, center+list+"&per_page=1", nil, outsider)
	require.Equal(t, http.StatusOK, listed.Code, listed.Body.String())
	require.Equal(t, "no-store", listed.Header().Get("Cache-Control"))
	result := decodeResult(t, listed)
	require.Equal(t, e.SUCCESS, result.Code)
	readerPage := result.Data.(map[string]any)
	require.EqualValues(t, 1, readerPage["per_page"])
	require.EqualValues(t, 1, readerPage["total"])
	first := request(http.MethodGet, center+detail, outsider, nil, e.SUCCESS)
	require.Equal(t, "first body", first["content"])
	for _, hidden := range []string{"history", "version", "visibility", "dept_id", "reader_dept_ids", "created_by", "allowed_actions", "current_revision_id"} {
		require.NotContains(t, first, hidden)
	}
	attachment(center, outsider, firstAttachment, title+" first attachment", e.SUCCESS)

	// 带编辑器类型切换的新工作稿只能在再次发布后对读者生效。
	draft["id"], draft["version"], draft["title"], draft["content"] = id, version, title+" edited", "second body"
	draft["visibility"], draft["reader_dept_ids"], draft["attachment_uuids"] = 3, []uint{b}, []string{secondAttachment}
	draft["editor_type"] = model.ArticleEditorRichText
	updated := request(http.MethodPost, admin+"update", editor, draft, e.SUCCESS)
	require.EqualValues(t, model.ArticleEditorRichText, updated["editor_type"])
	request(http.MethodPost, admin+"update", editor, draft, e.ArticleVersionConflict)
	version = uint(updated["version"].(float64))
	current = request(http.MethodGet, admin+detail, editor, nil, e.SUCCESS)
	require.EqualValues(t, model.ArticleEditorRichText, current["editor_type"])
	require.EqualValues(t, firstRevision, current["published_revision_id"])
	secondRevision := uint(current["revision_id"].(float64))
	require.NotEqual(t, firstRevision, secondRevision)
	previous := request(http.MethodGet, admin+detail+fmt.Sprintf("&revision_id=%d", firstRevision), editor, nil, e.SUCCESS)
	require.Equal(t, "first body", previous["content"])
	require.Equal(t, float64(4), previous["status"])
	require.Equal(t, []any{}, previous["allowed_actions"])
	verifyFirst := func() {
		t.Helper()
		total(center, outsider, 1)
		got := request(http.MethodGet, center+detail+fmt.Sprintf("&revision_id=%d", secondRevision), outsider, nil, e.SUCCESS)
		require.Equal(t, title, got["title"])
		require.Equal(t, "first body", got["content"])
		require.Equal(t, "published summary", got["summary"])
		attachment(center, outsider, firstAttachment, title+" first attachment", e.SUCCESS)
		attachment(center, outsider, secondAttachment, "", e.NotFound)
	}
	verifyFirst()
	flow("submit", editor, "", e.SUCCESS)
	verifyFirst()
	draft["version"], draft["editor_type"] = version, model.ArticleEditorMarkdown
	request(http.MethodPost, admin+"update", editor, draft, e.InvalidParameter)
	pending := request(http.MethodGet, admin+detail, editor, nil, e.SUCCESS)
	require.EqualValues(t, version, pending["version"])
	require.EqualValues(t, model.ArticleEditorRichText, pending["editor_type"])
	delete(draft, "editor_type")
	flow("reject", reviewer, "说明接收范围", e.SUCCESS)
	verifyFirst()
	flow("submit", editor, "", e.InvalidParameter)
	rejected := request(http.MethodGet, admin+detail, editor, nil, e.SUCCESS)
	require.Equal(t, float64(5), rejected["status"])
	require.EqualValues(t, firstRevision, rejected["published_revision_id"])
	require.Equal(t, "说明接收范围", rejected["history"].([]any)[0].(map[string]any)["reason"])
	draft["version"], draft["summary"] = version, "仅供所选部门阅读"
	// 省略范围和部门列表应保留指定部门，重新发布不能把它改成公开稿。
	delete(draft, "visibility")
	delete(draft, "reader_dept_ids")
	corrected := request(http.MethodPost, admin+"update", editor, draft, e.SUCCESS)
	version = uint(corrected["version"].(float64))
	verifyFirst()
	flow("submit", editor, "", e.SUCCESS)
	verifyFirst()
	// 公开发布权限不能替代部门发布权限。审批失败后工作稿与旧发布版均保持原状。
	requireApprovalAction(false)
	flow("approve", reviewer, "", e.AuthorizationErr)
	verifyFirst()
	bind(reviewerID, a, []uint{reviewerJob, departmentPublisher})
	requireApprovalAction(true)
	flow("approve", reviewer, "", e.SUCCESS)
	current = request(http.MethodGet, admin+detail, editor, nil, e.SUCCESS)
	require.EqualValues(t, model.ArticleStatusPublished, current["status"])
	require.Equal(t, current["revision_id"], current["published_revision_id"])
	require.NotEqual(t, float64(secondRevision), current["published_revision_id"])
	total(center, outsider, 0)
	total(center, invited, 1)
	request(http.MethodGet, center+detail, ownerReader, nil, e.NotFound)
	request(http.MethodGet, center+detail, outsider, nil, e.NotFound)
	invitedView := request(http.MethodGet, center+detail, invited, nil, e.SUCCESS)
	require.Equal(t, "second body", invitedView["content"])
	attachment(center, invited, secondAttachment, title+" second attachment", e.SUCCESS)
	attachment(center, outsider, secondAttachment, "", e.NotFound)
	attachment(center, outsider, firstAttachment, "", e.NotFound)
	attachment(center, invited, firstAttachment, "", e.NotFound)
	request(http.MethodGet, admin+detail, invited, nil, e.AuthorizationErr)
	moveReader := func(dept uint) {
		t.Helper()
		request(http.MethodPost, "/admin/v1/admin-user/update", authorization, map[string]any{"id": invitedID, "dept_ids": []uint{dept}}, e.SUCCESS)
	}
	moveReader(c)
	request(http.MethodGet, center+detail, invited, nil, e.NotFound)
	attachment(center, invited, secondAttachment, "", e.NotFound)
	moveReader(b)
	total(center, invited, 1)

	// 数据范围为全部的角色来自甲部门岗位，编辑即使属于乙部门也不能在乙建立稿件。
	cross := map[string]any{"dept_id": b, "title": title, "content": "cross-department"}
	request(http.MethodPost, admin+"create", editor, cross, e.AuthorizationErr)
	// 改为仅归属部门后，同一读者会话的站内读取资格也要重新判断。
	draft["version"], draft["content"], draft["visibility"], draft["reader_dept_ids"] = version, "third body", 2, []uint{}
	update := request(http.MethodPost, admin+"update", editor, draft, e.SUCCESS)
	version = uint(update["version"].(float64))
	flow("submit", editor, "", e.SUCCESS)
	total(center, invited, 1)
	total(center, ownerReader, 0)
	flow("approve", reviewer, "", e.SUCCESS)
	total(center, invited, 0)
	total(center, ownerReader, 1)
	// 同一角色仍由乙部门岗位授予，Casbin 继续放行，但已离开的甲部门行级权限必须收回。
	assign(b, []uint{writerJob})
	assign(a, []uint{})
	// 同一登录会话在其他部门仍有任岗，不能再用 AI 处理此前部门的稿件。
	request(http.MethodPost, admin+"ai-assist", editor, assist, e.NotFound)
	draft["version"] = version
	draft["editor_type"] = model.ArticleEditorMarkdown
	revokedName := uniqueCompactTestName("revokedTag")
	draft["tag_names"] = []string{revokedName}
	request(http.MethodPost, admin+"update", editor, draft, e.NotFound)
	request(http.MethodGet, admin+detail, editor, nil, e.NotFound)
	attachment(admin, editor, secondAttachment, "", e.NotFound)
	opts = request(http.MethodGet, admin+"department-options", editor, nil, e.SUCCESS)
	require.ElementsMatch(t, []uint{b}, deptIDs("owner_departments"))
	assign(b, []uint{})
	request(http.MethodPost, admin+"update", editor, draft, e.AuthorizationErr)
	current = request(http.MethodGet, admin+detail, authorization, nil, e.SUCCESS)
	require.EqualValues(t, model.ArticleEditorRichText, current["editor_type"])
	require.EqualValues(t, version, current["version"])
	var revokedTagCount int64
	require.NoError(t, db.Model(&model.Tag{}).Where("business_type = ? AND name = ?", model.TagBusinessTypeArticle, revokedName).Count(&revokedTagCount).Error)
	require.Zero(t, revokedTagCount)
	request(http.MethodGet, admin+detail, editor, nil, e.AuthorizationErr)
	attachment(admin, editor, secondAttachment, "", e.AuthorizationErr)
	got := request(http.MethodGet, center+detail, editor, nil, e.SUCCESS)
	require.Equal(t, "third body", got["content"])
	flow("unpublish", authorization, "", e.SUCCESS)
	withdrawn := request(http.MethodGet, admin+detail, authorization, nil, e.SUCCESS)
	require.Equal(t, float64(6), withdrawn["status"])
	require.Equal(t, float64(2), withdrawn["visibility"])
	history := withdrawn["history"].([]any)
	actions := make([]float64, len(history))
	for i, event := range history {
		actions[len(history)-1-i] = event.(map[string]any)["action"].(float64)
	}
	require.Equal(t, []float64{
		1, 3, 4, 7, // 首稿提交、通过并公开发布
		2, 3, 5, // 修改受众，提交后被退回
		2, 3, 4, 6, // 沿用指定部门再改稿并发布
		2, 3, 4, 6, 8, // 改为归属部门，发布后下架
	}, actions)
	request(http.MethodGet, center+detail, editor, nil, e.NotFound)
	total(center, ownerReader, 0)
	attachment(center, ownerReader, secondAttachment, "", e.NotFound)
}

// TestArticleLegacyApprovedPublish 验证升级前滞留在已审核状态的修订仍可通过原发布接口上线。
func TestArticleLegacyApprovedPublish(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	reader := orderUser(t, db, 1)
	const admin, center = "/admin/v1/article/", "/admin/v1/article-center/"
	for _, tc := range []struct {
		visibility uint8
		publish    string
		wrong      string
	}{
		{model.ArticleVisibilityPublic, "publish-public", "publish"},
		{model.ArticleVisibilityDepartment, "publish", "publish-public"},
	} {
		t.Run(tc.publish, func(t *testing.T) {
			call := orderFixture{t, db}.call
			title := uniqueCompactTestName("legacyart")
			created := call(http.MethodPost, admin+"create", authorization, map[string]any{
				"dept_id": 1, "title": title, "content": "before workflow upgrade", "visibility": tc.visibility,
			}, e.SUCCESS)
			id := uint(created["id"].(float64))
			t.Cleanup(func() {
				assert.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleEvent{}).Error)
				assert.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleRevision{}).Error)
				assert.NoError(t, db.Delete(&model.Article{}, id).Error)
			})
			action := map[string]any{"id": id, "version": created["version"]}
			submitted := call(http.MethodPost, admin+"submit", authorization, action, e.SUCCESS)
			// 以数据库夹具重现旧版本已经审核但未发布的状态；新审核接口直接发布。
			legacy := db.Model(&model.ArticleRevision{}).Where("article_id = ?", id).Update("status", model.ArticleStatusApproved)
			require.NoError(t, legacy.Error)
			require.EqualValues(t, 1, legacy.RowsAffected)
			detail := fmt.Sprintf("detail?id=%d", id)
			before := call(http.MethodGet, admin+detail, authorization, nil, e.SUCCESS)
			require.EqualValues(t, model.ArticleStatusApproved, before["status"])
			require.Zero(t, before["published_revision_id"])
			call(http.MethodGet, center+detail, reader.bearer, nil, e.NotFound)
			action["version"] = submitted["version"]
			call(http.MethodPost, admin+tc.wrong, authorization, action, e.AuthorizationErr)
			call(http.MethodPost, admin+tc.publish, authorization, action, e.SUCCESS)
			after := call(http.MethodGet, admin+detail, authorization, nil, e.SUCCESS)
			require.EqualValues(t, model.ArticleStatusPublished, after["status"])
			require.Equal(t, before["revision_id"], after["published_revision_id"])
			require.Equal(t, title, call(http.MethodGet, center+detail, reader.bearer, nil, e.SUCCESS)["title"])
		})
	}
}

// TestArticleEditorTypePersistence 验证编辑器类型由创建时的选择确定，后续改稿无法更换。
func TestArticleEditorTypePersistence(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	call := orderFixture{t, db}.call
	const base = "/admin/v1/article/"
	title := uniqueCompactTestName("editorType")
	for _, tc := range []struct {
		mode  uint8
		other uint8
	}{
		{model.ArticleEditorMarkdown, model.ArticleEditorRichText},
		{model.ArticleEditorRichText, model.ArticleEditorMarkdown},
	} {
		draft := map[string]any{"dept_id": 1, "title": title, "content": "原稿"}
		if tc.mode == model.ArticleEditorRichText {
			draft["editor_type"] = tc.mode
		}
		created := call(http.MethodPost, base+"create", authorization, draft, e.SUCCESS)
		id := uint(created["id"].(float64))
		t.Cleanup(func() {
			assert.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleEvent{}).Error)
			assert.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleRevision{}).Error)
			assert.NoError(t, db.Delete(&model.Article{}, id).Error)
		})
		require.EqualValues(t, tc.mode, created["editor_type"])
		detail := fmt.Sprintf("%sdetail?id=%d", base, id)
		before := call(http.MethodGet, detail, authorization, nil, e.SUCCESS)
		require.EqualValues(t, tc.mode, before["editor_type"])
		update := map[string]any{"id": id, "version": before["version"].(float64) + 1, "title": title, "content": "工作稿", "editor_type": tc.other}
		call(http.MethodPost, base+"update", authorization, update, e.ArticleVersionConflict)
		require.Equal(t, before, call(http.MethodGet, detail, authorization, nil, e.SUCCESS))
		update["version"], update["editor_type"] = before["version"], 3
		call(http.MethodPost, base+"update", authorization, update, e.InvalidParameter)
		require.Equal(t, before, call(http.MethodGet, detail, authorization, nil, e.SUCCESS))
		update["editor_type"] = tc.other
		updated := call(http.MethodPost, base+"update", authorization, update, e.SUCCESS)
		require.EqualValues(t, before["version"].(float64)+1, updated["version"])
		require.EqualValues(t, tc.other, updated["editor_type"])
		after := call(http.MethodGet, detail, authorization, nil, e.SUCCESS)
		require.EqualValues(t, tc.other, after["editor_type"])
		require.Equal(t, "工作稿", after["content"])
		delete(update, "editor_type")
		update["version"], update["content"] = updated["version"], "继续编辑"
		updated = call(http.MethodPost, base+"update", authorization, update, e.SUCCESS)
		require.EqualValues(t, tc.other, updated["editor_type"])
		after = call(http.MethodGet, detail, authorization, nil, e.SUCCESS)
		require.EqualValues(t, tc.other, after["editor_type"])
		require.Equal(t, "继续编辑", after["content"])
	}
	page := call(http.MethodGet, base+"list?keyword="+url.QueryEscape(title), authorization, nil, e.SUCCESS)
	rows := page["data"].([]any)
	require.Len(t, rows, 2)
	require.ElementsMatch(t, []any{float64(model.ArticleEditorMarkdown), float64(model.ArticleEditorRichText)}, []any{rows[0].(map[string]any)["editor_type"], rows[1].(map[string]any)["editor_type"]})
	call(http.MethodPost, base+"create", authorization, map[string]any{"dept_id": 1, "title": title, "content": "无效类型", "editor_type": 3}, e.InvalidParameter)
}
