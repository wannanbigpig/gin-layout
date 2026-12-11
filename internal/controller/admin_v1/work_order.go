package admin_v1

import (
	"github.com/gin-gonic/gin"
	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/service/workorder"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

type WorkOrderController struct{ controller.Api }

func NewWorkOrderController() *WorkOrderController { return &WorkOrderController{} }

// List 读取本人相关工单。
func (api WorkOrderController) List(c *gin.Context) {
	var p form.WorkOrderList
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	result, err := workorder.NewService().List(c.Request.Context(), requestScopeActor(c), &p, false)
	writeWorkResponse(c, api.Api, result, err)
}

// DepartmentList 读取获授权部门的工单队列。
func (api WorkOrderController) DepartmentList(c *gin.Context) {
	var p form.WorkOrderList
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	result, err := workorder.NewService().List(c.Request.Context(), requestScopeActor(c), &p, true)
	writeWorkResponse(c, api.Api, result, err)
}

// Detail 读取当前身份可访问的工单与历史。
func (api WorkOrderController) Detail(c *gin.Context) {
	var p form.ID
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	result, err := workorder.NewService().Detail(c.Request.Context(), requestScopeActor(c), p.ID)
	writeWorkResponse(c, api.Api, result, err)
}

// Options 获取可申请的部门和流程。
func (api WorkOrderController) Options(c *gin.Context) {
	var params form.WorkOrderOptionsQuery
	if validator.CheckQueryParams(c, &params) != nil {
		return
	}
	svc, ctx, actor := workorder.NewService(), c.Request.Context(), requestScopeActor(c)
	if params.TemplateID != 0 {
		result, err := svc.CheckApplication(ctx, actor, params.TemplateID, params.DeptID)
		writeWorkResponse(c, api.Api, result, err)
		return
	}
	result, err := svc.Options(ctx, actor)
	writeWorkResponse(c, api.Api, result, err)
}

// Candidates 获取本节点合格经办人。
func (api WorkOrderController) Candidates(c *gin.Context) {
	var p form.ID
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	result, err := workorder.NewService().Candidates(c.Request.Context(), requestScopeActor(c), p.ID)
	writeWorkResponse(c, api.Api, result, err)
}

// Submit 发起新工单。
func (api WorkOrderController) Submit(c *gin.Context) {
	var p form.WorkOrderSubmit
	if validator.CheckPostParams(c, &p) != nil {
		return
	}
	result, err := workorder.NewService().Submit(c.Request.Context(), requestScopeActor(c), &p)
	writeWorkResponse(c, api.Api, result, err)
}

// Resubmit 补充资料并开启新一轮审批。
func (api WorkOrderController) Resubmit(c *gin.Context) {
	var p form.WorkOrderResubmit
	if validator.CheckPostParams(c, &p) != nil {
		return
	}
	result, err := workorder.NewService().Resubmit(c.Request.Context(), requestScopeActor(c), &p)
	writeWorkResponse(c, api.Api, result, err)
}

// Act 使用路由声明的动作，服务在事务内重新校验节点与任职资格。
func (api WorkOrderController) Act(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var p form.WorkOrderAction
		if validator.CheckPostParams(c, &p) != nil {
			return
		}
		result, err := workorder.NewService().Act(c.Request.Context(), requestScopeActor(c), action, &p)
		writeWorkResponse(c, api.Api, result, err)
	}
}

// TransferOptions 返回具备申请责任移交资格的人员。
func (api WorkOrderController) TransferOptions(c *gin.Context) {
	var p form.ID
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	result, err := workorder.NewService().TransferOptions(c.Request.Context(), requestScopeActor(c), p.ID)
	writeWorkResponse(c, api.Api, result, err)
}

// Transfer 将工单的申请责任移交给合格人员。
func (api WorkOrderController) Transfer(c *gin.Context) {
	var p form.WorkOrderTransfer
	if validator.CheckPostParams(c, &p) != nil {
		return
	}
	result, err := workorder.NewService().Transfer(c.Request.Context(), requestScopeActor(c), &p)
	writeWorkResponse(c, api.Api, result, err)
}

// Upload 先保存申请人的私有文件，提交工单时再关联本轮申请。
func (api WorkOrderController) Upload(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		validator.ResponseError(c, err)
		return
	}
	result, err := workorder.UploadAttachment(c.Request.Context(), api.GetCurrentUserID(c), file)
	writeWorkResponse(c, api.Api, result, err)
}

// Attachment 仅在当前身份仍有访问权时打开工单中的文件。
func (api WorkOrderController) Attachment(c *gin.Context) {
	var p form.WorkOrderAttachmentQuery
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	stream, file, err := workorder.NewService().Attachment(c.Request.Context(), requestScopeActor(c), p.ID, p.UUID)
	if err != nil {
		api.Err(c, err)
		return
	}
	writePrivateAttachment(c, stream, file)
}

func writeWorkResponse(c *gin.Context, api controller.Api, result any, err error) {
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}
