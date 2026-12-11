package admin_v1

import (
	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// SMSConfigController 处理短信配置以及测试发送请求。
type SMSConfigController struct {
	controller.Api // 复用管理接口的响应和身份读取方法。
}

// NewSMSConfigController 创建短信配置与测试发送控制器。
func NewSMSConfigController() *SMSConfigController { return &SMSConfigController{} }

// Config 读取短信配置并遮盖敏感凭证。
func (api SMSConfigController) Config(c *gin.Context) {
	settings, err := service.NewSMSConfigService().Get(true)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, settings)
}

// Save 保存短信通道、模板和策略，并记录配置变更。
func (api SMSConfigController) Save(c *gin.Context) {
	params := form.NewSMSConfigPayload()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	diff, err := service.NewSMSConfigService().Save(params.ToConfig())
	if err != nil {
		api.Err(c, err)
		return
	}
	middleware.SetAuditChangeDiffRaw(c, diff)
	api.Success(c, nil)
}

// Test 使用指定的测试参数发送短信。
func (api SMSConfigController) Test(c *gin.Context) {
	params := form.NewSMSTestPayload()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	if err := service.NewSMSConfigService().Test(
		c.Request.Context(), c.GetUint(global.ContextKeyUID), params.CountryCode, params.PhoneNumber, params.Config.ToConfig(),
	); err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, nil)
}
