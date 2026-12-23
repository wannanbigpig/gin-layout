package todo

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/service/notification"
)

// reminderPageSize 是定时扫描待办提醒时每批读取的待办数。
const reminderPageSize = 200

// ReminderOptions 控制一次待办提醒扫描的时间窗口。
type ReminderOptions struct {
	LeadTime      time.Duration // 扫描窗口向未来延伸的时长
	CatchupWindow time.Duration // 允许补发逾期提醒的时间范围
	SMSEnabled    bool          // 本轮扫描是否处理短信通道
}

// ReminderResult 描述一次扫描结果，便于 cron 运行记录和测试核对。
type ReminderResult struct {
	Scanned     int // 本轮扫描的待办数量
	Handled     int // 本轮有效渠道均已处理的待办数，包含此前已投递的周期
	SMSQueued   int // 已排队等待短信投递的数量
	SMSAccepted int // 已获供应商确认受理的数量
	SMSFailed   int // 本轮发送失败的短信提醒数
	SMSUnknown  int // 供应商可能已受理、无法确认结果的数量
}

// ReminderDeps 为待办提醒提供数据库、时钟、通知通道及短信配额能力。
type ReminderDeps struct {
	DB                  *gorm.DB                             // 注入的待办提醒数据库连接
	Now                 func() time.Time                     // 提供扫描和计算到期时间的当前时刻
	NotificationFactory func(*gorm.DB) *notification.Service // 创建持久化站内提醒的通知服务
	SMSRuntimeFactory   reminderSMSRuntimeFactory            // 创建短信发送所需的供应商及配额配置
	SMSBudgetReserve    reminderSMSBudgetReserve             // 在短信发送前预占可用额度
}

// ReminderService 将待办的时间状态转换为站内通知。通知唯一键是最终幂等边界，
// 因此重复扫描或多个 cron 实例异常并发时不会重复投递实时事件。
type ReminderService struct {
	db                  *gorm.DB                             // 读写待办与提醒投递状态的数据库连接
	now                 func() time.Time                     // 取得本次提醒处理的当前时间
	notificationFactory func(*gorm.DB) *notification.Service // 创建发送站内提醒的通知服务
	smsRuntimeFactory   reminderSMSRuntimeFactory            // 加载当前短信发送器及运行配置
	smsBudgetReserve    reminderSMSBudgetReserve             // 为本次发送预留短信额度
}

// NewReminderService 创建使用默认通知和短信依赖的待办提醒服务。
func NewReminderService() *ReminderService {
	return NewReminderServiceWithDeps(ReminderDeps{})
}

