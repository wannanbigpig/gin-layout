package admin_test

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
)

// TestDisableAccountAndRevokeSessionUsePrimaryOrder 验证设备撤销和停用账号均先锁账号，后到的停用不会持会话锁等待。
func TestDisableAccountAndRevokeSessionUsePrimaryOrder(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	account, other := orderUser(t, db), orderUser(t, db)
	var user model.AdminUser
	require.NoError(t, db.First(&user, account.id).Error)
	_, session := newSessionLockFixtureForUser(t, db, &user)
	require.NoError(t, db.Create(&session).Error)
	// 大表使旧的活跃会话范围读选择 UID 二级索引。
	fillers := make([]model.AdminLoginLogs, 500)
	for i := range fillers {
		fillers[i] = model.AdminLoginLogs{UID: other.id, LoginStatus: model.LoginStatusSuccess, UserAgent: session.UserAgent, TokenExpires: session.TokenExpires}
	}
	require.NoError(t, db.CreateInBatches(&fillers, 100).Error)
	require.NoError(t, db.Exec("ANALYZE TABLE admin_login_logs").Error)

	held, disableStarted, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	const reason = "单条撤销先锁住会话"
	const revokeHook, candHook = "test:revoke_enter_session_primary", "test:disable_read_session_primary"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(revokeHook, func(tx *gorm.DB) {
		values, updates := tx.Statement.Dest.(map[string]any)
		if tx.Statement.Schema == nil || tx.Statement.Schema.Table != "admin_login_logs" || !updates || values["revoked_reason"] != reason {
			return
		}
		// 使用同一撤销事务点锁会话，固定 SQL 已获取主键、尚未维护二级索引的时序。
		var id uint
		err := tx.Session(&gorm.Session{NewDB: true}).Raw("SELECT id FROM admin_login_logs FORCE INDEX (PRIMARY) WHERE id = ? FOR UPDATE", session.ID).Scan(&id).Error
		if err != nil {
			_ = tx.AddError(err)
			return
		}
		close(held)
		select {
		case <-release:
		case <-time.After(8 * time.Second):
			_ = tx.AddError(context.DeadlineExceeded)
		}
	}))
	beginDisable := sync.OnceFunc(func() { close(disableStarted) })
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(candHook, func(tx *gorm.DB) {
		if lock, locking := tx.Statement.Clauses["FOR"].Expression.(clause.Locking); locking && lock.Strength == "UPDATE" &&
			tx.Statement.Schema != nil && tx.Statement.Schema.Table == "admin_user" {
			select {
			case <-held:
				beginDisable()
			default:
			}
		}
	}))
	var requests sync.WaitGroup
	defer func() {
		resume()
		requests.Wait()
		require.NoError(t, db.Callback().Update().Remove(revokeHook))
		require.NoError(t, db.Callback().Query().Remove(candHook))
	}()

	revokeBody := mustJSONBody(t, map[string]any{"id": session.ID, "reason": reason})
	disableBody := mustJSONBody(t, map[string]any{"id": account.id, "status": model.AdminUserStatusDisabled})
	revoked, disabled := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	requests.Go(func() { revoked <- postRequest("/admin/v1/auth/session/revoke", &revokeBody) })
	awaitFileQuery(t, held)
	requests.Go(func() { disabled <- postRequest("/admin/v1/admin-user/update", &disableBody) })
	awaitFileQuery(t, disableStarted)
	select {
	case response := <-disabled:
		t.Fatalf("停用未等待会话撤销: %s", response.Body)
	case <-time.After(60 * time.Millisecond):
	}
	resume()
	for _, response := range []<-chan *httptest.ResponseRecorder{revoked, disabled} {
		result := awaitArticleTagResult(t, response)
		require.Equal(t, e.SUCCESS, result.Code, result.Msg)
	}
	var stored model.AdminLoginLogs
	require.NoError(t, db.First(&stored, session.ID).Error)
	require.Equal(t, model.IsRevokedYes, stored.IsRevoked)
	require.Equal(t, reason, stored.RevokedReason)
	again := decodeResult(t, postRequest("/admin/v1/auth/session/revoke", &revokeBody))
	require.Equal(t, e.InvalidParameter, again.Code)
	require.Equal(t, "会话已撤销", again.Msg)
}

