package todo

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

const (
	// DefaultReminderLeadMinutes 是新用户待办提醒的默认提前分钟数。
	DefaultReminderLeadMinutes = 24 * 60
	// MaxReminderLeadMinutes 限制用户可以设定的待办提醒提前分钟数。
	MaxReminderLeadMinutes = 30 * 24 * 60
)

// ReminderPreference 是待办到期提醒的用户级渠道偏好。
type ReminderPreference struct {
	InAppEnabled bool `json:"in_app_enabled"` // 是否接收站内待办提醒，未设置个人偏好时默认开启
	SMSEnabled   bool `json:"sms_enabled"`    // 是否接收短信待办提醒，默认关闭；开启时账号须已绑定手机号
	SMSAvailable bool `json:"sms_available"`  // 启用中的账号是否已绑定可用于短信提醒的手机号
	LeadMinutes  int  `json:"lead_minutes"`   // 个人提前提醒分钟数，0=到期时提醒
}

// GetReminderPreference 返回有效偏好；未创建记录时默认开启站内、关闭短信。
func (s *Service) GetReminderPreference(ctx context.Context, userID uint) (*ReminderPreference, error) {
	if userID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	preference := model.NewNotificationPreference()
	preference.SetDB(db)
	preferenceErr := db.Where("user_id = ? AND scene = ?", userID, model.NotificationSceneTodoDue).First(preference).Error
	if preferenceErr != nil && !errors.Is(preferenceErr, gorm.ErrRecordNotFound) {
		return nil, preferenceErr
	}
	phoneAvailable, err := reminderSMSPhoneAvailable(db, userID)
	if err != nil {
		return nil, err
	}
	if errors.Is(preferenceErr, gorm.ErrRecordNotFound) || preference.ID == 0 {
		return &ReminderPreference{InAppEnabled: true, SMSAvailable: phoneAvailable, LeadMinutes: DefaultReminderLeadMinutes}, nil
	}
	return &ReminderPreference{
		InAppEnabled: preference.InAppEnabled == 1,
		SMSEnabled:   preference.SMSEnabled == 1,
		SMSAvailable: phoneAvailable,
		LeadMinutes:  effectiveReminderLeadMinutes(preference.LeadMinutes),
	}, nil
}

// UpdateReminderPreference 按当前用户 + todo_due 场景幂等更新渠道偏好。
func (s *Service) UpdateReminderPreference(ctx context.Context, userID uint, inAppEnabled, smsEnabled bool, leadMinutes *int) (*ReminderPreference, error) {
	if userID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	if leadMinutes != nil && (*leadMinutes < 0 || *leadMinutes > MaxReminderLeadMinutes) {
		return nil, e.NewBusinessError(e.InvalidParameter)
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	phoneAvailable, err := reminderSMSPhoneAvailable(db, userID)
	if err != nil {
		return nil, err
	}
	if smsEnabled && !phoneAvailable {
		return nil, e.NewBusinessError(e.InvalidParameter, "开启短信提醒前请先绑定手机号")
	}
	minutes := DefaultReminderLeadMinutes
	updateColumns := []string{"in_app_enabled", "sms_enabled", "updated_at"}
	if leadMinutes != nil {
		minutes = *leadMinutes
		updateColumns = append(updateColumns, "lead_minutes")
	}
	preference := &model.NotificationPreference{
		UserID:       userID,
		Scene:        model.NotificationSceneTodoDue,
		InAppEnabled: boolToUint8(inAppEnabled),
		SMSEnabled:   boolToUint8(smsEnabled),
		LeadMinutes:  uint16(minutes),
	}
	if err := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "scene"}},
		DoUpdates: clause.AssignmentColumns(updateColumns),
	}).Create(preference).Error; err != nil {
		return nil, err
	}
	if leadMinutes == nil {
		if err := db.Select("lead_minutes").Where("user_id = ? AND scene = ?", userID, model.NotificationSceneTodoDue).
			First(preference).Error; err != nil {
			return nil, err
		}
		minutes = effectiveReminderLeadMinutes(preference.LeadMinutes)
	}
	return &ReminderPreference{InAppEnabled: inAppEnabled, SMSEnabled: smsEnabled, SMSAvailable: phoneAvailable, LeadMinutes: minutes}, nil
}

// effectiveReminderLeadMinutes 返回有效的提醒提前分钟数，超出上限时使用默认值。
func effectiveReminderLeadMinutes(value uint16) int {
	if value > MaxReminderLeadMinutes {
		return DefaultReminderLeadMinutes
	}
	return int(value)
}

// reminderSMSPhoneAvailable 判断启用中的用户账号是否具备短信提醒所需的手机号。
func reminderSMSPhoneAvailable(db *gorm.DB, userID uint) (bool, error) {
	var fullPhone string
	err := db.Model(&model.AdminUser{}).
		Select("full_phone_number").
		Where("id = ? AND status = ? AND deleted_at = 0", userID, model.AdminUserStatusEnabled).
		Scan(&fullPhone).Error
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(fullPhone) != "", nil
}

// boolToUint8 将提醒偏好中的布尔开关转换为数据库的零或一。
func boolToUint8(value bool) uint8 {
	if value {
		return 1
	}
	return 0
}