// NewReminderServiceWithDeps 根据注入的数据库、通知和发送依赖创建待办提醒服务。
func NewReminderServiceWithDeps(deps ReminderDeps) *ReminderService {
	notificationFactory := deps.NotificationFactory
	if notificationFactory == nil {
		notificationFactory = func(db *gorm.DB) *notification.Service {
			return notification.NewServiceWithDeps(notification.ServiceDeps{DB: db})
		}
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	smsRuntimeFactory := deps.SMSRuntimeFactory
	if smsRuntimeFactory == nil {
		smsRuntimeFactory = defaultReminderSMSRuntime
	}
	smsBudgetReserve := deps.SMSBudgetReserve
	if smsBudgetReserve == nil {
		smsBudgetReserve = reserveReminderSMSBudget
	}
	return &ReminderService{
		db: deps.DB, now: now, notificationFactory: notificationFactory,
		smsRuntimeFactory: smsRuntimeFactory, smsBudgetReserve: smsBudgetReserve,
	}
}

// Run 扫描提醒窗口内的待办，处理到期提醒及短信投递并汇总结果。
func (s *ReminderService) Run(ctx context.Context, options ReminderOptions) (ReminderResult, error) {
	result := ReminderResult{}
	if options.LeadTime < 0 || options.CatchupWindow < 0 {
		return result, fmt.Errorf("todo reminder window must not be negative")
	}
	db := s.db
	if db == nil {
		var err error
		db, err = model.GetDB()
		if err != nil {
			return result, err
		}
	}
	if ctx != nil {
		db = db.WithContext(ctx)
	}

	now := s.now()
	windowStart := now.Add(-options.CatchupWindow)
	if options.CatchupWindow == 0 {
		// 默认按分钟扫描。即使关闭历史补偿，也要覆盖上个整分以来到期的零提前量待办。
		windowStart = now.Truncate(time.Minute).Add(-time.Minute)
	}
	windowEnd := now.Add(options.LeadTime)
	lastID := uint(0)
	for {
		items := make([]*model.UserTodo, 0, reminderPageSize)
		err := db.Model(&model.UserTodo{}).
			Where("user_todos.id > ? AND user_todos.deleted_at = 0", lastID).
			Where("user_todos.status IN ?", []any{model.TodoStatusPending, model.TodoStatusProcessing}).
			Where("user_todos.due_at IS NOT NULL AND user_todos.due_at >= ? AND user_todos.due_at <= ?", windowStart, windowEnd).
			Where("EXISTS (SELECT 1 FROM admin_user WHERE admin_user.id = user_todos.assignee_id AND admin_user.status = ? AND admin_user.deleted_at = 0)", model.AdminUserStatusEnabled).
			Order("user_todos.id ASC").
			Limit(reminderPageSize).
			Find(&items).Error
		if err != nil {
			return result, err
		}
		if len(items) == 0 {
			break
		}
		candidates, err := loadReminderCandidates(db, items, now, options)
		if err != nil {
			return result, err
		}
		for _, item := range items {
			result.Scanned++
			lastID = item.ID
			candidate, ok := candidates[item.ID]
			if !ok {
				continue
			}
			if (!candidate.inAppEnabled || candidate.delivered.inApp) && (!candidate.smsEnabled || candidate.delivered.sms) {
				// Handled 表示本轮有效渠道已处理，包含此前已经投递的周期。
				if candidate.inAppEnabled || candidate.smsEnabled {
					result.Handled++
				}
				continue
			}
			handled, smsQueued, err := s.notifyWithDeliveryState(ctx, db, item, now, options, candidate.delivered)
			if err != nil {
				return result, err
			}
			if handled {
				result.Handled++
			}
			if smsQueued {
				result.SMSQueued++
			}
		}
		if len(items) < reminderPageSize {
			break
		}
	}
	if options.SMSEnabled {
		smsResult, err := s.processSMSOutbox(ctx, db, now)
		result.SMSAccepted += smsResult.Accepted
		result.SMSFailed += smsResult.Failed
		result.SMSUnknown += smsResult.Unknown
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

// reminderDeliveryState 标记同一待办已送达或已登记的提醒渠道。
type reminderDeliveryState struct {
	inApp bool // 当前提醒周期是否已存在站内消息，软删除仍算已投递
	sms   bool // 当前提醒周期是否已有短信投递记录，包括失败或结果未知的尝试
}

// reminderCandidate 保存待办提醒收件人及各渠道启用和投递状态。
type reminderCandidate struct {
	userID       uint                  // 接收该待办提醒的管理员 ID
	inAppEnabled bool                  // 本轮按收件人的站内提醒偏好决定是否处理此渠道
	smsEnabled   bool                  // 本轮启用短信、用户已开启短信提醒且账号有手机号时为 true
	delivered    reminderDeliveryState // 当前提醒周期中各渠道已有的投递记录
}

// matchesLeadTime 按个人提前量筛选扫描结果，关闭补偿时仅为到点提醒保留上个扫描周期。
func (o ReminderOptions) matchesLeadTime(dueAt, now time.Time, leadMinutes int) bool {
	if o.CatchupWindow == 0 && leadMinutes > 0 && dueAt.Before(now) {
		return false
	}
	return !dueAt.After(now.Add(time.Duration(leadMinutes) * time.Minute))
}

// loadReminderCandidates 批量预查偏好和周期投递记录；只有缺少已开启渠道的待办才进入逐条事务。
// 消息软删除和短信失败/未知等状态均保留幂等身份，不能再次生成同周期投递。
func loadReminderCandidates(db *gorm.DB, items []*model.UserTodo, now time.Time, options ReminderOptions) (map[uint]*reminderCandidate, error) {
	preferencesByUser := make(map[uint]reminderSMSPreference)
	userIDs := make([]uint, 0, len(items))
	for _, item := range items {
		if _, exists := preferencesByUser[item.AssigneeID]; exists {
			continue
		}
		preferencesByUser[item.AssigneeID] = reminderSMSPreference{InAppEnabled: true, LeadMinutes: DefaultReminderLeadMinutes}
		userIDs = append(userIDs, item.AssigneeID)
	}
	var preferences []model.NotificationPreference
	if err := db.Model(&model.NotificationPreference{}).
		Select("user_id", "lead_minutes", "in_app_enabled", "sms_enabled").
		Where("scene = ? AND user_id IN ?", model.NotificationSceneTodoDue, userIDs).
		Find(&preferences).Error; err != nil {
		return nil, err
	}
	for _, preference := range preferences {
		preferencesByUser[preference.UserID] = reminderSMSPreference{
			InAppEnabled: preference.InAppEnabled == 1,
			SMSEnabled:   preference.SMSEnabled == 1,
			LeadMinutes:  effectiveReminderLeadMinutes(preference.LeadMinutes),
		}
	}
	phoneAvailable := make(map[uint]bool)
	if options.SMSEnabled {
		smsUserIDs := make([]uint, 0, len(userIDs))
		for _, userID := range userIDs {
			if preferencesByUser[userID].SMSEnabled {
				smsUserIDs = append(smsUserIDs, userID)
			}
		}
		if len(smsUserIDs) > 0 {
			var users []model.AdminUser
			if err := db.Select("id", "full_phone_number").Where("id IN ? AND status = ? AND deleted_at = 0", smsUserIDs, model.AdminUserStatusEnabled).Find(&users).Error; err != nil {
				return nil, err
			}
			for _, user := range users {
				phoneAvailable[user.ID] = normalizeReminderPhone(user.FullPhoneNumber) != ""
			}
		}
	}

	candidates := make(map[uint]*reminderCandidate, len(items))
	messageKeys, smsKeys := make([]string, 0, len(items)), make([]string, 0, len(items))
	messageTargets, smsTargets := make(map[string]*reminderCandidate), make(map[string]*reminderCandidate)
	for _, item := range items {
		preference := preferencesByUser[item.AssigneeID]
		if item.DueAt == nil || !options.matchesLeadTime(item.DueAt.Time, now, preference.LeadMinutes) {
			continue
		}
		candidate := &reminderCandidate{
			userID:       item.AssigneeID,
			inAppEnabled: preference.InAppEnabled,
			smsEnabled:   options.SMSEnabled && preference.SMSEnabled && phoneAvailable[item.AssigneeID],
		}
		candidates[item.ID] = candidate
		cycle := fmt.Sprintf("v1:%d:%d:%d", item.ID, item.DueAt.Time.Unix(), todoReminderType(item.DueAt.Time, now))
		if candidate.inAppEnabled {
			key := "tdr:" + cycle
			messageKeys = append(messageKeys, key)
			messageTargets[key] = candidate
		}
		if candidate.smsEnabled {
			key := "tds:" + cycle
			smsKeys = append(smsKeys, key)
			smsTargets[key] = candidate
		}
	}
	if len(messageKeys) > 0 {
		var messages []model.SysMessage
		// 已删除的收件消息仍是投递凭据，避免每次扫描重复尝试同一提醒。
		if err := db.Unscoped().
			Select("user_id", "batch_id").
			Where("user_id IN ? AND batch_id IN ?", userIDs, messageKeys).
			Find(&messages).Error; err != nil {
			return nil, err
		}
		for _, message := range messages {
			if target := messageTargets[message.BatchID]; target != nil && target.userID == message.UserID {
				target.delivered.inApp = true
			}
		}
	}
	if len(smsKeys) > 0 {
		var deliveries []model.SMSDelivery
		if err := db.Select("user_id", "idempotency_key").Where("idempotency_key IN ?", smsKeys).Find(&deliveries).Error; err != nil {
			return nil, err
		}
		for _, delivery := range deliveries {
			if target := smsTargets[delivery.IdempotencyKey]; target != nil && target.userID == delivery.UserID {
				target.delivered.sms = true
			}
		}
	}
	return candidates, nil
}

// notify 根据待办及当前时间处理一次提醒，返回处理及短信排队情况。
func (s *ReminderService) notify(ctx context.Context, db *gorm.DB, item *model.UserTodo, now time.Time, smsEnabled bool) (bool, bool, error) {
	return s.notifyWithDeliveryState(ctx, db, item, now, ReminderOptions{SMSEnabled: smsEnabled}, reminderDeliveryState{})
}

// notifyWithDeliveryState 结合已投递状态及用户偏好，在事务内按需生成站内提醒和短信发件记录。
func (s *ReminderService) notifyWithDeliveryState(ctx context.Context, db *gorm.DB, item *model.UserTodo, now time.Time, options ReminderOptions, delivered reminderDeliveryState) (bool, bool, error) {
	if item == nil || item.DueAt == nil {
		return false, false, nil
	}
	var message *model.SysMessage
	created := false
	handled := false
	smsQueued := false
	err := db.Transaction(func(tx *gorm.DB) error {
		current := model.NewUserTodo()
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_todos.id = ? AND user_todos.deleted_at = 0", item.ID).
			Where("user_todos.status IN ?", []any{model.TodoStatusPending, model.TodoStatusProcessing}).
			Where("user_todos.due_at = ?", item.DueAt.Time).
			Where("EXISTS (SELECT 1 FROM admin_user WHERE admin_user.id = user_todos.assignee_id AND admin_user.status = ? AND admin_user.deleted_at = 0)", model.AdminUserStatusEnabled).
			First(current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}

		preference, fullPhone, err := loadReminderChannels(tx, current.AssigneeID)
		if err != nil {
			return err
		}
		if !options.matchesLeadTime(current.DueAt.Time, now, preference.LeadMinutes) {
			return nil
		}
		if preference.InAppEnabled {
			if !delivered.inApp {
				message, created, err = s.notificationFactory(tx).Persist(ctx, buildReminderMessage(current, now))
				if err != nil {
					return err
				}
			}
			handled = true
		}
		if options.SMSEnabled && preference.SMSEnabled && fullPhone != "" {
			if !delivered.sms {
				smsQueued, err = persistTodoSMSDelivery(tx, current, now)
				if err != nil {
					return err
				}
			}
			handled = true
		}
		return nil
	})
	if err != nil || !handled || !created {
		return handled, smsQueued, err
	}
	if err := s.notificationFactory(db).DispatchCreated(ctx, message); err != nil {
		return true, smsQueued, err
	}
	return true, smsQueued, nil
}

// buildReminderMessage 根据截止时间生成即将到期或逾期待办的站内提醒内容。
func buildReminderMessage(item *model.UserTodo, now time.Time) notification.CreateMessageInput {
	dueAt := item.DueAt.Time
	topic := todoReminderType(dueAt, now)
	title := "待办即将到期"
	content := fmt.Sprintf("待办「%s」将在 %s 后到期，截止时间：%s。", item.Title, formatLeadTime(dueAt.Sub(now)), dueAt.Format("2006-01-02 15:04"))
	if topic == model.MessageTopicTodoOverdue {
		title = "待办已逾期"
		content = fmt.Sprintf("待办「%s」已逾期，截止时间：%s。", item.Title, dueAt.Format("2006-01-02 15:04"))
	}
	batchID := fmt.Sprintf("tdr:v1:%d:%d:%d", item.ID, dueAt.Unix(), topic)
	actionURL := strings.TrimSpace(item.ActionURL)
	normalizedActionURL, err := notification.NormalizeActionURL(actionURL)
	if err != nil || normalizedActionURL == "" {
		actionURL = "/todo/list"
	} else {
		actionURL = normalizedActionURL
	}
	return notification.CreateMessageInput{
		UserID:      item.AssigneeID,
		Category:    model.MessageCategoryTodo,
		Topic:       topic,
		Title:       title,
		Content:     content,
		ActionURL:   actionURL,
		ActionLabel: "查看待办",
		BatchID:     batchID,
		Payload: map[string]any{
			"todo_id":       item.ID,
			"source_type":   item.SourceType,
			"due_at":        dueAt.Format("2006-01-02 15:04:05"),
			"reminder_type": topic,
		},
	}
}

// formatLeadTime 将距截止时间的时长格式化为提醒文案中的分钟、小时等表达。
func formatLeadTime(duration time.Duration) string {
	minutes := int(math.Ceil(duration.Minutes()))
	if minutes < 1 {
		minutes = 1
	}
	if minutes < 60 {
		return fmt.Sprintf("%d 分钟", minutes)
	}
	if minutes%60 == 0 && minutes < 24*60 {
		return fmt.Sprintf("%d 小时", minutes/60)
	}
	if minutes%(24*60) == 0 {
		return fmt.Sprintf("%d 天", minutes/(24*60))
	}
	return fmt.Sprintf("%d 小时 %d 分钟", minutes/60, minutes%60)
}
