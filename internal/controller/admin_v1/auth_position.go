package admin_v1

import (
	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	"github.com/wannanbigpig/gin-layout/internal/service/admin"
	"github.com/wannanbigpig/gin-layout/internal/service/position"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// PositionController 处理岗位维护及岗位授权请求。
type PositionController struct {
	controller.Api // 复用管理接口的响应和身份读取方法。
}

// NewPositionController 创建岗位管理控制器。
func NewPositionController() *PositionController { return &PositionController{} }

// service 用请求上下文和当前操作者创建岗位服务。
func (api PositionController) service(c *gin.Context) *position.Service {
	return position.NewService(c.Request.Context(), api.GetCurrentUserID(c))
}

// List 按筛选条件分页返回岗位。
func (api PositionController) List(c *gin.Context) {
	var params form.PositionList
	if validator.CheckQueryParams(c, &params) != nil {
		return
	}
	rows, err := api.service(c).List(&params)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, rows)
}

// Detail 返回岗位、任岗人数及角色权限详情，按请求决定是否预览拟绑定的角色。
func (api PositionController) Detail(c *gin.Context) {
	var params form.PositionDetail
	if validator.CheckQueryParams(c, &params) != nil {
		return
	}
	row, err := api.service(c).Detail(&params, middleware.LocaleFromContext(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, row)
}

// Options 按关键词返回绑定岗位时可选的岗位。
func (api PositionController) Options(c *gin.Context) {
	var params form.PositionOptions
	if validator.CheckQueryParams(c, &params) != nil {
		return
	}
	rows, err := api.service(c).Options(params.Keyword)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, rows)
}

// Create 创建岗位并记录审计差异。
func (api PositionController) Create(c *gin.Context) {
	handleAuditWrite(api.Api, c, func() *form.CreatePosition { return &form.CreatePosition{} }, api.service(c).Create)
}

// Update 更新指定岗位并记录变更的字段。
func (api PositionController) Update(c *gin.Context) {
	handleAuditWrite(api.Api, c, func() *form.UpdatePosition { return &form.UpdatePosition{} }, func(p *form.UpdatePosition) (string, error) {
		return api.service(c).Update(p.ID, &p.CreatePosition)
	})
}

// Delete 删除指定岗位并记录审计差异。
func (api PositionController) Delete(c *gin.Context) {
	handleAuditWrite(api.Api, c, form.NewIdForm, func(p *form.ID) (string, error) { return api.service(c).Delete(p.ID) })
}

// BindRole 替换岗位直接绑定的角色并记录权限变更。
func (api PositionController) BindRole(c *gin.Context) {
	handleAuditWrite(api.Api, c, func() *form.PositionBindRole { return &form.PositionBindRole{} }, api.service(c).BindRole)
}

// Positions 返回管理员的直接角色、可见部门内的岗位，以及操作者可修改哪些绑定。
func (api AdminUserController) Positions(c *gin.Context) {
	var params form.UserPositions
	if validator.CheckQueryParams(c, &params) != nil {
		return
	}
	s := admin.NewAdminUserService()
	s.SetCtx(c)
	s.SetAdminUserId(api.GetCurrentUserID(c))
	rows, err := s.Positions(params.UserID)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, rows)
}

// BindPosition 替换指定管理员的岗位绑定并记录审计差异。
func (api AdminUserController) BindPosition(c *gin.Context) {
	s := admin.NewAdminUserService()
	s.SetCtx(c)
	s.SetAdminUserId(api.GetCurrentUserID(c))
	handleAuditWrite(api.Api, c, func() *form.UserBindPosition { return &form.UserBindPosition{} }, s.BindPosition)
}
