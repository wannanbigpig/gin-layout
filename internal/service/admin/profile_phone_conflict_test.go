package admin

import (
	"errors"
	"testing"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
	"github.com/wannanbigpig/gin-layout/internal/sms"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
	utils2 "github.com/wannanbigpig/gin-layout/pkg/utils"
)

// TestChangePhoneDoesNotConsumeOTPOnUniqueConflict 验证预检通过后因并发占号写入失败时保留验证码。
func TestChangePhoneDoesNotConsumeOTPOnUniqueConflict(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.Exec(`CREATE TABLE admin_user (id integer primary key, password text, phone_number text, country_code text, full_phone_number text, status integer, updated_at datetime, deleted_at integer not null default 0)`).Error; err != nil {
		t.Fatal(err)
	}
	const oldPhone = "13800138000"
	const newPhone = "13900139000"
	const password = "current-password"
	hash, err := utils2.PasswordHash(password)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO admin_user (id,password,phone_number,country_code,full_phone_number,status) VALUES (7,?,?,?, ?,1)`, hash, oldPhone, "86", "86"+oldPhone).Error; err != nil {
		t.Fatal(err)
	}

	// 空号通过查重后，模拟另一事务抢先提交时 MySQL 在写入处返回的唯一键错误。
	updateAttempted := false
	if err := db.Callback().Update().Before("gorm:update").Register("test:phone_unique_conflict", func(tx *gorm.DB) {
		updateAttempted = true
		_ = tx.AddError(&mysqlDriver.MySQLError{Number: 1062, Message: "Duplicate entry '8613900139000' for key 'admin_user.adu_phone_active_u'"})
	}); err != nil {
		t.Fatal(err)
	}
	previousOTP := newProfileOTPService
	stub := &profileOTPStub{purpose: auth.ProfileOTPPhone, phone: newPhone, challenge: "challenge", code: "123456"}
	newProfileOTPService = func() profileOTPClient { return stub }
	t.Cleanup(func() { newProfileOTPService = previousOTP })

	err = NewAdminUserService().changePhoneWithDB(db, 7, &form.ChangeProfilePhone{
		CountryCode: "86", PhoneNumber: newPhone, CurrentPassword: password,
		SMSChallengeID: stub.challenge, SMSCode: stub.code,
	}, sms.Config{Enabled: true})
	if !updateAttempted {
		t.Fatalf("change did not reach the phone write: %v", err)
	}
	var conflict *e.BusinessError
	if !errors.As(err, &conflict) || conflict.GetCode() != e.PhoneNumberExists {
		t.Errorf("expected PhoneNumberExists, got %v", err)
	}
	if stub.consumeCalls != 0 {
		t.Errorf("failed change consumed OTP %d time(s)", stub.consumeCalls)
	}
	var currentPhone string
	if err := db.Table("admin_user").Where("id = 7").Pluck("full_phone_number", &currentPhone).Error; err != nil || currentPhone != "86"+oldPhone {
		t.Fatalf("failed change modified phone: %q, err=%v", currentPhone, err)
	}
}
