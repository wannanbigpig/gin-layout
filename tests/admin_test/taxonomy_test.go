package admin_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/taxonomy"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// 目录维护的全链路，包括按业务隔离同名标签以及已退出当前稿的修订仍能阻止删除。
func TestTagAndArticleCategoryManagement(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	const tag, category = "/admin/v1/tag/", "/admin/v1/article-category/"
	name := uniqueTestName("taxonomy")
	renamed := name + "-renamed"
	t.Cleanup(func() {
		names := []string{name, renamed}
		assert.NoError(t, db.Unscoped().Where("name IN ?", names).Delete(&model.Tag{}).Error)
		assert.NoError(t, db.Unscoped().Where("name IN ?", names).Delete(&model.ArticleCategory{}).Error)
	})
	post := func(path string, payload map[string]any, want int) {
		t.Helper()
		body := mustJSONBody(t, payload)
		res := postRequest(path, &body)
		require.Equal(t, want, decodeResult(t, res).Code, "%s: %s", path, res.Body.String())
	}
	list := func(path string, filter url.Values) []any {
		t.Helper()
		filter.Set("keyword", name)
		filter.Set("page", "1")
		filter.Set("per_page", "20")
		res := getRequest(path+"list", &filter)
		result := decodeResult(t, res)
		require.Equal(t, e.SUCCESS, result.Code, "%s: %s", path, res.Body.String())
		return result.Data.(map[string]any)["data"].([]any)
	}
	item := func(path string, filter url.Values) map[string]any {
		t.Helper()
		rows := list(path, filter)
		require.Len(t, rows, 1)
		return rows[0].(map[string]any)
	}

	articleTag := map[string]any{"business_type": "article", "name": name}
	articleFilter := url.Values{"business_type": {"article"}}
	post(tag+"create", articleTag, e.SUCCESS)
	post(tag+"create", articleTag, e.InvalidParameter)
	post(tag+"create", map[string]any{"name": name}, e.InvalidParameter)
	post(tag+"create", map[string]any{"business_type": "cases", "name": name}, e.SUCCESS)
	post(category+"create", map[string]any{"name": name}, e.SUCCESS)
	post(category+"create", map[string]any{"name": name}, e.InvalidParameter)
	tagRow := item(tag, articleFilter)
	require.Equal(t, "article", tagRow["business_type"])
	require.Equal(t, float64(1), tagRow["status"])
	tagID := uint(tagRow["id"].(float64))
	otherTagID := uint(item(tag, url.Values{"business_type": {"cases"}})["id"].(float64))
	catRow := item(category, url.Values{})
	require.NotContains(t, catRow, "business_type")
	categoryID := uint(catRow["id"].(float64))
	require.Len(t, list(tag, url.Values{}), 2)
	post(tag+"update", map[string]any{"id": tagID, "name": name, "business_type": "cases"}, e.InvalidParameter)
	for path, id := range map[string]uint{tag: tagID, category: categoryID} {
		post(path+"update", map[string]any{"id": id, "name": renamed, "sort": 8, "status": 0}, e.SUCCESS)
		row := item(path, url.Values{"status": {"0"}})
		require.Equal(t, renamed, row["name"])
		require.Equal(t, float64(8), row["sort"])
		require.Equal(t, float64(0), row["status"])
	}

	article := &model.Article{DeptID: 1, CreatedBy: 1, Version: 1}
	require.NoError(t, db.Create(article).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Where("article_id = ?", article.ID).Delete(&model.ArticleRevision{}).Error)
		assert.NoError(t, db.Delete(article).Error)
	})
	revision := &model.ArticleRevision{
		ArticleID: article.ID, Title: name, CategoryID: categoryID, Category: name,
		Tags: []model.ArticleTaxon{{ID: tagID, Name: name}}, EditedBy: 1, Status: model.ArticleStatusDraft, Visibility: model.ArticleVisibilityPublic,
	}
	require.NoError(t, db.Create(revision).Error)
	post(tag+"delete", map[string]any{"id": tagID}, e.InvalidParameter)
	post("/admin/v1/article-tag/delete", map[string]any{"id": tagID}, e.InvalidParameter)
	post(category+"delete", map[string]any{"id": categoryID}, e.InvalidParameter)
	post(tag+"delete", map[string]any{"id": otherTagID}, e.SUCCESS)
	require.Empty(t, list(tag, url.Values{"business_type": {"cases"}}))

	require.NoError(t, db.Delete(revision).Error)
	for path, id := range map[string]uint{tag: tagID, category: categoryID} {
		post(path+"delete", map[string]any{"id": id}, e.SUCCESS)
		require.Empty(t, list(path, url.Values{}))
		post(path+"update", map[string]any{"id": id, "name": name}, e.NotFound)
	}
	post(tag+"create", map[string]any{"business_type": "article", "name": renamed}, e.SUCCESS)
	post(category+"create", map[string]any{"name": renamed}, e.SUCCESS)
}

