package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// TestLoadRevocableSessionPreservesDatabaseFailure 验证读取待撤销会话时将数据库故障作为技术错误返回。
func TestLoadRevocableSessionPreservesDatabaseFailure(t *testing.T) {
	db := newSessionTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = loadRevocableSession(db, 1)
	if err == nil {
		t.Fatal("expected database error")
	}
	var businessErr *e.BusinessError
	if errors.As(err, &businessErr) && businessErr.GetCode() == e.NotFound {
		t.Fatalf("database failure must not be reported as NotFound: %v", err)
	}
}

// TestRevokeSessionUpdatesDatabaseWhenRedisUnavailable 验证 Redis 不可用时仍持久化强制下线状态、原因和时间。
func TestRevokeSessionUpdatesDatabaseWhenRedisUnavailable(t *testing.T) {
	db := newSessionTestDB(t)
	expires := utils.FormatDate{Time: time.Now().Add(time.Hour)}
	loginLog := model.AdminLoginLogs{
		UID:          1,
		Username:     "admin",
		JwtID:        "jwt-id",
		LoginStatus:  model.LoginStatusSuccess,
		IsRevoked:    model.IsRevokedNo,
		TokenExpires: &expires,
	}
	if err := db.Create(&loginLog).Error; err != nil {
		t.Fatalf("create login log failed: %v", err)
	}

	service := NewLoginServiceWithDeps(LoginServiceDeps{
		LoginLogDB: db,
		WriteTokenToBlacklist: func(_ string, _ time.Duration) error {
			return errRedisUnavailable
		},
	})
	var controls []SessionControl
	previousPublisher := SessionControlPublisher
	SessionControlPublisher = func(_ context.Context, control SessionControl) { controls = append(controls, control) }
	t.Cleanup(func() { SessionControlPublisher = previousPublisher })
	if err := service.RevokeSession(context.Background(), loginLog.ID, "force offline"); err != nil {
		t.Fatalf("RevokeSession returned error: %v", err)
	}

	var stored model.AdminLoginLogs
	if err := db.First(&stored, loginLog.ID).Error; err != nil {
		t.Fatalf("query login log failed: %v", err)
	}
	if stored.IsRevoked != model.IsRevokedYes {
		t.Fatalf("expected session to be revoked, got %d", stored.IsRevoked)
	}
	if stored.RevokedReason != "force offline" || stored.RevokedAt == nil {
		t.Fatalf("unexpected revoke fields: %#v", stored)
	}
	if len(controls) != 1 || controls[0].UserID != loginLog.UID || controls[0].SessionID != loginLog.JwtID || controls[0].Code != SessionControlCodeKicked {
		t.Fatalf("expected a kick scoped to the revoked account and JWT, got %+v", controls)
	}
}

// TestRevokeSessionRejectsExpiredSession 验证强制下线时拒绝已过期的会话。
func TestRevokeSessionRejectsExpiredSession(t *testing.T) {
	db := newSessionTestDB(t)
	expires := utils.FormatDate{Time: time.Now().Add(-time.Minute)}
	loginLog := model.AdminLoginLogs{
		UID:          1,
		Username:     "admin",
		JwtID:        "jwt-id",
		LoginStatus:  model.LoginStatusSuccess,
		IsRevoked:    model.IsRevokedNo,
		TokenExpires: &expires,
	}
	if err := db.Create(&loginLog).Error; err != nil {
		t.Fatalf("create login log failed: %v", err)
	}

	service := NewLoginServiceWithDeps(LoginServiceDeps{LoginLogDB: db})
	if err := service.RevokeSession(context.Background(), loginLog.ID, "force offline"); err == nil {
		t.Fatal("expected expired session revoke to fail")
	}
}

func newSessionTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	statement := `CREATE TABLE admin_login_logs (
		id integer primary key autoincrement,
		created_at datetime,
		updated_at datetime,
		deleted_at integer not null default 0,
		uid integer,
		username text,
		jwt_id text,
		session_id text not null default '',
        idle_expires_at integer not null default 0,
        session_expires_at integer not null default 0,
        access_seconds integer not null default 0,
        refresh_seconds integer not null default 0,
        warning_seconds integer not null default 0,
		access_token text,
		refresh_token text,
		token_hash text,
		refresh_token_hash text,
		ip text,
		user_agent text,
		os text,
		browser text,
		execution_time integer,
		login_status integer,
		login_fail_reason text,
		type integer,
		is_revoked integer,
		revoked_code integer,
		revoked_reason text,
		revoked_at datetime,
		token_expires datetime,
		refresh_expires datetime
	)`
	if err := db.Exec(statement).Error; err != nil {
		t.Fatalf("create login logs table failed: %v", err)
	}
	if err := db.Exec(`CREATE TABLE admin_user (id INTEGER PRIMARY KEY, username TEXT, deleted_at INTEGER DEFAULT 0, status INTEGER, is_super_admin INTEGER)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO admin_user (id, username, status, is_super_admin) VALUES (1, 'admin', 1, 1), (20, 'other', 1, 0)`).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

// TestRevokeRefreshAliveSessionWithExpiredOrMissingAccessExpiry 验证访问令牌已过期或缺少期限时仍能撤销有效的刷新会话。
func TestRevokeRefreshAliveSessionWithExpiredOrMissingAccessExpiry(t *testing.T) {
	for _, missing := range []bool{false, true} {
		db := newSessionTestDB(t)
		access := &utils.FormatDate{Time: time.Now().Add(-time.Minute)}
		if missing {
			access = nil
		}
		refresh := &utils.FormatDate{Time: time.Now().Add(time.Hour)}
		entry := model.AdminLoginLogs{UID: 20, JwtID: "refresh-alive", LoginStatus: model.LoginStatusSuccess, TokenExpires: access, RefreshExpires: refresh}
		if err := db.Create(&entry).Error; err != nil {
			t.Fatal(err)
		}
		s := NewLoginServiceWithDeps(LoginServiceDeps{LoginLogDB: db, WriteTokenToBlacklist: func(string, time.Duration) error { t.Fatal("expired access must not write redis"); return nil }})
		if err := s.RevokeSession(context.Background(), entry.ID, ""); err != nil {
			t.Fatal(err)
		}
		var got model.AdminLoginLogs
		if err := db.First(&got, entry.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.IsRevoked != model.IsRevokedYes {
			t.Fatal("refresh-alive session was not revoked")
		}
	}
}

// TestPrepareUserTokenRevocationParticipatesInCallerTransaction 验证调用方回滚事务时，预处理的会话撤销也随之回滚。
func TestPrepareUserTokenRevocationParticipatesInCallerTransaction(t *testing.T) {
	db := newSessionTestDB(t)
	expires := utils.FormatDate{Time: time.Now().Add(time.Hour)}
	entry := model.AdminLoginLogs{
		UID:          30,
		JwtID:        "transactional-revoke",
		LoginStatus:  model.LoginStatusSuccess,
		IsRevoked:    model.IsRevokedNo,
		TokenExpires: &expires,
	}
	if err := db.Create(&entry).Error; err != nil {
		t.Fatal(err)
	}

	service := NewLoginServiceWithDeps(LoginServiceDeps{LoginLogDB: db})
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	prepared, err := service.PrepareUserTokenRevocation(tx, entry.UID, model.RevokedCodePasswordChangeAdmin, "password changed")
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("prepare revocation failed: %v", err)
	}
	if prepared == nil {
		_ = tx.Rollback()
		t.Fatal("expected prepared revocation")
	}
	if err := tx.Rollback().Error; err != nil {
		t.Fatalf("rollback failed: %v", err)
	}

	var stored model.AdminLoginLogs
	if err := db.First(&stored, entry.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.IsRevoked != model.IsRevokedNo {
		t.Fatalf("expected rollback to preserve active session, got %d", stored.IsRevoked)
	}
}
