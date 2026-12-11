package model

import (
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// LoginSecurityState 记录登录失败计数与锁定状态。
type LoginSecurityState struct {
	BaseModel                      // 记录主键、创建及更新时间
	Username     string            `json:"username" gorm:"column:username;type:varchar(50);not null;default:'';uniqueIndex:lss_username;comment:登录账号"` // 登录账号
	FailCount    uint              `json:"fail_count" gorm:"column:fail_count;type:int unsigned;not null;default:0;comment:连续失败次数"`                    // 连续失败次数
	LockUntil    *utils.FormatDate `json:"lock_until" gorm:"column:lock_until;type:datetime;comment:锁定截止时间"`                                           // 锁定截止时间
	LastFailedAt *utils.FormatDate `json:"last_failed_at" gorm:"column:last_failed_at;type:datetime;comment:最近失败时间"`                                   // 最近失败时间
}

// NewLoginSecurityState 创建登录安全状态模型，并将通用模型方法绑定到该实例。
func NewLoginSecurityState() *LoginSecurityState {
	return BindModel(&LoginSecurityState{})
}

// TableName 指定登录安全状态对应的数据库表名。
func (m *LoginSecurityState) TableName() string {
	return "login_security_state"
}

// FindByUsername 查询指定账号的登录安全状态。
func (m *LoginSecurityState) FindByUsername(username string) error {
	username = strings.TrimSpace(username)
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Where("username = ?", username).First(m).Error
}

// IncrementFailCount 记录一次登录失败，达到阈值时锁定账号。
// 唯一用户名上的原子写入同时处理首次失败与已有计数，避免并发建行丢失失败次数。
func (m *LoginSecurityState) IncrementFailCount(username string, maxFailures int, lockMinutes int) error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}

	now := time.Now()
	lockUntil := now.Add(time.Duration(lockMinutes) * time.Minute)
	state := LoginSecurityState{
		Username:     username,
		FailCount:    1,
		LastFailedAt: &utils.FormatDate{Time: now},
	}
	if maxFailures <= 1 {
		state.LockUntil = &utils.FormatDate{Time: lockUntil}
	}
	return db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "username"}},
		// MySQL 按赋值顺序求值，先基于原计数判断阈值，再递增计数。
		DoUpdates: clause.Set{
			{Column: clause.Column{Name: "lock_until"}, Value: gorm.Expr(
				"CASE WHEN fail_count + 1 >= ? THEN ? ELSE lock_until END",
				maxFailures, lockUntil,
			)},
			{Column: clause.Column{Name: "fail_count"}, Value: gorm.Expr("fail_count + 1")},
			{Column: clause.Column{Name: "last_failed_at"}, Value: now},
			{Column: clause.Column{Name: "updated_at"}, Value: now},
		},
	}).Create(&state).Error
}
