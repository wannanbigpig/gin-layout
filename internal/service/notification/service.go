package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"uuid"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// Event 表示投递给客户端的通知事件，可包含消息详情或业务进度。
type Event struct {
	Event           string                         `json:"event"`                      // 事件名，message_created=新消息，message_read=单条已读，message_read_all=批量已读，message_deleted=删除，export_progress=导出进度
	UserID          uint                           `json:"user_id"`                    // 接收消息的管理员 ID
	Message         *resources.SysMessageResources `json:"message,omitempty"`          // 新建消息时推送给收件人的消息详情
	MessageID       uint                           `json:"message_id,omitempty"`       // 单条消息状态变化时对应的消息 ID
	Category        string                         `json:"category,omitempty"`         // 消息分类，内置 export=导出，system=系统，todo=待办
	Topic           uint8                          `json:"topic,omitempty"`            // 消息主题，1=导出结果，2=导出进度，3=手动通知，4=即将到期，5=已逾期，6=工单流转
	Data            map[string]any                 `json:"data,omitempty"`             // 该事件的附加业务数据，例如导出进度
	UnreadCount     *int64                         `json:"unread_count,omitempty"`     // 事件携带的收件人未读消息数
	RefreshRequired bool                           `json:"refresh_required,omitempty"` // 手动群发异步到达时需重新读取通知状态
}

// ServiceDeps 为通知服务提供数据库、本机广播及跨实例发布能力。
type ServiceDeps struct {
	DB          *gorm.DB                           // 注入的站内通知数据库连接
	BroadcastFn func(Event)                        // 将事件广播给本实例收件人连接
	PublishFn   func(context.Context, Event) error // 将通知事件发布给其他服务实例
}

// Service 负责保存通知、维护已读状态并向收件人推送事件。
type Service struct {
	db          *gorm.DB                           // 读写通知的数据库连接
	broadcastFn func(Event)                        // 将通知发送给本实例连接
	publishFn   func(context.Context, Event) error // 发布跨实例通知的回调
	asyncManual bool                               // 是否通过后台批处理分发手动通知事件
}

// CreateMessageInput 描述为一个用户写入的通知及其批次和跳转信息。
type CreateMessageInput struct {
	UserID      uint           // 接收消息的管理员 ID
	Category    string         // 消息分类，内置 export=导出，system=系统，todo=待办
	Topic       uint8          // 消息主题，1=导出结果，2=导出进度，3=手动通知，4=即将到期，5=已逾期，6=工单流转
	Title       string         // 收件人看到的消息标题
	Content     string         // 收件人看到的消息正文
	ActionURL   string         // 点击通知后打开的站内相对路径
	ActionLabel string         // 打开关联页面的按钮文案
	Payload     map[string]any // 存入消息的附加业务数据
	BatchID     string         // 用于识别同一批次通知；结合收件人标识避免重复入库
}

// SendInput 表示管理员手动发送通知的输入参数。
type SendInput struct {
	Title        string // 管理员指定的通知标题
	Content      string // 管理员填写的通知正文
	Category     string // 可自定义的手动通知分类，空值默认 system（系统），todo 专用于待办提醒，禁止手动使用
	ActionURL    string // 点击通知后打开的站内相对路径
	ActionLabel  string // 打开关联页面的按钮文案
	AudienceType uint8  // 投递范围，1=全部启用账号，2=指定的启用账号
	UserIDs      []uint // audience_type=2 时选取的收件人 ID
	SenderID     uint   // 手动发出通知的管理员 ID
}

// SendResult 表示发送通知的结果。
type SendResult struct {
	BatchID string `json:"batch_id"` // 本次手动发送共用的投递批次标识
	Total   int    `json:"total"`    // 解析投递范围后实际处理的收件人数
	Success int    `json:"success"`  // 发送成功的收件人数
	Failed  int    `json:"failed"`   // 发送失败的收件人数
}

// ExportResultInput 描述导出结束时要通知的用户、文件和执行结果。
type ExportResultInput struct {
	UserID         uint   // 接收导出结果的管理员 ID
	PublicID       string // 面向用户展示和查询的导出记录标识
	Scene          uint8  // 导出场景，1=请求日志，2=文件列表
	Status         uint8  // 导出状态，1=待执行，2=生成中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断
	ExportRecordID uint   // 导出记录的数据库主键
	TaskRunID      uint   // 与导出记录关联的任务执行记录 ID
	FileID         uint   // 可下载文件的数据库主键
	FileUUID       string // 导出结果文件的 UUID
	FileName       string // 展示给收件人的导出文件名称
	ErrorMessage   string // 导出失败时记录的原因
}

