package todo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	baseservice "github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/sms"
)

const (
	// todoSMSBusinessType 将待办短信投递记录与其他业务类型区分。
	todoSMSBusinessType uint8 = 1
	// todoSMSMaxAttempts 限制同一待办短信允许尝试发送的次数。
	todoSMSMaxAttempts uint = 3
	// todoSMSBatchSize 是单批处理的待办短信投递记录数。
	todoSMSBatchSize = 100
	// staleSMSSendingAfter 是发送中记录转为结果未知前等待的时长。
	staleSMSSendingAfter = 10 * time.Minute
	// todoSMSRetryBase 是待办短信在可重试失败后的基础退避时长。
	todoSMSRetryBase = 5 * time.Minute
)

// reminderSMSPreference 保存用户是否接收站内和短信提醒以及提前量。
type reminderSMSPreference struct {
	InAppEnabled bool // 未设置偏好时开启，有记录时以 in_app_enabled=1 为准
	SMSEnabled   bool // 仅当用户的 sms_enabled=1 时开启，未设置偏好时关闭
	LeadMinutes  int  // 个人提前提醒分钟数，0=到期时提醒
}

// reminderSMSSender 描述待办提醒所需的短信发送接口。
type reminderSMSSender interface {
	// Send 使用待办提醒场景和模板参数向指定手机号发送提醒，返回发送结果。
	Send(context.Context, uint8, string, map[string]string) (sms.SendResult, error)
}

// reminderSMSRuntime 保存当前提醒短信的发送通道、暂停状态及全局配额。
type reminderSMSRuntime struct {
	Paused           bool              // 是否暂停本轮短信投递
	Sender           reminderSMSSender // 向短信供应商发起投递的发送器
	Provider         string            // 当前启用的短信供应商标识
	GlobalDailyLimit int               // 与验证码、配置测试等短信发送共用的全局日额度
}

// reminderSMSRuntimeFactory 按当前配置构建待办短信的发送环境。
type reminderSMSRuntimeFactory func() (reminderSMSRuntime, error)

// reminderSMSBudgetReserve 在实际发送前为待办短信预留发送额度。
type reminderSMSBudgetReserve func(context.Context, int) error

// reminderSMSProcessResult 汇总短信提醒的受理、失败和结果未知次数。
type reminderSMSProcessResult struct {
	Accepted int // 本轮已获供应商受理的投递次数
	Failed   int // 本轮识别为失败的投递次数
	Unknown  int // 供应商受理结果未明的发送次数，自动重试已停用
}

// loadReminderChannels 读取待办提醒渠道偏好及接收手机号，缺少偏好时采用默认设置。
func loadReminderChannels(db *gorm.DB, userID uint) (reminderSMSPreference, string, error) {
	preference := reminderSMSPreference{InAppEnabled: true, LeadMinutes: DefaultReminderLeadMinutes}
	var row model.NotificationPreference
	err := db.Where("user_id = ? AND scene = ?", userID, model.NotificationSceneTodoDue).First(&row).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return preference, "", err
	}
	if err == nil {
		preference.InAppEnabled = row.InAppEnabled == 1
		preference.SMSEnabled = row.SMSEnabled == 1
		preference.LeadMinutes = effectiveReminderLeadMinutes(row.LeadMinutes)
	}

	var user model.AdminUser
	if err := db.Select("id", "full_phone_number").
		Where("id = ? AND status = ? AND deleted_at = 0", userID, model.AdminUserStatusEnabled).
		First(&user).Error; err != nil {
		return preference, "", err
	}
	return preference, normalizeReminderPhone(user.FullPhoneNumber), nil
}

