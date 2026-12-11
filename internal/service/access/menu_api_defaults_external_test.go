package access

import (
	"net/http"
	"testing"
)

// TestAddExternalBinding 验证注册单条外部菜单绑定后能读到对应菜单编码和外部来源标记。
func TestAddExternalBinding(t *testing.T) {
	ClearExternalBindings()
	defer ClearExternalBindings()

	AddExternalBinding(ExternalMenuAPIBinding{
		MenuCode: "product:list",
		Route:    "/admin/v1/product/list",
		Method:   http.MethodGet,
	})

	bindings := LoadExternalBindings()
	if len(bindings) != 1 {
		t.Fatalf("expected 1 external binding, got %d", len(bindings))
	}
	if bindings[0].MenuCode != "product:list" {
		t.Fatalf("unexpected menu code: %s", bindings[0].MenuCode)
	}
	if bindings[0].Source != BindingSourceExternal {
		t.Fatalf("expected external source %d, got %d", BindingSourceExternal, bindings[0].Source)
	}
}

// TestAddExternalBindings 验证批量注册的两条外部菜单绑定均可读取。
func TestAddExternalBindings(t *testing.T) {
	ClearExternalBindings()
	defer ClearExternalBindings()

	bindings := []ExternalMenuAPIBinding{
		{MenuCode: "product:list", Route: "/admin/v1/product/list", Method: http.MethodGet},
		{MenuCode: "product:create", Route: "/admin/v1/product/create", Method: http.MethodPost},
	}
	AddExternalBindings(bindings)

	loaded := LoadExternalBindings()
	if len(loaded) != 2 {
		t.Fatalf("expected 2 external bindings, got %d", len(loaded))
	}
}

// TestLoadExternalBindingsReturnsClone 验证修改加载结果不会改变注册的外部菜单绑定。
func TestLoadExternalBindingsReturnsClone(t *testing.T) {
	ClearExternalBindings()
	defer ClearExternalBindings()

	AddExternalBinding(ExternalMenuAPIBinding{
		MenuCode: "test:code",
		Route:    "/test",
		Method:   http.MethodGet,
	})

	loaded := LoadExternalBindings()
	loaded[0].MenuCode = "mutated"

	original := LoadExternalBindings()
	if original[0].MenuCode == "mutated" {
		t.Fatal("expected LoadExternalBindings to return a clone")
	}
}

// TestClearExternalBindings 验证清空外部菜单绑定后再次加载得到空列表。
func TestClearExternalBindings(t *testing.T) {
	ClearExternalBindings()
	defer ClearExternalBindings()

	AddExternalBinding(ExternalMenuAPIBinding{
		MenuCode: "test:code",
		Route:    "/test",
		Method:   http.MethodGet,
	})

	ClearExternalBindings()
	bindings := LoadExternalBindings()
	if len(bindings) != 0 {
		t.Fatalf("expected 0 external bindings after clear, got %d", len(bindings))
	}
}

// TestMergeBindingsNoDuplicates 验证内置和外部菜单绑定合并时，同一条绑定只计一次。
func TestMergeBindingsNoDuplicates(t *testing.T) {
	builtin := []defaultMenuAPIBinding{
		{MenuCode: "menu:list", Route: "/admin/v1/menu/list", Method: http.MethodGet},
		{MenuCode: "menu:update", Route: "/admin/v1/menu/update", Method: http.MethodPost},
	}
	external := []ExternalMenuAPIBinding{
		{MenuCode: "menu:list", Route: "/admin/v1/menu/list", Method: http.MethodGet}, // duplicate
		{MenuCode: "product:list", Route: "/admin/v1/product/list", Method: http.MethodGet},
	}

	merged := MergeBindings(builtin, external)
	if len(merged) != 3 {
		t.Fatalf("expected 3 merged bindings, got %d", len(merged))
	}
}

// TestMergeBindingsEmptyBuiltin 验证仅有外部绑定时仍保留其菜单编码。
func TestMergeBindingsEmptyBuiltin(t *testing.T) {
	external := []ExternalMenuAPIBinding{
		{MenuCode: "product:list", Route: "/admin/v1/product/list", Method: http.MethodGet},
	}

	merged := MergeBindings(nil, external)
	if len(merged) != 1 {
		t.Fatalf("expected 1 merged binding, got %d", len(merged))
	}
	if merged[0].MenuCode != "product:list" {
		t.Fatalf("unexpected menu code: %s", merged[0].MenuCode)
	}
}

