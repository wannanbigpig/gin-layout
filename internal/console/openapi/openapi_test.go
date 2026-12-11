package openapi

import (
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.yaml.in/yaml/v4"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/routers"
)

func TestAnyRouteOpenAPIPath(t *testing.T) {
	handle := func(*gin.Context) {}
	catalog, err := routers.CompileRouteTree(routers.RouteGroupDef{
		Security: routers.SecurityAccessTokenPermission,
		Routes: []routers.RouteDef{
			routers.Any("multi", "多方法接口", handle),
			routers.GET("single", "单方法接口", handle),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Paths map[string]map[string]any
	}
	if err := yaml.Unmarshal([]byte(buildYAML(collectEndpoints(catalog))), &document); err != nil {
		t.Fatal(err)
	}
	path := document.Paths["/multi"]
	for _, method := range []string{"get", "post", "put", "patch", "delete", "head", "options", "trace"} {
		operation, ok := path[method].(map[string]any)
		if !ok || operation["x-security-policy"] != "access_token_permission" || operation["operationId"] != operationID(method, "/multi") {
			t.Errorf("unexpected operation for %s: %v", method, path[method])
		}
	}
	additional, ok := path["x-additional-methods"].([]any)
	if len(path) != 9 || !ok || len(additional) != 1 || additional[0] != "CONNECT" {
		t.Errorf("unexpected path item keys or additional methods: %v", path)
	}
	if single := document.Paths["/single"]; len(single) != 1 || single["get"] == nil {
		t.Errorf("unexpected single-method path item: %v", single)
	}
}

func TestBuildYAMLRendersCredentialSecuritySchemes(t *testing.T) {
	endpoints := []endpoint{
		{Path: "/public", Method: "get", Summary: "public", Tag: "test", Security: routers.SecurityPublic},
		{Path: "/refresh", Method: "post", Summary: "refresh", Tag: "test", Security: routers.SecurityRefreshCookie},
		{Path: "/ws", Method: "get", Summary: "ws", Tag: "test", Security: routers.SecurityWebSocketTicket},
		{Path: "/auth", Method: "get", Summary: "auth", Tag: "test", Auth: routers.AuthModeAuth, Security: routers.SecurityAccessTokenPermission},
	}
	yaml := buildYAML(endpoints)
	for _, expected := range []string{
		"version: \"" + global.Version + "\"",
		"RefreshCookie:\n      type: apiKey",
		"WebSocketTicket:\n      type: apiKey",
		"\"/public\":\n    get:",
		"\"/refresh\":\n    post:",
		"- RefreshCookie: []",
		"- WebSocketTicket: []",
		"- BearerAuth: []",
		"x-security-policy: \"public\"",
	} {
		if !strings.Contains(yaml, expected) {
			t.Errorf("generated YAML missing %q", expected)
		}
	}
}

func TestProtocolResponses(t *testing.T) {
	for _, tc := range []struct {
		endpoint endpoint
		want     []string
	}{
		{endpoint{Path: "/ping", Method: "get"}, []string{"text/plain", "example: pong"}},
		{endpoint{Path: "/health/readiness", Method: "get"}, []string{"'503'", "#/components/schemas/Readiness"}},
		{endpoint{
			Path:     "/admin/v1/common/ws",
			Method:   "get",
			Security: routers.SecurityWebSocketTicket,
		}, []string{"'101'", "Switching Protocols"}},
	} {
		var operation strings.Builder
		writeOperation(&operation, tc.endpoint, tc.endpoint.Path)
		for _, expected := range tc.want {
			if !strings.Contains(operation.String(), expected) {
				t.Errorf("%s: missing %s", tc.endpoint.Path, expected)
			}
		}
		if strings.Contains(operation.String(), "#/components/schemas/Response") {
			t.Errorf("%s: unexpected envelope", tc.endpoint.Path)
		}
	}
}
