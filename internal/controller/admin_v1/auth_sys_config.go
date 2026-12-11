package admin_v1

import (
	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	"github.com/wannanbigpig/gin-layout/internal/service/sys_config"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// SysConfigController 系统参数控制器。
type SysConfigController struct {
	controller.Api // 复用管理接口的响应和身份读取方法。
}

// NewSysConfigController 创建系统配置项管理控制器。
func NewSysConfigController() *SysConfigController {
	return &SysConfigController{}
}

// List 按筛选条件分页查询系统配置项。
func (api SysConfigController) List(c *gin.Context) {
	params := form.NewSysConfigListQuery()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	result, err := sys_config.NewSysConfigService().List(params, middleware.LocaleFromContext(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// Detail 按 ID 返回系统配置项详情。
func (api SysConfigController) Detail(c *gin.Context) {
	params := form.NewIdForm()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	detail, err := sys_config.NewSysConfigService().Detail(params.ID, middleware.LocaleFromContext(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, detail)
}

// Value 按配置键返回对应的系统配置值。
func (api SysConfigController) Value(c *gin.Context) {
	params := form.NewSysConfigKeyQuery()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	value, err := sys_config.NewSysConfigService().PublicValue(params.ConfigKey)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, value)
}

// Create 新增系统配置项。
func (api SysConfigController) Create(c *gin.Context) {
	params := form.NewCreateSysConfigForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	service := sys_config.NewSysConfigService()
	middleware.SetAuditRequestBodyRaw(c, service.MaskedAuditRequestBody(0, &params.SysConfigPayload))
	changeDiff, err := service.CreateWithAuditDiff(params)
	if err != nil {
		api.Err(c, err)
		return
	}
	middleware.SetAuditChangeDiffRaw(c, changeDiff)
	api.Success(c, nil)
}

// Update 更新指定系统配置项。
func (api SysConfigController) Update(c *gin.Context) {
	params := form.NewUpdateSysConfigForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	service := sys_config.NewSysConfigService()
	middleware.SetAuditRequestBodyRaw(c, service.MaskedAuditRequestBody(params.Id, &params.SysConfigPayload))
	changeDiff, err := service.UpdateWithAuditDiff(params)
	if err != nil {
		api.Err(c, err)
		return
	}
	middleware.SetAuditChangeDiffRaw(c, changeDiff)
	api.Success(c, nil)
}

// Delete 删除指定系统配置项。
func (api SysConfigController) Delete(c *gin.Context) {
	handleAuditWrite(api.Api, c, form.NewIdForm, func(p *form.ID) (string, error) {
		return sys_config.NewSysConfigService().DeleteWithAuditDiff(p.ID)
	})
}

// Refresh 刷新系统配置缓存。
func (api SysConfigController) Refresh(c *gin.Context) {
	if err := sys_config.NewSysConfigService().RefreshCache(); err != nil {
		api.Err(c, err)
		return
	}
	diff := auditdiff.Marshal(auditdiff.BuildFieldDiff(nil, map[string]any{
		"action": "refresh_cache",
	}, []auditdiff.FieldRule{
		{Field: "action", Label: "操作"},
	}))
	middleware.SetAuditChangeDiffRaw(c, diff)
	api.Success(c, nil)
}
