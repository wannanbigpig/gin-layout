package admin_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

func TestPermissionEditRequiresLogin(t *testing.T) {
	body := `{"id":10,"name":"ping","description":"服务心跳检测接口","method":"GET","route":"/ping","is_auth":0,"sort":100}`
	resp := anonymousPostRequest("/admin/v1/permission/update", &body)

	assert.Equal(t, http.StatusUnauthorized, resp.Code)
	result := decodeResult(t, resp)
	assert.Equal(t, e.NotLogin, result.Code)
}

func TestPermissionListRequiresLogin(t *testing.T) {
	queryParams := &url.Values{}
	queryParams.Set("page", "1")
	queryParams.Set("per_page", "1")
	queryParams.Set("name", "ping")
	queryParams.Set("method", "GET")
	queryParams.Set("route", "/ping")
	queryParams.Set("is_auth", "1")
	resp := anonymousGetRequest("/admin/v1/permission/list", queryParams)

	assert.Equal(t, http.StatusUnauthorized, resp.Code)
	result := decodeResult(t, resp)
	assert.Equal(t, e.NotLogin, result.Code)
}

func TestPermissionListWithAuthorization(t *testing.T) {
	requireMySQL(t)

	queryParams := &url.Values{}
	queryParams.Set("page", "1")
	queryParams.Set("per_page", "5")
	queryParams.Set("method", "GET")

	resp := getRequest("/admin/v1/permission/list", queryParams)

	assert.Equal(t, http.StatusOK, resp.Code)
	result := decodeResult(t, resp)
	assert.Equal(t, e.SUCCESS, result.Code)
}

func TestPermissionOptionsWithAuthorization(t *testing.T) {
	requireMySQL(t)

	resp := getRequest("/admin/v1/permission/options", &url.Values{"keyword": {"菜单"}})
	assert.Equal(t, http.StatusOK, resp.Code)
	assert.Equal(t, e.SUCCESS, decodeResult(t, resp).Code)
}

func TestPermissionUpdateValidationWithAuthorization(t *testing.T) {
	requireMySQL(t)

	body := `{}`
	resp := postRequest("/admin/v1/permission/update", &body)

	assert.Equal(t, http.StatusBadRequest, resp.Code)
	result := decodeResult(t, resp)
	assert.Equal(t, e.InvalidParameter, result.Code)
}

func TestPermissionEnglishSortEditPreservesChineseSource(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	api := &model.Api{
		Code:            uniqueCompactTestName("apisort"),
		Name:            "自定义接口名称",
		NameI18n:        `{"zh-CN":"目录原名","en-US":"API Permission List"}`,
		DescriptionI18n: `{"zh-CN":"目录原描述","en-US":"List API permissions"}`,
		Method:          "GET",
		Sort:            10,
	}
	require.NoError(t, db.Create(api).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(&model.Api{}, api.ID).Error) })
	list := func(locale string) map[string]any {
		t.Helper()
		query := url.Values{"keyword": {api.Code}, "page": {"1"}, "per_page": {"1"}}
		resp := performRequestWithHeaders(http.MethodGet, "/admin/v1/permission/list?"+query.Encode(), nil, authorization, map[string]string{"Accept-Language": locale})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		rows := decodeResult(t, resp).Data.(map[string]any)["data"].([]any)
		require.Len(t, rows, 1)
		return rows[0].(map[string]any)
	}
	english := list("en-US")
	require.Equal(t, "API Permission List", english["name"])
	require.Equal(t, "List API permissions", english["description"])
	require.Equal(t, api.Name, english["name_zh_cn"])
	require.Equal(t, "", english["description_zh_cn"])

	for _, sort := range []int{27, 0} {
		payload, err := json.Marshal(map[string]any{
			"id":          api.ID,
			"name":        english["name_zh_cn"],
			"description": english["description_zh_cn"],
			"sort":        sort,
		})
		require.NoError(t, err)
		body := string(payload)
		updated := performRequestWithHeaders(http.MethodPost, "/admin/v1/permission/update", &body, authorization, map[string]string{"Accept-Language": "en-US"})
		require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
		chinese := list("zh-CN")
		require.Equal(t, api.Name, chinese["name"])
		require.Equal(t, "", chinese["description"])
		require.Equal(t, float64(sort), chinese["sort"])
		english = list("en-US")
		require.Equal(t, "API Permission List", english["name"])
		require.Equal(t, "List API permissions", english["description"])
	}
}

func TestPermissionOptionsPageAfterFirstTwoHundred(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	prefix := uniqueCompactTestName("apiopt")
	rows := make([]model.Api, 201)
	for i := range rows {
		rows[i] = model.Api{Code: prefix + strconv.Itoa(i), Name: prefix, Route: "/test/" + prefix + "/" + strconv.Itoa(i), Method: "GET", IsAuth: 2}
	}
	require.NoError(t, db.CreateInBatches(&rows, 50).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Where("name = ?", prefix).Delete(&model.Api{}).Error) })
	query := url.Values{"keyword": {prefix}, "is_auth": {"2"}}
	page := func() []any {
		resp := getRequest("/admin/v1/permission/options", &query)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		return decodeResult(t, resp).Data.(map[string]any)["result"].([]any)
	}
	first := page()
	require.Len(t, first, 200)
	query.Set("page", "2")
	last := page()
	require.Len(t, last, 1)
	assert.Equal(t, float64(rows[0].ID), last[0].(map[string]any)["id"])
	assert.NotEqual(t, last[0], first[199])
}
