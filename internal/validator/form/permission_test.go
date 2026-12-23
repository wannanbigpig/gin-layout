package form

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	validatorx "github.com/wannanbigpig/gin-layout/internal/validator"
)

func TestUpdatePermissionAllowsThreeStateIsAuth(t *testing.T) {
	if err := validatorx.InitValidatorTrans("zh"); err != nil {
		t.Fatalf("init validator: %v", err)
	}
	gin.SetMode(gin.TestMode)

	body := `{"id":1,"name":"route-authz","description":"test","is_auth":2,"sort":100}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req

	payload := NewUpdateApiForm()
	if err := ctx.ShouldBind(payload); err != nil {
		t.Fatalf("expected is_auth=2 to pass validation, got %v", err)
	}
}

func TestUpdatePermissionAllowsOmittedIsAuth(t *testing.T) {
	if err := validatorx.InitValidatorTrans("zh"); err != nil {
		t.Fatalf("init validator: %v", err)
	}
	body := `{"id":1,"name":"route-authz","description":"test","sort":100}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req

	payload := NewUpdateApiForm()
	if err := ctx.ShouldBind(payload); err != nil {
		t.Fatalf("expected omitted is_auth to pass validation, got %v", err)
	}
}

func TestListPermissionAllowsThreeStateIsAuth(t *testing.T) {
	if err := validatorx.InitValidatorTrans("zh"); err != nil {
		t.Fatalf("init validator: %v", err)
	}
	gin.SetMode(gin.TestMode)

	req := httptest.NewRequest(http.MethodGet, "/?is_auth=2", nil)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req

	payload := NewListApiQuery()
	if err := ctx.ShouldBindQuery(payload); err != nil {
		t.Fatalf("expected list is_auth=2 to pass validation, got %v", err)
	}
}

func TestListPermissionFiltersByAnyMethod(t *testing.T) {
	if err := validatorx.InitValidatorTrans("zh"); err != nil {
		t.Fatal(err)
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/?method=ANY", nil)
	payload := NewListApiQuery()
	if err := ctx.ShouldBindQuery(payload); err != nil || payload.Method != "ANY" {
		t.Fatalf("expected ANY permission filter, got %q, %v", payload.Method, err)
	}
}

func TestUpdatePermissionRejectsUnknownIsAuth(t *testing.T) {
	if err := validatorx.InitValidatorTrans("zh"); err != nil {
		t.Fatalf("init validator: %v", err)
	}
	gin.SetMode(gin.TestMode)

	body := `{"id":1,"name":"route-invalid","is_auth":3,"sort":100}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req

	payload := NewUpdateApiForm()
	if err := ctx.ShouldBind(payload); err == nil {
		t.Fatal("expected is_auth=3 to fail validation")
	}
}

func TestPermissionSortRequiredAndNonNegative(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field string
		valid bool
	}{
		{"zero", `,"sort":0`, true},
		{"max", `,"sort":2147483647`, true},
		{"absent", "", false},
		{"null", `,"sort":null`, false},
		{"negative", `,"sort":-1`, false},
		{"fraction", `,"sort":1.5`, false},
		{"overflow", `,"sort":2147483648`, false},
		{"string", `,"sort":"0"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"id":1,"name":"接口","is_auth":1` + tc.field + "}"
			for _, payload := range []any{NewUpdateApiForm(), NewCreateApiForm()} {
				if err := bindJSONBody(t, body, payload); (err == nil) != tc.valid {
					t.Errorf("%T %s validation error=%v", payload, tc.name, err)
				}
			}
		})
	}
}

func TestPermissionSortFormRequiresExplicitNumber(t *testing.T) {
	for _, tc := range []struct {
		sort  string
		valid bool
	}{{"0", true}, {"12", true}, {"", false}, {"-1", false}, {"12ab", false}} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("id=1&name=api&sort="+tc.sort))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = req
		if err := ctx.ShouldBind(NewUpdateApiForm()); (err == nil) != tc.valid {
			t.Errorf("form sort=%q validation error=%v", tc.sort, err)
		}
	}
}
