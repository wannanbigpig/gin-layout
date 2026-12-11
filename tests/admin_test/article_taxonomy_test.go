package admin_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
)

// 用同篇文章的两份修订校验目录改名、停用、草稿保存及站内阅读查询的边界。
func TestArticleTaxonomyPublicationAndSelections(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	category := func() model.ArticleCategory {
		t.Helper()
		c := model.ArticleCategory{Name: uniqueCompactTestName("artcat"), Status: 1}
		require.NoError(t, db.Create(&c).Error)
		t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(&c).Error) })
		return c
	}
	tag := func(business string) model.Tag {
		t.Helper()
		label := model.Tag{BusinessType: business, Name: uniqueCompactTestName("arttag"), Status: 1}
		require.NoError(t, db.Create(&label).Error)
		t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(&label).Error) })
		return label
	}
	first, second := category(), category()
	one, two, foreign := tag("article"), tag("article"), tag("product")
	name := uniqueCompactTestName("artreview")
	reviewer := model.AdminUser{Username: name, Nickname: name, Status: 1, CountryCode: "86", IsSuperAdmin: 1}
	require.NoError(t, db.Create(&reviewer).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(&reviewer).Error) })
	claims := token.NewAdminCustomClaims(&reviewer)
	jwt, err := token.Generate(claims)
	require.NoError(t, err)
	session := model.AdminLoginLogs{UID: reviewer.ID, Username: name, JwtID: claims.ID, LoginStatus: model.LoginStatusSuccess, Type: model.LoginTypeLogin, TokenExpires: &utils.FormatDate{Time: claims.ExpiresAt.Time}}
	require.NoError(t, db.Create(&session).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(&session).Error) })
	request := func(method, path, bearer string, fields any, code int) map[string]any {
		t.Helper()
		var body *string
		if fields != nil {
			b := mustJSONBody(t, fields)
			body = &b
		}
		rec := performRequest(method, path, body, bearer)
		res := decodeResult(t, rec)
		require.Equal(t, code, res.Code, "%s %s: %s", method, path, res.Msg)
		return res.Data.(map[string]any)
	}
	const admin, center = "/admin/v1/article/", "/admin/v1/article-center/"
	opts := request(http.MethodGet, admin+"taxonomy-options", authorization, nil, e.SUCCESS)
	option := func(id uint, name string) map[string]any { return map[string]any{"id": float64(id), "name": name} }
	require.Contains(t, opts["categories"], option(first.ID, first.Name))
	require.Contains(t, opts["tags"], option(one.ID, one.Name))
	require.NotContains(t, opts["tags"], option(foreign.ID, foreign.Name))

	title := uniqueCompactTestName("artmeta")
	fields := map[string]any{"title": title, "content": "Working Markdown", "dept_id": 1, "category_id": first.ID, "category": "untrusted name", "tag_ids": []uint{foreign.ID}}
	request(http.MethodPost, admin+"create", authorization, fields, e.InvalidParameter)
	fields["tag_ids"] = []uint{two.ID, one.ID}
	created := request(http.MethodPost, admin+"create", authorization, fields, e.SUCCESS)
	id, version := uint(created["id"].(float64)), uint(created["version"].(float64))
	t.Cleanup(func() {
		assert.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleEvent{}).Error)
		assert.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleRevision{}).Error)
		assert.NoError(t, db.Delete(&model.Article{}, id).Error)
	})
	detail := fmt.Sprintf("detail?id=%d", id)
	firstDraft := request(http.MethodGet, admin+detail, authorization, nil, e.SUCCESS)
	firstRev := uint(firstDraft["revision_id"].(float64))
	require.Equal(t, first.Name, firstDraft["category"])
	oldTags := []any{option(two.ID, two.Name), option(one.ID, one.Name)}
	require.Equal(t, oldTags, firstDraft["tags"])
	flow := func(action, bearer string) {
		t.Helper()
		change := request(http.MethodPost, admin+action, bearer, map[string]any{"id": id, "version": version}, e.SUCCESS)
		version = uint(change["version"].(float64))
	}
	flow("submit", authorization)
	flow("approve", "Bearer "+jwt)
	rename := uniqueCompactTestName("renamed")
	require.NoError(t, db.Model(&first).Update("name", rename).Error)
	require.NoError(t, db.Model(&two).Update("name", rename).Error)
	write := func() {
		t.Helper()
		fields["id"], fields["version"] = id, version
		ch := request(http.MethodPost, admin+"update", authorization, fields, e.SUCCESS)
		version = uint(ch["version"].(float64))
	}
	fields["category_id"], fields["tag_ids"] = second.ID, []uint{two.ID}
	fields["tag_names"] = []string{rename, "  " + foreign.Name + " ", foreign.Name}
	write()
	delete(fields, "tag_names")
	var fromName model.Tag
	require.NoError(t, db.Where("business_type = ? AND name = ?", model.TagBusinessTypeArticle, foreign.Name).Take(&fromName).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(&fromName).Error) })
	require.NotEqual(t, foreign.ID, fromName.ID)
	working := request(http.MethodGet, admin+detail, authorization, nil, e.SUCCESS)
	require.Equal(t, second.Name, working["category"])
	require.Equal(t, []any{option(two.ID, rename), option(fromName.ID, foreign.Name)}, working["tags"])
	options := request(http.MethodGet, admin+"taxonomy-options", authorization, nil, e.SUCCESS)
	require.Contains(t, options["tags"], option(fromName.ID, foreign.Name))
	list := func(cat, tag uint, want int) {
		t.Helper()
		path := fmt.Sprintf("%slist?keyword=%s&category_id=%d&tag_id=%d", center, url.QueryEscape(title), cat, tag)
		page := request(http.MethodGet, path, "Bearer "+jwt, nil, e.SUCCESS)
		require.EqualValues(t, want, page["total"])
		if want == 1 {
			require.Equal(t, oldTags, page["data"].([]any)[0].(map[string]any)["tags"])
		}
	}
	read := request(http.MethodGet, center+detail, "Bearer "+jwt, nil, e.SUCCESS)
	require.Equal(t, firstDraft["category"], read["category"])
	require.Equal(t, oldTags, read["tags"])
	list(first.ID, one.ID, 1)
	list(second.ID, one.ID, 0)
	list(first.ID, foreign.ID, 0)
	historical := request(http.MethodGet, admin+detail+fmt.Sprintf("&revision_id=%d", firstRev), authorization, nil, e.SUCCESS)
	require.Equal(t, oldTags, historical["tags"])
	// 原客户端省略新版字段，保留结构化选择；目录停用后当前工作稿仍可保留、移除。
	delete(fields, "category")
	delete(fields, "category_id")
	delete(fields, "tag_ids")
	write()
	fields["tag_names"] = []string{one.Name}
	write()
	appended := request(http.MethodGet, admin+detail, authorization, nil, e.SUCCESS)
	require.Equal(t, []any{option(two.ID, rename), option(fromName.ID, foreign.Name), option(one.ID, one.Name)}, appended["tags"])
	delete(fields, "tag_names")
	require.NoError(t, db.Model(&second).Update("status", 0).Error)
	require.NoError(t, db.Model(&two).Update("status", 0).Error)
	fields["category_id"], fields["tag_ids"] = second.ID, []uint{two.ID}
	write()
	fields["category_id"], fields["tag_ids"] = uint(0), []uint{}
	write()
	cleared := request(http.MethodGet, admin+detail, authorization, nil, e.SUCCESS)
	require.EqualValues(t, 0, cleared["category_id"])
	require.Empty(t, cleared["category"])
	require.Equal(t, []any{}, cleared["tags"])
	fields["category_id"], fields["version"] = second.ID, version
	request(http.MethodPost, admin+"update", authorization, fields, e.InvalidParameter)
	fields["category_id"], fields["tag_ids"] = uint(0), []uint{two.ID}
	request(http.MethodPost, admin+"update", authorization, fields, e.InvalidParameter)
	// 禁用标签不能通过手输重新启用；同一请求中先解析的新标签也回滚。
	rollbackName := uniqueCompactTestName("artrollback")
	fields["tag_ids"], fields["tag_names"] = []uint{}, []string{rollbackName, rename}
	request(http.MethodPost, admin+"update", authorization, fields, e.InvalidParameter)
	var count int64
	require.NoError(t, db.Model(&model.Tag{}).Where("name = ?", rollbackName).Count(&count).Error)
	require.Zero(t, count)
	fields["tag_names"], fields["version"] = []string{rollbackName}, version-1
	request(http.MethodPost, admin+"update", authorization, fields, e.ArticleVersionConflict)
	require.NoError(t, db.Model(&model.Tag{}).Where("name = ?", rollbackName).Count(&count).Error)
	require.Zero(t, count)
	fields["tag_names"], fields["version"] = []string{"  "}, version
	request(http.MethodPost, admin+"update", authorization, fields, e.InvalidParameter)
	names := make([]string, 100)
	for i := range names {
		names[i] = fmt.Sprintf("%s-%d", rollbackName, i)
	}
	fields["tag_names"], fields["tag_ids"] = names, []uint{one.ID}
	request(http.MethodPost, admin+"update", authorization, fields, e.InvalidParameter)
	require.NoError(t, db.Model(&model.Tag{}).Where("name IN ?", names).Count(&count).Error)
	require.Zero(t, count)
	delete(fields, "tag_names")
	// 原有自由文本写入和筛选仍被接受。
	delete(fields, "category_id")
	fields["tag_ids"], fields["category"] = []uint{}, "Legacy data"
	write()
	page := request(http.MethodGet, admin+"list?keyword="+url.QueryEscape(title)+"&category=Legacy+data", authorization, nil, e.SUCCESS)
	require.EqualValues(t, 1, page["total"])
}