// TestMergeBindingsEmptyExternal 验证未注册外部绑定时仍保留内置绑定。
func TestMergeBindingsEmptyExternal(t *testing.T) {
	builtin := []defaultMenuAPIBinding{
		{MenuCode: "menu:list", Route: "/admin/v1/menu/list", Method: http.MethodGet},
	}

	merged := MergeBindings(builtin, nil)
	if len(merged) != 1 {
		t.Fatalf("expected 1 merged binding, got %d", len(merged))
	}
}

// TestGetBindingStats 验证分别统计内置、外部、重复绑定以及去重后的绑定总数。
func TestGetBindingStats(t *testing.T) {
	builtin := []defaultMenuAPIBinding{
		{MenuCode: "menu:list", Route: "/admin/v1/menu/list", Method: http.MethodGet},
	}
	external := []ExternalMenuAPIBinding{
		{MenuCode: "menu:list", Route: "/admin/v1/menu/list", Method: http.MethodGet}, // duplicate
		{MenuCode: "product:list", Route: "/admin/v1/product/list", Method: http.MethodGet},
	}

	stats := GetBindingStats(builtin, external)
	if stats["builtin_count"] != 1 {
		t.Fatalf("expected builtin_count=1, got %d", stats["builtin_count"])
	}
	if stats["external_count"] != 2 {
		t.Fatalf("expected external_count=2, got %d", stats["external_count"])
	}
	if stats["total_count"] != 2 {
		t.Fatalf("expected total_count=2, got %d", stats["total_count"])
	}
	if stats["duplicate_count"] != 1 {
		t.Fatalf("expected duplicate_count=1, got %d", stats["duplicate_count"])
	}
}

// TestBindingDiff 验证绑定差集仅返回外部新增的菜单绑定。
func TestBindingDiff(t *testing.T) {
	builtin := []defaultMenuAPIBinding{
		{MenuCode: "menu:list", Route: "/admin/v1/menu/list", Method: http.MethodGet},
	}
	external := []ExternalMenuAPIBinding{
		{MenuCode: "menu:list", Route: "/admin/v1/menu/list", Method: http.MethodGet}, // exists in builtin
		{MenuCode: "product:list", Route: "/admin/v1/product/list", Method: http.MethodGet},
	}

	diff := BindingDiff(builtin, external)
	if len(diff) != 1 {
		t.Fatalf("expected 1 diff binding, got %d", len(diff))
	}
	if diff[0].MenuCode != "product:list" {
		t.Fatalf("unexpected menu code in diff: %s", diff[0].MenuCode)
	}
}

// TestNewMenuAPIDefaultsServiceWithExternalBindings 验证默认服务同时加载内置绑定和已注册的外部绑定。
func TestNewMenuAPIDefaultsServiceWithExternalBindings(t *testing.T) {
	ClearExternalBindings()
	defer ClearExternalBindings()

	AddExternalBinding(ExternalMenuAPIBinding{
		MenuCode: "product:list",
		Route:    "/admin/v1/product/list",
		Method:   http.MethodGet,
	})

	service := NewMenuAPIDefaultsService()
	stats := service.BindingStats()

	if stats["external_count"] != 1 {
		t.Fatalf("expected 1 external binding, got %d", stats["external_count"])
	}
	if stats["builtin_count"] == 0 {
		t.Fatal("expected builtin bindings to be loaded")
	}
}

// TestNewMenuAPIDefaultsServiceWithDepsExternalBindings 验证显式注入依赖时也能加载已注册的外部绑定。
func TestNewMenuAPIDefaultsServiceWithDepsExternalBindings(t *testing.T) {
	service := NewMenuAPIDefaultsServiceWithDeps(MenuAPIDefaultsServiceDeps{
		ExternalBindings: []ExternalMenuAPIBinding{
			{MenuCode: "product:list", Route: "/admin/v1/product/list", Method: http.MethodGet},
		},
	})

	stats := service.BindingStats()
	if stats["external_count"] != 1 {
		t.Fatalf("expected 1 external binding, got %d", stats["external_count"])
	}
}

// TestNewMenuAPIDefaultsServiceWithoutExternalBindings 验证关闭外部绑定后，已注册的外部条目不会加载到服务中。
func TestNewMenuAPIDefaultsServiceWithoutExternalBindings(t *testing.T) {
	ClearExternalBindings()
	defer ClearExternalBindings()

	AddExternalBinding(ExternalMenuAPIBinding{
		MenuCode: "product:list",
		Route:    "/admin/v1/product/list",
		Method:   http.MethodGet,
	})

	includeExternal := false
	service := NewMenuAPIDefaultsServiceWithDeps(MenuAPIDefaultsServiceDeps{
		IncludeExternal: &includeExternal,
	})

	stats := service.BindingStats()
	if stats["external_count"] != 0 {
		t.Fatalf("expected 0 external bindings when disabled, got %d", stats["external_count"])
	}
}