// persistTodoSMSDelivery 按待办和截止时间版本幂等写入短信提醒发件记录。
func persistTodoSMSDelivery(tx *gorm.DB, item *model.UserTodo, now time.Time) (bool, error) {
	if item == nil || item.DueAt == nil {
		return false, nil
	}
	reminderType := todoReminderType(item.DueAt.Time, now)
	variables, err := json.Marshal(map[string]string{
		"title":  truncateSMSVariable(item.Title, 30),
		"due_at": item.DueAt.Time.Format("2006-01-02 15:04"),
	})
	if err != nil {
		return false, err
	}
	delivery := model.NewSMSDelivery()
	delivery.IdempotencyKey = fmt.Sprintf("tds:v1:%d:%d:%d", item.ID, item.DueAt.Time.Unix(), reminderType)
	delivery.Scene = model.NotificationSceneTodoDue
	delivery.UserID = item.AssigneeID
	delivery.BusinessType = todoSMSBusinessType
	delivery.BusinessID = item.ID
	delivery.BusinessVersion = todoSMSBusinessVersion(item.DueAt.Time, reminderType)
	delivery.Variables = string(variables)
	delivery.Status = model.SMSDeliveryStatusPending
	delivery.MaxAttempts = todoSMSMaxAttempts
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(delivery)
	return result.RowsAffected == 1, result.Error
}

// processSMSOutbox 处理待办短信发件箱中的待发送及重试记录，汇总投递结果。
func (s *ReminderService) processSMSOutbox(ctx context.Context, db *gorm.DB, now time.Time) (reminderSMSProcessResult, error) {
	result := reminderSMSProcessResult{}
	var runErrors []error
	stale := db.Model(&model.SMSDelivery{}).
		Where("scene = ? AND status = ? AND updated_at < ?", model.NotificationSceneTodoDue, model.SMSDeliveryStatusSending, now.Add(-staleSMSSendingAfter)).
		Updates(map[string]any{
			"status":     model.SMSDeliveryStatusUnknown,
			"last_error": "sender stopped while provider outcome was unresolved",
		})
	if stale.Error != nil {
		return result, stale.Error
	}
	if stale.RowsAffected > 0 {
		result.Unknown += int(stale.RowsAffected)
		runErrors = append(runErrors, fmt.Errorf("%d stale SMS deliveries moved to unknown", stale.RowsAffected))
	}

	var runtime reminderSMSRuntime
	var runtimeErr error
	lastID, claimedCount := uint(0), 0
	for claimedCount < todoSMSBatchSize {
		deliveries := make([]*model.SMSDelivery, 0, todoSMSBatchSize)
		if err := db.Where("id > ?", lastID).Where("scene = ? AND (status = ? OR (status = ? AND next_attempt_at <= ?))",
			model.NotificationSceneTodoDue, model.SMSDeliveryStatusPending, model.SMSDeliveryStatusRetryWait, now).
			Order("id ASC").Limit(todoSMSBatchSize).Find(&deliveries).Error; err != nil {
			return result, err
		}
		if len(deliveries) == 0 {
			break
		}
		if lastID == 0 {
			runtime, runtimeErr = s.smsRuntimeFactory()
			if runtimeErr == nil && runtime.Paused {
				return result, errors.Join(runErrors...)
			}
		}
		for _, candidate := range deliveries {
			if claimedCount >= todoSMSBatchSize {
				break
			}
			lastID = candidate.ID
			delivery, phone, claimed, err := claimTodoSMSDelivery(db, candidate.ID, now)
			if err != nil {
				runErrors = append(runErrors, err)
				continue
			}
			if !claimed {
				continue
			}
			claimedCount++
			if runtimeErr != nil || runtime.Sender == nil {
				if err := finishSMSKnownFailure(db, delivery, now, "sms configuration unavailable", ""); err != nil {
					runErrors = append(runErrors, err)
				} else {
					result.Failed++
					runErrors = append(runErrors, fmt.Errorf("SMS delivery %d configuration unavailable", delivery.ID))
				}
				continue
			}
			variables := make(map[string]string)
			if err := json.Unmarshal([]byte(delivery.Variables), &variables); err != nil {
				if finishErr := finishSMSPermanentFailure(db, delivery, now, "invalid template variables", runtime.Provider); finishErr != nil {
					runErrors = append(runErrors, finishErr)
				} else {
					result.Failed++
					runErrors = append(runErrors, fmt.Errorf("SMS delivery %d has invalid template variables", delivery.ID))
				}
				continue
			}
			if err := s.smsBudgetReserve(ctx, runtime.GlobalDailyLimit); err != nil {
				if finishErr := finishSMSKnownFailure(db, delivery, now, "SMS daily budget unavailable or exhausted", runtime.Provider); finishErr != nil {
					runErrors = append(runErrors, finishErr)
				} else {
					result.Failed++
					runErrors = append(runErrors, fmt.Errorf("SMS delivery %d budget unavailable", delivery.ID))
				}
				continue
			}
			sendResult, sendErr := runtime.Sender.Send(ctx, sms.SceneTodoDue, phone, variables)
			if sendErr != nil {
				log.Logger.Warn("待办提醒短信发送失败", zap.Uint("delivery_id", delivery.ID), zap.String("provider", runtime.Provider), zap.Error(sendErr))
			}
			// 由供应商受理状态决定能否重试。超时可能发生在对方已受理之后，结果未知的记录留待核查。
			switch sendResult.State {
			case sms.SendStateAccepted:
				if err := finishSMSAccepted(db, delivery, now, runtime.Provider, sendResult); err != nil {
					runErrors = append(runErrors, err)
					continue
				}
				result.Accepted++
			case sms.SendStateFailed, sms.SendStateNotSent:
				reason := "provider rejected SMS request"
				if sendResult.State == sms.SendStateNotSent {
					reason = "SMS request rejected before provider send"
				}
				if err := finishSMSKnownFailure(db, delivery, now, reason, runtime.Provider, sendResult); err != nil {
					runErrors = append(runErrors, err)
					continue
				}
				result.Failed++
				runErrors = append(runErrors, fmt.Errorf("SMS delivery %d: %s", delivery.ID, reason))
			default:
				if err := finishSMSUnknown(db, delivery, now, runtime.Provider, sendResult); err != nil {
					runErrors = append(runErrors, err)
					continue
				}
				result.Unknown++
				runErrors = append(runErrors, fmt.Errorf("SMS delivery %d provider outcome unknown", delivery.ID))
			}
		}
	}
	return result, errors.Join(runErrors...)
}

