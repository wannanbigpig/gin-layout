package todo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"uuid"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/notification"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// Service 管理个人待办及由业务事件创建或关闭的待办。
type Service struct {
	db  *gorm.DB         // 读写个人待办的数据库连接
	now func() time.Time // 计算到期和统计口径时使用的当前时间
}

// BusinessTodoInput 描述业务方交给指定用户的待办及其幂等来源。
type BusinessTodoInput struct {
	AssigneeID uint   // 接受这条待办的管理员 ID
	CreatorID  uint   // 创建人或业务触发人 ID，系统可为 0
	SourceType string // 来源业务模块的标识；manual 保留给用户手动创建的待办
	SourceKey  string // 来源业务提供的幂等键，与接收人和来源类型共同标识同一项业务
	// StartNewCycle 仅由来源模块在业务对象重新进入待处理状态时设置。
	// 普通重复投递保持 false，避免把已经关闭的待办重新打开。
	StartNewCycle bool
	Title         string     // 待办标题
	Description   string     // 待办说明
	Priority      uint8      // 优先级，1=低，2=普通，3=高，4=紧急
	ActionURL     string     // 点击待办时打开的关联页面路径
	DueAt         *time.Time // 截止时刻，未设置日期的待办不会进入到期提醒扫描
}

// BusinessTodoCloseInput 按收件人和业务来源定位待办，并指定关闭后的状态。
type BusinessTodoCloseInput struct {
	AssigneeID uint   // 接受这条待办的管理员 ID
	SourceType string // 来源业务模块的标识；manual 保留给用户手动创建的待办
	SourceKey  string // 来源业务提供的幂等键，与接收人和来源类型共同标识同一项业务
	Status     uint8  // 关闭结果，3=已完成，5=已取消
}

// NewService 创建使用系统时间的个人待办服务。
func NewService() *Service {
	return &Service{now: time.Now}
}

// NewServiceWithDB 创建复用指定数据库连接或事务的待办服务。
func NewServiceWithDB(db *gorm.DB) *Service {
	return &Service{db: db, now: time.Now}
}

// dbOrDefault 获取待办服务当前使用的数据库，并在提供上下文时绑定该上下文。
func (s *Service) dbOrDefault(ctx context.Context) (*gorm.DB, error) {
	db := s.db
	if db == nil {
		var err error
		db, err = model.GetDB()
		if err != nil {
			return nil, err
		}
	}
	if ctx != nil {
		db = db.WithContext(ctx)
	}
	return db, nil
}

// currentTime 返回待办计算使用的当前时间，优先使用注入的时钟。
func (s *Service) currentTime() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// List 按负责人及筛选条件分页查询个人待办。
func (s *Service) List(ctx context.Context, assigneeID uint, params *form.UserTodoList) (*resources.Collection, error) {
	if assigneeID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	if params == nil {
		params = form.NewUserTodoListQuery()
	}
	page, perPage := params.Page, params.PerPage
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	query := db.Model(&model.UserTodo{}).Where("assignee_id = ?", assigneeID)
	if status := params.Status; status != 0 {
		query = query.Where("status = ?", status)
	}
	if priority := params.Priority; priority != 0 {
		query = query.Where("priority = ?", priority)
	}
	if sourceType := strings.TrimSpace(params.SourceType); sourceType != "" {
		query = query.Where("source_type = ?", sourceType)
	}
	if keyword := strings.TrimSpace(params.Keyword); keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("(title LIKE ? OR description LIKE ?)", like, like)
	}
	if params.GroupID != nil {
		query = query.Where("group_id = ?", *params.GroupID)
	}
	query = applyDueScope(query, params.DueScope, s.currentTime())

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, err
	}
	items := make([]*model.UserTodo, 0)
	order := clause.OrderBy{Expression: clause.Expr{
		SQL:  "CASE WHEN status IN (?, ?) THEN 0 ELSE 1 END ASC, CASE WHEN status IN (?, ?) AND due_at IS NOT NULL AND due_at < ? THEN 0 ELSE 1 END ASC, priority DESC, CASE WHEN due_at IS NULL THEN 1 ELSE 0 END ASC, due_at ASC, created_at DESC, id DESC",
		Vars: []any{model.TodoStatusPending, model.TodoStatusProcessing, model.TodoStatusPending, model.TodoStatusProcessing, s.currentTime()},
	}}
	if direction := query_builder.SortDirection(params.SortOrder); params.SortBy == "due_at" && direction != "" {
		order = clause.OrderBy{Expression: clause.Expr{SQL: "CASE WHEN due_at IS NULL THEN 1 ELSE 0 END ASC, due_at " + direction + ", id DESC"}}
	}
	if err := query.
		Clauses(order).
		Offset((page - 1) * perPage).Limit(perPage).Find(&items).Error; err != nil {
		return nil, err
	}
	return resources.NewUserTodoTransformer().ToCollection(page, perPage, total, items), nil
}

