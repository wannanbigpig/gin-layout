package resources

import (
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// UserTodoResources 表示个人待办响应。
type UserTodoResources struct {
	ID              uint              `json:"id"`                // 待办 ID
	AssigneeID      uint              `json:"assignee_id"`       // 待办负责人的管理员 ID
	CreatorID       uint              `json:"creator_id"`        // 创建者的管理员 ID
	GroupID         uint              `json:"group_id"`          // 待办分组 ID，0=未分组
	SourceType      string            `json:"source_type"`       // 待办来源，manual=手动创建，product_activation=产品启用，业务模块可扩展其他来源
	SourceKey       string            `json:"source_key"`        // 同一待办来源内区分业务事项的键
	Title           string            `json:"title"`             // 待办标题
	Description     string            `json:"description"`       // 待办描述
	Priority        uint8             `json:"priority"`          // 优先级，1=低，2=普通，3=高，4=紧急
	Status          uint8             `json:"status"`            // 待办状态，1=待处理，2=处理中，3=已完成，5=已取消
	ActionURL       string            `json:"action_url"`        // 点击后跳转的地址
	DueAt           *utils.FormatDate `json:"due_at"`            // 待办的截止时间
	CompletedAt     *utils.FormatDate `json:"completed_at"`      // 标记为已完成的时间
	CanceledAt      *utils.FormatDate `json:"canceled_at"`       // 标记为已取消的时间
	CanEdit         bool              `json:"can_edit"`          // 仅手动创建的待办允许本人编辑
	CanDelete       bool              `json:"can_delete"`        // 仅手动创建的待办允许本人删除
	CanUpdateStatus bool              `json:"can_update_status"` // 仅手动创建的待办允许本人通过个人入口更改状态
	CreatedAt       utils.FormatDate  `json:"created_at"`        // 记录创建时间
	UpdatedAt       utils.FormatDate  `json:"updated_at"`        // 记录最近更新时间
}

// UserTodoSummaryResources 汇总各状态待办数以及已逾期和当日到期数量。
type UserTodoSummaryResources struct {
	Total      int64 `json:"total"`      // 纳入待办统计的记录总数
	Pending    int64 `json:"pending"`    // 尚未开始处理的待办数
	Processing int64 `json:"processing"` // 处理中的待办数
	Completed  int64 `json:"completed"`  // 已完成的待办数
	Canceled   int64 `json:"canceled"`   // 已取消的待办数
	Overdue    int64 `json:"overdue"`    // 已逾期的待办数
	DueToday   int64 `json:"due_today"`  // 今天到期的待办数
}

// UserTodoListResources 在分页数据中附带当前分组的全量状态统计。
type UserTodoListResources struct {
	*Collection                           // 当前页的记录及分页信息
	Summary     *UserTodoSummaryResources `json:"summary"` // 当前待办列表的汇总指标
}

// UserTodoGroupResources 返回个人待办分组 ID 和显示名。
type UserTodoGroupResources struct {
	ID   uint   `json:"id"`   // 待办分组 ID
	Name string `json:"name"` // 待办分组名称
}

// NewUserTodoGroupResource 将待办分组转换为包含 ID 和名称的响应。
func NewUserTodoGroupResource(group *model.UserTodoGroup) *UserTodoGroupResources {
	if group == nil {
		return nil
	}
	return &UserTodoGroupResources{ID: group.ID, Name: group.Name}
}

// NewUserTodoGroupCollection 将待办分组记录转换为分组列表。
func NewUserTodoGroupCollection(groups []*model.UserTodoGroup) []UserTodoGroupResources {
	result := make([]UserTodoGroupResources, 0, len(groups))
	for _, group := range groups {
		result = append(result, *NewUserTodoGroupResource(group))
	}
	return result
}

// UserTodoTransformer 将待办记录转换为接口响应。
type UserTodoTransformer struct{}

// NewUserTodoTransformer 创建个人待办资源的转换器。
func NewUserTodoTransformer() UserTodoTransformer {
	return UserTodoTransformer{}
}

// ToStruct 将一条个人待办转换为详情响应。
func (UserTodoTransformer) ToStruct(item *model.UserTodo) *UserTodoResources {
	if item == nil {
		return nil
	}
	manual := item.SourceType == model.TodoSourceManual
	return &UserTodoResources{
		ID:              item.ID,
		AssigneeID:      item.AssigneeID,
		CreatorID:       item.CreatorID,
		GroupID:         item.GroupID,
		SourceType:      item.SourceType,
		SourceKey:       item.SourceKey,
		Title:           item.Title,
		Description:     item.Description,
		Priority:        item.Priority,
		Status:          item.Status,
		ActionURL:       item.ActionURL,
		DueAt:           item.DueAt,
		CompletedAt:     item.CompletedAt,
		CanceledAt:      item.CanceledAt,
		CanEdit:         manual,
		CanDelete:       manual,
		CanUpdateStatus: manual,
		CreatedAt:       item.CreatedAt,
		UpdatedAt:       item.UpdatedAt,
	}
}

// ToCollection 将个人待办记录转换为分页列表。
func (r UserTodoTransformer) ToCollection(page, perPage int, total int64, data []*model.UserTodo) *Collection {
	items := make([]any, 0, len(data))
	for _, item := range data {
		items = append(items, r.ToStruct(item))
	}
	return NewCollection().SetPaginate(page, perPage, total).ToCollection(items)
}
