package form

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestMutationStringLengthsMatchDatabaseColumns 验证写表单接受达到列宽的中文输入，并拒绝超出一字的输入。
func TestMutationStringLengthsMatchDatabaseColumns(t *testing.T) {
	menuFields := func() map[string]any {
		return map[string]any{"id": 1, "title_i18n": map[string]string{"zh-CN": "菜单"}, "type": 1}
	}
	for _, tc := range []struct {
		name       string
		field      string
		limit      int
		base       map[string]any
		newPayload func() any
	}{
		{"product_name", "name", 200, map[string]any{}, func() any { return NewCreateProductForm() }},
		{"department_name", "name", 60, map[string]any{"id": 1}, func() any { return NewCreateDeptForm() }},
		{"department_description", "description", 255, map[string]any{"id": 1, "name": "部门"}, func() any { return NewUpdateDeptForm() }},
		{"role_name", "name", 60, map[string]any{"id": 1}, func() any { return NewCreateRoleForm() }},
		{"role_description", "description", 255, map[string]any{"id": 1, "name": "角色"}, func() any { return NewUpdateRoleForm() }},
		{"api_description", "description", 255, map[string]any{"id": 1, "name": "接口", "sort": 1}, func() any { return NewUpdateApiForm() }},
		{"api_route", "route", 160, map[string]any{"id": 1, "name": "接口", "sort": 1, "is_auth": 1}, func() any { return NewCreateApiForm() }},
		{"menu_code", "code", 120, menuFields(), func() any { return NewCreateMenuForm() }},
		{"menu_path", "path", 255, menuFields(), func() any { return NewUpdateMenuForm() }},
		{"menu_component", "component_key", 255, menuFields(), func() any { return NewCreateMenuForm() }},
		{"menu_animation", "animate_enter", 60, menuFields(), func() any { return NewCreateMenuForm() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, size := range []int{tc.limit, tc.limit + 1} {
				tc.base[tc.field] = strings.Repeat("字", size)
				body, err := json.Marshal(tc.base)
				if err != nil {
					t.Fatal(err)
				}
				err = bindJSONBody(t, string(body), tc.newPayload())
				if (err != nil) != (size > tc.limit) {
					t.Fatalf("size=%d validation=%v", size, err)
				}
			}
		})
	}
}