// ExportProgressInput 表示只用于实时展示的导出进度，不写入站内消息表。
type ExportProgressInput struct {
	UserID         uint   // 接收导出进度的管理员 ID
	Scene          uint8  // 导出场景，1=请求日志，2=文件列表
	PublicID       string // 面向用户展示和查询的导出记录标识
	Status         uint8  // 导出状态，1=待执行，2=生成中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断
	Progress       uint8  // 完成百分比，范围为 0 至 100
	ProcessedCount uint64 // 已处理的记录数
	TotalCount     uint64 // 预计导出的记录总数
}

// NewService 创建使用默认持久化及实时推送依赖的站内消息服务。
func NewService() *Service {
	svc := NewServiceWithDeps(ServiceDeps{})
	svc.asyncManual = true
	return svc
}

// NewServiceWithDeps 根据传入的数据库和推送函数创建站内消息服务，补齐默认推送实现。
func NewServiceWithDeps(deps ServiceDeps) *Service {
	svc := &Service{
		db:          deps.DB,
		broadcastFn: deps.BroadcastFn,
		publishFn:   deps.PublishFn,
	}
	if svc.broadcastFn == nil {
		svc.broadcastFn = BroadcastEvent
	}
	if svc.publishFn == nil {
		svc.publishFn = PublishEvent
	}
	return svc
}

// Create 持久化站内消息，仅在实际新建记录时推送创建事件。
func (s *Service) Create(ctx context.Context, input CreateMessageInput) (*model.SysMessage, error) {
	message, created, err := s.Persist(ctx, input)
	if err != nil || !created {
		return message, err
	}
	if err := s.DispatchCreated(ctx, message); err != nil {
		return nil, err
	}
	return message, nil
}

// Persist 持久化一条通知但不发送实时事件。调用方可把它放在业务事务中，
// 并在事务成功提交后调用 DispatchCreated，避免业务状态和消息记录分叉。
func (s *Service) Persist(ctx context.Context, input CreateMessageInput) (*model.SysMessage, bool, error) {
	if input.UserID == 0 {
		return nil, false, fmt.Errorf("message user id is required")
	}
	if strings.TrimSpace(input.Title) == "" {
		return nil, false, fmt.Errorf("message title is required")
	}
	actionURL, err := NormalizeActionURL(input.ActionURL)
	if err != nil {
		return nil, false, err
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, false, err
	}

	payload, err := json.Marshal(input.Payload)
	if err != nil {
		return nil, false, err
	}

	message := model.NewSysMessage()
	message.UserID = input.UserID
	message.BatchID = strings.TrimSpace(input.BatchID)
	if message.BatchID == "" {
		message.BatchID = uuid.New().String()
	}
	message.Category = strings.TrimSpace(input.Category)
	message.Topic = input.Topic
	message.Title = strings.TrimSpace(input.Title)
	message.Content = strings.TrimSpace(input.Content)
	message.ActionURL = actionURL
	message.ActionLabel = strings.TrimSpace(input.ActionLabel)
	message.Payload = string(payload)
	message.IsRead = model.MessageUnread

	result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(message)
	if result.Error != nil {
		return nil, false, result.Error
	}
	if result.RowsAffected == 0 {
		existing := model.NewSysMessage()
		// 收件人删除不释放批次投递凭据，重试仍复用原记录且不重新广播。
		if err := db.Unscoped().
			Where("user_id = ? AND batch_id = ?", message.UserID, message.BatchID).
			First(existing).Error; err != nil {
			return nil, false, err
		}
		return existing, false, nil
	}
	return message, true, nil
}

// DispatchCreated 在消息事务提交后广播实时事件；持久消息仍是最终交付凭据。
func (s *Service) DispatchCreated(ctx context.Context, message *model.SysMessage) error {
	if message == nil || message.ID == 0 {
		return nil
	}
	unreadCount, err := s.UnreadCount(ctx, message.UserID)
	if err != nil {
		return err
	}
	event := Event{
		Event:       "message_created",
		UserID:      message.UserID,
		Message:     resources.NewSysMessageTransformer().ToStruct(message),
		MessageID:   message.ID,
		Category:    message.Category,
		UnreadCount: &unreadCount,
	}
	s.dispatch(ctx, event)
	return nil
}