// applyDueScope 将到期范围转换为待办状态和截止时间的查询条件。
func applyDueScope(db *gorm.DB, scope uint8, now time.Time) *gorm.DB {
	active := []any{model.TodoStatusPending, model.TodoStatusProcessing}
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	next := start.AddDate(0, 0, 1)
	switch scope {
	case form.TodoDueOverdue:
		return db.Where("status IN ? AND due_at IS NOT NULL AND due_at < ?", active, now)
	case form.TodoDueToday:
		return db.Where("status IN ? AND due_at >= ? AND due_at < ?", active, start, next)
	case form.TodoDueUpcoming:
		return db.Where("status IN ? AND due_at >= ?", active, next)
	case form.TodoDueUnscheduled:
		return db.Where("due_at IS NULL")
	default:
		return db
	}
}

// Summary 统计当前负责人的全部待办。
func (s *Service) Summary(ctx context.Context, assigneeID uint) (*resources.UserTodoSummaryResources, error) {
	return s.SummaryInGroup(ctx, assigneeID, nil)
}

// SummaryInGroup 汇总指定负责人的待办数量和到期情况，可限定分组。
func (s *Service) SummaryInGroup(ctx context.Context, assigneeID uint, groupID *uint) (*resources.UserTodoSummaryResources, error) {
	if assigneeID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	now := s.currentTime()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	next := start.AddDate(0, 0, 1)
	var row struct {
		Total      int64 // 当前范围内的待办总数
		Pending    int64 // 尚未开始处理的待办数
		Processing int64 // 正在处理的待办数
		Completed  int64 // 已完成的待办数
		Canceled   int64 // 已取消的待办数
		Overdue    int64 // 已过期且仍待处理的待办数
		DueToday   int64 // 今天到期且仍待处理的待办数
	}
	query := db.Model(&model.UserTodo{}).Where("assignee_id = ?", assigneeID)
	if groupID != nil {
		query = query.Where("group_id = ?", *groupID)
	}
	err = query.
		Select(`COUNT(*) AS total,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS pending,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS processing,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS completed,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS canceled,
			COALESCE(SUM(CASE WHEN status IN ? AND due_at IS NOT NULL AND due_at < ? THEN 1 ELSE 0 END), 0) AS overdue,
			COALESCE(SUM(CASE WHEN status IN ? AND due_at >= ? AND due_at < ? THEN 1 ELSE 0 END), 0) AS due_today`,
			model.TodoStatusPending, model.TodoStatusProcessing, model.TodoStatusCompleted, model.TodoStatusCanceled,
			[]any{model.TodoStatusPending, model.TodoStatusProcessing}, now,
			[]any{model.TodoStatusPending, model.TodoStatusProcessing}, start, next).
		Scan(&row).Error
	if err != nil {
		return nil, err
	}
	return &resources.UserTodoSummaryResources{
		Total: row.Total, Pending: row.Pending, Processing: row.Processing,
		Completed: row.Completed, Canceled: row.Canceled, Overdue: row.Overdue, DueToday: row.DueToday,
	}, nil
}

// CreateManual 为当前负责人创建手动待办，并校验分组、优先级及截止时间。
func (s *Service) CreateManual(ctx context.Context, assigneeID uint, params *form.UserTodoCreate) (*model.UserTodo, error) {
	if assigneeID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	if params == nil || strings.TrimSpace(params.Title) == "" {
		return nil, e.NewBusinessError(e.InvalidParameter, "待办标题不能为空")
	}
	dueAt, err := parseDueAt(params.DueAt)
	if err != nil {
		return nil, err
	}
	actionURL, err := normalizeActionURL(params.ActionURL)
	if err != nil {
		return nil, err
	}
	sourceKey := strings.TrimSpace(params.SourceKey)
	if sourceKey == "" {
		sourceKey = "manual:" + uuid.New().String()
	}
	item := model.NewUserTodo()
	item.AssigneeID = assigneeID
	item.CreatorID = assigneeID
	item.GroupID = params.GroupID
	item.SourceType = model.TodoSourceManual
	item.SourceKey = sourceKey
	item.Title = strings.TrimSpace(params.Title)
	item.Description = strings.TrimSpace(params.Description)
	item.Priority = normalizePriority(params.Priority)
	item.Status = model.TodoStatusPending
	item.ActionURL = actionURL
	item.DueAt = dueAt
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := validateOwnedTodoGroup(tx, assigneeID, params.GroupID); err != nil {
			return err
		}
		return tx.Create(item).Error
	}); err != nil {
		if isTodoDuplicate(err) {
			return nil, e.NewBusinessError(e.InvalidParameter, "待办标识已存在")
		}
		return nil, err
	}
	return item, nil
}

