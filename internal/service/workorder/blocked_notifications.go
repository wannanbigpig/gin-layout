package workorder

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/service/notification"
	"github.com/wannanbigpig/gin-layout/internal/service/workgrant"
)

// notifyBlockedSteps 为当前无合格办理人的进行中节点创建主管提醒，指定节点 ID 时只检查该节点。
// 人员可能已经失去最后一个部门或岗位，撤权时须从活跃节点检查，不能依赖该账号当前的所属部门。
func notifyBlockedSteps(ctx context.Context, tx *gorm.DB, stepID uint) (func(), error) {
	q := tx.Table("work_order_step s").Joins("JOIN work_order o ON o.id=s.order_id AND o.current_step_id=s.id AND o.status=1").
		Where("s.status=1 AND s.assignee_id=0 AND NOT EXISTS (?)", workgrant.CurrentReachableCandidates(tx))
	if stepID != 0 {
		q = q.Where("s.id=?", stepID)
	}
	var steps []model.WorkOrderStep
	if err := q.Select("s.id,s.order_id,s.dept_id").Find(&steps).Error; err != nil {
		return nil, err
	}
	var created []*model.SysMessage
	svc := notification.NewServiceWithDeps(notification.ServiceDeps{DB: tx})
	for _, step := range steps {
		var recipients []uint
		batch := fmt.Sprintf("work-order:blocked:%d", step.ID)
		// 权限重算可能重复检查同一节点；用节点和收件人幂等，也可在新的主管任职后补发。
		existing := tx.Table("sys_messages sent").Select("1").Where("sent.batch_id=? AND sent.user_id=wo_user.id", batch)
		err := workgrant.QueueDispatchers(tx).Where("wo_member.dept_id=? AND NOT EXISTS (?)", step.DeptID, existing).Pluck("wo_user.id", &recipients).Error
		if err != nil {
			return nil, err
		}
		for _, uid := range recipients {
			message, fresh, err := svc.Persist(ctx, notification.CreateMessageInput{UserID: uid, Category: model.MessageCategorySystem, Topic: model.MessageTopicWorkOrder,
				BatchID: batch, Title: "工单节点暂无合格办理人", Content: fmt.Sprintf("工单 #%d", step.OrderID), ActionURL: fmt.Sprintf("/work/orders?id=%d", step.OrderID), ActionLabel: "查看工单"})
			if err != nil {
				return nil, err
			}
			if fresh {
				created = append(created, message)
			}
		}
	}
	return dispatchWorkMessages(ctx, created), nil
}
