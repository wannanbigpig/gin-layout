package auth

import (
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
)

// TestRecordLoginLogLoginCommitsUserAndLogTogether 验证成功登录时登录记录和用户最近登录 IP 一同持久化。
func TestRecordLoginLogLoginCommitsUserAndLogTogether(t *testing.T) {
	db := newLoginRecordTestDB(t, true)
	if err := db.Exec(`INSERT INTO admin_user(id, deleted_at, username, password, status, is_super_admin, last_ip, last_login) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		1, 0, "admin", "hash", model.AdminUserStatusEnabled, 0, "", nil).Error; err != nil {
		t.Fatalf("insert admin_user failed: %v", err)
	}

	service := NewLoginServiceWithDeps(LoginServiceDeps{LoginLogDB: db})
	adminUser := &model.AdminUser{ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 1}}, Username: "admin", Password: "hash", Status: model.AdminUserStatusEnabled}
	claims := token.AdminCustomClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        "jwt-1",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}

	if err := service.recordLoginLog(adminUser, claims, "access-token", "", LoginLogInfo{IP: "127.0.0.1"}, model.LoginTypeLogin); err != nil {
		t.Fatalf("recordLoginLog returned error: %v", err)
	}

	var logCount int64
	if err := db.Table("admin_login_logs").Count(&logCount).Error; err != nil {
		t.Fatalf("count admin_login_logs failed: %v", err)
	}
	if logCount != 1 {
		t.Fatalf("expected one login log, got %d", logCount)
	}

	var stored struct {
		LastIP string
	}
	if err := db.Table("admin_user").Select("last_ip").Where("id = ?", 1).Take(&stored).Error; err != nil {
		t.Fatalf("query admin_user failed: %v", err)
	}
	if stored.LastIP != "127.0.0.1" {
		t.Fatalf("expected last_ip updated, got %q", stored.LastIP)
	}
}

// TestRecordLoginLogLoginRollsBackWhenUserUpdateFails 验证更新用户登录信息失败时回滚同次登录记录。
func TestRecordLoginLogLoginRollsBackWhenUserUpdateFails(t *testing.T) {
	db := newLoginRecordTestDB(t, false)
	if err := db.Exec(`INSERT INTO admin_user(id, deleted_at, username, password, status, is_super_admin, last_ip) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		1, 0, "admin", "hash", model.AdminUserStatusEnabled, 0, "").Error; err != nil {
		t.Fatalf("insert admin_user failed: %v", err)
	}

	service := NewLoginServiceWithDeps(LoginServiceDeps{LoginLogDB: db})
	adminUser := &model.AdminUser{ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 1}}, Username: "admin", Password: "hash", Status: model.AdminUserStatusEnabled}
	claims := token.AdminCustomClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        "jwt-rollback",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}

	if err := service.recordLoginLog(adminUser, claims, "access-token", "", LoginLogInfo{IP: "127.0.0.1"}, model.LoginTypeLogin); err == nil {
		t.Fatal("expected recordLoginLog to fail when admin_user update fails")
	}

	var logCount int64
	if err := db.Table("admin_login_logs").Count(&logCount).Error; err != nil {
		t.Fatalf("count admin_login_logs failed: %v", err)
	}
	if logCount != 0 {
		t.Fatalf("expected login log insert rolled back, got %d", logCount)
	}
}