// UpdateManual 更新当前负责人手动创建的待办，保留未提交的字段。
func (s *Service) UpdateManual(ctx context.Context, assigneeID uint, params *form.UserTodoUpdate) (*model.UserTodo, error) {
	if assigneeID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	if params == nil || params.ID == 0 {
		return nil, e.NewBusinessError(e.InvalidParameter)
	}
	updates := make(map[string]any)
	if params.Title != nil {
		title := strings.TrimSpace(*params.Title)
		if title == "" {
			return nil, e.NewBusinessError(e.InvalidParameter, "待办标题不能为空")
		}
		updates["title"] = title
	}
	if params.Description != nil {
		updates["description"] = strings.TrimSpace(*params.Description)
	}
	if params.Priority != nil {
		if !validPriority(*params.Priority) {
			return nil, e.NewBusinessError(e.InvalidParameter, "待办优先级无效")
		}
		updates["priority"] = *params.Priority
	}
	if params.ActionURL != nil {
		actionURL, err := normalizeActionURL(*params.ActionURL)
		if err != nil {
			return nil, err
		}
		updates["action_url"] = actionURL
	}
	if params.DueAt != nil {
		dueAt, err := parseDueAt(*params.DueAt)
		if err != nil {
			return nil, err
		}
		updates["due_at"] = dueAt
	}
	if params.GroupID != nil {
		updates["group_id"] = *params.GroupID
	}
	if len(updates) == 0 {
		return nil, e.NewBusinessError(e.InvalidParameter, "没有可更新的待办字段")
	}
	var updated *model.UserTodo
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		if params.GroupID != nil {
			if err := validateOwnedTodoGroup(tx, assigneeID, *params.GroupID); err != nil {
				return err
			}
		}
		item, err := loadOwnedTodoForUpdate(tx, assigneeID, params.ID)
		if err != nil {
			return err
		}
		if item.SourceType != model.TodoSourceManual {
			return e.NewBusinessError(e.InvalidParameter, "业务来源待办不允许通过个人接口编辑")
		}
		if err := tx.Model(item).Updates(updates).Error; err != nil {
			return err
		}
		updated = item
		return tx.First(updated, item.ID).Error
	})
	return updated, err
}

// UpdateStatus 校验状态流转并更新待办及其完成或取消时间。
func (s *Service) UpdateStatus(ctx context.Context, assigneeID, id uint, status uint8) (*model.UserTodo, error) {
	if assigneeID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	if !validStatus(status) {
		return nil, e.NewBusinessError(e.InvalidParameter, "待办状态无效")
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	var updated *model.UserTodo
	err = db.Transaction(func(tx *gorm.DB) error {
		item, err := loadOwnedTodoForUpdate(tx, assigneeID, id)
		if err != nil {
			return err
		}
		if item.SourceType != model.TodoSourceManual {
			return e.NewBusinessError(e.InvalidParameter, "业务来源待办需在对应业务中处理")
		}
		if item.Status == status {
			updated = item
			return nil
		}
		if !canTransitionTodoStatus(item.Status, status) {
			return e.NewBusinessError(e.InvalidParameter, fmt.Sprintf("待办状态不允许从 %d 变更为 %d", item.Status, status))
		}
		updates := todoStatusUpdates(status, s.currentTime())
		if err := tx.Model(item).Updates(updates).Error; err != nil {
			return err
		}
		updated = item
		return tx.First(updated, item.ID).Error
	})
	return updated, err
}

// DeleteManual 按归属和来源原子删除当前负责人的手动待办。
func (s *Service) DeleteManual(ctx context.Context, assigneeID, id uint) error {
	if assigneeID == 0 {
		return e.NewBusinessError(e.NotLogin)
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// 来源按字节对比，与旧的 Go 判断一致，避免 MySQL 排序规则将其他来源视为 manual。
		manual := tx.Model(&model.UserTodo{}).
			Where("id = ? AND assignee_id = ? AND HEX(source_type) = HEX(?)", id, assigneeID, model.TodoSourceManual)
		// 先取得写锁，保留原来在锁等待结束后生成软删除时间的顺序。
		if err := manual.Session(&gorm.Session{}).UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
			return err
		}
		deleted := manual.Delete(&model.UserTodo{})
		if deleted.Error != nil || deleted.RowsAffected > 0 {
			return deleted.Error
		}
		// 条件未命中时按当前记录返回原有的业务错误，即便调用方的事务已有快照。
		item, err := loadOwnedTodoForUpdate(tx, assigneeID, id)
		if err != nil {
			return err
		}
		if item.SourceType != model.TodoSourceManual {
			return e.NewBusinessError(e.InvalidParameter, "业务来源待办不允许通过个人接口删除")
		}
		return tx.Delete(item).Error
	})
}

