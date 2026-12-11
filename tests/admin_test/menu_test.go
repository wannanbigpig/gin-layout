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

func TestMenuListWithAuthorization(t *testing.T) {
	requireMySQL(t)

	resp := getRequest("/admin/v1/menu/list", &url.Values{"page": {"1"}, "per_page": {"5"}})

	assert.Equal(t, http.StatusOK, resp.Code)
	result := decodeResult(t, resp)
	assert.Equal(t, e.SUCCESS, result.Code)
	firstMenu := firstMenuNode(result.Data)
	if firstMenu != nil {
		_, hasTitle := firstMenu["title"]
		assert.True(t, hasTitle)
		_, hasTitleI18n := firstMenu["title_i18n"]
		assert.False(t, hasTitleI18n)
	}
}

func TestMenuListRequiresLogin(t *testing.T) {
	resp := anonymousGetRequest("/admin/v1/menu/list", &url.Values{"page": {"1"}, "per_page": {"5"}})

	assert.Equal(t, http.StatusUnauthorized, resp.Code)
	result := decodeResult(t, resp)
	assert.Equal(t, e.NotLogin, result.Code)
}

func TestMenuProtectedRoutesRequireLogin(t *testing.T) {
	postCases := []struct {
		name  string
		route string
		body  string
	}{
		{name: "菜单创建需要登录", route: "/admin/v1/menu/create", body: `{}`},
		{name: "菜单更新需要登录", route: "/admin/v1/menu/update", body: `{}`},
		{name: "菜单删除需要登录", route: "/admin/v1/menu/delete", body: `{}`},
		{name: "刷新菜单权限需要登录", route: "/admin/v1/menu/update-all-menu-permissions", body: `{}`},
	}

	for _, tc := range postCases {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			resp := anonymousPostRequest(tc.route, &body)

			assert.Equal(t, http.StatusUnauthorized, resp.Code)
			result := decodeResult(t, resp)
			assert.Equal(t, e.NotLogin, result.Code)
		})
	}

	resp := anonymousGetRequest("/admin/v1/menu/detail", &url.Values{"id": {"1"}})
	assert.Equal(t, http.StatusUnauthorized, resp.Code)
	result := decodeResult(t, resp)
	assert.Equal(t, e.NotLogin, result.Code)
}