// TestRecordLoginLogRejectsStaleAuthenticatedUserSnapshot 验证认证后密码已变更时拒绝创建会话。
func TestRecordLoginLogRejectsStaleAuthenticatedUserSnapshot(t *testing.T) {
	db := newLoginRecordTestDB(t, true)
	if err := db.Exec(`INSERT INTO admin_user(id, deleted_at, username, password, status, is_super_admin, last_ip) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		1, 0, "admin", "new-hash", model.AdminUserStatusEnabled, 0, "").Error; err != nil {
		t.Fatal(err)
	}

	service := NewLoginServiceWithDeps(LoginServiceDeps{LoginLogDB: db})
	staleUser := &model.AdminUser{
		ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 1}},
		Username:                "admin",
		Password:                "old-hash",
		Status:                  model.AdminUserStatusEnabled,
	}
	claims := token.AdminCustomClaims{RegisteredClaims: jwt.RegisteredClaims{
		ID:        "jwt-stale-user",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}}

	if err := service.recordLoginLog(staleUser, claims, "access-token", "", LoginLogInfo{}, model.LoginTypeLogin); err == nil {
		t.Fatal("expected stale password snapshot to be rejected")
	}
	var count int64
	if err := db.Table("admin_login_logs").Where("jwt_id = ?", "jwt-stale-user").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("expected no session for stale snapshot, got %d", count)
	}
}

// TestRecordSMSLoginRejectsChangedPhoneSnapshot 验证手机号在认证后发生变更时拒绝记录成功的短信登录。
func TestRecordSMSLoginRejectsChangedPhoneSnapshot(t *testing.T) {
	db := newLoginRecordTestDB(t, true)
	if err := db.Exec(`INSERT INTO admin_user(id, deleted_at, username, password, full_phone_number, status, is_super_admin, last_ip) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		1, 0, "admin", "hash", "8613900000000", model.AdminUserStatusEnabled, 0, "").Error; err != nil {
		t.Fatal(err)
	}
	service := NewLoginServiceWithDeps(LoginServiceDeps{LoginLogDB: db})
	staleUser := &model.AdminUser{
		ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 1}},
		Username:                "admin", Password: "hash", FullPhoneNumber: "8613800000000", Status: model.AdminUserStatusEnabled,
	}
	claims := token.AdminCustomClaims{RegisteredClaims: jwt.RegisteredClaims{ID: "jwt-stale-phone", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}}
	if err := service.recordLoginLog(staleUser, claims, "access-token", "", LoginLogInfo{}, model.LoginTypeSMS); err == nil {
		t.Fatal("expected changed phone snapshot to be rejected")
	}
}

// TestEnqueueLoginLogAfterStopFallsBackWithoutPanic 验证日志队列停止后拒绝入队，且不会重启消费者。
func TestEnqueueLoginLogAfterStopFallsBackWithoutPanic(t *testing.T) {
	resetLoginLogWorkerForTest()
	t.Cleanup(resetLoginLogWorkerForTest)
	StopLoginLogWorker(time.Second)

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("enqueueLoginLogAsync panicked after stop: %v", r)
		}
	}()
	if enqueueLoginLogAsync(&model.AdminLoginLogs{Username: "admin"}) {
		t.Fatal("expected enqueue to return false after worker stopped")
	}
	loginLogQueueMu.RLock()
	defer loginLogQueueMu.RUnlock()
	require.Nil(t, loginLogWorkerDone, "expected no worker to be started after stop")
}

// TestStopLoginLogWorkerWaitsForBufferedWrites 验证慢落库期间每个停止调用都等待，且已经入队的失败登录日志全部写入。
func TestStopLoginLogWorkerWaitsForBufferedWrites(t *testing.T) {
	db := newLoginRecordTestDB(t, true)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	resetLoginLogWorkerForTest()
	t.Cleanup(resetLoginLogWorkerForTest)
	core, logs := observer.New(zap.WarnLevel)
	t.Cleanup(log.ReplaceLoggerForTesting(zap.New(core)))

	started := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register("test:slow-login-log", func(tx *gorm.DB) {
		if entry, ok := tx.Statement.Dest.(*model.AdminLoginLogs); ok && entry.Username == "first" {
			close(started)
			<-release
		}
	}))
	svc := NewLoginServiceWithDeps(LoginServiceDeps{LoginLogDB: db})
	svc.RecordLoginFailLog("first", "invalid credentials", LoginLogInfo{})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("login log worker did not reach the first write")
	}
	svc.RecordLoginFailLog("buffered", "invalid credentials", LoginLogInfo{})

	const warnAfter = 10 * time.Millisecond
	stop := func() <-chan struct{} {
		done := make(chan struct{})
		go func() {
			StopLoginLogWorker(warnAfter)
			close(done)
		}()
		return done
	}
	first := stop()
	require.Eventually(t, func() bool {
		loginLogQueueMu.RLock()
		defer loginLogQueueMu.RUnlock()
		return loginLogWorkerState.stopped
	}, time.Second, time.Millisecond, "stop did not close the queue")
	second := stop()
	for i, done := range []<-chan struct{}{first, second} {
		select {
		case <-done:
			t.Errorf("stop call %d returned while the database write was blocked", i+1)
		case <-time.After(3 * warnAfter):
		}
	}
	require.Equal(t, 1, logs.FilterMessage("login log async worker is still draining").Len())

	unblock()
	for i, done := range []<-chan struct{}{first, second} {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("stop call %d did not return after the database write was released", i+1)
		}
	}
	var names []string
	require.NoError(t, db.Model(&model.AdminLoginLogs{}).Order("id").Pluck("username", &names).Error)
	require.Equal(t, []string{"first", "buffered"}, names)
	StopLoginLogWorker(0)
}

