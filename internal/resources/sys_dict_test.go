package resources

import (
	"encoding/json"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

func TestDictOptionValuesPreserveJSONTypes(t *testing.T) {
	for _, tc := range []struct {
		row      model.SysDictItem
		expected string
	}{
		{model.SysDictItem{TypeCode: "yes_no", NumberValue: new(uint8(0))}, "0"},
		{model.SysDictItem{TypeCode: "task_run_status", NumberValue: new(uint8(6))}, "6"},
		{model.SysDictItem{TypeCode: "task_run_status", NumberValue: new(uint8(9))}, "9"},
		{model.SysDictItem{TypeCode: "http_method", TextValue: new("GET")}, `"GET"`},
		{model.SysDictItem{TypeCode: "custom_code", TextValue: new("001")}, `"001"`},
		{model.SysDictItem{TypeCode: "custom_code", TextValue: new("2")}, `"2"`},
	} {
		options, err := ToSysDictOptions([]model.SysDictItem{tc.row})
		if err != nil {
			t.Fatal(err)
		}
		listItem := NewSysDictItemTransformer().ToStruct(&tc.row)
		for _, value := range []any{listItem.Value, options[0].Value} {
			got, err := json.Marshal(value)
			if err != nil || string(got) != tc.expected {
				t.Fatalf("%s value = %s, error = %v, want %s", tc.row.TypeCode, got, err, tc.expected)
			}
		}
	}
}

func TestDictOptionsRejectInvalidBuiltinNumber(t *testing.T) {
	for _, row := range []model.SysDictItem{
		{TypeCode: "task_run_status", TextValue: new("01")},
		{TypeCode: "task_run_status", TextValue: new("retrying")},
		{TypeCode: "task_run_status", TextValue: new("256")},
		{TypeCode: "task_run_status", NumberValue: new(uint8(10))},
		{TypeCode: "task_detail_record_mode", NumberValue: new(uint8(0))},
		{TypeCode: "yes_no", NumberValue: new(uint8(1)), TextValue: new("1")},
	} {
		if _, err := ToSysDictOptions([]model.SysDictItem{row}); err == nil {
			t.Errorf("expected invalid %s dictionary item to fail", row.TypeCode)
		}
	}
}