// 业务标签管理者只能维护路由指定的业务，跨业务管理页仍可独立配置同名标签。
func TestArticleTagScopeAndBusinessTypes(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	call := (orderFixture{t: t, db: db}).call
	editor := orderUser(t, db)
	roleName := uniqueCompactTestName("tagrole")
	role := model.Role{Code: roleName, Name: roleName, Status: 1, DataScope: access.DataScopeAll}
	require.NoError(t, db.Create(&role).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Where("role_id=?", role.ID).Delete(&model.AdminUserRoleMap{}).Error)
		assert.NoError(t, db.Where("role_id=?", role.ID).Delete(&model.RoleMenuMap{}).Error)
		assert.NoError(t, db.Unscoped().Delete(&role).Error)
	})
	require.NoError(t, db.Create(&model.AdminUserRoleMap{Uid: editor.id, RoleId: role.ID}).Error)
	grant := func(codes ...string) {
		t.Helper()
		for _, code := range codes {
			require.NoError(t, db.Create(&model.RoleMenuMap{RoleId: role.ID, MenuId: findMenuByCode(t, code).ID}).Error)
		}
		require.NoError(t, access.NewPermissionSyncCoordinator().SyncUser(editor.id))
	}
	grant("articleTag:list", "articleTag:create", "articleTag:update", "articleTag:delete")

	const scoped, shared = "/admin/v1/article-tag/", "/admin/v1/tag/"
	name, foreign := uniqueTestName("tag-scope"), uniqueCompactTestName("custom")
	t.Cleanup(func() {
		assert.NoError(t, db.Unscoped().Where("name LIKE ?", name+"%").Delete(&model.Tag{}).Error)
	})
	call(http.MethodGet, shared+"business-types", editor.bearer, nil, e.AuthorizationErr)
	call(http.MethodGet, shared+"list", editor.bearer, nil, e.AuthorizationErr)
	for _, action := range []string{"create", "update", "delete"} {
		call(http.MethodPost, shared+action, editor.bearer, map[string]any{"id": 1, "name": name, "business_type": foreign}, e.AuthorizationErr)
	}
	call(http.MethodPost, shared+"create", authorization, map[string]any{"name": name, "business_type": foreign, "status": 0}, e.SUCCESS)
	call(http.MethodPost, scoped+"create", editor.bearer, map[string]any{"name": name}, e.SUCCESS)
	call(http.MethodPost, scoped+"create", editor.bearer, map[string]any{"name": name, "business_type": "article"}, e.InvalidParameter)
	call(http.MethodPost, scoped+"create", editor.bearer, map[string]any{"name": name + "-spoof", "business_type": foreign}, e.InvalidParameter)
	call(http.MethodGet, scoped+"list?business_type="+foreign, editor.bearer, nil, e.InvalidParameter)
	list := "list?keyword=" + url.QueryEscape(name)
	entry := call(http.MethodGet, scoped+list+"&per_page=1", editor.bearer, nil, e.SUCCESS)
	require.EqualValues(t, 1, entry["total"])
	rows := entry["data"].([]any)
	require.Len(t, rows, 1)
	articleTag := rows[0].(map[string]any)
	require.Equal(t, "article", articleTag["business_type"])
	articleID := uint(articleTag["id"].(float64))
	other := call(http.MethodGet, shared+list+"&business_type="+foreign, authorization, nil, e.SUCCESS)
	require.EqualValues(t, 1, other["total"])
	foreignID := uint(other["data"].([]any)[0].(map[string]any)["id"].(float64))

	call(http.MethodPost, scoped+"update", editor.bearer, map[string]any{"id": articleID, "name": name + "-article", "business_type": foreign}, e.InvalidParameter)
	call(http.MethodPost, scoped+"delete", editor.bearer, map[string]any{"id": articleID, "business_type": foreign}, e.InvalidParameter)
	call(http.MethodPost, scoped+"update", editor.bearer, map[string]any{"id": foreignID, "name": name + "-spoof"}, e.NotFound)
	call(http.MethodPost, scoped+"delete", editor.bearer, map[string]any{"id": foreignID}, e.NotFound)
	call(http.MethodPost, scoped+"update", editor.bearer, map[string]any{"id": articleID, "name": name + "-article"}, e.SUCCESS)
	call(http.MethodPost, shared+"update", authorization, map[string]any{"id": foreignID, "name": name + "-other"}, e.SUCCESS)
	read := call(http.MethodGet, scoped+list, editor.bearer, nil, e.SUCCESS)
	require.Equal(t, name+"-article", read["data"].([]any)[0].(map[string]any)["name"])
	call(http.MethodPost, scoped+"delete", editor.bearer, map[string]any{"id": articleID}, e.SUCCESS)
	read = call(http.MethodGet, shared+list, authorization, nil, e.SUCCESS)
	require.EqualValues(t, 1, read["total"])
	require.Equal(t, name+"-other", read["data"].([]any)[0].(map[string]any)["name"])

	grant("tag:create")
	types := func() []string {
		t.Helper()
		res := call(http.MethodGet, shared+"business-types", editor.bearer, nil, e.SUCCESS)
		var codes []string
		for _, value := range res["types"].([]any) {
			codes = append(codes, value.(string))
		}
		require.NotEmpty(t, codes)
		require.Equal(t, "article", codes[0])
		require.True(t, slices.IsSorted(codes[1:]))
		return codes
	}
	require.Contains(t, types(), foreign)
	call(http.MethodPost, shared+"delete", authorization, map[string]any{"id": foreignID}, e.SUCCESS)
	require.NotContains(t, types(), foreign)
}

