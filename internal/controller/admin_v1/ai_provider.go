package admin_v1

import (
	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	"github.com/wannanbigpig/gin-layout/internal/service/aiprovider"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// AIProviderController 处理 AI 供应商的配置和默认项管理。
type AIProviderController struct {
	controller.Api // 通用后台响应
}

// NewAIProviderController 创建供应商控制器。
func NewAIProviderController() *AIProviderController { return &AIProviderController{} }

// List 返回当前页配置和凭据存在标记。
func (api AIProviderController) List(c *gin.Context) {
	var p form.Paginate
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	result, err := aiprovider.List(c.Request.Context(), &p)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// Create 创建供应商后返回 ID。
func (api AIProviderController) Create(c *gin.Context) {
	middleware.SetAuditRequestBodyRaw(c, `{"api_key":"[redacted]"}`)
	var p form.AIProviderFields
	if validator.CheckPostParams(c, &p) != nil {
		return
	}
	id, err := aiprovider.Create(c.Request.Context(), &p)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, gin.H{"id": id})
}

// Update 保存设置，未提交新密钥时沿用现有凭据。
func (api AIProviderController) Update(c *gin.Context) {
	middleware.SetAuditRequestBodyRaw(c, `{"api_key":"[redacted]"}`)
	var p form.AIProviderUpdate
	if validator.CheckPostParams(c, &p) != nil {
		return
	}
	if err := aiprovider.Update(c.Request.Context(), &p); err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, gin.H{"id": p.ID})
}

// Delete 移除供应商。
func (api AIProviderController) Delete(c *gin.Context) {
	var p form.ID
	if validator.CheckPostParams(c, &p) != nil {
		return
	}
	if err := aiprovider.Delete(c.Request.Context(), p.ID); err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, nil)
}

// SetDefault 设置启用的供应商为系统默认项。
func (api AIProviderController) SetDefault(c *gin.Context) {
	var p form.ID
	if validator.CheckPostParams(c, &p) != nil {
		return
	}
	if err := aiprovider.SetDefault(c.Request.Context(), p.ID); err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, nil)
}