// TestMenuAPIDefaultsServiceAddExternalBinding 验证向服务追加外部绑定后，外部条目数和合并总数同时更新。
func TestMenuAPIDefaultsServiceAddExternalBinding(t *testing.T) {
	service := NewMenuAPIDefaultsServiceWithDeps(MenuAPIDefaultsServiceDeps{
		Bindings: []defaultMenuAPIBinding{
			{MenuCode: "menu:list", Route: "/admin/v1/menu/list", Method: http.MethodGet},
		},
	})

	service.AddExternalBinding(ExternalMenuAPIBinding{
		MenuCode: "product:list",
		Route:    "/admin/v1/product/list",
		Method:   http.MethodGet,
	})

	stats := service.BindingStats()
	if stats["external_count"] != 1 {
		t.Fatalf("expected 1 external binding after add, got %d", stats["external_count"])
	}
	if stats["total_count"] != 2 {
		t.Fatalf("expected 2 total bindings after add, got %d", stats["total_count"])
	}
}

// TestMenuAPIDefaultsServiceBuiltinBindings 验证单独读取内置和外部绑定时，各自只包含相应来源的条目。
func TestMenuAPIDefaultsServiceBuiltinBindings(t *testing.T) {
	service := NewMenuAPIDefaultsServiceWithDeps(MenuAPIDefaultsServiceDeps{
		Bindings: []defaultMenuAPIBinding{
			{MenuCode: "menu:list", Route: "/admin/v1/menu/list", Method: http.MethodGet},
		},
	})

	builtin := service.BuiltinBindings()
	if len(builtin) != 1 {
		t.Fatalf("expected 1 builtin binding, got %d", len(builtin))
	}

	external := service.ExternalBindings()
	if len(external) != 0 {
		t.Fatalf("expected 0 external bindings, got %d", len(external))
	}
}

// TestDefaultMenuAPIBindingRouteSetIncludesExternal 验证默认绑定路由集合包含已注册的外部路由。
func TestDefaultMenuAPIBindingRouteSetIncludesExternal(t *testing.T) {
	ClearExternalBindings()
	defer ClearExternalBindings()

	AddExternalBinding(ExternalMenuAPIBinding{
		MenuCode: "generated:list",
		Route:    "/admin/v1/generated/list",
		Method:   http.MethodGet,
	})

	routeSet := DefaultMenuAPIBindingRouteSet()
	key := http.MethodGet + " /admin/v1/generated/list"
	if _, ok := routeSet[key]; !ok {
		t.Fatal("expected external binding route to be included in route set")
	}
}

// TestBuiltinDefaultMenuAPIBindingRouteSetExcludesExternal 验证内置绑定路由集合排除已注册的外部路由。
func TestBuiltinDefaultMenuAPIBindingRouteSetExcludesExternal(t *testing.T) {
	ClearExternalBindings()
	defer ClearExternalBindings()

	AddExternalBinding(ExternalMenuAPIBinding{
		MenuCode: "generated:list",
		Route:    "/admin/v1/generated/list",
		Method:   http.MethodGet,
	})

	routeSet := BuiltinDefaultMenuAPIBindingRouteSet()
	key := http.MethodGet + " /admin/v1/generated/list"
	if _, ok := routeSet[key]; ok {
		t.Fatal("expected external binding route to be excluded from builtin route set")
	}
}

// TestFormatExternalBindings 验证生成的外部绑定代码包含菜单编码。
func TestFormatExternalBindings(t *testing.T) {
	bindings := []ExternalMenuAPIBinding{
		{MenuCode: "product:list", Route: "/admin/v1/product/list", Method: http.MethodGet, Source: BindingSourceExternal, Description: "产品列表"},
	}

	code := FormatExternalBindings(bindings)
	if code == "" {
		t.Fatal("expected non-empty code output")
	}
	if !containsString(code, "product:list") {
		t.Fatal("expected code to contain menu code")
	}
}

// TestFormatExternalBindingsEmpty 验证没有外部绑定时生成结果为空。
func TestFormatExternalBindingsEmpty(t *testing.T) {
	code := FormatExternalBindings(nil)
	if code != "" {
		t.Fatal("expected empty code output for nil bindings")
	}
}

func containsString(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsStringHelper(s, substr))
}

func containsStringHelper(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
