package admin_v1

import (
	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/service/dashboard"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// DashboardController 处理工作台个人数据和运营指标查询。
type DashboardController struct {
	controller.Api // 复用管理接口的响应和身份读取方法。
}

// personalDashboardService 提供当前管理员的个人工作台数据。
type personalDashboardService interface {
	// SetAdminUserId 指定个人工作台数据所属的管理员。
	SetAdminUserId(uint)
	// Personal 返回该管理员的个人工作台数据。
	Personal() (*dashboard.Personal, error)
}

// newPersonalDashboardService 为当前管理员的个人工作台创建概览查询服务。
var newPersonalDashboardService = func() personalDashboardService {
	return dashboard.NewOverviewService()
}

// NewDashboardController 创建工作台概览、统计和监控接口的控制器。
func NewDashboardController() *DashboardController {
	return &DashboardController{}
}

// Personal 返回当前登录用户自己的登录摘要与最近操作。
func (api DashboardController) Personal(c *gin.Context) {
	service := newPersonalDashboardService()
	service.SetAdminUserId(api.GetCurrentUserID(c))

	personal, err := service.Personal()
	if err != nil {
		api.Err(c, err)
		return
	}

	api.Success(c, personal)
}

// Overview 返回管理工作台的全局运营概览。
func (api DashboardController) Overview(c *gin.Context) {
	service := dashboard.NewOverviewService()
	service.SetAdminUserId(api.GetCurrentUserID(c))

	overview, err := service.Overview()
	if err != nil {
		api.Err(c, err)
		return
	}

	api.Success(c, overview)
}

// Statistics 按请求的统计区间返回工作台运营指标。
func (api DashboardController) Statistics(c *gin.Context) {
	params := form.NewDashboardStatisticsQuery()
	if err := validator.CheckQueryParams(c, params); err != nil {
		return
	}
	service := dashboard.NewOverviewService()
	service.SetAdminUserId(api.GetCurrentUserID(c))

	statistics, err := service.StatisticsRange(params.StartDate, params.EndDate)
	if err != nil {
		api.Err(c, err)
		return
	}

	api.Success(c, statistics)
}

// Monitor 返回工作台系统监控数据。
func (api DashboardController) Monitor(c *gin.Context) {
	service := dashboard.NewMonitorService()

	snapshot, err := service.GetSnapshot()
	if err != nil {
		api.Err(c, err)
		return
	}

	api.Success(c, snapshot)
}
