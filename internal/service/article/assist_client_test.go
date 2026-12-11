package article

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wannanbigpig/gin-layout/internal/service/aiprovider"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func TestWritingAssistantProviderProtocols(t *testing.T) {
	for _, tc := range []struct {
		name       string
		protocol   uint8
		path, data string
	}{
		{"openai-compatible", 1, "/v1/chat/completions", `{"choices":[{"message":{"role":"assistant","content":"[\"财务\",\" 采购 \",\"财务\"]"},"finish_reason":"stop"}]}`},
		{"anthropic", 2, "/v1/messages", `{"content":[{"type":"thinking","thinking":"internal"},{"type":"text","text":"[\"财务\",\" 采购 \",\"财务\"]"}],"stop_reason":"end_turn"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, tc.path, r.URL.Path)
				var got struct {
					Model    string
					System   string
					Messages []assistantMessage
				}
				require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
				require.Equal(t, "demo-model", got.Model)
				if tc.protocol == 1 {
					require.Equal(t, "Bearer test-credential", r.Header.Get("Authorization"))
					require.Empty(t, r.Header.Get("x-api-key"))
					require.Equal(t, "system", got.Messages[0].Role)
				} else {
					require.Equal(t, "test-credential", r.Header.Get("x-api-key"))
					require.Empty(t, r.Header.Get("Authorization"))
					require.Equal(t, "2023-06-01", r.Header.Get("anthropic-version"))
					require.NotEmpty(t, got.System)
				}
				message := got.Messages[len(got.Messages)-1]
				require.JSONEq(t, `{"title":"报销","content":"采购流程"}`, message.Content)
				_, _ = w.Write([]byte(tc.data))
			}))
			defer server.Close()
			got, err := requestSuggestion(context.Background(), server.Client(), &aiprovider.RuntimeConfig{BaseURL: server.URL + "/v1", Model: "demo-model", Protocol: tc.protocol, APIKey: "test-credential"}, &form.ArticleAssist{Title: "报销", Content: "采购流程", Action: 3})
			require.NoError(t, err)
			require.Equal(t, []string{"财务", "采购"}, got.Tags)
			require.Empty(t, got.Text)
		})
	}
}

func TestWritingSuggestionsOnlyReturnCompleteUsableContent(t *testing.T) {
	out, err := parseSuggestion(1, "## 新稿\n\n![图](attachment:image)")
	require.NoError(t, err)
	require.Contains(t, out.Text, "attachment:image")
	out, err = parseSuggestion(2, "  项目摘要  ")
	require.NoError(t, err)
	require.Equal(t, "项目摘要", out.Text)
	for _, raw := range []string{"", "标签：业务", "[]", `[" "]`, `[1]`} {
		_, err = parseSuggestion(3, raw)
		require.Error(t, err)
	}
	_, err = parseSuggestion(2, strings.Repeat("文", 1001))
	require.Error(t, err)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"partial draft"},"finish_reason":"length"}]}`))
	}))
	defer server.Close()
	_, err = requestSuggestion(context.Background(), server.Client(), &aiprovider.RuntimeConfig{BaseURL: server.URL, Protocol: 1}, &form.ArticleAssist{Content: "draft", Action: 1})
	require.Error(t, err)
}

func TestProviderRequestsDoNotDiscloseCredentialsOrReachPrivateServices(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:443", "10.0.0.5:443", "169.254.169.254:443", "[::1]:443", "[::ffff:127.0.0.1]:443", "100.64.1.1:443"} {
		require.Error(t, checkProviderPeer(context.Background(), "tcp", addr, nil))
	}
	require.ErrorIs(t, suggestionClient.CheckRedirect(nil, nil), http.ErrUseLastResponse)
	require.NoError(t, checkProviderPeer(context.Background(), "tcp", "1.1.1.1:443", nil))
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid Bearer test-credential", http.StatusUnauthorized)
	}))
	defer server.Close()
	_, err := requestSuggestion(context.Background(), server.Client(), &aiprovider.RuntimeConfig{BaseURL: server.URL, Protocol: 1, APIKey: "test-credential"}, &form.ArticleAssist{Content: "draft", Action: 1})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "test-credential")
}
