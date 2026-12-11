package admin_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

func TestMissingManagedUserReturnsBusinessErrorWithoutUnauthorized(t *testing.T) {
	requireWritableDB(t)
	const id = uint(4294967295)
	resp := getRequest("/admin/v1/admin-user/detail", &url.Values{"id": {"4294967295"}})
	if resp.Code != http.StatusBadRequest || decodeResult(t, resp).Code != e.UserDoesNotExist {
		t.Fatalf("missing user detail: HTTP=%d %s", resp.Code, resp.Body.String())
	}
	for _, tc := range []struct {
		route string
		body  map[string]any
	}{
		{"/admin/v1/admin-user/update", map[string]any{"id": id, "nickname": "missing"}},
		{"/admin/v1/admin-user/delete", map[string]any{"id": id}},
		{"/admin/v1/admin-user/bind-role", map[string]any{"user_id": id, "role_ids": []uint{}}},
	} {
		body := mustJSONBody(t, tc.body)
		resp := postRequest(tc.route, &body)
		if resp.Code != http.StatusBadRequest || decodeResult(t, resp).Code != e.UserDoesNotExist {
			t.Fatalf("%s: HTTP=%d %s", tc.route, resp.Code, resp.Body.String())
		}
	}
}

func TestDepartmentDeleteRechecksChildrenAndClearsCustomScope(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	parent := model.Department{
		Code:  uniqueCompactTestName("reviewdept"),
		Name:  "删除复核父部门",
		Pids:  "0",
		Level: 1,
	}
	if err := db.Create(&parent).Error; err != nil {
		t.Fatal(err)
	}
	child := model.Department{
		Code:  uniqueCompactTestName("reviewchild"),
		Name:  "删除复核子部门",
		Pid:   parent.ID,
		Pids:  fmt.Sprint(parent.ID),
		Level: 2,
	}
	if err := db.Create(&child).Error; err != nil {
		t.Fatal(err)
	}
	// 故意保持父节点 children_num=0，证明删除核对真实关联而非缓存计数。
	scope := model.RoleDataScopeDept{RoleId: firstActiveRoleID(t), DeptId: parent.ID}
	if err := db.Create(&scope).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("id = ?", scope.ID).Delete(&model.RoleDataScopeDept{})
		db.Unscoped().Where("id IN ?", []uint{parent.ID, child.ID}).Delete(&model.Department{})
	})
	body := mustJSONBody(t, map[string]any{"id": parent.ID})
	resp := postRequest("/admin/v1/department/delete", &body)
	if got := decodeResult(t, resp).Code; got != e.DepartmentHasChildren {
		t.Fatalf("expected actual child to block delete, got %d: %s", got, resp.Body.String())
	}
	if err := db.Unscoped().Delete(&child).Error; err != nil {
		t.Fatal(err)
	}
	resp = postRequest("/admin/v1/department/delete", &body)
	if resp.Code != http.StatusOK || decodeResult(t, resp).Code != e.SUCCESS {
		t.Fatalf("department delete failed: %s", resp.Body.String())
	}
	var count int64
	if err := db.Model(&model.RoleDataScopeDept{}).Where("dept_id = ?", parent.ID).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("deleted department retained %d custom scope rows", count)
	}
}