// UpsertBusinessTodo 按 assignee/source_type/source_key 幂等创建或更新业务待办。
// 重复同步只更新业务描述字段，保留用户处理状态，避免业务重试重新打开已关闭待办。
func (s *Service) UpsertBusinessTodo(ctx context.Context, input BusinessTodoInput) (*model.UserTodo, error) {
	input.SourceType = strings.ToLower(strings.TrimSpace(input.SourceType))
	input.SourceKey = strings.TrimSpace(input.SourceKey)
	input.Title = strings.TrimSpace(input.Title)
	if input.AssigneeID == 0 || input.SourceType == "" || input.SourceType == model.TodoSourceManual || input.SourceKey == "" || input.Title == "" {
		return nil, e.NewBusinessError(e.InvalidParameter, "业务待办参数不完整")
	}
	if len([]rune(input.SourceType)) > 40 || len([]rune(input.SourceKey)) > 128 || len([]rune(input.Title)) > 255 {
		return nil, e.NewBusinessError(e.InvalidParameter, "业务待办字段超出长度限制")
	}
	priority := normalizePriority(input.Priority)
	if !validPriority(priority) {
		return nil, e.NewBusinessError(e.InvalidParameter, "待办优先级无效")
	}
	actionURL, err := normalizeActionURL(input.ActionURL)
	if err != nil {
		return nil, err
	}
	var dueAt *utils.FormatDate
	if input.DueAt != nil {
		dueAt = &utils.FormatDate{Time: input.DueAt.In(time.Local)}
	}
	item := model.NewUserTodo()
	item.AssigneeID = input.AssigneeID
	item.CreatorID = input.CreatorID
	item.SourceType = input.SourceType
	item.SourceKey = input.SourceKey
	item.Title = input.Title
	item.Description = strings.TrimSpace(input.Description)
	item.Priority = priority
	item.Status = model.TodoStatusPending
	item.ActionURL = actionURL
	item.DueAt = dueAt
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	latest := model.NewUserTodo()
	err = db.Where("assignee_id = ? AND source_type = ? AND source_key = ?", input.AssigneeID, input.SourceType, input.SourceKey).
		Order("id DESC").First(latest).Error
	if err == nil && !input.StartNewCycle && (latest.Status == model.TodoStatusCompleted || latest.Status == model.TodoStatusCanceled) {
		return latest, nil
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	err = db.Clauses(clause.OnConflict{
		DoUpdates: clause.Assignments(map[string]any{
			"title": input.Title, "description": item.Description, "priority": priority,
			"action_url": item.ActionURL, "due_at": dueAt, "updated_at": s.currentTime(),
		}),
	}).Create(item).Error
	if err != nil {
		return nil, err
	}
	result := model.NewUserTodo()
	if err := db.Where("assignee_id = ? AND source_type = ? AND source_key = ? AND status IN ?",
		input.AssigneeID, input.SourceType, input.SourceKey,
		[]any{model.TodoStatusPending, model.TodoStatusProcessing}).Order("id DESC").First(result).Error; err != nil {
		return nil, err
	}
	return result, nil
}

// CloseBusinessTodo 幂等关闭一个业务来源待办，仅接受 3=已完成、5=已取消。
func (s *Service) CloseBusinessTodo(ctx context.Context, input BusinessTodoCloseInput) (*model.UserTodo, error) {
	input.SourceType = strings.ToLower(strings.TrimSpace(input.SourceType))
	input.SourceKey = strings.TrimSpace(input.SourceKey)
	if input.AssigneeID == 0 || input.SourceType == "" || input.SourceType == model.TodoSourceManual || input.SourceKey == "" ||
		(input.Status != model.TodoStatusCompleted && input.Status != model.TodoStatusCanceled) {
		return nil, e.NewBusinessError(e.InvalidParameter, "业务待办关闭参数无效")
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	var closed *model.UserTodo
	err = db.Transaction(func(tx *gorm.DB) error {
		item := model.NewUserTodo()
		active := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("assignee_id = ? AND source_type = ?", input.AssigneeID, input.SourceType)
		if tx.Dialector.Name() == "mysql" {
			// 命中完整活动唯一键时仅锁记录，避免交叉审批在创建下一步待办时互等索引间隙。
			active = active.Where("active_source_key = ?", input.SourceKey)
		} else {
			active = active.Where("source_key = ? AND status IN ?", input.SourceKey,
				[]any{model.TodoStatusPending, model.TodoStatusProcessing}).Order("id DESC")
		}
		err := active.First(item).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			err = tx.Where("assignee_id = ? AND source_type = ? AND source_key = ?", input.AssigneeID, input.SourceType, input.SourceKey).
				Order("id DESC").First(item).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.NotFound)
			}
		}
		if err != nil {
			return err
		}
		if item.Status == input.Status {
			closed = item
			return nil
		}
		if !canTransitionTodoStatus(item.Status, input.Status) {
			return e.NewBusinessError(e.InvalidParameter, "已关闭待办不允许切换终态")
		}
		if err := tx.Model(item).Updates(todoStatusUpdates(input.Status, s.currentTime())).Error; err != nil {
			return err
		}
		closed = item
		return tx.First(closed, item.ID).Error
	})
	return closed, err
}

