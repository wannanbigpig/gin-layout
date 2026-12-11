package admin_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

// TestArticleImmediatePublishIsIndependentOfReview 验证岗位权限、版本、读者范围和审计都沿实际 HTTP 入口执行。
func TestArticleImmediatePublishIsIndependentOfReview(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	f := orderFixture{t, db}
	ownerDept, readerDept, outsideDept := f.dept(), f.dept(), f.dept()
	submitter := orderUser(t, db, ownerDept)
	publisher := orderUser(t, db, ownerDept, readerDept)
	ownerReader := orderUser(t, db, ownerDept)
	invited := orderUser(t, db, readerDept)
	outsider := orderUser(t, db, outsideDept)
	f.bind(submitter, ownerDept, articlePublishingJob(f, "list", "update", "submit"))
	f.bind(publisher, ownerDept, articlePublishingJob(f, "list", "create", "publishImmediately"))

	const admin, center = "/admin/v1/article/", "/admin/v1/article-center/"
	const immediately = 9 // 对外约定的动作编号，用于列表、详情及审计历史。
	title := uniqueCompactTestName("articlepub")
	create := func(dept uint, bearer, title string) map[string]any {
		t.Helper()
		row := f.call(http.MethodPost, admin+"create", bearer, map[string]any{
			"dept_id": dept, "title": title, "content": "公开的首版",
			"visibility": model.ArticleVisibilityPublic,
		}, e.SUCCESS)
		id := uint(row["id"].(float64))
		t.Cleanup(func() {
			revisions := db.Model(&model.ArticleRevision{}).Select("id").Where("article_id = ?", id)
			assert.NoError(t, db.Where("revision_id IN (?)", revisions).Delete(&model.ArticleRevisionDepartment{}).Error)
			assert.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleEvent{}).Error)
			assert.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleRevision{}).Error)
			assert.NoError(t, db.Delete(&model.Article{}, id).Error)
		})
		return row
	}
	action := func(endpoint, bearer string, row map[string]any, want int) map[string]any {
		t.Helper()
		return f.call(http.MethodPost, admin+endpoint, bearer, map[string]any{"id": row["id"], "version": row["version"]}, want)
	}
	foreign := create(readerDept, authorization, title+" other department")
	action("publish-immediately", publisher.bearer, foreign, e.NotFound)
	foreignDraft := f.call(http.MethodGet, fmt.Sprintf("%sdetail?id=%.0f", admin, foreign["id"]), authorization, nil, e.SUCCESS)
	require.EqualValues(t, model.ArticleStatusDraft, foreignDraft["status"])
	require.Zero(t, foreignDraft["published_revision_id"])

	draft := create(ownerDept, publisher.bearer, title)
	detail := fmt.Sprintf("detail?id=%.0f", draft["id"])
	list := "list?keyword=" + url.QueryEscape(title)
	working := func(bearer string) map[string]any {
		t.Helper()
		return f.call(http.MethodGet, admin+detail, bearer, nil, e.SUCCESS)
	}
	requireAllowed := func(bearer string, enabled, disabled float64) {
		t.Helper()
		row := working(bearer)
		require.Contains(t, row["allowed_actions"], enabled)
		require.NotContains(t, row["allowed_actions"], disabled)
		page := f.call(http.MethodGet, admin+list, bearer, nil, e.SUCCESS)
		rows := page["data"].([]any)
		require.Len(t, rows, 1)
		require.Equal(t, row["allowed_actions"], rows[0].(map[string]any)["allowed_actions"])
	}
	requireCurrentHistory := func(row map[string]any, expected ...float64) {
		t.Helper()
		var events []map[string]any
		for _, item := range row["history"].([]any) {
			event := item.(map[string]any)
			if event["revision_id"] == row["revision_id"] {
				events = append(events, event)
			}
		}
		require.Len(t, events, len(expected))
		for i, want := range expected {
			require.Equal(t, want, events[i]["action"])
			if want == immediately || want == float64(model.ArticleActionApprove) {
				require.EqualValues(t, publisher.id, events[i]["actor_id"])
			}
		}
		require.Contains(t, events[1]["reason"], "立即发布", "自动审核事件需要记录缘由")
	}
	requirePublishedRevision := func(row map[string]any, submittedBy uint) {
		t.Helper()
		var revision model.ArticleRevision
		id := uint(row["published_revision_id"].(float64))
		require.NoError(t, db.Select("submitted_by", "published_at").First(&revision, id).Error)
		require.Equal(t, submittedBy, revision.SubmittedBy)
		require.NotNil(t, revision.PublishedAt)
	}
	verifyReader := func(bearer string, wantBody string, wantCode int) {
		t.Helper()
		row := f.call(http.MethodGet, center+detail, bearer, nil, wantCode)
		page := f.call(http.MethodGet, center+list, bearer, nil, e.SUCCESS)
		if wantCode == e.SUCCESS {
			require.Equal(t, wantBody, row["content"])
			require.EqualValues(t, 1, page["total"])
		} else {
			require.Zero(t, page["total"])
		}
	}

	requireAllowed(submitter.bearer, float64(model.ArticleActionSubmit), immediately)
	requireAllowed(publisher.bearer, immediately, float64(model.ArticleActionSubmit))
	action("publish-immediately", submitter.bearer, draft, e.AuthorizationErr)
	action("submit", publisher.bearer, draft, e.AuthorizationErr)
	verifyReader(outsider.bearer, "", e.NotFound)
	published := action("publish-immediately", publisher.bearer, draft, e.SUCCESS)
	require.Equal(t, draft["version"].(float64)+1, published["version"])
	first := working(publisher.bearer)
	require.EqualValues(t, model.ArticleStatusPublished, first["status"])
	require.Equal(t, first["current_revision_id"], first["published_revision_id"])
	requireCurrentHistory(first, immediately, float64(model.ArticleActionApprove), float64(model.ArticleActionCreate))
	requirePublishedRevision(first, 0)
	verifyReader(outsider.bearer, "公开的首版", e.SUCCESS)

	updated := f.call(http.MethodPost, admin+"update", submitter.bearer, map[string]any{
		"id": draft["id"], "version": published["version"], "title": title, "content": "仅指定部门可读的新版",
		"visibility": model.ArticleVisibilitySelected, "reader_dept_ids": []uint{readerDept},
	}, e.SUCCESS)
	pending := action("submit", submitter.bearer, updated, e.SUCCESS)
	waiting := working(submitter.bearer)
	require.EqualValues(t, model.ArticleStatusPending, waiting["status"])
	require.Equal(t, first["published_revision_id"], waiting["published_revision_id"])
	require.NotEqual(t, waiting["current_revision_id"], waiting["published_revision_id"])
	verifyReader(outsider.bearer, "公开的首版", e.SUCCESS)

	require.Contains(t, working(publisher.bearer)["allowed_actions"], float64(immediately))
	action("publish-immediately", submitter.bearer, pending, e.AuthorizationErr)
	action("approve", publisher.bearer, pending, e.AuthorizationErr)
	action("publish", publisher.bearer, pending, e.AuthorizationErr)
	action("publish-public", publisher.bearer, pending, e.AuthorizationErr)
	action("publish-immediately", publisher.bearer, updated, e.ArticleVersionConflict)
	require.Equal(t, waiting["history"], working(publisher.bearer)["history"])

	nowPublished := action("publish-immediately", publisher.bearer, pending, e.SUCCESS)
	require.Equal(t, pending["version"].(float64)+1, nowPublished["version"])
	latest := working(publisher.bearer)
	require.EqualValues(t, model.ArticleStatusPublished, latest["status"])
	require.Equal(t, waiting["current_revision_id"], latest["published_revision_id"])
	require.EqualValues(t, model.ArticleVisibilitySelected, latest["visibility"])
	require.Equal(t, []any{float64(readerDept)}, latest["reader_dept_ids"])
	require.NotContains(t, latest["allowed_actions"], float64(immediately))
	requireCurrentHistory(latest, immediately, float64(model.ArticleActionApprove), float64(model.ArticleActionSubmit), float64(model.ArticleActionUpdate))
	requirePublishedRevision(latest, submitter.id)
	verifyReader(invited.bearer, "仅指定部门可读的新版", e.SUCCESS)
	verifyReader(ownerReader.bearer, "", e.NotFound)
	verifyReader(outsider.bearer, "", e.NotFound)
}

