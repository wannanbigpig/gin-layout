package resources

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

// TestSortResourceValues 验证部门和角色在转换及序列化时保留零值和超出 uint16 的排序值。
func TestSortResourceValues(t *testing.T) {
	for _, tc := range []struct {
		name      string
		max       uint
		transform func(uint) any
	}{
		{"department", math.MaxInt32, func(value uint) any {
			return NewDeptTreeTransformer().ToStruct(&model.Department{Sort: value})
		}},
		{"role", 1<<23 - 1, func(value uint) any {
			return NewRoleTransformer().ToStruct(&model.Role{Sort: value})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, value := range []uint{0, 1 << 16, tc.max} {
				body, err := json.Marshal(tc.transform(value))
				if err != nil {
					t.Fatal(err)
				}
				var result struct {
					Sort *uint `json:"sort"`
				}
				if err := json.Unmarshal(body, &result); err != nil {
					t.Fatal(err)
				}
				if result.Sort == nil || *result.Sort != value {
					t.Errorf("want sort=%d, got %s", value, body)
				}
			}
		})
	}
}