// 模拟中间件已经放行，业务开始写入前离岗事务已经提交。
func TestCatalogWritesRejectStalePermission(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	admittedVersion, err := casbinx.PermissionVersionInTx(db)
	require.NoError(t, err)
	require.NotZero(t, admittedVersion)
	require.NoError(t, access.RunPermissionTransaction(db, casbinx.AdvancePermissionVersion))

	cases := []struct {
		path    string
		catalog taxonomy.Catalog
		model   any
	}{
		{"tag", taxonomy.Tags, model.NewTag()},
		{"article-tag", taxonomy.BusinessTags(model.TagBusinessTypeArticle), model.NewTag()},
		{"article-category", taxonomy.ArticleCategories, model.NewArticleCategory()},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			name := uniqueTestName("revoked")
			fields := form.TaxonomyFields{Name: name + "-changed"}
			data := map[string]any{"name": name, "status": 1}
			if tc.catalog != taxonomy.ArticleCategories {
				data["business_type"] = model.TagBusinessTypeArticle
				fields.BusinessType = model.TagBusinessTypeArticle
			}
			createFields := fields
			createFields.Name = name + "-new"
			namesToCheck := []string{name, fields.Name, createFields.Name}
			require.NoError(t, db.Model(tc.model).Create(data).Error)
			t.Cleanup(func() {
				assert.NoError(t, db.Unscoped().Where("name IN ?", namesToCheck).Delete(tc.model).Error)
			})
			var id uint
			require.NoError(t, db.Model(tc.model).Where("name = ?", name).Pluck("id", &id).Error)
			require.NotZero(t, id)
			reject := func(action string, write func(context.Context) (string, error)) {
				t.Helper()
				ctx := access.WithVerifiedPermission(context.Background(), http.MethodPost, "/admin/v1/"+tc.path+"/"+action, admittedVersion)
				_, err := write(ctx)
				var businessErr *e.BusinessError
				if assert.ErrorAs(t, err, &businessErr, action) {
					assert.Equal(t, e.AuthorizationErr, businessErr.GetCode(), action)
				}
			}
			reject("create", func(ctx context.Context) (string, error) { return tc.catalog.Create(ctx, &createFields) })
			reject("update", func(ctx context.Context) (string, error) { return tc.catalog.Update(ctx, id, &fields) })
			reject("delete", func(ctx context.Context) (string, error) { return tc.catalog.Delete(ctx, id) })
			var names []string
			require.NoError(t, db.Model(tc.model).Where("name IN ?", namesToCheck).Pluck("name", &names).Error)
			require.Equal(t, []string{name}, names)
		})
	}
}
