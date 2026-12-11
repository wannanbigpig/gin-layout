package admin_test

import (
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

func TestArticleDepartmentIdentityDoesNotBlockMove(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	a, b, title := articleDepartmentLockFixture(t, db, false, false)
	pause, resume, cleanup := pauseArticleDepartmentIdentity(t, db, 1)
	var requests sync.WaitGroup
	defer func() { resume(); requests.Wait(); cleanup() }()
	saved, moved := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	save := articleDepartmentSaveBody(t, title, b.ID, a.ID)
	move := mustJSONBody(t, map[string]any{"id": a.ID, "pid": b.ID, "name": a.Name})
	requests.Go(func() { saved <- postRequest("/admin/v1/article/create", &save) })
	awaitFileQuery(t, pause)
	requests.Go(func() { moved <- postRequest("/admin/v1/department/update", &move) })
	waitArticleDepartmentResult(t, moved, e.SUCCESS)
	resume()
	waitArticleDepartmentResult(t, saved, e.SUCCESS)

	require.NoError(t, db.First(&a, a.ID).Error)
	require.Equal(t, b.ID, a.Pid)
}

// TestDeletingArticleDepartmentPreservesPublicationAudience 验证部门删除后解绑文章且不会扩大既有阅读范围。
func TestDeletingArticleDepartmentPreservesPublicationAudience(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	f := orderFixture{t, db}
	reader, owner, title := articleDepartmentLockFixture(t, db, false, false)
	formerMember := orderUser(t, db, owner.ID)
	invited := orderUser(t, db, reader.ID)
	const manage, published = "/admin/v1/article/", "/admin/v1/article-center/"
	type articleCase struct {
		row         map[string]any
		visibility  uint8
		invitedCode int
	}
	ids := make(map[string]articleCase)
	for _, tc := range []struct {
		name        string
		visibility  uint8
		departments []uint
		invitedCode int
	}{
		{"public", model.ArticleVisibilityPublic, nil, e.SUCCESS},
		{"owner_only", model.ArticleVisibilityDepartment, nil, e.NotFound},
		{"selected", model.ArticleVisibilitySelected, []uint{owner.ID, reader.ID}, e.SUCCESS},
		{"all_selected_deleted", model.ArticleVisibilitySelected, []uint{owner.ID}, e.NotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := orderFixture{t, db}
			draft := f.call("POST", manage+"create", authorization, map[string]any{
				"title": title, "content": "original", "dept_id": owner.ID,
				"visibility": tc.visibility, "reader_dept_ids": tc.departments,
			}, e.SUCCESS)
			row := f.call("POST", manage+"publish-immediately", authorization, draft, e.SUCCESS)
			path := fmt.Sprintf("detail?id=%.0f", row["id"])
			f.call("GET", published+path, formerMember.bearer, nil, e.SUCCESS)
			ids[tc.name] = articleCase{row, tc.visibility, tc.invitedCode}
		})
	}
	f.call("POST", "/admin/v1/department/delete", authorization, map[string]any{"id": owner.ID}, e.SUCCESS)
	for name, tc := range ids {
		t.Run(name+"_unbound", func(t *testing.T) {
			f := orderFixture{t, db}
			path := fmt.Sprintf("detail?id=%.0f", tc.row["id"])
			detail := f.call("GET", manage+path, authorization, nil, e.SUCCESS)
			require.Zero(t, detail["dept_id"])
			require.Empty(t, detail["dept_name"])
			require.EqualValues(t, tc.visibility, detail["visibility"])
			f.call("GET", published+path, invited.bearer, nil, tc.invitedCode)
			formerCode := e.NotFound
			if tc.visibility == model.ArticleVisibilityPublic {
				formerCode = e.SUCCESS
			}
			f.call("GET", published+path, formerMember.bearer, nil, formerCode)
			if name == "all_selected_deleted" {
				require.Empty(t, detail["reader_dept_ids"])
				revision := f.call("POST", manage+"update", authorization, map[string]any{
					"id": tc.row["id"], "version": tc.row["version"], "title": title, "content": "edited", "dept_id": 0,
				}, e.SUCCESS)
				f.call("POST", manage+"publish-immediately", authorization, revision, e.SUCCESS)
				f.call("GET", published+path, invited.bearer, nil, e.NotFound)
			}
		})
	}
	byOldDepartment := f.call("GET", fmt.Sprintf("%slist?dept_id=%d", manage, owner.ID), authorization, nil, e.SUCCESS)
	require.Zero(t, byOldDepartment["total"])
}