func TestMenuWriteFlow(t *testing.T) {
	requireWritableDB(t)

	title := uniqueTestName("menu")
	cleanupMenus(t, testResourcePrefix+"menu")

	createBody := map[string]any{
		"title_i18n": map[string]string{
			"zh-CN": title,
		},
		"code":             title,
		"name":             title,
		"path":             "/" + title,
		"component_key":    "test/component",
		"sort":             10,
		"type":             2,
		"status":           1,
		"is_show":          1,
		"is_auth":          1,
		"animate_enter":    "fadeIn",
		"animate_leave":    "fadeOut",
		"animate_duration": 0.75,
	}
	createBytes, _ := json.Marshal(createBody)
	createPayload := string(createBytes)
	createResp := postRequest("/admin/v1/menu/create", &createPayload)
	createResult := decodeResult(t, createResp)
	assert.Equal(t, e.SUCCESS, createResult.Code)

	for _, tc := range []struct {
		field      string
		code, name string
		want       int
	}{
		{"code", title, title, e.MenuCodeExists},
		{"name", "", title, e.MenuRouteNameExists},
		{"full_path", "", title + "-other", e.MenuPathExists},
	} {
		t.Run("duplicate_"+tc.field, func(t *testing.T) {
			body, _ := json.Marshal(map[string]any{
				"title_i18n": map[string]string{"zh-CN": title + "-duplicate"},
				"code":       tc.code,
				"name":       tc.name,
				"path":       "/" + title,
				"type":       2,
			})
			payload := string(body)
			result := decodeResult(t, postRequest("/admin/v1/menu/create", &payload))
			assert.Equal(t, tc.want, result.Code, result.Msg)
		})
	}

	menu := findMenuByTitle(t, title)

	userMenus := decodeResult(t, getRequest("/admin/v1/admin-user/user-menu-info", nil))
	require.Equal(t, e.SUCCESS, userMenus.Code)
	var route map[string]any
	for _, item := range userMenus.Data.(map[string]any)["result"].([]any) {
		node := item.(map[string]any)
		if node["name"] == title {
			route = node
			break
		}
	}
	require.NotNil(t, route)
	assert.Equal(t, "/"+title, route["full_path"])
	assert.Equal(t, "fadeIn", route["animate_enter"])
	assert.Equal(t, "fadeOut", route["animate_leave"])
	assert.EqualValues(t, 0.75, route["animate_duration"])

	detailResp := getRequest("/admin/v1/menu/detail", &url.Values{"id": {strconv.FormatUint(uint64(menu.ID), 10)}})
	detailResult := decodeResult(t, detailResp)
	assert.Equal(t, e.SUCCESS, detailResult.Code)
	detailData, ok := detailResult.Data.(map[string]any)
	assert.True(t, ok)
	_, hasTitle := detailData["title"]
	assert.False(t, hasTitle)
	titleI18n, ok := detailData["title_i18n"].(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, title, titleI18n["zh-CN"])

	updateBody := map[string]any{
		"id": menu.ID,
		"title_i18n": map[string]string{
			"zh-CN": title,
			"en-US": title + "-u-en",
		},
		"name":          title + "-u-name",
		"path":          "/" + title + "-u-path",
		"component_key": "test/component",
		"sort":          20,
		"type":          2,
		"status":        1,
		"is_show":       1,
		"is_auth":       1,
	}
	updateBytes, _ := json.Marshal(updateBody)
	updatePayload := string(updateBytes)
	updateResp := postRequest("/admin/v1/menu/update", &updatePayload)
	updateResult := decodeResult(t, updateResp)
	assert.Equal(t, e.SUCCESS, updateResult.Code, updateResult.Msg)

	updatedDetailResp := getRequest("/admin/v1/menu/detail", &url.Values{"id": {strconv.FormatUint(uint64(menu.ID), 10)}})
	updatedDetailResult := decodeResult(t, updatedDetailResp)
	assert.Equal(t, e.SUCCESS, updatedDetailResult.Code)
	updatedDetailData, ok := updatedDetailResult.Data.(map[string]any)
	assert.True(t, ok)
	_, hasUpdatedTitle := updatedDetailData["title"]
	assert.False(t, hasUpdatedTitle)
	updatedTitleI18n, ok := updatedDetailData["title_i18n"].(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, title, updatedTitleI18n["zh-CN"])
	assert.Equal(t, title+"-u-en", updatedTitleI18n["en-US"])

	childTitle := uniqueTestName("menu-child")
	childJSON, _ := json.Marshal(map[string]any{"pid": menu.ID, "type": 2, "name": childTitle, "path": childTitle, "title_i18n": map[string]string{"zh-CN": childTitle}})
	childBody := string(childJSON)
	if created := decodeResult(t, postRequest("/admin/v1/menu/create", &childBody)); created.Code != e.SUCCESS {
		t.Fatalf("create child: %v", created)
	}
	child := findMenuByTitle(t, childTitle)
	updateBody["type"], updateBody["code"] = 3, uniqueCompactTestName("button")
	buttonJSON, _ := json.Marshal(updateBody)
	buttonBody := string(buttonJSON)
	rejected := decodeResult(t, postRequest("/admin/v1/menu/update", &buttonBody))
	assert.Equal(t, e.ParentMenuTypeInvalid, rejected.Code, rejected.Msg)
	assert.Equal(t, uint8(2), findMenuByTitle(t, title).Type)

	removeChildJSON, _ := json.Marshal(map[string]any{"id": child.ID})
	removeChild := string(removeChildJSON)
	childRemoved := decodeResult(t, postRequest("/admin/v1/menu/delete", &removeChild))
	assert.Equal(t, e.SUCCESS, childRemoved.Code, childRemoved.Msg)
	converted := decodeResult(t, postRequest("/admin/v1/menu/update", &buttonBody))
	assert.Equal(t, e.SUCCESS, converted.Code, converted.Msg)

	refreshBody := `{}`
	refreshResp := postRequest("/admin/v1/menu/update-all-menu-permissions", &refreshBody)
	refreshResult := decodeResult(t, refreshResp)
	assert.Equal(t, e.SUCCESS, refreshResult.Code, refreshResult.Msg)

	deleteBytes, _ := json.Marshal(map[string]any{"id": menu.ID})
	deletePayload := string(deleteBytes)
	deleteResp := postRequest("/admin/v1/menu/delete", &deletePayload)
	deleteResult := decodeResult(t, deleteResp)
	assert.Equal(t, e.SUCCESS, deleteResult.Code, deleteResult.Msg)
}