// loadOwnedTodoForUpdate 在事务内加写锁查询指定负责人拥有的待办。
func loadOwnedTodoForUpdate(tx *gorm.DB, assigneeID, id uint) (*model.UserTodo, error) {
	item := model.NewUserTodo()
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND assignee_id = ?", id, assigneeID).First(item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, e.NewBusinessError(e.NotFound)
	}
	if err != nil {
		return nil, err
	}
	return item, nil
}

// parseDueAt 解析可选的待办截止时间，无法解析时返回参数错误。
func parseDueAt(value string) (*utils.FormatDate, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	parsed, ok := utils.ParseTimeBoundary(value)
	if !ok {
		return nil, e.NewBusinessError(e.InvalidParameter, "due_at 格式应为 YYYY-MM-DD HH:mm:ss 或 RFC3339")
	}
	return &utils.FormatDate{Time: parsed}, nil
}

// normalizeActionURL 校验并规范化待办跳转地址，仅接受站内相对路径或空值。
func normalizeActionURL(value string) (string, error) {
	return notification.NormalizeActionURL(value)
}

// normalizePriority 规范化待办优先级，省略时采用普通优先级。
func normalizePriority(priority uint8) uint8 {
	if priority == 0 {
		return model.TodoPriorityNormal
	}
	return priority
}

// validPriority 判断待办优先级是否为支持的四个等级之一。
func validPriority(priority uint8) bool {
	switch priority {
	case model.TodoPriorityLow, model.TodoPriorityNormal, model.TodoPriorityHigh, model.TodoPriorityUrgent:
		return true
	default:
		return false
	}
}

// validStatus 判断提交的状态是否属于允许的待办状态。
func validStatus(status uint8) bool {
	switch status {
	case model.TodoStatusPending, model.TodoStatusProcessing, model.TodoStatusCompleted, model.TodoStatusCanceled:
		return true
	default:
		return false
	}
}

// canTransitionTodoStatus 判断待办能否从现有状态流转到目标状态。
func canTransitionTodoStatus(from, to uint8) bool {
	if from == to {
		return true
	}
	switch from {
	case model.TodoStatusPending:
		return to == model.TodoStatusProcessing || to == model.TodoStatusCompleted || to == model.TodoStatusCanceled
	case model.TodoStatusProcessing:
		return to == model.TodoStatusPending || to == model.TodoStatusCompleted || to == model.TodoStatusCanceled
	default:
		return false
	}
}

// todoStatusUpdates 为目标状态构造更新字段，设置或清除完成和取消时间。
func todoStatusUpdates(status uint8, now time.Time) map[string]any {
	updates := map[string]any{"status": status, "completed_at": nil, "canceled_at": nil}
	timestamp := &utils.FormatDate{Time: now}
	if status == model.TodoStatusCompleted {
		updates["completed_at"] = timestamp
	}
	if status == model.TodoStatusCanceled {
		updates["canceled_at"] = timestamp
	}
	return updates
}

// isTodoDuplicate 识别待办写入时数据库返回的重复键错误。
func isTodoDuplicate(err error) bool {
	var mysqlErr *mysqlDriver.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "duplicate") || strings.Contains(message, "unique constraint")
}
