package form

import (
	"fmt"
	"math"
	"testing"
)

// TestMutationSortBounds 验证新增和编辑保留缺省排序及零值，并按实际列宽拒绝超界值。
func TestMutationSortBounds(t *testing.T) {
	const (
		mediumIntMax   = 1<<23 - 1
		deptFields     = `"name":"部门"`
		menuFields     = `"type":1,"title_i18n":{"zh-CN":"菜单"}`
		roleFields     = `"name":"角色"`
		configFields   = `"config_key":"example","config_name_i18n":{"zh-CN":"参数"},"value_type":1`
		dictTypeFields = `"type_name_i18n":{"zh-CN":"类型"}`
		dictItemFields = `"type_code":"example","label_i18n":{"zh-CN":"选项"},"value":"item"`
		updateID       = `"id":1,`
	)
	for _, tc := range []struct {
		name       string
		fields     string
		max        int64
		newPayload func() any
	}{
		{"create_dept", deptFields, math.MaxInt32, func() any { return NewCreateDeptForm() }},
		{"update_dept", updateID + deptFields, math.MaxInt32, func() any { return NewUpdateDeptForm() }},
		{"create_menu", menuFields, math.MaxInt32, func() any { return NewCreateMenuForm() }},
		{"update_menu", updateID + menuFields, math.MaxInt32, func() any { return NewUpdateMenuForm() }},
		{"create_role", roleFields, mediumIntMax, func() any { return NewCreateRoleForm() }},
		{"update_role", updateID + roleFields, mediumIntMax, func() any { return NewUpdateRoleForm() }},
		{"create_config", configFields, math.MaxUint32, func() any { return NewCreateSysConfigForm() }},
		{"update_config", updateID + configFields, math.MaxUint32, func() any { return NewUpdateSysConfigForm() }},
		{"create_dict_type", `"type_code":"example",` + dictTypeFields, math.MaxUint32, func() any { return NewCreateSysDictTypeForm() }},
		{"update_dict_type", updateID + dictTypeFields, math.MaxUint32, func() any { return NewUpdateSysDictTypeForm() }},
		{"create_dict_item", dictItemFields, math.MaxUint32, func() any { return NewCreateSysDictItemForm() }},
		{"update_dict_item", updateID + dictItemFields, math.MaxUint32, func() any { return NewUpdateSysDictItemForm() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := bindJSONBody(t, "{"+tc.fields+"}", tc.newPayload()); err != nil {
				t.Fatalf("omitted sort: %v", err)
			}
			for _, value := range []int64{-1, 0, tc.max, tc.max + 1} {
				body := fmt.Sprintf(`{%s,"sort":%d}`, tc.fields, value)
				err := bindJSONBody(t, body, tc.newPayload())
				if (err != nil) != (value < 0 || value > tc.max) {
					t.Errorf("sort=%d max=%d validation=%v", value, tc.max, err)
				}
			}
		})
	}
}