// TestRootArticleCreateDoesNotWaitForMembershipRemoval 验证根账号创建文章只依赖活动部门身份。
func TestRootArticleCreateDoesNotWaitForMembershipRemoval(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	_, owner, title := articleDepartmentLockFixture(t, db, false, false)
	var originalDepartments []uint
	require.NoError(t, db.Model(&model.AdminUserDeptMap{}).Where("uid = ?", global.SuperAdminId).Pluck("dept_id", &originalDepartments).Error)
	add := mustJSONBody(t, map[string]any{"id": global.SuperAdminId, "dept_ids": append(slices.Clone(originalDepartments), owner.ID)})
	require.Equal(t, e.SUCCESS, decodeResult(t, postRequest("/admin/v1/admin-user/update", &add)).Code)

	membershipLocked, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	pause := sync.OnceFunc(func() { close(membershipLocked); <-release })
	const hook = "test:pause_root_department_membership_removal"
	require.NoError(t, db.Callback().Delete().After("gorm:delete").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "admin_user_department_map" && tx.Error == nil && tx.RowsAffected > 0 {
			pause()
		}
	}))
	var requests sync.WaitGroup
	defer func() {
		resume()
		requests.Wait()
		require.NoError(t, db.Callback().Delete().Remove(hook))
	}()
	remove := mustJSONBody(t, map[string]any{"id": global.SuperAdminId, "dept_ids": originalDepartments})
	membershipDone := make(chan *httptest.ResponseRecorder, 1)
	requests.Go(func() { membershipDone <- postRequest("/admin/v1/admin-user/update", &remove) })
	awaitFileQuery(t, membershipLocked)

	articleDone := make(chan *httptest.ResponseRecorder, 1)
	save := mustJSONBody(t, map[string]any{"title": title, "content": "draft", "dept_id": owner.ID})
	requests.Go(func() { articleDone <- postRequest("/admin/v1/article/create", &save) })
	waitArticleDepartmentResult(t, articleDone, e.SUCCESS)
	resume()
	waitArticleDepartmentResult(t, membershipDone, e.SUCCESS)
	var article model.Article
	require.NoError(t, db.Where("dept_id = ? AND created_by = ?", owner.ID, global.SuperAdminId).Take(&article).Error)
	var revision model.ArticleRevision
	require.NoError(t, db.First(&revision, article.CurrentRevisionID).Error)
	require.Equal(t, model.ArticleVisibilityPublic, revision.Visibility)
}

func TestArticleEditDepartmentIdentityDoesNotBlockMove(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	a, b, title := articleDepartmentLockFixture(t, db, false, false)
	prefix := uniqueCompactTestName("article_dept_edit")
	departments := make([]model.Department, 1500)
	for i := range departments {
		departments[i] = model.Department{Code: fmt.Sprintf("%s-%04d", prefix, i), Name: "无关部门", Level: 1, Pids: "0"}
	}
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("code LIKE ?", prefix+"-%").Delete(&model.Department{}).Error)
	})
	require.NoError(t, db.CreateInBatches(&departments, 200).Error)
	require.NoError(t, db.Exec("ANALYZE TABLE department").Error)

	article := model.Article{DeptID: b.ID, CreatedBy: global.SuperAdminId, Version: 1}
	require.NoError(t, db.Create(&article).Error)
	revision := model.ArticleRevision{
		ArticleID: article.ID, Title: title, Content: "draft", Status: model.ArticleStatusDraft,
		Visibility: model.ArticleVisibilityPublic, EditedBy: global.SuperAdminId,
	}
	require.NoError(t, db.Create(&revision).Error)
	require.NoError(t, db.Model(&article).Update("current_revision_id", revision.ID).Error)

	held, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	pause := sync.OnceFunc(func() { close(held); <-release })
	const hook = "test:pause_dept_move_against_article_edit"
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
		lock, ok := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
		if tx.Statement.Table == "department" && ok && lock.Strength == "UPDATE" && tx.Error == nil {
			pause()
		}
	}))
	var requests sync.WaitGroup
	defer func() {
		resume()
		requests.Wait()
		require.NoError(t, db.Callback().Query().Remove(hook))
	}()
	moved, saved := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	move := mustJSONBody(t, map[string]any{"id": a.ID, "pid": b.ID, "name": a.Name})
	save := mustJSONBody(t, map[string]any{
		"id": article.ID, "version": 1, "title": title, "content": "draft",
		"visibility": model.ArticleVisibilitySelected, "reader_dept_ids": []uint{b.ID, a.ID},
	})
	requests.Go(func() { moved <- postRequest("/admin/v1/department/update", &move) })
	awaitFileQuery(t, held)
	requests.Go(func() { saved <- postRequest("/admin/v1/article/update", &save) })
	waitArticleDepartmentResult(t, saved, e.SUCCESS)
	resume()
	waitArticleDepartmentResult(t, moved, e.SUCCESS)
}