// claimTodoSMSDelivery 在事务内核对提醒是否仍适用，并领取可发送的记录及接收号码。
func claimTodoSMSDelivery(db *gorm.DB, id uint, now time.Time) (*model.SMSDelivery, string, bool, error) {
	delivery := model.NewSMSDelivery()
	phone := ""
	claimed := false
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND (status = ? OR (status = ? AND next_attempt_at <= ?))", id,
				model.SMSDeliveryStatusPending, model.SMSDeliveryStatusRetryWait, now).
			First(delivery).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		item := model.NewUserTodo()
		if delivery.Scene != model.NotificationSceneTodoDue || delivery.BusinessType != todoSMSBusinessType {
			return cancelSMSDelivery(tx, delivery.ID, "unsupported SMS delivery business type")
		}
		if err := tx.Where("id = ? AND assignee_id = ? AND deleted_at = 0 AND status IN ?", delivery.BusinessID, delivery.UserID,
			[]any{model.TodoStatusPending, model.TodoStatusProcessing}).First(item).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return cancelSMSDelivery(tx, delivery.ID, "todo is no longer active")
			}
			return err
		}
		if item.DueAt == nil || delivery.BusinessVersion != todoSMSBusinessVersion(item.DueAt.Time, todoReminderType(item.DueAt.Time, now)) {
			return cancelSMSDelivery(tx, delivery.ID, "todo reminder cycle changed")
		}
		preference, fullPhone, err := loadReminderChannels(tx, delivery.UserID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return cancelSMSDelivery(tx, delivery.ID, "recipient is no longer active")
		}
		if err != nil {
			return err
		}
		if !preference.SMSEnabled {
			return cancelSMSDelivery(tx, delivery.ID, "SMS preference disabled")
		}
		if fullPhone == "" {
			return cancelSMSDelivery(tx, delivery.ID, "recipient phone unavailable")
		}
		// 提前量缩短后若尚未进入提醒窗口，保留投递记录和尝试次数，供后续扫描按届时偏好重新判断。
		if item.DueAt.Time.After(now.Add(time.Duration(preference.LeadMinutes) * time.Minute)) {
			return nil
		}
		attempt := delivery.AttemptCount + 1
		if err := tx.Model(&model.SMSDelivery{}).Where("id = ?", delivery.ID).Updates(map[string]any{
			"status":           model.SMSDeliveryStatusSending,
			"attempt_count":    attempt,
			"last_attempt_at":  now,
			"next_attempt_at":  nil,
			"recipient_masked": maskReminderPhone(fullPhone),
			"last_error":       "",
		}).Error; err != nil {
			return err
		}
		delivery.Status = model.SMSDeliveryStatusSending
		delivery.AttemptCount = attempt
		phone = fullPhone
		claimed = true
		return nil
	})
	return delivery, phone, claimed, err
}

