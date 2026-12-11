package func_make

import (
	"strings"
	"testing"
)

// TestCall 通过批量和单个注册入口绑定函数，核对按名称调用时的参数和返回值。
func TestCall(t *testing.T) {
	registry := New()
	if err := registry.Registers(map[string]any{"echo": func(value string) string { return value }}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register("join", func(values ...string) string { return strings.Join(values, "") }); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []any
		want string
	}{
		{"echo", []any{"1"}, "1"},
		{"join", []any{"2323", "ddd"}, "2323ddd"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := registry.Call(tc.name, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			if len(result) != 1 || result[0].String() != tc.want {
				t.Errorf("调用结果 = %v，期望 %q", result, tc.want)
			}
		})
	}
}
