package api_permission

import (
	"errors"
	"strings"
	"testing"

	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestApiBuildListCondition 验证 API 列表能组合关键词、多语言名称、方法、路由、认证和生效状态筛选。
func TestApiBuildListCondition(t *testing.T) {
	isAuth := int8(1)
	isEffective := int8(0)
	params := &form.ListPermission{
		Name:        "ping",
		Method:      "GET",
		Route:       "/ping",
		Keyword:     "svc",
		IsAuth:      &isAuth,
		IsEffective: &isEffective,
	}

	condition, args := NewApiService().buildListCondition(params)
	expected := "(name like ? OR name_i18n like ? OR route like ? OR code = ?) AND (name like ? OR name_i18n like ?) AND method = ? AND route like ? AND is_auth = ? AND is_effective = ?"
	if condition != expected {
		t.Fatalf("unexpected condition: %s", condition)
	}
	if len(args) != 10 {
		t.Fatalf("unexpected args len: %d", len(args))
	}
}

// TestValidateAuthModeUpdateAllowsOmittedAndSameValue 验证更新 API 时允许省略认证模式，或提交与路由声明相同的值。
func TestValidateAuthModeUpdateAllowsOmittedAndSameValue(t *testing.T) {
	same := int8(2)
	if err := validateAuthModeUpdate(2, nil); err != nil {
		t.Fatalf("omitted is_auth should be allowed: %v", err)
	}
	if err := validateAuthModeUpdate(2, &same); err != nil {
		t.Fatalf("same is_auth should be compatible: %v", err)
	}
}

// TestValidateAuthModeUpdateRejectsChange 验证修改路由声明生成的认证模式时返回参数错误，并说明配置来源。
func TestValidateAuthModeUpdateRejectsChange(t *testing.T) {
	requested := int8(1)
	err := validateAuthModeUpdate(2, &requested)
	var businessErr *e.BusinessError
	if !errors.As(err, &businessErr) {
		t.Fatalf("expected business error, got %T: %v", err, err)
	}
	if businessErr.GetCode() != e.InvalidParameter || !strings.Contains(businessErr.GetMessage(), "路由声明") {
		t.Fatalf("unexpected error: %v", businessErr)
	}
}

// TestAPIPermissionDiffExcludesGeneratedAuthMode 验证可编辑字段的审计规则排除由路由声明生成的认证模式。
func TestAPIPermissionDiffExcludesGeneratedAuthMode(t *testing.T) {
	for _, rule := range apiPermissionDiffRules {
		if rule.Field == "is_auth" {
			t.Fatal("generated is_auth must not be part of editable audit fields")
		}
	}
}