// TestDisableAccountRevokesConcurrentRefreshSession 验证停用等待账号锁后能发现刚提交的刷新会话。
func TestDisableAccountRevokesConcurrentRefreshSession(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	account := orderUser(t, db)
	var user model.AdminUser
	require.NoError(t, db.First(&user, account.id).Error)
	refreshToken, session := newSessionLockFixtureForUser(t, db, &user)
	require.NoError(t, db.Create(&session).Error)

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	refreshDB := newSessionLockConnection(t, db, ctx)
	refreshReady, disableStarted, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	require.NoError(t, refreshDB.Callback().Create().After("gorm:create").Register("test:refresh_before_account_disable_commit", func(tx *gorm.DB) {
		if tx.Statement.Table == "admin_login_logs" && tx.Error == nil {
			close(refreshReady)
			select {
			case <-release:
			case <-ctx.Done():
				_ = tx.AddError(ctx.Err())
			}
		}
	}))
	const hook = "test:disable_account_row_attempt"
	beginDisable := sync.OnceFunc(func() { close(disableStarted) })
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
		if lock, locking := tx.Statement.Clauses["FOR"].Expression.(clause.Locking); locking && lock.Strength == "UPDATE" &&
			tx.Statement.Schema != nil && tx.Statement.Schema.Table == "admin_user" {
			beginDisable()
		}
	}))
	var requests sync.WaitGroup
	defer func() {
		resume()
		requests.Wait()
		require.NoError(t, db.Callback().Query().Remove(hook))
	}()

	refreshed := make(chan error, 1)
	requests.Go(func() {
		_, _, err := auth.NewLoginServiceWithDeps(auth.LoginServiceDeps{LoginLogDB: refreshDB}).
			RefreshByToken(refreshToken, auth.LoginLogInfo{UserAgent: session.UserAgent})
		refreshed <- err
	})
	awaitFileQuery(t, refreshReady)
	disableBody := mustJSONBody(t, map[string]any{"id": account.id, "status": model.AdminUserStatusDisabled})
	disabled := make(chan *httptest.ResponseRecorder, 1)
	requests.Go(func() { disabled <- postRequest("/admin/v1/admin-user/update", &disableBody) })
	awaitFileQuery(t, disableStarted)
	select {
	case response := <-disabled:
		t.Fatalf("停用未等待刷新提交: %s", response.Body)
	case <-time.After(60 * time.Millisecond):
	}
	resume()
	awaitFileMutation(t, refreshed)
	result := awaitArticleTagResult(t, disabled)
	require.Equal(t, e.SUCCESS, result.Code, result.Msg)

	var stored []model.AdminLoginLogs
	require.NoError(t, db.Where("user_agent = ?", session.UserAgent).Order("id").Find(&stored).Error)
	require.Len(t, stored, 2)
	require.Equal(t, model.RevokedCodeTokenRefresh, stored[0].RevokedCode)
	require.Equal(t, model.LoginTypeRefresh, stored[1].Type)
	require.Equal(t, model.IsRevokedYes, stored[1].IsRevoked)
	require.Equal(t, model.RevokedCodeSystemForce, stored[1].RevokedCode)
	require.Equal(t, "系统强制登出（账号被封）", stored[1].RevokedReason)
}

// TestPrepareAccountSessionRevocationKeepsOuterSnapshotCompatibility 验证已固定旧快照的事务仍会撤销之后已提交的会话。
func TestPrepareAccountSessionRevocationKeepsOuterSnapshotCompatibility(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	account := orderUser(t, db)
	var user model.AdminUser
	require.NoError(t, db.First(&user, account.id).Error)
	_, session := newSessionLockFixtureForUser(t, db, &user)
	outer := db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	require.NoError(t, outer.Error)
	defer outer.Rollback()
	var count int64
	require.NoError(t, outer.Model(&model.AdminLoginLogs{}).Where("user_agent = ?", session.UserAgent).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, db.Create(&session).Error)

	_, err := auth.NewLoginService().PrepareUserTokenRevocation(outer, account.id, model.RevokedCodePasswordChangeAdmin, "旧快照撤销")
	require.NoError(t, err)
	require.NoError(t, outer.Commit().Error)
	var stored model.AdminLoginLogs
	require.NoError(t, db.First(&stored, session.ID).Error)
	require.Equal(t, model.IsRevokedYes, stored.IsRevoked)
	require.Equal(t, model.RevokedCodePasswordChangeAdmin, stored.RevokedCode)
}
