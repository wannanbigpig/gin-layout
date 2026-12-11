package access

import (
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
)

// TestParseAncestorIDs 验证解析父级路径时忽略根占位符 0 并保留祖先顺序。
func TestParseAncestorIDs(t *testing.T) {
	got := parseAncestorIDs("0,2,7")
	if len(got) != 2 || got[0] != 2 || got[1] != 7 {
		t.Fatalf("unexpected ancestor ids: %#v", got)
	}
}

// TestIsRealRoleMenu 验证可授权节点只包含需要权限的按钮和叶子页面，排除展示目录、父页和登录可见菜单。
func TestIsRealRoleMenu(t *testing.T) {
	descendants := map[uint]struct{}{
		7: {},
	}

	if !isRealRoleMenu(model.RolePermissionMenuInfo{ID: 78, Type: model.BUTTON, IsAuth: global.Yes, Status: global.Yes}, descendants) {
		t.Fatal("expected auth button to be a real role menu")
	}

	if isRealRoleMenu(model.RolePermissionMenuInfo{ID: 2, Type: model.CATALOGUE, IsAuth: global.Yes, Status: global.Yes}, descendants) {
		t.Fatal("expected catalogue menu to be filtered out")
	}

	if isRealRoleMenu(model.RolePermissionMenuInfo{ID: 7, Type: model.MENU, IsAuth: global.Yes, Status: global.Yes}, descendants) {
		t.Fatal("expected page parent with assignable descendants to be filtered out")
	}

	if !isRealRoleMenu(model.RolePermissionMenuInfo{ID: 5, Type: model.MENU, IsAuth: global.Yes, Status: global.Yes}, descendants) {
		t.Fatal("expected auth leaf page to be kept")
	}

	if isRealRoleMenu(model.RolePermissionMenuInfo{ID: 1, Type: model.MENU, IsAuth: global.No, Status: global.Yes}, descendants) {
		t.Fatal("expected login-visible menu to be filtered out")
	}
}

// TestRoleMenuRuleSetNormalizeKeepsOnlyRealMenuIDs 验证保存角色菜单前过滤不可授权节点并去除重复 ID。
func TestRoleMenuRuleSetNormalizeKeepsOnlyRealMenuIDs(t *testing.T) {
	rules := &roleMenuRuleSet{
		realMenuIDs: map[uint]struct{}{
			34: {},
			78: {},
		},
	}

	got := rules.normalize([]uint{1, 2, 34, 34, 78})
	if len(got) != 2 || got[0] != 34 || got[1] != 78 {
		t.Fatalf("unexpected normalized menu ids: %#v", got)
	}
}
