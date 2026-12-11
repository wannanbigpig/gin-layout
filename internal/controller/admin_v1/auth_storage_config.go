package admin_v1

import (
	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/sys_config"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
	"go.uber.org/zap"
)

// StorageConfigController 处理存储驱动配置、凭据读取及连通性测试请求。
type StorageConfigController struct {
	controller.Api // 复用管理接口的响应和身份读取方法。
}

// NewStorageConfigController 创建文件存储配置控制器。
func NewStorageConfigController() *StorageConfigController {
	return &StorageConfigController{}
}

// Config 读取文件存储配置并遮盖敏感字段。
func (api StorageConfigController) Config(c *gin.Context) {
	settings, err := service.NewStorageConfigService().Get(true)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, settings)
}

// Save 保存文件存储配置，刷新配置缓存并记录审计差异。
func (api StorageConfigController) Save(c *gin.Context) {
	params := form.NewStorageConfigPayload()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	diff, err := service.NewStorageConfigService().SaveWithAuditDiff(service.StorageSettings{
		ActiveDriver: params.ActiveDriver,
		Config:       params.Config,
	})
	if err != nil {
		api.Err(c, err)
		return
	}
	middleware.SetAuditChangeDiffRaw(c, diff)
	if err := sys_config.NewSysConfigService().RefreshCache(); err != nil {
		log.Logger.Warn("存储配置已保存，运行时缓存刷新失败", zap.Error(err))
	}
	api.Success(c, nil)
}

// Test 验证提交的存储驱动配置是否可用。
func (api StorageConfigController) Test(c *gin.Context) {
	params := form.NewStorageConfigPayload()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	if err := service.NewStorageConfigService().Test(c.Request.Context(), service.StorageSettings{
		ActiveDriver: params.ActiveDriver,
		Config:       params.Config,
	}); err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, nil)
}

// Secret 返回指定存储驱动的单个敏感配置字段。
func (api StorageConfigController) Secret(c *gin.Context) {
	query := form.NewStorageSecretQuery()
	if err := validator.CheckQueryParams(c, &query); err != nil {
		return
	}

	value, err := service.NewStorageConfigService().GetSensitiveValue(query.Driver, query.Field)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, map[string]string{
		"value": value,
	})
}
