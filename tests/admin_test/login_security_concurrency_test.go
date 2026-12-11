package admin_test

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

// TestConcurrentFirstLoginFailuresBothCount 验证同一账号尚无失败记录时，两次并发失败都会计入锁定。
func TestConcurrentFirstLoginFailuresBothCount(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	username := uniqueCompactTestName("firstloginfail")
	t.Cleanup(func() {
		require.NoError(t, db.Where("username = ?", username).Delete(&model.LoginSecurityState{}).Error)
	})

	ready, release := make(chan struct{}, 2), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	const hook = "test:pause_initial_login_failure_insert"
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(hook, func(tx *gorm.DB) {
		if state, ok := tx.Statement.Dest.(*model.LoginSecurityState); ok && state.Username == username {
			ready <- struct{}{}
			<-release
		}
	}))
	var attempts sync.WaitGroup
	defer func() {
		resume()
		attempts.Wait()
		require.NoError(t, db.Callback().Create().Remove(hook))
	}()
	errs := make(chan error, 2)
	for range 2 {
		attempts.Go(func() {
			state := model.NewLoginSecurityState()
			state.SetDB(db)
			errs <- state.IncrementFailCount(username, 2, 15)
		})
	}
	awaitFileQuery(t, ready)
	awaitFileQuery(t, ready)
	resume()
	awaitFileMutation(t, errs)
	awaitFileMutation(t, errs)

	var state model.LoginSecurityState
	require.NoError(t, db.Where("username = ?", username).Take(&state).Error)
	require.Equal(t, uint(2), state.FailCount)
	require.NotNil(t, state.LockUntil)
}
