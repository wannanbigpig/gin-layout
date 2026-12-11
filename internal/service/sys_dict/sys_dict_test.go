package sys_dict

import (
	"encoding/json"
	"errors"
	"testing"

	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestUpdateTypeRejectsImmutableTypeCodeBeforeDBLookup 验证尝试更改字典类型编码时先返回业务错误。
func TestUpdateTypeRejectsImmutableTypeCodeBeforeDBLookup(t *testing.T) {
	typeCode := "new_type"
	err := NewSysDictService().UpdateType(&form.UpdateSysDictType{Id: 1, TypeCode: &typeCode})

	var businessErr *e.BusinessError
	if !errors.As(err, &businessErr) {
		t.Fatalf("expected business error, got %T: %v", err, err)
	}
	if businessErr.GetCode() != e.InvalidParameter {
		t.Fatalf("expected code %d, got %d", e.InvalidParameter, businessErr.GetCode())
	}
}

// TestItemDiffPreservesTextAndNumberDistinction 验证字典值从文本变为数字时，即使显示相同也会留下审计差异。
func TestItemDiffPreservesTextAndNumberDistinction(t *testing.T) {
	diff := buildSysDictItemDiffJSON(map[string]any{"value": "0"}, map[string]any{"value": uint8(0)})
	var changes []struct {
		Field  string
		Before any
		After  any
	}
	if err := json.Unmarshal([]byte(diff), &changes); err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Field != "value" || changes[0].Before != "0" || changes[0].After != float64(0) {
		t.Fatalf("dictionary value type change missing from audit: %s", diff)
	}
}
