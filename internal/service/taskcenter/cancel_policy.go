package taskcenter

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	baseservice "github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
	"github.com/wannanbigpig/gin-layout/internal/taskoutbox"
)

// cancelPolicy 取得任务声明的取消策略，内置导出沿用原有的提交资格校验。
func cancelPolicy(code string) taskkit.CancelPolicy {
	if IsExportTaskCode(code) {
		return taskkit.CancelPolicy{Mode: taskkit.RevokeOnAccept, OnRequestTx: cancelExport}
	}
	spec, _ := taskkit.Async(code)
	return spec.Cancel
}

// cancelRestriction 返回当前入口无法申请取消的原因，历史非受管任务保留原入口。
func cancelRestriction(run *model.TaskRun, businessEntry bool) string {
	if !taskkit.Managed(run.SourceID) || IsExportTaskCode(run.TaskCode) {
		return ""
	}
	spec, ok := taskkit.Async(run.TaskCode)
	if !ok {
		return "任务未注册，无法取消"
	}
	if spec.Cancel.BusinessOnly && !businessEntry {
		return "请从对应业务页面取消任务"
	}
	return ""
}

// cancelExport 在取消事务中撤销导出提交资格，文件已经提交时拒绝取消。
func cancelExport(ctx context.Context, tx *gorm.DB, request taskkit.CancelRequest) error {
	export := baseservice.NewExportCenterServiceWithDeps(baseservice.ExportCenterServiceDeps{DB: tx})
	err := export.MarkCanceledIfExists(ctx, request.RunID, request.Reason)
	if errors.Is(err, baseservice.ErrExportRecordFinalized) {
		return ErrTaskRunStatusChanged
	}
	return err
}

// cancelSnapshot 固定首次申请的策略与入口，Worker 收尾时无需依赖该进程当前的注册版本。
type cancelSnapshot struct {
	Mode            string   `json:"mode"`                     // 空值=协作取消，revoke=申请时撤销提交资格
	Status          uint8    `json:"status"`                   // 申请前状态，1=待执行，2=运行中，6=等待重试
	BusinessEntry   bool     `json:"business_entry,omitempty"` // 是否由已鉴权的业务入口申请
	SubscriberNames []string `json:"subscribers,omitempty"`    // 申请时声明的结果订阅
}

// request 从已锁定的执行记录和首次申请人信息构造业务请求。
func (s *cancelSnapshot) request(run *model.TaskRun, actor RunFinish) taskkit.CancelRequest {
	return taskkit.CancelRequest{
		RunID: run.ID, TaskCode: run.TaskCode, SourceID: run.SourceID, Queue: run.Queue, Attempt: run.Attempt,
		Status: s.Status, BusinessEntry: s.BusinessEntry,
		CanceledBy: actor.CanceledBy, CanceledByAccount: actor.CanceledByAccount, Reason: actor.CancelReason,
	}
}

// acceptCancellation 仅在已取得运行行锁且确认首次申请后执行，任一步失败均由外层事务回滚。
func acceptCancellation(ctx context.Context, tx *gorm.DB, run *model.TaskRun, actor RunFinish, businessEntry bool) (*cancelSnapshot, error) {
	managed := taskkit.Managed(run.SourceID)
	if !managed && !IsExportTaskCode(run.TaskCode) {
		return nil, nil
	}
	policy := cancelPolicy(run.TaskCode)
	snapshot := &cancelSnapshot{Mode: policy.Mode, Status: run.Status, BusinessEntry: businessEntry, SubscriberNames: policy.SubscriberNames()}
	if policy.OnRequestTx != nil {
		if err := policy.OnRequestTx(ctx, tx, snapshot.request(run, actor)); err != nil {
			return nil, err
		}
	}
	if managed {
		if err := taskoutbox.StopPublish(tx, run.ID); err != nil {
			return nil, err
		}
	}
	return snapshot, nil
}