// NotifyExportResult 根据导出任务的执行结果创建对应的站内通知。
func (s *Service) NotifyExportResult(ctx context.Context, input ExportResultInput) (*model.SysMessage, error) {
	title, content := buildExportMessageText(input.Scene, input.Status)
	batchID := ""
	if input.TaskRunID > 0 {
		batchID = fmt.Sprintf("export:%d:%d", input.TaskRunID, input.Status)
	}
	return s.Create(ctx, CreateMessageInput{
		UserID:      input.UserID,
		Category:    model.MessageCategoryExport,
		Topic:       model.MessageTopicExportFinished,
		Title:       title,
		Content:     content,
		ActionURL:   "/my-exports",
		ActionLabel: "查看我的导出",
		BatchID:     batchID,
		Payload: map[string]any{
			"public_id": strings.TrimSpace(input.PublicID),
			"scene":     input.Scene,
			"status":    input.Status,
		},
	})
}

// PublishExportProgress 发送轻量实时进度。数据库中的导出记录仍是最终事实来源，
// WebSocket/Redis 不可用时由前端低频轮询兜底，因此推送失败不应中断导出任务。
func (s *Service) PublishExportProgress(ctx context.Context, input ExportProgressInput) {
	if input.UserID == 0 || strings.TrimSpace(input.PublicID) == "" {
		return
	}
	s.dispatch(ctx, Event{
		Event:       "export_progress",
		UnreadCount: new(int64), // 保持既有进度事件的零值字段。
		UserID:      input.UserID,
		Category:    model.MessageCategoryExport,
		Topic:       model.MessageTopicExportProgress,
		Data: map[string]any{
			"scene":           input.Scene,
			"public_id":       strings.TrimSpace(input.PublicID),
			"status":          input.Status,
			"progress":        input.Progress,
			"processed_count": input.ProcessedCount,
			"total_count":     input.TotalCount,
			"stage":           input.Status, // 运行中（2）和等待自动重试（6）使用对应的导出阶段。
		},
	})
}

// Send 管理员手动发送系统通知，支持全员或指定用户。
func (s *Service) Send(ctx context.Context, input SendInput) (*SendResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(input.Title) == "" {
		return nil, fmt.Errorf("message title is required")
	}
	if strings.TrimSpace(input.Content) == "" {
		return nil, fmt.Errorf("message content is required")
	}
	actionURL, err := NormalizeActionURL(input.ActionURL)
	if err != nil {
		return nil, err
	}
	input.ActionURL = actionURL
	input.Category = strings.TrimSpace(input.Category)
	if input.Category == "" {
		input.Category = model.MessageCategorySystem
	}
	if input.Category == model.MessageCategoryTodo {
		return nil, fmt.Errorf("message category %q is reserved for todo reminders", input.Category)
	}

	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}

	// 确定接收人列表：去重并过滤为真实存在且启用的用户，避免向无效/禁用账号发消息
	userIDs, err := resolveRecipients(db, input.AudienceType, input.UserIDs)
	if err != nil {
		return nil, err
	}

	batchID := uuid.New().String()
	result := &SendResult{BatchID: batchID, Total: len(userIDs)}
	if len(userIDs) == 0 {
		return result, nil
	}

	payload, err := json.Marshal(buildSendPayload(input))
	if err != nil {
		return nil, err
	}

	// 一次性构建并批量插入，sender_id/batch_id 在插入时即写入，避免逐条 insert + update 的 N+1
	messages := make([]*model.SysMessage, 0, len(userIDs))
	for _, uid := range userIDs {
		msg := model.NewSysMessage()
		msg.UserID = uid
		msg.SenderID = input.SenderID
		msg.BatchID = batchID
		msg.Category = strings.TrimSpace(input.Category)
		msg.Topic = model.MessageTopicManual
		msg.Title = strings.TrimSpace(input.Title)
		msg.Content = strings.TrimSpace(input.Content)
		msg.ActionURL = strings.TrimSpace(input.ActionURL)
		msg.ActionLabel = strings.TrimSpace(input.ActionLabel)
		msg.Payload = string(payload)
		msg.IsRead = model.MessageUnread
		messages = append(messages, msg)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return tx.CreateInBatches(messages, 200).Error
	}); err != nil {
		return nil, err
	}
	result.Success = len(messages)

	// 消息入库后即可返回，实时投递失败时收件人仍可从消息列表读取。
	if s.asyncManual {
		messageIDs := make([]uint, 0, len(messages))
		for _, msg := range messages {
			messageIDs = append(messageIDs, msg.ID)
		}
		queueManualNotification(manualNotificationBatch{service: s, db: db, messageIDs: messageIDs, batchID: batchID})
	} else {
		for _, event := range s.manualNotificationEvents(db, messages, userIDs) {
			s.dispatch(ctx, event)
		}
	}
	return result, nil
}

