package admin_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/aiprovider"
)

// TestAIProviderConfiguration 验证真实路由下的多供应商管理、密钥保存与默认项并发切换。
func TestAIProviderConfiguration(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	fixture := orderFixture{t: t, db: db}
	call := fixture.call
	const base = "/admin/v1/system/ai-provider/"
	user := orderUser(t, db)
	call(http.MethodGet, base+"list", user.bearer, nil, e.AuthorizationErr)
	name := uniqueCompactTestName("aiReader")
	role := model.Role{Name: name, Code: name, Status: 1}
	require.NoError(t, db.Create(&role).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Where("role_id = ?", role.ID).Delete(&model.RoleMenuMap{}).Error)
		require.NoError(t, db.Where("role_id = ?", role.ID).Delete(&model.AdminUserRoleMap{}).Error)
		require.NoError(t, db.Unscoped().Delete(&role).Error)
	})
	require.NoError(t, db.Create(&model.AdminUserRoleMap{Uid: user.id, RoleId: role.ID}).Error)
	require.NoError(t, db.Create(&model.RoleMenuMap{RoleId: role.ID, MenuId: findMenuByCode(t, "aiProvider:list").ID}).Error)
	require.NoError(t, access.NewPermissionSyncCoordinator().SyncUser(user.id))
	call(http.MethodGet, base+"list", user.bearer, nil, e.SUCCESS)
	secret := "fixture-provider-key"
	fields := map[string]any{"name": "写作服务", "protocol": 1, "base_url": "https://writer.example/v1/", "model": "editor", "api_key": secret}
	call(http.MethodPost, base+"create", user.bearer, fields, e.AuthorizationErr)
	first := uint(call(http.MethodPost, base+"create", authorization, fields, e.SUCCESS)["id"].(float64))
	fields["name"], fields["protocol"] = "第二供应商", 2
	second := uint(call(http.MethodPost, base+"create", authorization, fields, e.SUCCESS)["id"].(float64))
	t.Cleanup(func() { require.NoError(t, db.Delete(&model.AIProvider{}, []uint{first, second}).Error) })
	list := call(http.MethodGet, base+"list?page=1&per_page=20", user.bearer, nil, e.SUCCESS)
	row := list["data"].([]any)[0].(map[string]any)
	require.Equal(t, true, row["has_api_key"])
	require.NotContains(t, row, "api_key")
	require.NotContains(t, row, "api_key_ciphertext")
	require.NotContains(t, fmt.Sprint(list), secret)
	var stored model.AIProvider
	require.NoError(t, db.First(&stored, first).Error)
	require.NotContains(t, stored.APIKeyCiphertext, secret)
	require.NotEmpty(t, stored.APIKeyCiphertext)

	params := func(id uint) map[string]any { return map[string]any{"id": id} }
	for _, route := range []string{"update", "delete", "set-default"} {
		call(http.MethodPost, base+route, user.bearer, params(first), e.AuthorizationErr)
	}
	call(http.MethodPost, base+"set-default", authorization, params(first), e.SUCCESS)
	current, err := aiprovider.Default(t.Context())
	require.NoError(t, err)
	require.Equal(t, secret, current.APIKey)
	require.Equal(t, "https://writer.example/v1", current.BaseURL)
	require.EqualValues(t, 1, current.Protocol)
	fields["id"], fields["api_key"] = first, ""
	fields["base_url"] = "https://elsewhere.example/v1"
	call(http.MethodPost, base+"update", authorization, fields, e.InvalidParameter)
	current, err = aiprovider.Default(t.Context())
	require.NoError(t, err)
	require.Equal(t, "https://writer.example/v1", current.BaseURL)
	fields["base_url"] = "https://writer.example/v1/"
	call(http.MethodPost, base+"update", authorization, fields, e.SUCCESS)
	current, err = aiprovider.Default(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 2, current.Protocol)
	require.Equal(t, secret, current.APIKey)
	fields["base_url"], fields["api_key"] = "https://another.example/v1", "rotated-fixture-key"
	call(http.MethodPost, base+"update", authorization, fields, e.SUCCESS)
	current, err = aiprovider.Default(t.Context())
	require.NoError(t, err)
	require.Equal(t, fields["api_key"], current.APIKey)

	start := make(chan struct{})
	result := make(chan *httptest.ResponseRecorder, 2)
	for _, id := range []uint{first, second} {
		body := mustJSONBody(t, params(id))
		go func() {
			<-start
			result <- performRequest(http.MethodPost, base+"set-default", &body, authorization)
		}()
	}
	close(start)
	for range 2 {
		rec := <-result
		require.Equal(t, e.SUCCESS, decodeResult(t, rec).Code, rec.Body.String())
	}
	rows := call(http.MethodGet, base+"list?page=1", authorization, nil, e.SUCCESS)["data"].([]any)
	defaults := 0
	for _, entry := range rows {
		if entry.(map[string]any)["is_default"] == float64(1) {
			defaults++
		}
	}
	require.Equal(t, 1, defaults)
	call(http.MethodPost, base+"set-default", authorization, params(first), e.SUCCESS)
	fields["enabled"], fields["api_key"] = 0, ""
	call(http.MethodPost, base+"update", authorization, fields, e.SUCCESS)
	_, err = aiprovider.Default(t.Context())
	var businessErr *e.BusinessError
	require.ErrorAs(t, err, &businessErr)
	require.Equal(t, e.ServiceDependencyNotReady, businessErr.GetCode())
	call(http.MethodPost, base+"set-default", authorization, params(first), e.InvalidParameter)
	call(http.MethodPost, base+"set-default", authorization, params(second), e.SUCCESS)
	call(http.MethodPost, base+"delete", authorization, params(second), e.SUCCESS)
	_, err = aiprovider.Default(t.Context())
	require.ErrorAs(t, err, &businessErr)
	require.Equal(t, e.ServiceDependencyNotReady, businessErr.GetCode())
	call(http.MethodPost, base+"set-default", authorization, params(second), e.NotFound)
}

// TestAIProviderCredentialAudit 读取真实创建、轮换操作的持久化请求审计，确认凭据没有写入日志字段。
func TestAIProviderCredentialAudit(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	const base = "/admin/v1/system/ai-provider/"
	const original, rotated = "audit-fixture-api-key-create", "audit-fixture-api-key-update"
	fields := map[string]any{"name": "凭据审计", "protocol": 1, "base_url": "https://writer.example/v1", "model": "writer", "api_key": original}
	body := mustJSONBody(t, fields)
	created := decodeResult(t, performRequest(http.MethodPost, base+"create", &body, authorization))
	require.Equal(t, e.SUCCESS, created.Code)
	id := uint(created.Data.(map[string]any)["id"].(float64))
	t.Cleanup(func() { require.NoError(t, db.Delete(&model.AIProvider{}, id).Error) })
	fields["id"], fields["api_key"] = id, rotated
	body = mustJSONBody(t, fields)
	updated := decodeResult(t, performRequest(http.MethodPost, base+"update", &body, authorization))
	require.Equal(t, e.SUCCESS, updated.Code)
	var logs []model.RequestLogs
	require.Eventually(t, func() bool {
		return db.Where("request_id IN ?", []string{created.RequestId, updated.RequestId}).Find(&logs).Error == nil && len(logs) == 2
	}, 5*time.Second, 50*time.Millisecond)
	for _, item := range logs {
		require.JSONEq(t, `{"api_key":"[redacted]"}`, item.RequestBody)
		for _, field := range []string{item.RequestBody, item.ResponseBody, item.ChangeDiff} {
			require.NotContains(t, field, original)
			require.NotContains(t, field, rotated)
		}
	}
}