// articlePublishingJob 创建角色和岗位，通过种子菜单验证实际授权绑定。
func articlePublishingJob(f orderFixture, codes ...string) uint {
	t, db := f.t, f.db
	t.Helper()
	key := uniqueCompactTestName("artpubrole")
	role := model.Role{Code: key, Name: key, Status: 1, DataScope: access.DataScopeAll}
	position := model.Position{Code: key, Name: key, Status: 1}
	require.NoError(t, db.Create(&role).Error)
	require.NoError(t, db.Create(&position).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Where("position_id = ?", position.ID).Delete(&model.AdminUserPositionMap{}).Error)
		assert.NoError(t, db.Where("position_id = ?", position.ID).Delete(&model.PositionRoleMap{}).Error)
		assert.NoError(t, db.Where("role_id = ?", role.ID).Delete(&model.RoleMenuMap{}).Error)
		assert.NoError(t, db.Unscoped().Delete(&position).Error)
		assert.NoError(t, db.Unscoped().Delete(&role).Error)
	})
	require.NoError(t, db.Create(&model.PositionRoleMap{PositionID: position.ID, RoleID: role.ID}).Error)
	for _, code := range codes {
		menu := findMenuByCode(t, "article:"+code)
		require.NoError(t, db.Create(&model.RoleMenuMap{RoleId: role.ID, MenuId: menu.ID}).Error)
	}
	return position.ID
}