// manualNotificationEvents 构建站内通知事件，并附上收件人的当前未读数。
func (s *Service) manualNotificationEvents(db *gorm.DB, messages []*model.SysMessage, userIDs []uint) []Event {
	unreadCounts := s.unreadCountsByUsers(db, userIDs)
	transformer := resources.NewSysMessageTransformer()
	events := make([]Event, 0, len(messages))
	for _, msg := range messages {
		event := Event{
			Event:           "message_created",
			UserID:          msg.UserID,
			Message:         transformer.ToStruct(msg),
			MessageID:       msg.ID,
			Category:        msg.Category,
			RefreshRequired: s.asyncManual,
		}
		if unreadCounts != nil {
			count := unreadCounts[msg.UserID] // 聚合查询成功但无分组，表示该用户已无未读。
			event.UnreadCount = &count
		}
		events = append(events, event)
	}
	return events
}

// resolveRecipients 根据接收人类型返回去重后的有效接收人 ID 列表。
func resolveRecipients(db *gorm.DB, audienceType uint8, requested []uint) ([]uint, error) {
	if db == nil {
		return nil, model.ErrDBUninitialized
	}
	userDB := db.Model(&model.AdminUser{})
	var userIDs []uint
	switch audienceType {
	case model.MessageRecipientTypeAll:
		if err := userDB.Where("status = ? AND deleted_at = 0", model.AdminUserStatusEnabled).Pluck("id", &userIDs).Error; err != nil {
			return nil, err
		}
	case model.MessageRecipientTypeUser:
		ids := dedupIDs(requested)
		if len(ids) == 0 {
			return nil, nil
		}
		if err := userDB.Where("id IN ? AND status = ? AND deleted_at = 0", ids, model.AdminUserStatusEnabled).Pluck("id", &userIDs).Error; err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("invalid audience_type: %d", audienceType)
	}
	return userIDs, nil
}

// buildSendPayload 构建手动通知的 payload，仅包含非空的操作字段。
func buildSendPayload(input SendInput) map[string]any {
	payload := map[string]any{}
	if v := strings.TrimSpace(input.ActionURL); v != "" {
		payload["action_url"] = v
	}
	if v := strings.TrimSpace(input.ActionLabel); v != "" {
		payload["action_label"] = v
	}
	return payload
}

