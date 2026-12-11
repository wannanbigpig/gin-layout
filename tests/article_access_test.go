package tests

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// 外部文章路径已撤下，站内阅读的三个入口均需登录。
func TestArticleReadingRoutesRequireLogin(t *testing.T) {
	router, err := SetupRouter()
	require.NoError(t, err)
	for _, route := range router.Routes() {
		require.NotContains(t, route.Path, "/public/v1/article/")
	}
	for _, tc := range []struct {
		prefix       string
		status, code int
	}{
		{"/public/v1/article/", http.StatusNotFound, e.NotFound},
		{"/admin/v1/article-center/", http.StatusUnauthorized, e.NotLogin},
	} {
		for _, endpoint := range []string{"list", "detail", "attachment"} {
			path := tc.prefix + endpoint
			t.Run(path, func(t *testing.T) {
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
				require.Equal(t, tc.status, rec.Code, rec.Body.String())
				var result struct {
					Code int `json:"code"`
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
				require.Equal(t, tc.code, result.Code)
			})
		}
	}
}