// cancelSMSDelivery 将失去发送条件的短信投递标记为已取消，并记录原因。
func cancelSMSDelivery(db *gorm.DB, id uint, reason string) error {
	return db.Model(&model.SMSDelivery{}).Where("id = ?", id).Updates(map[string]any{
		"status":     model.SMSDeliveryStatusCanceled,
		"last_error": reason,
	}).Error
}

// finishSMSAccepted 保存供应商受理短信的时间和回执信息。
func finishSMSAccepted(db *gorm.DB, delivery *model.SMSDelivery, now time.Time, provider string, result sms.SendResult) error {
	return finishSMSDelivery(db, delivery, map[string]any{
		"status":              model.SMSDeliveryStatusAccepted,
		"accepted_at":         now,
		"provider":            provider,
		"provider_request_id": result.ProviderRequestID,
		"provider_message_id": result.ProviderMessageID,
		"provider_code":       result.ProviderCode,
		"last_error":          "",
	})
}

// finishSMSKnownFailure 记录明确的短信发送失败，按已尝试次数安排重试或停止投递。
func finishSMSKnownFailure(db *gorm.DB, delivery *model.SMSDelivery, now time.Time, reason, provider string, results ...sms.SendResult) error {
	result := sms.SendResult{}
	if len(results) > 0 {
		result = results[0]
	}
	status := model.SMSDeliveryStatusRetryWait
	nextAttemptAt := any(now.Add(todoSMSRetryDelay(delivery.AttemptCount)))
	if delivery.AttemptCount >= delivery.MaxAttempts {
		status = model.SMSDeliveryStatusFailed
		nextAttemptAt = nil
	}
	return finishSMSDelivery(db, delivery, map[string]any{
		"status":              status,
		"next_attempt_at":     nextAttemptAt,
		"provider":            provider,
		"provider_request_id": result.ProviderRequestID,
		"provider_message_id": result.ProviderMessageID,
		"provider_code":       result.ProviderCode,
		"last_error":          reason,
	})
}

// finishSMSPermanentFailure 记录不可重试的短信失败并清除下次发送时间。
func finishSMSPermanentFailure(db *gorm.DB, delivery *model.SMSDelivery, _ time.Time, reason, provider string) error {
	return finishSMSDelivery(db, delivery, map[string]any{
		"status":          model.SMSDeliveryStatusFailed,
		"next_attempt_at": nil,
		"provider":        provider,
		"last_error":      reason,
	})
}

// finishSMSUnknown 将供应商结果不明确的投递标记为未知，避免自动重复发送。
func finishSMSUnknown(db *gorm.DB, delivery *model.SMSDelivery, _ time.Time, provider string, result sms.SendResult) error {
	return finishSMSDelivery(db, delivery, map[string]any{
		"status":              model.SMSDeliveryStatusUnknown,
		"next_attempt_at":     nil,
		"provider":            provider,
		"provider_request_id": result.ProviderRequestID,
		"provider_message_id": result.ProviderMessageID,
		"provider_code":       result.ProviderCode,
		"last_error":          "provider outcome unknown; automatic retry disabled",
	})
}

