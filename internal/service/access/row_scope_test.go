package access

import "testing"

func TestRecordCreationScopesDoNotLetSelfGrantImpersonateAnotherDepartment(t *testing.T) {
	rows := RecordRows{scope: &scopeResult{OwnerUID: 7, HasOwnerUID: true, DeptIDs: []uint{2}, OwnDeptIDs: []uint{3}}}
	for _, example := range []struct {
		dept, owner     uint
		member, allowed bool
	}{
		{1, 7, false, false}, // 仅本人权限不能借不相关的部门建档。
		{1, 7, true, true},
		{1, 9, true, false},
		{2, 7, false, true}, // 广范围的独立部门授权继续生效。
		{3, 7, false, true}, // 仅本人任岗范围已按真实成员关系计算。
		{3, 9, false, false},
	} {
		if got := rows.AllowsCreate(example.dept, example.owner, example.member); got != example.allowed {
			t.Errorf("%+v: got %v", example, got)
		}
	}
	if !rows.Allows(1, 7) {
		t.Error("existing personally owned records lost their original scope")
	}
}
