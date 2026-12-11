package admin_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
)

func newSessionLockFixture(t *testing.T, db *gorm.DB) (string, model.AdminLoginLogs) {
	t.Helper()
	return newSessionLockFixtureForUser(t, db, findAdminUserByUsername(t, "super_admin"))
}

func newSessionLockFixtureForUser(t *testing.T, db *gorm.DB, user *model.AdminUser) (string, model.AdminLoginLogs) {
	t.Helper()
	now := time.Now().UTC()
	expires := now.Add(time.Hour)
	refresh, err := token.Generate(auth.RefreshClaims{
		UserID: user.ID, TokenID: uuid.NewString(), Username: user.Username,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: global.Issuer, Subject: global.PcAdminRefreshSubject,
			ExpiresAt: jwt.NewNumericDate(expires), IssuedAt: jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now), ID: uuid.NewString(),
		},
	})
	require.NoError(t, err)
	hash := sha256.Sum256([]byte(refresh))
	original := model.AdminLoginLogs{
		UID: user.ID, Username: user.Username, JwtID: uuid.NewString(), RefreshTokenHash: hex.EncodeToString(hash[:]),
		UserAgent: uniqueTestName("session_lock"), LoginStatus: model.LoginStatusSuccess, Type: model.LoginTypeLogin,
		TokenExpires: &utils.FormatDate{Time: expires}, RefreshExpires: &utils.FormatDate{Time: expires},
	}
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("user_agent = ?", original.UserAgent).Delete(&model.AdminLoginLogs{}).Error)
	})
	return refresh, original
}

func newSessionLockConnection(t *testing.T, db *gorm.DB, ctx context.Context) *gorm.DB {
	t.Helper()
	pool, err := db.DB()
	require.NoError(t, err)
	conn, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	require.NoError(t, err)
	return conn.WithContext(ctx)
}

// TestRefreshAndRevokeSessionUseSameRowOrder 验证同一会话先进入刷新的事务时，管理员撤销只等待该行。
func TestRefreshAndRevokeSessionUseSameRowOrder(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	refreshToken, original := newSessionLockFixture(t, db)
	require.NoError(t, db.Create(&original).Error)

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	refreshDB := newSessionLockConnection(t, db, ctx)
	revokeDB := newSessionLockConnection(t, db, ctx)
	refreshHolding, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	pauseRefresh := sync.OnceFunc(func() {
		close(refreshHolding)
		select {
		case <-release:
		case <-ctx.Done():
		}
	})
	var workers sync.WaitGroup
	defer func() {
		resume()
		cancel()
		workers.Wait()
	}()
	require.NoError(t, refreshDB.Callback().Query().After("gorm:query").Register("test:refresh_holds_session", func(tx *gorm.DB) {
		if _, locking := tx.Statement.Clauses["FOR"]; tx.Statement.Table == "admin_login_logs" && locking && tx.Error == nil && tx.RowsAffected > 0 {
			pauseRefresh()
		}
	}))
	require.NoError(t, refreshDB.Callback().Update().After("gorm:update").Register("test:refresh_updates_session", func(tx *gorm.DB) {
		if tx.Statement.Table == "admin_login_logs" && tx.Error == nil && tx.RowsAffected > 0 {
			pauseRefresh()
		}
	}))
	// 若首次写入由 Exec 执行，创建新会话前也已经持有旧会话的写锁。
	require.NoError(t, refreshDB.Callback().Create().Before("gorm:create").Register("test:refresh_before_session_creation", func(tx *gorm.DB) {
		if tx.Statement.Table == "admin_login_logs" && tx.Error == nil {
			pauseRefresh()
		}
	}))
	revokeStarted := make(chan struct{})
	startRevoke := sync.OnceFunc(func() { close(revokeStarted) })
	require.NoError(t, revokeDB.Callback().Query().Before("gorm:query").Register("test:revoke_lock_account", func(tx *gorm.DB) {
		if _, locking := tx.Statement.Clauses["FOR"]; tx.Statement.Table == "admin_user" && locking {
			startRevoke()
		}
	}))

	refreshService := auth.NewLoginServiceWithDeps(auth.LoginServiceDeps{LoginLogDB: refreshDB})
	revokeService := auth.NewLoginServiceWithDeps(auth.LoginServiceDeps{
		LoginLogDB: revokeDB, WriteTokenToBlacklist: func(string, time.Duration) error { return nil },
	})
	refreshed, revoked := make(chan error, 1), make(chan error, 1)
	workers.Go(func() {
		_, _, err := refreshService.RefreshByToken(refreshToken, auth.LoginLogInfo{UserAgent: original.UserAgent})
		refreshed <- err
	})
	awaitFileQuery(t, refreshHolding)
	workers.Go(func() {
		revoked <- revokeService.RevokeSession(ctx, original.ID, "会话并发撤销")
	})
	awaitFileQuery(t, revokeStarted)
	assertFileMutationWaits(t, revoked)
	resume()
	awaitFileMutation(t, refreshed)
	awaitFileMutation(t, revoked)

	var logs []model.AdminLoginLogs
	require.NoError(t, db.Where("user_agent = ?", original.UserAgent).Order("id").Find(&logs).Error)
	require.Len(t, logs, 2)
	require.Equal(t, original.ID, logs[0].ID)
	require.Equal(t, model.IsRevokedYes, logs[0].IsRevoked)
	require.Equal(t, model.RevokedCodeTokenRefresh, logs[0].RevokedCode)
	require.Equal(t, model.LoginTypeRefresh, logs[1].Type)
	require.Equal(t, model.IsRevokedYes, logs[1].IsRevoked)
	require.Equal(t, model.RevokedCodeSystemForce, logs[1].RevokedCode)
	require.Equal(t, original.DeviceSessionID(), logs[1].SessionID)
}

