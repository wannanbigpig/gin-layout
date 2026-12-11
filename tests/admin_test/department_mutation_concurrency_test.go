package admin_test

import (
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// TestDepartmentDeleteSeesChildCommittedBeforePermissionLock 验证删除等待期间新增的子部门会阻止父部门删除。
func TestDepartmentDeleteSeesChildCommittedBeforePermissionLock(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	name := uniqueCompactTestName("deptdelete")
	parent := model.Department{Code: name, Name: name, Pids: "0", Level: 1}
	require.NoError(t, db.Create(&parent).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("id = ? OR pid = ?", parent.ID, parent.ID).Delete(&model.Department{}).Error)
	})

	reached, release := make(chan struct{}), make(chan struct{})
	var paused atomic.Bool
	var releaseOnce sync.Once
	resume := func() { releaseOnce.Do(func() { close(release) }) }
	callback := uniqueTestName("pause_department_delete")
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table != "permission_policy_versions" {
			return
		}
		lock, ok := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
		if ok && lock.Strength == "UPDATE" && paused.CompareAndSwap(false, true) {
			close(reached)
			<-release
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Query().Remove(callback)) })
	defer resume()

	deleteBody := mustJSONBody(t, map[string]any{"id": parent.ID})
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- postRequest("/admin/v1/department/delete", &deleteBody) }()
	awaitFileQuery(t, reached)

	childName := uniqueCompactTestName("deptchild")
	createBody := mustJSONBody(t, map[string]any{"name": childName, "pid": parent.ID, "sort": 1})
	created := decodeResult(t, postRequest("/admin/v1/department/create", &createBody))
	require.Equal(t, e.SUCCESS, created.Code, created.Msg)
	resume()

	select {
	case response := <-done:
		result := decodeResult(t, response)
		require.Equal(t, e.DepartmentHasChildren, result.Code, result.Msg)
	case <-time.After(5 * time.Second):
		t.Fatal("department delete did not finish")
	}
	var child model.Department
	require.NoError(t, db.Where("pid = ? AND name = ?", parent.ID, childName).First(&child).Error)
	require.NoError(t, db.First(&parent, parent.ID).Error)
	require.EqualValues(t, 1, parent.ChildrenNum)
}