// finishSMSDelivery 仅更新仍处于本次发送尝试的记录，防止旧结果覆盖后续投递状态。
func finishSMSDelivery(db *gorm.DB, delivery *model.SMSDelivery, updates map[string]any) error {
	if delivery == nil {
		return nil
	}
	result := db.Model(&model.SMSDelivery{}).
		Where("id = ? AND status = ? AND attempt_count = ?", delivery.ID, model.SMSDeliveryStatusSending, delivery.AttemptCount).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("SMS delivery %d state changed while finishing", delivery.ID)
	}
	return nil
}

// defaultReminderSMSRuntime 从系统短信配置构建待办提醒使用的发送环境。
func defaultReminderSMSRuntime() (reminderSMSRuntime, error) {
	settings, err := baseservice.NewSMSConfigService().Get(false)
	if err != nil {
		return reminderSMSRuntime{}, err
	}
	return buildReminderSMSRuntime(settings)
}

// buildReminderSMSRuntime 根据短信开关、提醒场景路由及供应商设置创建发送环境。
func buildReminderSMSRuntime(settings sms.Config) (reminderSMSRuntime, error) {
	if !settings.Enabled {
		return reminderSMSRuntime{Paused: true}, nil
	}
	route, ok := settings.Routes[sms.SceneTodoDue]
	if !ok {
		return reminderSMSRuntime{}, errors.New("todo_due SMS route is not configured")
	}
	dispatcher, err := sms.NewDispatcher(settings, nil)
	if err != nil {
		return reminderSMSRuntime{}, err
	}
	return reminderSMSRuntime{Sender: dispatcher, Provider: route.Provider, GlobalDailyLimit: settings.OTP.GlobalDailyLimit}, nil
}

// reserveReminderSMSBudget 通过 Redis 原子预留短信提醒的发送配额。
func reserveReminderSMSBudget(ctx context.Context, limit int) error {
	client := data.RedisInitializedClient()
	if client == nil || !data.RedisInitializedReady() || limit < 1 {
		return errors.New("SMS budget storage is unavailable")
	}
	// 与其他短信入口共用日计数器，1=已预留，0=额度耗尽；首次预留时开始 24 小时窗口。
	const script = `
local current=tonumber(redis.call('GET',KEYS[1]) or '0')
if current>=tonumber(ARGV[1]) then return 0 end
current=redis.call('INCR',KEYS[1])
if current==1 then redis.call('EXPIRE',KEYS[1],86400) end
return 1`
	allowed, err := client.Eval(ctx, script, []string{"sms:budget:global-day"}, limit).Int()
	if err != nil || allowed != 1 {
		return errors.New("SMS daily budget unavailable or exhausted")
	}
	return nil
}

// todoReminderType 根据待办截止时间区分即将到期和已逾期的提醒。
func todoReminderType(dueAt, now time.Time) uint8 {
	if dueAt.After(now) {
		return model.MessageTopicTodoDueSoon
	}
	return model.MessageTopicTodoOverdue
}

// todoSMSBusinessVersion 用截止时间和提醒类型构造短信投递的业务版本。
func todoSMSBusinessVersion(dueAt time.Time, reminderType uint8) string {
	return fmt.Sprintf("%d:%d", dueAt.Unix(), reminderType)
}

// todoSMSRetryDelay 按尝试次数计算指数退避间隔，最长为一小时。
func todoSMSRetryDelay(attempt uint) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := todoSMSRetryBase << (attempt - 1)
	if delay > time.Hour {
		return time.Hour
	}
	return delay
}

// truncateSMSVariable 去除短信模板变量首尾空白，并按字符数限制长度。
func truncateSMSVariable(value string, maxRunes int) string {
	value = strings.TrimSpace(value)
	if maxRunes < 1 || utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	runes := []rune(value)
	return string(runes[:maxRunes])
}

// normalizeReminderPhone 给非空接收号码补齐国际号码前导加号。
func normalizeReminderPhone(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if strings.HasPrefix(value, "+") {
		return value
	}
	return "+" + value
}

// maskReminderPhone 遮盖提醒手机号中间部分，短号码全部遮盖。
func maskReminderPhone(value string) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= 7 {
		return "****"
	}
	return string(runes[:3]) + "****" + string(runes[len(runes)-4:])
}