// TestForceRevocationFollowsDeviceRotations 验证从旧列表行可撤销两次轮换后的当前令牌，保留同账号的另一台设备。
func TestForceRevocationFollowsDeviceRotations(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	refresh, original := newSessionLockFixture(t, db)
	original.SessionID = original.JwtID
	_, otherDevice := newSessionLockFixture(t, db)
	otherDevice.SessionID = otherDevice.JwtID
	require.NoError(t, db.Create(&original).Error)
	require.NoError(t, db.Create(&otherDevice).Error)

	svc := auth.NewLoginServiceWithDeps(auth.LoginServiceDeps{
		LoginLogDB:            db,
		WriteTokenToBlacklist: func(string, time.Duration) error { return nil },
	})
	for range 2 {
		_, renewed, err := svc.RefreshByToken(refresh, auth.LoginLogInfo{UserAgent: original.UserAgent})
		require.NoError(t, err)
		refresh = renewed
	}
	require.NoError(t, svc.RevokeSession(t.Context(), original.ID, "同设备强制下线"))
	var chain []model.AdminLoginLogs
	require.NoError(t, db.Where("uid = ? AND session_id = ?", original.UID, original.SessionID).Order("id").Find(&chain).Error)
	require.Len(t, chain, 3)
	require.Equal(t, model.RevokedCodeTokenRefresh, chain[0].RevokedCode)
	require.Equal(t, model.RevokedCodeTokenRefresh, chain[1].RevokedCode)
	require.Equal(t, model.RevokedCodeSystemForce, chain[2].RevokedCode)
	require.NoError(t, db.First(&otherDevice, otherDevice.ID).Error)
	require.Equal(t, model.IsRevokedNo, otherDevice.IsRevoked)
	_, _, err := svc.RefreshByToken(refresh, auth.LoginLogInfo{})
	require.Error(t, err)
}

