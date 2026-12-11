package form

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCreateSysDictTypeRejectsInvalidStatus(t *testing.T) {
	err := bindJSONBody(t, `{"type_code":"test_type","type_name_i18n":{"zh-CN":"测试字典"},"status":2}`, NewCreateSysDictTypeForm())
	if err == nil {
		t.Fatal("expected status=2 to fail validation")
	}
}

func TestUpdateSysDictTypeRejectsTypeCode(t *testing.T) {
	body := `{"id":1,"type_code":"new_type","type_name_i18n":{"zh-CN":"测试字典"},"status":1}`
	if err := bindJSONBody(t, body, NewUpdateSysDictTypeForm()); err == nil {
		t.Fatal("expected update sys dict type_code to fail validation")
	}
}

func TestUpdateSysDictTypeAllowsOmittedTypeCode(t *testing.T) {
	body := `{"id":1,"type_name_i18n":{"zh-CN":"测试字典"},"status":1}`
	if err := bindJSONBody(t, body, NewUpdateSysDictTypeForm()); err != nil {
		t.Fatalf("expected update sys dict type without type_code to pass validation, got %v", err)
	}
}

func TestCreateSysDictItemAllowsValidBinaryFlags(t *testing.T) {
	body := `{"type_code":"test_type","label_i18n":{"zh-CN":"启用","en-US":"Enabled"},"value":"1","is_default":1,"status":0}`
	if err := bindJSONBody(t, body, NewCreateSysDictItemForm()); err != nil {
		t.Fatalf("expected sys_dict_item payload to pass validation, got %v", err)
	}
}

func TestCreateSysDictItemRejectsInvalidDefaultFlag(t *testing.T) {
	body := `{"type_code":"test_type","label_i18n":{"zh-CN":"启用"},"value":"1","is_default":2}`
	err := bindJSONBody(t, body, NewCreateSysDictItemForm())
	if err == nil {
		t.Fatal("expected is_default=2 to fail validation")
	}
}

func TestDictionaryValueFormEncoding(t *testing.T) {
	for _, tc := range []struct {
		value   string
		numeric bool
	}{
		{"0", true},
		{"001", false},
	} {
		form := url.Values{"type_code": {"test"}, "label_i18n": {`{"zh-CN":"测试"}`}, "value": {tc.value}}
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
		ctx.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		params := NewCreateSysDictItemForm()
		if err := ctx.ShouldBind(params); err != nil {
			t.Fatal(err)
		}
		text, number := params.Value.Columns(tc.numeric)
		if tc.numeric {
			if text != nil || number == nil || *number != 0 {
				t.Fatalf("number form value %q: text=%v number=%v", tc.value, text, number)
			}
		} else if number != nil || text == nil || *text != tc.value {
			t.Fatalf("text form value %q: text=%v number=%v", tc.value, text, number)
		}
	}
}