func resetLoginLogWorkerForTest() {
	StopLoginLogWorker(time.Second)
	loginLogQueueMu.Lock()
	loginLogQueue = nil
	loginLogWorkerState.stopped = false
	loginLogWorkerDone = nil
	loginLogQueueOnce = sync.Once{}
	loginLogQueueMu.Unlock()
}

func newLoginRecordTestDB(t *testing.T, withLastLoginColumn bool) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}

	adminUserDDL := `CREATE TABLE admin_user (
		id integer primary key,
		deleted_at integer not null default 0,
		username text,
		password text,
		full_phone_number text,
		status integer,
		is_super_admin integer,
		last_ip text,
		updated_at datetime`
	if withLastLoginColumn {
		adminUserDDL += `,
		last_login datetime`
	}
	adminUserDDL += `)`
	if err := db.Exec(adminUserDDL).Error; err != nil {
		t.Fatalf("create admin_user failed: %v", err)
	}

	loginLogDDL := `CREATE TABLE admin_login_logs (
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
	if err := db.Exec(loginLogDDL).Error; err != nil {
		t.Fatalf("create admin_login_logs failed: %v", err)
	}
	return db
}

// TestSuccessfulSessionPersistsBeforeReturnWithoutServiceDBOverride 验证未单独设置服务数据库时，成功会话在方法返回前已可查询。
func TestSuccessfulSessionPersistsBeforeReturnWithoutServiceDBOverride(t *testing.T) {
	db := newLoginRecordTestDB(t, true)
	entry := model.NewAdminLoginLogs()
	entry.SetDB(db)
	entry.Username = "admin"
	entry.JwtID = "immediate"
	entry.LoginStatus = model.LoginStatusSuccess
	s := NewLoginService()
	if err := s.persistLoginLog(entry, false); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Table("admin_login_logs").Where("jwt_id = ?", "immediate").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("successful session must exist before return; count=%d", count)
	}
}

// TestSuccessfulSessionInsertFailureRollsBackLastLogin 验证会话写入失败时保留用户原先的登录 IP。
func TestSuccessfulSessionInsertFailureRollsBackLastLogin(t *testing.T) {
	db := newLoginRecordTestDB(t, true)
	if err := db.Exec(`INSERT INTO admin_user(id, deleted_at, username, last_ip) VALUES (1, 0, 'admin', 'old')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`DROP TABLE admin_login_logs`).Error; err != nil {
		t.Fatal(err)
	}
	entry := model.NewAdminLoginLogs()
	entry.UID = 1
	entry.IP = "new"
	entry.LoginStatus = model.LoginStatusSuccess
	s := NewLoginServiceWithDeps(LoginServiceDeps{LoginLogDB: db})
	if err := s.persistLoginLog(entry, true); err == nil {
		t.Fatal("must reject success when session insert fails")
	}
	var ip string
	if err := db.Table("admin_user").Select("last_ip").Where("id = 1").Scan(&ip).Error; err != nil {
		t.Fatal(err)
	}
	if ip != "old" {
		t.Fatalf("last login was committed without session: %s", ip)
	}
}
