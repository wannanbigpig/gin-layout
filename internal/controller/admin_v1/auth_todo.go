package admin_v1

import (
	"context"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/todo"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// userTodoService 个人待办控制器所需的待办、分组和提醒偏好读写能力。
type userTodoService interface {
	// List 按筛选条件分页查询指定用户的待办事项。
	List(context.Context, uint, *form.UserTodoList) (*resources.Collection, error)
	// Summary 汇总指定用户的待办情况。
	Summary(context.Context, uint) (*resources.UserTodoSummaryResources, error)
	// SummaryInGroup 按可选的分组条件汇总指定用户的待办情况。
	SummaryInGroup(context.Context, uint, *uint) (*resources.UserTodoSummaryResources, error)
	// CreateManual 为指定用户创建手动待办并返回新记录。
	CreateManual(context.Context, uint, *form.UserTodoCreate) (*model.UserTodo, error)
	// UpdateManual 更新指定用户的手动待办并返回修改后的记录。
	UpdateManual(context.Context, uint, *form.UserTodoUpdate) (*model.UserTodo, error)
	// UpdateStatus 变更指定用户某条待办的状态，并返回修改后的记录。
	UpdateStatus(context.Context, uint, uint, uint8) (*model.UserTodo, error)
	// DeleteManual 删除指定用户的一条手动待办。
	DeleteManual(context.Context, uint, uint) error
	// ListGroups 返回指定用户的待办分组列表。
	ListGroups(context.Context, uint) ([]*model.UserTodoGroup, error)
	// CreateGroup 创建指定用户的待办分组并返回新分组。
	CreateGroup(context.Context, uint, string) (*model.UserTodoGroup, error)
	// RenameGroup 更新指定用户的待办分组名称并返回该分组。
	RenameGroup(context.Context, uint, uint, string) (*model.UserTodoGroup, error)
	// DeleteGroup 删除指定用户的待办分组，将原组内待办移至未分组。
	DeleteGroup(context.Context, uint, uint) error
	// MoveToGroup 将指定用户的待办移至目标分组并返回该待办。
	MoveToGroup(context.Context, uint, uint, uint) (*model.UserTodo, error)
	// GetReminderPreference 查询指定用户的待办提醒渠道和提前时间。
	GetReminderPreference(context.Context, uint) (*todo.ReminderPreference, error)
	// UpdateReminderPreference 更新指定用户的待办提醒渠道和提前时间，并返回生效设置。
	UpdateReminderPreference(context.Context, uint, bool, bool, *int) (*todo.ReminderPreference, error)
}

// newUserTodoService 创建处理个人待办、分组和提醒偏好的服务。
var newUserTodoService = func() userTodoService {
	return todo.NewService()
}

// UserTodoController 处理当前用户的待办、分组及提醒设置请求。
type UserTodoController struct {
	controller.Api // 复用管理接口的响应和身份读取方法。
}

// NewUserTodoController 创建个人待办、分组和提醒设置的控制器。
func NewUserTodoController() *UserTodoController {
	return &UserTodoController{}
}

// List 分页返回当前用户的待办事项。
func (api UserTodoController) List(c *gin.Context) {
	params := form.NewUserTodoListQuery()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	svc := newUserTodoService()
	userID := api.GetCurrentUserID(c)
	var result *resources.Collection
	var summary *resources.UserTodoSummaryResources
	var summaryErr error
	var group errgroup.Group
	group.Go(func() error {
		var err error
		result, err = svc.List(c.Request.Context(), userID, params)
		return err
	})
	group.Go(func() error {
		summary, summaryErr = svc.SummaryInGroup(c.Request.Context(), userID, params.GroupID)
		return nil
	})
	if err := group.Wait(); err != nil {
		api.Err(c, err)
		return
	}
	if summaryErr != nil {
		log.Logger.Error("todo list summary failed", zap.Uint("user_id", userID), zap.Error(summaryErr))
	}
	api.Success(c, &resources.UserTodoListResources{Collection: result, Summary: summary})
}

// Summary 返回当前用户的待办统计。
func (api UserTodoController) Summary(c *gin.Context) {
	params := &form.UserTodoSummaryQuery{}
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	result, err := newUserTodoService().SummaryInGroup(c.Request.Context(), api.GetCurrentUserID(c), params.GroupID)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// Create 为当前用户创建一条手动待办。
func (api UserTodoController) Create(c *gin.Context) {
	params := form.NewUserTodoCreateForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	item, err := newUserTodoService().CreateManual(c.Request.Context(), api.GetCurrentUserID(c), params)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, resources.NewUserTodoTransformer().ToStruct(item))
}

// Update 编辑当前用户的手动待办事项。
func (api UserTodoController) Update(c *gin.Context) {
	params := form.NewUserTodoUpdateForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	item, err := newUserTodoService().UpdateManual(c.Request.Context(), api.GetCurrentUserID(c), params)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, resources.NewUserTodoTransformer().ToStruct(item))
}

