package role

import (
	"encoding/json"
	"testing"
)

// TestBuildRoleDiffIncludesStatusDisplay 验证角色启停状态发生变化时，审计差异包含对应的展示文案。
func TestBuildRoleDiffIncludesStatusDisplay(t *testing.T) {
	raw := buildRoleDiff(
		map[string]any{"status": uint8(0)},
		map[string]any{"status": uint8(1)},
	)
	var items []map[string]any
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		t.Fatalf("expected valid json diff, got err=%v raw=%s", err, raw)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 diff item, got %d", len(items))
	}
	if items[0]["before_display"] != "禁用" || items[0]["after_display"] != "启用" {
		t.Fatalf("unexpected status display mapping: %#v", items[0])
	}
}

// TestBuildRoleDiffIncludesDataScopeAndDepartments 验证角色审计记录数据范围和授权部门的变化。
func TestBuildRoleDiffIncludesDataScopeAndDepartments(t *testing.T) {
	raw := buildRoleDiff(map[string]any{
		"data_scope": uint8(3),
		"dept_ids":   []uint{},
	}, map[string]any{
		"data_scope": uint8(5),
		"dept_ids":   []uint{2, 4},
	})
	var items []map[string]any
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0]["field"] != "data_scope" || items[0]["after_display"] != "自定义部门" || items[1]["field"] != "dept_ids" {
		t.Fatalf("missing data scope audit: %s", raw)
	}
}