func TestMenuUpdateOmittedLocaleUsesReplaceSemantics(t *testing.T) {
	requireWritableDB(t)

	title := uniqueTestName("menu-replace")
	cleanupMenus(t, testResourcePrefix+"menu-replace")
	t.Cleanup(func() {
		cleanupMenus(t, testResourcePrefix+"menu-replace")
	})

	createBody := map[string]any{
		"title_i18n": map[string]string{
			"zh-CN": title + "-zh",
			"en-US": title + "-en",
		},
		"name":          title,
		"path":          "/" + title,
		"component_key": "test/component",
		"sort":          10,
		"type":          2,
		"status":        1,
		"is_show":       1,
		"is_auth":       1,
	}
	createBytes, _ := json.Marshal(createBody)
	createPayload := string(createBytes)
	createResp := postRequest("/admin/v1/menu/create", &createPayload)
	createResult := decodeResult(t, createResp)
	assert.Equal(t, e.SUCCESS, createResult.Code, createResult.Msg)

	menu := findMenuByTitle(t, title+"-zh")

	updateBody := map[string]any{
		"id": menu.ID,
		"title_i18n": map[string]string{
			"zh-CN": title + "-zh-updated",
		},
		"name":          title + "-name-updated",
		"path":          "/" + title + "-path-updated",
		"component_key": "test/component",
		"sort":          20,
		"type":          2,
		"status":        1,
		"is_show":       1,
		"is_auth":       1,
	}
	updateBytes, _ := json.Marshal(updateBody)
	updatePayload := string(updateBytes)
	updateResp := postRequest("/admin/v1/menu/update", &updatePayload)
	updateResult := decodeResult(t, updateResp)
	assert.Equal(t, e.SUCCESS, updateResult.Code, updateResult.Msg)

	detailResp := getRequest("/admin/v1/menu/detail", &url.Values{"id": {strconv.FormatUint(uint64(menu.ID), 10)}})
	detailResult := decodeResult(t, detailResp)
	assert.Equal(t, e.SUCCESS, detailResult.Code, detailResult.Msg)
	detailData, ok := detailResult.Data.(map[string]any)
	assert.True(t, ok)
	titleI18n, ok := detailData["title_i18n"].(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, title+"-zh-updated", titleI18n["zh-CN"])
	_, hasEn := titleI18n["en-US"]
	assert.False(t, hasEn)

	stored, err := model.NewMenuI18n().LocaleTitleMapByMenuID(menu.ID)
	assert.NoError(t, err)
	assert.Equal(t, map[string]string{"zh-CN": title + "-zh-updated"}, stored)
}

func firstMenuNode(data any) map[string]any {
	switch typed := data.(type) {
	case []any:
		if len(typed) == 0 {
			return nil
		}
		node, _ := typed[0].(map[string]any)
		return node
	case map[string]any:
		rows, ok := typed["data"].([]any)
		if !ok || len(rows) == 0 {
			return nil
		}
		node, _ := rows[0].(map[string]any)
		return node
	default:
		return nil
	}
}