// TestArticleConcurrentTypedTags 验证并发保存反序标签时复用同一批目录项，修订保留各自输入顺序。
func TestArticleConcurrentTypedTags(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	first := uniqueCompactTestName("concurrentTag")
	second := strings.ToUpper(first)
	t.Cleanup(func() {
		assert.NoError(t, db.Unscoped().Where("business_type = ? AND name IN ?", model.TagBusinessTypeArticle, []string{first, second}).Delete(&model.Tag{}).Error)
	})
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, names := range [][]string{{first, second}, {second, first}} {
		payload := mustJSONBody(t, map[string]any{"dept_id": 1, "title": names[0], "content": "Draft", "tag_names": names})
		go func() {
			<-start
			responses <- performRequest(http.MethodPost, "/admin/v1/article/create", &payload, authorization)
		}()
	}
	close(start)
	tagIDs := map[string]uint{}
	for range 2 {
		resp := <-responses
		result := decodeResult(t, resp)
		require.Equal(t, e.SUCCESS, result.Code, resp.Body.String())
		id := uint(result.Data.(map[string]any)["id"].(float64))
		t.Cleanup(func() {
			assert.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleEvent{}).Error)
			assert.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleRevision{}).Error)
			assert.NoError(t, db.Delete(&model.Article{}, id).Error)
		})
		var revision model.ArticleRevision
		require.NoError(t, db.Where("article_id = ?", id).Take(&revision).Error)
		require.Len(t, revision.Tags, 2)
		require.Equal(t, revision.Title, revision.Tags[0].Name)
		require.NotEqual(t, revision.Tags[0].ID, revision.Tags[1].ID)
		for _, tag := range revision.Tags {
			if previous, ok := tagIDs[tag.Name]; ok {
				require.Equal(t, previous, tag.ID)
			}
			tagIDs[tag.Name] = tag.ID
		}
	}
	require.Len(t, tagIDs, 2)
}
