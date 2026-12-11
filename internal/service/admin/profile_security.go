package admin

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
	"github.com/wannanbigpig/gin-layout/internal/sms"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
	utils2 "github.com/wannanbigpig/gin-layout/pkg/utils"
)

// profileSMSSettings 读取换绑手机号和修改密码时使用的短信验证配置。
var profileSMSSettings = auth.ProfileSMSSettings

// profileOTPClient 为个人安全资料变更提供短信挑战签发和核销能力。
type profileOTPClient interface {
	// Send 为当前用户和指定资料变更用途发送短信验证码，并返回验证请求信息。
	Send(context.Context, uint, uint8, string, string, string, sms.Config) (*auth.SMSCodeResult, error)
	// Consume 核验并消费与用户、用途及手机号匹配的验证码。
	Consume(context.Context, uint, uint8, string, string, string, string, sms.Config) error
}

// newProfileOTPService 创建个人资料安全操作使用的短信验证码客户端。
var newProfileOTPService = func() profileOTPClient { return auth.NewProfileOTPService() }

// ProfileSecurityOptions 返回当前账号安全操作是否要求短信验证。
func (s *AdminUserService) ProfileSecurityOptions() (map[string]bool, error) {
	settings, err := profileSMSSettings()
	if err != nil {
		return nil, err
	}
	return map[string]bool{"sms_verification_required": settings.Enabled}, nil
}

// SendProfileCode 为换绑向新手机号发码，为改密向已绑定手机号发码，两类验证码按用途与登录验证码隔离。
func (s *AdminUserService) SendProfileCode(ctx context.Context, uid uint, params *form.ProfileCodeRequest, clientIP string) (*auth.SMSCodeResult, error) {
	if uid == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	if params == nil {
		return nil, e.NewBusinessError(e.InvalidParameter)
	}
	settings, err := profileSMSSettings()
	if err != nil {
		return nil, err
	}
	if !settings.Enabled {
		return nil, e.NewBusinessError(e.InvalidParameter, "当前未启用手机号登录，无需短信验证码")
	}
	user := model.NewAdminUsers()
	if err := user.GetById(uid); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.UserDoesNotExist)
		}
		return nil, err
	}
	var countryCode, phone string
	switch params.Purpose {
	case auth.ProfileOTPPhone:
		if params.CountryCode == "" || params.PhoneNumber == "" {
			return nil, e.NewBusinessError(e.InvalidParameter, "请填写新手机号")
		}
		if !utils2.ComparePasswords(user.Password, params.CurrentPassword) {
			return nil, e.NewBusinessError(e.CurrentPasswordWrong)
		}
		countryCode, phone = params.CountryCode, params.PhoneNumber
		if strings.TrimPrefix(countryCode, "+")+phone == user.FullPhoneNumber {
			return nil, e.NewBusinessError(e.InvalidParameter, "新手机号与当前绑定手机号相同")
		}
	case auth.ProfileOTPPassword:
		if user.PhoneNumber == "" {
			return nil, e.NewBusinessError(e.InvalidParameter, "请先绑定手机号再修改密码")
		}
		countryCode, phone = user.CountryCode, user.PhoneNumber
	default:
		return nil, e.NewBusinessError(e.InvalidParameter)
	}
	return newProfileOTPService().Send(ctx, uid, params.Purpose, countryCode, phone, clientIP, settings)
}

// ChangePhone 校验本人身份及换绑要求后更新登录手机号，并撤销原有会话。
func (s *AdminUserService) ChangePhone(uid uint, params *form.ChangeProfilePhone) error {
	if uid == 0 {
		return e.NewBusinessError(e.NotLogin)
	}
	if params == nil || params.PhoneNumber == "" || params.CountryCode == "" {
		return e.NewBusinessError(e.InvalidParameter)
	}
	settings, err := profileSMSSettings()
	if err != nil {
		return err
	}
	db, err := model.GetDB()
	if err != nil {
		return e.NewBusinessError(e.UpdateUserFailed)
	}
	return s.changePhoneWithDB(db, uid, params, settings)
}

// changePhoneWithDB 在事务内校验当前密码和新手机号的唯一性，启用短信验证时还会核销验证码。
// 换绑手机号与撤销数据库会话一同提交，提交后同步令牌黑名单并通知在线连接退出。
func (s *AdminUserService) changePhoneWithDB(db *gorm.DB, uid uint, params *form.ChangeProfilePhone, settings sms.Config) error {
	newCountryCode := strings.TrimPrefix(strings.TrimSpace(params.CountryCode), "+")
	newFullPhone := newCountryCode + strings.TrimSpace(params.PhoneNumber)
	pendingRevocations := make([]userTokenRevocation, 0, 1)
	err := access.RunInTransaction(db, func(tx *gorm.DB) error {
		user := model.NewAdminUsers()
		user.SetDB(tx)
		if err := loadAdminUserForUpdate(tx, user, uid); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.UserDoesNotExist)
			}
			return err
		}
		if !utils2.ComparePasswords(user.Password, params.CurrentPassword) {
			return e.NewBusinessError(e.CurrentPasswordWrong)
		}
		if user.FullPhoneNumber == newFullPhone {
			return e.NewBusinessError(e.InvalidParameter, "新手机号与当前绑定手机号相同")
		}
		if err := s.validateUniqueFields(tx, map[string]interface{}{"full_phone_number": newFullPhone}, uid); err != nil {
			return err
		}
		// 先由唯一索引裁决并发抢号，再核销验证码。验证失败会回滚本次手机号更新。
		if err := tx.Model(&model.AdminUser{}).Where("id = ? AND deleted_at = 0", uid).
			Updates(map[string]any{"phone_number": params.PhoneNumber, "country_code": newCountryCode, "full_phone_number": newFullPhone}).Error; err != nil {
			return adminUserUniqueWriteError(err)
		}
		if settings.Enabled {
			if err := newProfileOTPService().Consume(context.Background(), uid, auth.ProfileOTPPhone,
				newCountryCode, params.PhoneNumber, params.SMSChallengeID, params.SMSCode, settings); err != nil {
				return err
			}
		}
		// 在改号事务内撤销登录记录，提交成功后再同步黑名单并通知在线连接。
		if revocation := profileCredentialRevocation(uid, false, true); revocation != nil {
			if err := s.prepareUserTokenRevocation(tx, revocation); err != nil {
				return err
			}
			pendingRevocations = append(pendingRevocations, *revocation)
		}
		return nil
	})
	if err := s.handleMutationError(err, e.UpdateUserFailed); err != nil {
		return err
	}
	s.revokeUserTokensAfterCommit(pendingRevocations)
	return nil
}