// dedupIDs 去重并剔除 0 值 ID。
func dedupIDs(ids []uint) []uint {
	seen := make(map[uint]struct{}, len(ids))
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// NormalizeActionURL 只接受站内相对路径，并返回可安全存储的标准值。
func NormalizeActionURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || strings.Contains(value, `\`) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return "", e.NewBusinessError(e.InvalidParameter, "action_url 仅支持站内相对路径")
	}
	return value, nil
}

// unreadCountsByUsers 一次查询批量统计指定用户的未读消息数。
func (s *Service) unreadCountsByUsers(db *gorm.DB, userIDs []uint) map[uint]int64 {
	counts := make(map[uint]int64, len(userIDs))
	if len(userIDs) == 0 {
		return counts
	}
	// 按收件人汇总尚未读取的通知数。
	type row struct {
		UserID uint  // 需要回填未读计数的收件人 ID
		Cnt    int64 // 该收件人的未读消息数
	}
	var rows []row
	if err := db.Model(&model.SysMessage{}).
		Select("user_id, COUNT(*) AS cnt").
		Where("user_id IN ? AND is_read = ?", userIDs, model.MessageUnread).
		Group("user_id").
		Scan(&rows).Error; err != nil {
		log.Warn("query unread message counts failed", zap.Error(err))
		return nil
	}
	for _, r := range rows {
		counts[r.UserID] = r.Cnt
	}
	return counts
}

// List 按用户及消息筛选条件分页读取站内消息。
func (s *Service) List(ctx context.Context, userID uint, params *form.SysMessageList) (*resources.Collection, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if params == nil {
		params = form.NewSysMessageListQuery()
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	query := query_builder.New().
		AddEq("user_id", userID).
		AddEq("category", strings.TrimSpace(params.Category))
	if params.IsRead != nil {
		query.AddEq("is_read", *params.IsRead)
	}
	condition, args := query.Build()
	normalizedPage := params.Page
	if normalizedPage < 1 {
		normalizedPage = 1
	}
	normalizedPerPage := params.PerPage
	if normalizedPerPage < 1 {
		normalizedPerPage = 10
	}

	base := db.WithContext(ctx).Model(&model.SysMessage{})
	if strings.TrimSpace(condition) != "" {
		base = base.Where(condition, args...)
	}

	var total int64
	if err := base.Count(&total).Error; err != nil {
		log.Logger.Warn("count sys messages failed", zap.Uint("user_id", userID), zap.Error(err))
		return nil, err
	}

	list := make([]*model.SysMessage, 0)
	err = base.Select([]string{
		"id", "user_id", "category", "topic", "title", "content",
		"payload", "action_url", "action_label", "is_read", "read_at", "created_at", "updated_at",
	}).Order("id desc").Offset((normalizedPage - 1) * normalizedPerPage).Limit(normalizedPerPage).Find(&list).Error
	if err != nil {
		log.Logger.Warn("list sys messages failed", zap.Uint("user_id", userID), zap.Error(err))
		return nil, err
	}
	return resources.NewSysMessageTransformer().ToCollection(normalizedPage, normalizedPerPage, total, list), nil
}

// UnreadCount 统计指定用户的未读站内消息数。
func (s *Service) UnreadCount(ctx context.Context, userID uint) (int64, error) {
	if userID == 0 {
		return 0, nil
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return 0, err
	}
	var count int64
	err = db.Model(&model.SysMessage{}).
		Where("user_id = ? AND is_read = ?", userID, model.MessageUnread).
		Count(&count).Error
	return count, err
}

// MarkRead 将指定用户的一条消息标记为已读，返回是否变更及剩余未读数。
func (s *Service) MarkRead(ctx context.Context, userID, id uint) (bool, int64, error) {
	if userID == 0 || id == 0 {
		return false, 0, nil
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return false, 0, err
	}
	now := utils.FormatDate{Time: time.Now()}
	affected, err := writeRecipientMessages(db, userID, func(tx *gorm.DB) *gorm.DB {
		return tx.Model(&model.SysMessage{}).
			Where("id = ? AND user_id = ? AND is_read = ?", id, userID, model.MessageUnread).
			Updates(map[string]any{"is_read": model.MessageRead, "read_at": &now})
	})
	if err != nil {
		return false, 0, err
	}
	unreadCount, err := s.UnreadCount(ctx, userID)
	if err != nil {
		return affected > 0, 0, err
	}
	if affected > 0 {
		s.dispatch(ctx, Event{
			Event:       "message_read",
			UserID:      userID,
			MessageID:   id,
			UnreadCount: &unreadCount,
		})
	}
	return affected > 0, unreadCount, nil
}

// Delete 只隐藏当前用户收到的消息；保留原记录和批次唯一键，避免重试投递后消息重新出现。
func (s *Service) Delete(ctx context.Context, userID, id uint) (bool, int64, error) {
	if userID == 0 || id == 0 {
		return false, 0, nil
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return false, 0, err
	}
	affected, err := writeRecipientMessages(db, userID, func(tx *gorm.DB) *gorm.DB {
		return tx.Where("id = ? AND user_id = ?", id, userID).Delete(&model.SysMessage{})
	})
	if err != nil {
		return false, 0, err
	}
	unreadCount, err := s.UnreadCount(ctx, userID)
	if err != nil {
		return affected > 0, 0, err
	}
	if affected > 0 {
		s.dispatch(ctx, Event{Event: "message_deleted", UserID: userID, MessageID: id, UnreadCount: &unreadCount})
	}
	return affected > 0, unreadCount, nil
}

// MarkAllRead 将用户全部或指定分类的消息标记为已读，返回变更条数和剩余未读数。
func (s *Service) MarkAllRead(ctx context.Context, userID uint, category string) (int64, int64, error) {
	if userID == 0 {
		return 0, 0, nil
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return 0, 0, err
	}
	now := utils.FormatDate{Time: time.Now()}
	category = strings.TrimSpace(category)
	affected, err := writeRecipientMessages(db, userID, func(tx *gorm.DB) *gorm.DB {
		query := tx.Model(&model.SysMessage{}).Where("user_id = ? AND is_read = ?", userID, model.MessageUnread)
		if category != "" {
			query = query.Where("category = ?", category)
		}
		return query.Updates(map[string]any{"is_read": model.MessageRead, "read_at": &now})
	})
	if err != nil {
		return 0, 0, err
	}
	unreadCount, err := s.UnreadCount(ctx, userID)
	if err != nil {
		return affected, 0, err
	}
	if affected > 0 {
		s.dispatch(ctx, Event{
			Event:       "message_read_all",
			UserID:      userID,
			Category:    category,
			UnreadCount: &unreadCount,
		})
	}
	return affected, unreadCount, nil
}

// writeRecipientMessages 在自持 MySQL 事务中先按账号主键排队，再执行原消息写入并返回命中数。
func writeRecipientMessages(db *gorm.DB, userID uint, write func(*gorm.DB) *gorm.DB) (int64, error) {
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested || db.Dialector.Name() != "mysql" {
		// 调用方已持有事务时沿用其锁序，避免在已有消息锁之后再请求账号行。
		result := write(db)
		return result.RowsAffected, result.Error
	}
	// 软删的账号仍有主键。历史消息没有账号时直接处理，避免对缺失主键加间隙锁。
	var recipientID uint
	if err := db.Unscoped().Model(&model.AdminUser{}).Where("id = ?", userID).Pluck("id", &recipientID).Error; err != nil {
		return 0, err
	}
	if recipientID == 0 {
		result := write(db)
		return result.RowsAffected, result.Error
	}
	var affected int64
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("UPDATE admin_user SET id = id WHERE id = ?", recipientID).Error; err != nil {
			return err
		}
		result := write(tx)
		affected = result.RowsAffected
		return result.Error
	})
	return affected, err
}

// dbOrDefault 获取消息服务的数据库连接，并带上调用方上下文。
func (s *Service) dbOrDefault(ctx context.Context) (*gorm.DB, error) {
	if s.db != nil {
		if ctx != nil {
			return s.db.WithContext(ctx), nil
		}
		return s.db, nil
	}
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	if ctx != nil {
		return db.WithContext(ctx), nil
	}
	return db, nil
}

// dispatch 在本实例广播消息事件，并发布给其他实例。
func (s *Service) dispatch(ctx context.Context, event Event) {
	if s.broadcastFn != nil {
		s.broadcastFn(event)
	}
	if s.publishFn == nil {
		return
	}
	if err := s.publishFn(ctx, event); err != nil && log.Logger != nil {
		log.Logger.Warn("publish message realtime event failed", zap.Error(err), zap.String("event", event.Event))
	}
}

// buildExportMessageText 根据导出场景及任务状态生成站内通知标题和正文。
func buildExportMessageText(scene, status uint8) (string, string) {
	sceneName := exportSceneName(scene)
	switch status {
	case model.TaskRunStatusSuccess:
		return sceneName + "导出完成", sceneName + "导出已完成，可前往我的导出下载。"
	case model.TaskRunStatusTimeout:
		return sceneName + "导出超时", sceneName + "导出超时，请重试。"
	case model.TaskRunStatusInterrupted:
		return sceneName + "导出中断", sceneName + "导出中断，请重试。"
	case model.TaskRunStatusFailed:
		return sceneName + "导出失败", sceneName + "导出失败，请重试；如持续失败请联系管理员。"
	default:
		return sceneName + "导出状态更新", sceneName + "导出状态已更新。"
	}
}

// exportSceneName 返回通知中用于展示的导出场景名称。
func exportSceneName(scene uint8) string {
	switch scene {
	case model.ExportSceneRequestLog:
		return "请求日志"
	case model.ExportSceneFileList:
		return "文件资源"
	default:
		return "导出任务"
	}
}