func TestArticleDepartmentIdentityPreservesCurrentRead(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	for _, mode := range []string{"article_first", "delete_first", "new_reader", "blank_code"} {
		t.Run(mode, func(t *testing.T) {
			a, b, title := articleDepartmentLockFixture(t, db, mode == "new_reader", mode == "blank_code")
			save := articleDepartmentSaveBody(t, title, b.ID, a.ID)
			saved := make(chan *httptest.ResponseRecorder, 1)
			write := func() { saved <- postRequest("/admin/v1/article/create", &save) }
			var requests sync.WaitGroup
			if mode == "delete_first" {
				writer := db.Begin()
				require.NoError(t, writer.Error)
				defer requests.Wait()
				defer writer.Rollback()
				require.NoError(t, writer.Delete(&a).Error)
				requests.Go(write)
				select {
				case rec := <-saved:
					t.Fatalf("文章在部门删除提交前返回: %s", rec.Body)
				case <-time.After(60 * time.Millisecond):
				}
				require.NoError(t, writer.Commit().Error)
				waitArticleDepartmentResult(t, saved, e.DepartmentNotFound)
				return
			}

			step := int32(1)
			if mode == "article_first" {
				step = 2
			}
			paused, resume, cleanup := pauseArticleDepartmentIdentity(t, db, step)
			defer func() { resume(); requests.Wait(); cleanup() }()
			requests.Go(write)
			awaitFileQuery(t, paused)
			var dropped chan error
			switch mode {
			case "article_first":
				dropped = make(chan error, 1)
				requests.Go(func() { dropped <- db.Delete(&a).Error })
				select {
				case err := <-dropped:
					t.Fatalf("部门删除在文章提交前返回: %v", err)
				case <-time.After(60 * time.Millisecond):
				}
			case "new_reader":
				require.NoError(t, db.Create(&a).Error)
			case "blank_code":
				move := mustJSONBody(t, map[string]any{"id": a.ID, "pid": b.ID, "name": a.Name})
				rec := postRequest("/admin/v1/department/update", &move)
				require.Equal(t, e.SUCCESS, decodeResult(t, rec).Code, rec.Body.String())
				require.NoError(t, db.First(&a, a.ID).Error)
				require.NotEmpty(t, a.Code)
			}

			resume()
			waitArticleDepartmentResult(t, saved, e.SUCCESS)
			if dropped != nil {
				select {
				case err := <-dropped:
					require.NoError(t, err)
				case <-time.After(3 * time.Second):
					t.Fatal("部门删除未完成")
				}
			}
		})
	}
}

func articleDepartmentSaveBody(t *testing.T, title string, owner, reader uint) string {
	t.Helper()
	return mustJSONBody(t, map[string]any{
		"title": title, "content": "draft", "visibility": model.ArticleVisibilitySelected,
		"dept_id": owner, "reader_dept_ids": []uint{reader},
	})
}

func waitArticleDepartmentResult(t *testing.T, result <-chan *httptest.ResponseRecorder, code int) {
	t.Helper()
	select {
	case rec := <-result:
		require.Equal(t, code, decodeResult(t, rec).Code, rec.Body.String())
	case <-time.After(3 * time.Second):
		t.Fatal("文章或部门请求未完成")
	}
}

func pauseArticleDepartmentIdentity(t *testing.T, db *gorm.DB, step int32) (<-chan struct{}, func(), func()) {
	t.Helper()
	held, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	var calls atomic.Int32
	const hook = "test:pause_article_department_identity"
	require.NoError(t, db.Callback().Row().After("gorm:row").Register(hook, func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "FOR SHARE OF active") && calls.Add(1) == step {
			close(held)
			<-release
		}
	}))
	return held, resume, func() { require.NoError(t, db.Callback().Row().Remove(hook)) }
}

func articleDepartmentLockFixture(t *testing.T, db *gorm.DB, newReader, blankCode bool) (model.Department, model.Department, string) {
	t.Helper()
	prefix := uniqueCompactTestName("article_dept")
	a := model.Department{Code: prefix + "a", Name: "读者部门", Level: 1, Pids: "0"}
	b := model.Department{Code: prefix + "b", Name: "归属部门", Level: 1, Pids: "0"}
	require.NoError(t, db.Create(&b).Error)
	if blankCode {
		a.Code = ""
	}
	if newReader {
		a.ID = b.ID + 1
	} else {
		require.NoError(t, db.Create(&a).Error)
	}

	title := uniqueCompactTestName("article_dept_title")
	t.Cleanup(func() {
		var ids, revisions []uint
		require.NoError(t, db.Model(&model.ArticleRevision{}).Where("title = ?", title).Pluck("article_id", &ids).Error)
		if len(ids) > 0 {
			require.NoError(t, db.Model(&model.ArticleRevision{}).Where("article_id IN ?", ids).Pluck("id", &revisions).Error)
			require.NoError(t, db.Where("article_id IN ?", ids).Delete(&model.ArticleEvent{}).Error)
			require.NoError(t, db.Where("revision_id IN ?", revisions).Delete(&model.ArticleRevisionDepartment{}).Error)
			require.NoError(t, db.Where("article_id IN ?", ids).Delete(&model.ArticleRevision{}).Error)
			require.NoError(t, db.Delete(&model.Article{}, ids).Error)
		}
		require.NoError(t, db.Unscoped().Delete(&model.Department{}, []uint{a.ID, b.ID}).Error)
	})
	return a, b, title
}
