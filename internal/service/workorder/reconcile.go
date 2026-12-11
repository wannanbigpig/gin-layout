package workorder

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/workgrant"
)

// ReconcileAssignmentsInTx 在权限变更事务持有写锁时收回失效经办权。空人员集合表示检查全部进行中的指派。
func ReconcileAssignmentsInTx(ctx context.Context, tx *gorm.DB, uids []uint) error {
	q := tx.Model(&model.WorkOrderStep{}).Where("status=1 AND (assignee_id<>0 OR target_type=3)")
	if uids != nil {
		if len(uids) == 0 {
			return nil
		}
		q = q.Where("(assignee_id IN ? OR (target_type=3 AND target_id IN ?))", uids, uids)
	}
	var steps []model.WorkOrderStep
	if err := q.Order("order_id").Find(&steps).Error; err != nil {
		return err
	}
	for _, old := range steps {
		var o model.WorkOrder
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&o, old.OrderID).Error; err != nil {
			return err
		}
		if o.Status != 1 || o.CurrentStepID != old.ID {
			continue
		}
		people, err := workgrant.StepCandidates(tx, stepNode(old.DeptID, old.TargetType, old.TargetID, old.BackupPositionID, old.Name), o.DeptID, o.ApplicantID, old.AssigneeID, o.ResponsibleID)
		if err != nil {
			return err
		}
		step := old
		if optionContains(people, step.AssigneeID) {
			continue
		}
		action, reason := "release", "经办资格已变更，工单退回当前节点"
		if step.TargetType == 3 && optionContains(people, step.TargetID) {
			step.AssigneeID = step.TargetID
			action = "assign"
			reason = "指定人员已恢复办理资格"
		} else {
			step.AssigneeID = 0
		}
		if step.AssigneeID == old.AssigneeID {
			continue
		}
		if err := tx.Model(&step).Update("assignee_id", step.AssigneeID).Error; err != nil {
			return err
		}
		if err := tx.Model(&o).Update("version", o.Version+1).Error; err != nil {
			return err
		}
		who := step.AssigneeID
		if action == "release" {
			who = old.AssigneeID
		}
		event := model.WorkOrderEvent{OrderID: o.ID, StepID: old.ID, Round: o.Round, Action: action, ActorName: "系统", AssigneeID: who, Reason: reason}
		if err := tx.Create(&event).Error; err != nil {
			return err
		}
		// 待办与撤权同时提交。实时通知须等到最外层权限事务成功提交。
		after, err := syncWorkItems(ctx, tx, &o, &old, &step, action, 0, 0)
		if err != nil {
			return err
		}
		if after != nil {
			access.AfterPermissionCommit(ctx, after)
		}
	}
	after, err := notifyBlockedSteps(ctx, tx, 0)
	if err != nil {
		return err
	}
	access.AfterPermissionCommit(ctx, after)
	return nil
}