// TestForceRevocationUsesCurrentDeviceAfterOuterSnapshot 验证上层已固定快照时仍可撤销随后轮换的设备会话。
func TestForceRevocationUsesCurrentDeviceAfterOuterSnapshot(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	refresh, original := newSessionLockFixture(t, db)
	require.NoError(t, db.Create(&original).Error)
	outer := db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	require.NoError(t, outer.Error)
	defer outer.Rollback()
	var seen model.AdminLoginLogs
	require.NoError(t, outer.First(&seen, original.ID).Error)
	svc := auth.NewLoginServiceWithDeps(auth.LoginServiceDeps{LoginLogDB: db})
	_, renewed, err := svc.RefreshByToken(refresh, auth.LoginLogInfo{UserAgent: original.UserAgent})
	require.NoError(t, err)
	revoker := auth.NewLoginServiceWithDeps(auth.LoginServiceDeps{
		LoginLogDB: outer, WriteTokenToBlacklist: func(string, time.Duration) error { return nil },
	})
	require.NoError(t, revoker.RevokeSession(t.Context(), original.ID, "历史快照强制下线"))
	require.NoError(t, outer.Commit().Error)
	_, _, err = svc.RefreshByToken(renewed, auth.LoginLogInfo{})
	var rejected *e.BusinessError
	require.ErrorAs(t, err, &rejected)
	require.Equal(t, e.RefreshTokenInvalid, rejected.GetCode())
}