// Status 变更当前用户指定待办的状态。
func (api UserTodoController) Status(c *gin.Context) {
	params := form.NewUserTodoStatusForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	item, err := newUserTodoService().UpdateStatus(c.Request.Context(), api.GetCurrentUserID(c), params.ID, params.Status)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, resources.NewUserTodoTransformer().ToStruct(item))
}

// Delete 删除当前用户指定的待办事项。
func (api UserTodoController) Delete(c *gin.Context) {
	params := form.NewUserTodoDeleteForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	if err := newUserTodoService().DeleteManual(c.Request.Context(), api.GetCurrentUserID(c), params.ID); err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, nil)
}

// Groups 返回当前用户的待办分组。
func (api UserTodoController) Groups(c *gin.Context) {
	groups, err := newUserTodoService().ListGroups(c.Request.Context(), api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, map[string]any{"groups": resources.NewUserTodoGroupCollection(groups)})
}

// CreateGroup 为当前用户新增待办分组。
func (api UserTodoController) CreateGroup(c *gin.Context) {
	params := &form.UserTodoGroupCreate{}
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	group, err := newUserTodoService().CreateGroup(c.Request.Context(), api.GetCurrentUserID(c), params.Name)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, resources.NewUserTodoGroupResource(group))
}

// RenameGroup 重命名当前用户的待办分组。
func (api UserTodoController) RenameGroup(c *gin.Context) {
	params := &form.UserTodoGroupRename{}
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	group, err := newUserTodoService().RenameGroup(c.Request.Context(), api.GetCurrentUserID(c), params.ID, params.Name)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, resources.NewUserTodoGroupResource(group))
}

// DeleteGroup 删除当前用户指定的待办分组。
func (api UserTodoController) DeleteGroup(c *gin.Context) {
	params := &form.UserTodoGroupID{}
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	if err := newUserTodoService().DeleteGroup(c.Request.Context(), api.GetCurrentUserID(c), params.ID); err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, nil)
}

// MoveGroup 将当前用户的待办移至指定分组。
func (api UserTodoController) MoveGroup(c *gin.Context) {
	params := &form.UserTodoMoveGroup{}
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	item, err := newUserTodoService().MoveToGroup(c.Request.Context(), api.GetCurrentUserID(c), params.ID, params.GroupID)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, resources.NewUserTodoTransformer().ToStruct(item))
}

// ReminderPreference 查询当前用户的待办提醒偏好。
func (api UserTodoController) ReminderPreference(c *gin.Context) {
	result, err := newUserTodoService().GetReminderPreference(c.Request.Context(), api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// UpdateReminderPreference 保存当前用户的待办提醒偏好。
func (api UserTodoController) UpdateReminderPreference(c *gin.Context) {
	params := form.NewUserTodoReminderPreferenceForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, err := newUserTodoService().UpdateReminderPreference(
		c.Request.Context(), api.GetCurrentUserID(c), *params.InAppEnabled, *params.SMSEnabled, params.LeadMinutes,
	)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}
