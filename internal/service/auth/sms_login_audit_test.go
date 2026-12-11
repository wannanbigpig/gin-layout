package auth

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/sms"
)

// TestSMSLoginFailureRecordsTypedLoginAuditWithoutCredentials 验证短信登录关闭时记录失败审计，且审计记录不含会话凭证。
func TestSMSLoginFailureRecordsTypedLoginAuditWithoutCredentials(t *testing.T) {
	db := newLoginRecordTestDB(t, true)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	resetLoginLogWorkerForTest()
	t.Cleanup(resetLoginLogWorkerForTest)
	service := &SMSLoginService{
		loginService: NewLoginServiceWithDeps(LoginServiceDeps{LoginLogDB: db}),
		configLoader: func() (sms.Config, error) { return sms.Config{}, nil },
	}
	_, err = service.Login(context.Background(), "86", "13800138000", "private-challenge", "654321", LoginLogInfo{IP: "192.0.2.8"})
	if err == nil {
		t.Fatal("disabled SMS login must fail")
	}
	StopLoginLogWorker(time.Second)
	var entries []model.AdminLoginLogs
	if err := db.Find(&entries).Error; err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected one failed SMS login record, got %d", len(entries))
	}
	entry := entries[0]
	if entry.Type != model.LoginTypeSMS || entry.LoginStatus != model.LoginStatusFail || entry.IP != "192.0.2.8" || entry.LoginFailReason == "" {
		t.Fatalf("incorrect SMS failure audit: %#v", entry)
	}
	if entry.AccessToken != "" || entry.RefreshToken != "" || entry.JwtID != "" {
		t.Fatal("failed login audit must not contain session credentials")
	}
}

// TestInvalidSMSChallengeRecordsFailure 验证无效的短信登录凭证会记录登录失败及请求 IP。
func TestInvalidSMSChallengeRecordsFailure(t *testing.T) {
	client := smsTestRedis(t)
	restoreConfig := config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.Security.CredentialEncryptionKey = "sms-login-audit-test-master-key-32"
	})
	t.Cleanup(restoreConfig)
	db := newLoginRecordTestDB(t, true)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	resetLoginLogWorkerForTest()
	t.Cleanup(resetLoginLogWorkerForTest)
	settings := validSMSLoginTestConfig(t)
	service := &SMSLoginService{
		redis:        client,
		loginService: NewLoginServiceWithDeps(LoginServiceDeps{LoginLogDB: db}),
		configLoader: func() (sms.Config, error) { return settings, nil },
	}
	_, err = service.Login(context.Background(), "86", "13800138000", uuid.NewString(), "654321", LoginLogInfo{IP: "192.0.2.9"})
	if err == nil {
		t.Fatal("unknown challenge must fail")
	}
	StopLoginLogWorker(time.Second)
	var entries []model.AdminLoginLogs
	if err := db.Find(&entries).Error; err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected one invalid-challenge audit, got %d", len(entries))
	}
	entry := entries[0]
	if entry.Type != model.LoginTypeSMS || entry.LoginStatus != model.LoginStatusFail || entry.IP != "192.0.2.9" {
		t.Fatalf("incorrect invalid-challenge audit: %#v", entry)
	}
}
