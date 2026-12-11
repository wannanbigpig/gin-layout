package menu

import (
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/i18n"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestMenuBuildListCondition 验证菜单列表支持多语言标题、路径和编码搜索，并叠加鉴权与状态筛选。
func TestMenuBuildListCondition(t *testing.T) {
	isAuth := int8(1)
	status := int8(1)
	params := &form.ListMenu{
		Keyword: "dashboard",
		IsAuth:  &isAuth,
		Status:  &status,
	}

	condition, args := NewMenuService().buildListCondition(params, true)
	expected := "(id IN (SELECT menu_id FROM menu_i18n WHERE title like ?) OR path like ? OR code = ?) AND is_auth = ? AND status = ?"
	if condition != expected {
		t.Fatalf("unexpected condition: %s", condition)
	}
	if len(args) != 5 {
		t.Fatalf("unexpected args len: %d", len(args))
	}
}

// TestAssembleFullPath 验证菜单相对路径与父路径拼接、外链保持原样、按钮路径为空。
func TestAssembleFullPath(t *testing.T) {
	service := NewMenuService()
	if got := service.buildFullPath("users", "/admin", model.MENU); got != "/admin/users" {
		t.Fatalf("unexpected full path: %s", got)
	}
	if got := service.buildFullPath("https://example.com", "/admin", model.MENU); got != "https://example.com" {
		t.Fatalf("unexpected external path: %s", got)
	}
	if got := service.buildFullPath("button", "/admin", model.BUTTON); got != "" {
		t.Fatalf("expected empty path for button, got %s", got)
	}
}

// TestBuildPids 验证构建祖先路径时追加父节点 ID，并处理无祖先路径的情况。
func TestBuildPids(t *testing.T) {
	service := NewMenuService()
	if got := service.buildPids("0,1", 10); got != "0,1,10" {
		t.Fatalf("unexpected pids: %s", got)
	}
	if got := service.buildPids("", 10); got != "10" {
		t.Fatalf("unexpected root pids: %s", got)
	}
}

// TestMenuLocalePriority 验证传入日语时，菜单的语言回退顺序以简体中文为首、英语为末。
func TestMenuLocalePriority(t *testing.T) {
	priorities := menuLocalePriority("ja-JP")
	if len(priorities) != 3 {
		t.Fatalf("unexpected priorities length: %d", len(priorities))
	}
	if priorities[0] != i18n.LocaleZhCN || priorities[2] != i18n.LocaleEnUS {
		t.Fatalf("unexpected priorities: %+v", priorities)
	}
}
