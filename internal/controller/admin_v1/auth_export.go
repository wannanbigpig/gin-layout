package admin_v1

import (
	"context"
	"encoding/json"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/taskcenter"
)

// asyncExportRequest 描述一次异步导出任务的差异化输入。
// taskCode 同时用作任务中心 TaskCode 与队列任务类型；payload 为该导出场景的业务过滤参数
// （无需预置 trigger_user_id，由编排逻辑统一注入）。
type asyncExportRequest struct {
	taskCode  string                              // 用于创建任务执行记录的导出任务编码
	queueName string                              // 导出消息投递到的逻辑队列
	payload   map[string]any                      // 传给导出任务的参数，包含发起人和筛选条件
	hasRows   func(context.Context) (bool, error) // 按本次筛选检查是否有数据，空结果直接结束请求
}

// submitAsyncExport 先检查可导出数据，再通过任务中心登记运行和导出记录。
func submitAsyncExport(api controller.Api, c *gin.Context, req asyncExportRequest) {
	if req.hasRows == nil {
		api.FailCode(c, e.ServerErr)
		return
	}
	hasRows, err := req.hasRows(c.Request.Context())
	if err != nil {
		api.Err(c, err)
		return
	}
	if !hasRows {
		api.FailCode(c, e.NoExportData)
		return
	}

	uid := api.GetCurrentUserID(c)
	account := ""
	if user := api.GetCurrentAdminUserSnapshot(c); user != nil {
		account = user.Username
	}

	if req.payload == nil {
		req.payload = map[string]any{}
	}
	req.payload["trigger_user_id"] = uid

	rawPayload, err := json.Marshal(req.payload)
	if err != nil {
		api.Err(c, err)
		return
	}
	exportRecord, err := taskcenter.NewTaskCenterService().SubmitExport(c.Request.Context(), taskcenter.RunStart{
		TaskCode: req.taskCode, Queue: req.queueName, Payload: rawPayload, TriggerUserID: uid, TriggerAccount: account,
	})
	if err != nil {
		api.Err(c, err)
		return
	}

	api.Success(c, map[string]any{
		"public_id": exportRecord.PublicID,
		"status":    exportRecord.Status,
	})
}
