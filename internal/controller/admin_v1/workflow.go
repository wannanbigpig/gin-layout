package admin_v1

import (
	"github.com/gin-gonic/gin"
	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/service/workflow"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

type WorkflowController struct{ controller.Api }

func NewWorkflowController() *WorkflowController { return &WorkflowController{} }

// List 分页读取流程配置。
func (api WorkflowController) List(c *gin.Context) {
	var p form.WorkflowList
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	result, err := workflow.NewService().List(c.Request.Context(), &p)
	writeWorkResponse(c, api.Api, result, err)
}

// Detail 查看流程草稿和发布状态。
func (api WorkflowController) Detail(c *gin.Context) {
	var p form.ID
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	result, err := workflow.NewService().Detail(c.Request.Context(), p.ID)
	writeWorkResponse(c, api.Api, result, err)
}

// Options 读取可用于流程配置的组织选项。
func (api WorkflowController) Options(c *gin.Context) {
	var p form.WorkflowOptionsQuery
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	result, err := workflow.NewService().Options(c.Request.Context(), p.DeptID)
	writeWorkResponse(c, api.Api, result, err)
}

// Preview 模拟指定发起部门的审批路径。
func (api WorkflowController) Preview(c *gin.Context) {
	var p form.WorkflowPreviewQuery
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	result, err := workflow.NewService().Preview(c.Request.Context(), p.ID, p.DeptID)
	writeWorkResponse(c, api.Api, result, err)
}

// Versions 查询已发布版本。
func (api WorkflowController) Versions(c *gin.Context) {
	var p form.ID
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	result, err := workflow.NewService().Versions(c.Request.Context(), p.ID)
	writeWorkResponse(c, api.Api, result, err)
}

// Save 保存流程草稿。
func (api WorkflowController) Save(c *gin.Context) {
	var p form.WorkflowSave
	if validator.CheckPostParams(c, &p) != nil {
		return
	}
	result, err := workflow.NewService().Save(c.Request.Context(), requestScopeActor(c), &p)
	writeWorkResponse(c, api.Api, result, err)
}

// Publish 发布新版本并启用流程。
func (api WorkflowController) Publish(c *gin.Context) {
	var p form.WorkflowAction
	if validator.CheckPostParams(c, &p) != nil {
		return
	}
	result, err := workflow.NewService().Publish(c.Request.Context(), requestScopeActor(c), &p)
	writeWorkResponse(c, api.Api, result, err)
}

// Disable 停用新申请入口。
func (api WorkflowController) Disable(c *gin.Context) {
	var p form.WorkflowAction
	if validator.CheckPostParams(c, &p) != nil {
		return
	}
	result, err := workflow.NewService().Disable(c.Request.Context(), requestScopeActor(c), &p)
	writeWorkResponse(c, api.Api, result, err)
}

// Delete 软删除无在途工单的自建流程。
func (api WorkflowController) Delete(c *gin.Context) {
	var p form.WorkflowAction
	if validator.CheckPostParams(c, &p) != nil {
		return
	}
	err := workflow.NewService().Delete(c.Request.Context(), requestScopeActor(c), &p)
	writeWorkResponse(c, api.Api, nil, err)
}