// TestConcurrentRefreshRetainsInvalidErrorAfterRevocation 验证撤销先取得写权限时，后续刷新仍按原错误拒绝。
func TestConcurrentRefreshRetainsInvalidErrorAfterRevocation(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	refreshToken, original := newSessionLockFixture(t, db)
	require.NoError(t, db.Create(&original).Error)

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	revokeTx := db.WithContext(ctx).Begin()
	require.NoError(t, revokeTx.Error)
	var worker sync.WaitGroup
	defer func() {
		_ = revokeTx.Rollback()
		cancel()
		worker.Wait()
	}()
	revoker := auth.NewLoginServiceWithDeps(auth.LoginServiceDeps{
		LoginLogDB: revokeTx, WriteTokenToBlacklist: func(string, time.Duration) error { return nil },
	})
	require.NoError(t, revoker.RevokeSession(ctx, original.ID, "先提交的会话撤销"))

	refreshDB := newSessionLockConnection(t, db, ctx)
	reached := make(chan struct{})
	observeRead := sync.OnceFunc(func() { close(reached) })
	require.NoError(t, refreshDB.Callback().Query().Before("gorm:query").Register("test:refresh_checks_revoked_session", func(tx *gorm.DB) {
		if _, locking := tx.Statement.Clauses["FOR"]; tx.Statement.Table == "admin_user" && locking {
			observeRead()
		}
	}))
	refreshed := make(chan error, 1)
	worker.Go(func() {
		service := auth.NewLoginServiceWithDeps(auth.LoginServiceDeps{LoginLogDB: refreshDB})
		_, _, err := service.RefreshByToken(refreshToken, auth.LoginLogInfo{UserAgent: original.UserAgent})
		refreshed <- err
	})
	awaitFileQuery(t, reached)
	assertFileMutationWaits(t, refreshed)
	require.NoError(t, revokeTx.Commit().Error)
	select {
	case err := <-refreshed:
		var businessErr *e.BusinessError
		require.ErrorAs(t, err, &businessErr)
		require.Equal(t, e.RefreshTokenInvalid, businessErr.GetCode())
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	var logs []model.AdminLoginLogs
	require.NoError(t, db.Where("user_agent = ?", original.UserAgent).Find(&logs).Error)
	require.Len(t, logs, 1)
	require.Equal(t, model.RevokedCodeSystemForce, logs[0].RevokedCode)
}

// TestBatchSessionRevocationByJWTMatchesCurrentRecords 验证同 JWT 多行、多个 JWT、撤销条件和旧快照。
func TestBatchSessionRevocationByJWTMatchesCurrentRecords(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	for _, nested := range []bool{false, true} {
		t.Run(map[bool]string{false: "pool", true: "older_snapshot"}[nested], func(t *testing.T) {
			marker := uniqueTestName("session_jwt_batch")
			t.Cleanup(func() {
				require.NoError(t, db.Unscoped().Where("user_agent = ?", marker).Delete(&model.AdminLoginLogs{}).Error)
			})
			a, b, unrelated := uuid.NewString(), uuid.NewString(), uuid.NewString()
			first := model.AdminLoginLogs{UserAgent: marker, JwtID: a}
			already := model.AdminLoginLogs{UserAgent: marker, JwtID: a, IsRevoked: model.IsRevokedYes, RevokedCode: model.RevokedCodeUserLogout}
			deleted := model.AdminLoginLogs{UserAgent: marker, JwtID: a}
			other := model.AdminLoginLogs{UserAgent: marker, JwtID: unrelated}
			require.NoError(t, db.Create([]*model.AdminLoginLogs{&first, &already, &deleted, &other}).Error)
			require.NoError(t, db.Delete(&deleted).Error)

			actor := db
			if nested {
				actor = db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
				require.NoError(t, actor.Error)
				defer actor.Rollback()
				var count int64
				require.NoError(t, actor.Model(&model.AdminLoginLogs{}).Where("user_agent = ?", marker).Count(&count).Error)
				require.EqualValues(t, 3, count)
			}
			second := model.AdminLoginLogs{UserAgent: marker, JwtID: a}
			third := model.AdminLoginLogs{UserAgent: marker, JwtID: b}
			require.NoError(t, db.Create([]*model.AdminLoginLogs{&second, &third}).Error)

			revoker := model.NewAdminLoginLogs()
			revoker.SetDB(actor)
			reason := "测试保留批量 JWT 撤销"
			require.NoError(t, revoker.UpdateRevokedStatusByJwtIds([]string{b, a, a, uuid.NewString()}, model.RevokedCodeSystemForce, reason, utils.FormatDate{Time: time.Now().UTC()}))
			if nested {
				require.NoError(t, actor.Commit().Error)
			}

			var stored []model.AdminLoginLogs
			require.NoError(t, db.Unscoped().Where("user_agent = ?", marker).Find(&stored).Error)
			byID := make(map[uint]model.AdminLoginLogs, len(stored))
			for _, row := range stored {
				byID[row.ID] = row
			}
			require.Len(t, byID, 6)
			for _, id := range []uint{first.ID, second.ID, third.ID} {
				require.Equal(t, model.IsRevokedYes, byID[id].IsRevoked)
				require.Equal(t, model.RevokedCodeSystemForce, byID[id].RevokedCode)
				require.Equal(t, reason, byID[id].RevokedReason)
			}
			require.Equal(t, model.RevokedCodeUserLogout, byID[already.ID].RevokedCode)
			require.Equal(t, model.IsRevokedNo, byID[deleted.ID].IsRevoked)
			require.Equal(t, model.IsRevokedNo, byID[other.ID].IsRevoked)
		})
	}
}

// TestSessionRefreshUsesCurrentVersionInOlderTransaction 验证旧快照中可发现新会话，也不会刷新已撤销会话。
func TestSessionRefreshUsesCurrentVersionInOlderTransaction(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	for _, visible := range []bool{false, true} {
		t.Run(map[bool]string{false: "committed_after_snapshot", true: "revoked_after_snapshot"}[visible], func(t *testing.T) {
			refreshToken, original := newSessionLockFixture(t, db)
			if visible {
				require.NoError(t, db.Create(&original).Error)
			}
			outer := db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
			require.NoError(t, outer.Error)
			defer outer.Rollback()
			var count int64
			require.NoError(t, outer.Model(&model.AdminLoginLogs{}).Where("jwt_id = ? AND is_revoked = ?", original.JwtID, model.IsRevokedNo).Count(&count).Error)
			if visible {
				require.EqualValues(t, 1, count)
				require.NoError(t, db.Model(&original).Update("is_revoked", model.IsRevokedYes).Error)
			} else {
				require.Zero(t, count)
				require.NoError(t, db.Create(&original).Error)
			}

			service := auth.NewLoginServiceWithDeps(auth.LoginServiceDeps{LoginLogDB: outer})
			response, replacement, err := service.RefreshByToken(refreshToken, auth.LoginLogInfo{UserAgent: original.UserAgent})
			if visible {
				var businessErr *e.BusinessError
				require.ErrorAs(t, err, &businessErr)
				require.Equal(t, e.RefreshTokenInvalid, businessErr.GetCode())
				require.Nil(t, response)
				require.Empty(t, replacement)
				return
			}
			require.NoError(t, err)
			require.Equal(t, original.JwtID, response.PreviousSessionID)
			require.NotEmpty(t, replacement)
			var current model.AdminLoginLogs
			require.NoError(t, outer.First(&current, original.ID).Error)
			require.Equal(t, model.RevokedCodeTokenRefresh, current.RevokedCode)
		})
	}
}
