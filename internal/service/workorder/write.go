package workorder

import (
	"context"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/workflow"
	"github.com/wannanbigpig/gin-layout/internal/service/workgrant"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// operation 保存本次操作对应的申请表或节点动作。
type operation struct {
	id         uint                  // 工单 ID，新建为 0
	version    uint                  // 客户端读取的工单版本
	action     string                // 实际 HTTP 动作
	templateID uint                  // 初次申请的模板
	deptID     uint                  // 初次申请的发起部门
	fields     *form.WorkOrderFields // 本轮完整申请快照
	assigneeID uint                  // 转派或申请责任移交目标
	reason     string                // 办理意见
}

// Submit 固定启用模板的发布版本并开启第一轮申请。
func (s *Service) Submit(ctx context.Context, actor access.DataScopeInput, p *form.WorkOrderSubmit) (*resources.WorkOrderMutation, error) {
	return change(ctx, actor, operation{action: "submit", templateID: p.TemplateID, deptID: p.DeptID, fields: &p.WorkOrderFields})
}

// Resubmit 沿用原流程版本，从第一步重新审核修改后的申请。
func (s *Service) Resubmit(ctx context.Context, actor access.DataScopeInput, p *form.WorkOrderResubmit) (*resources.WorkOrderMutation, error) {
	return change(ctx, actor, operation{action: "resubmit", id: p.ID, version: p.Version, fields: &p.WorkOrderFields})
}

// Act 提交认领、指派或当前步骤的办理决定。
func (s *Service) Act(ctx context.Context, actor access.DataScopeInput, action string, p *form.WorkOrderAction) (*resources.WorkOrderMutation, error) {
	if !slices.Contains([]string{"claim", "assign", "approve", "reject", "return"}, action) {
		return nil, invalid("未知的工单动作")
	}
	reason := strings.TrimSpace(p.Reason)
	if reason == "" && (action == "assign" || action == "reject" || action == "return") {
		return nil, invalid("请填写办理意见")
	}
	return change(ctx, actor, operation{id: p.ID, version: p.Version, action: action, assigneeID: p.AssigneeID, reason: reason})
}

// change 将权限版本、工单版本、节点办理、待办、通知与事件置于同一事务。
func change(ctx context.Context, actor access.DataScopeInput, op operation) (*resources.WorkOrderMutation, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	var order model.WorkOrder
	var after, blockedAfter func()
	err = access.RunInTransaction(db.WithContext(ctx), func(tx *gorm.DB) error {
		// 与任岗变更的写锁互斥，禁止入场时的旧授权在撤岗提交后仍写入工单。
		if err := access.VerifyOperationForWrite(ctx, tx); err != nil {
			return err
		}
		var old *model.WorkOrderStep
		if op.id != 0 {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, op.id).Error; err != nil {
				return missing(err)
			}
			if err := verifyAction(tx, &order, actor, op.action); err != nil {
				return err
			}
			if order.Version != op.version {
				return invalid("工单已更新，请刷新后重试")
			}
			if order.Status == 1 {
				old = &model.WorkOrderStep{}
				if err := tx.First(old, order.CurrentStepID).Error; err != nil {
					return err
				}
			}
		}
		var next *model.WorkOrderStep
		var eventStep uint
		var involved uint
		var previousResponsible uint
		if op.fields != nil {
			var err error
			next, err = submitRound(tx, &order, actor, op)
			if err != nil {
				return err
			}
			eventStep = next.ID
			involved = next.AssigneeID
		} else if op.action == "transfer" {
			previousResponsible = order.ApplicantResponsibility()
			if err := transferResponsibility(tx, &order, old, op.assigneeID); err != nil {
				return err
			}
			next = old
			eventStep, involved = order.CurrentStepID, op.assigneeID
		} else {
			if old == nil {
				return invalid("当前工单无法办理")
			}
			step := *old
			next, err = advance(tx, &order, &step, op, actor.UID)
			if err != nil {
				return err
			}
			eventStep = step.ID
			involved = step.AssigneeID
		}
		order.Version++
		if err := tx.Save(&order).Error; err != nil {
			return err
		}
		event := model.WorkOrderEvent{OrderID: order.ID, StepID: eventStep, Round: order.Round, Action: op.action, ActorID: actor.UID, AssigneeID: involved, Reason: op.reason}
		if err := tx.Model(&model.AdminUser{}).Where("id=?", actor.UID).Pluck("nickname", &event.ActorName).Error; err != nil {
			return err
		}
		if op.fields != nil {
			event.Title = order.Title
			event.FormData = order.FormData
		}
		if err := tx.Create(&event).Error; err != nil {
			return err
		}
		if op.fields != nil {
			if err := bindAttachments(tx, actor.UID, &order, event.ID, op.fields.AttachmentUUIDs); err != nil {
				return err
			}
		}
		var err error
		if next != nil && next.AssigneeID == 0 && (old == nil || old.ID != next.ID) {
			blockedAfter, err = notifyBlockedSteps(ctx, tx, next.ID)
			if err != nil {
				return err
			}
		}
		after, err = syncWorkItems(ctx, tx, &order, old, next, op.action, actor.UID, previousResponsible)
		return err
	})
	if err != nil {
		return nil, err
	}
	if blockedAfter != nil {
		blockedAfter()
	}
	if after != nil {
		after()
	}
	return &resources.WorkOrderMutation{ID: order.ID, Version: order.Version}, nil
}

// verifyAction 校验与当前节点相匹配的经办人、部门、岗位和动作授权。
func verifyAction(tx *gorm.DB, o *model.WorkOrder, actor access.DataScopeInput, action string) error {
	var row itemRow
	if err := joined(tx).Where("o.id=?", o.ID).Select(rowColumns).Take(&row).Error; err != nil {
		return missing(err)
	}
	if action == "transfer" && actor.IsSuperAdmin && actor.UID != global.SuperAdminId {
		var count int64
		if err := tx.Model(&model.AdminUser{}).Where("id = ? AND status = ? AND is_super_admin = ?", actor.UID, global.Yes, global.Yes).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return denial()
		}
	}
	if err := newCapabilities(tx, actor).apply(&row); err != nil {
		return err
	}
	if !slices.Contains(row.AllowedActions, action) {
		return denial()
	}
	return nil
}

// submitRound 校验申请资格和整条审批链，避免提交一张已知无人能处理的申请。
func submitRound(tx *gorm.DB, o *model.WorkOrder, actor access.DataScopeInput, op operation) (*model.WorkOrderStep, error) {
	var v *model.WorkflowVersion
	var err error
	if op.action == "submit" {
		o.ApplicantID = actor.UID
		o.ResponsibleID = actor.UID
		o.DeptID = op.deptID
		o.TemplateID = op.templateID
		v, err = loadApplicantWorkflow(tx, actor.UID, op.templateID, op.deptID)
		if err != nil {
			return nil, err
		}
		o.TemplateVersionID = v.ID
	} else {
		v, err = workflow.LoadVersion(tx, o.TemplateVersionID)
		if err != nil {
			return nil, err
		}
	}
	fields := op.fields
	o.Title = strings.TrimSpace(fields.Title)
	if o.Title == "" {
		return nil, invalid("请填写工单标题")
	}
	if err := workflow.ValidateForm(v.Definition, fields.FormData); err != nil {
		return nil, err
	}
	if err := verifyApplicationNodes(tx, v.Definition.Nodes, o.DeptID, o.ApplicantID, o.ResponsibleID); err != nil {
		return nil, err
	}
	o.FormData = fields.FormData
	if o.FormData == nil {
		o.FormData = map[string]any{}
	}
	o.Round++
	o.Status = 1
	if o.ID == 0 {
		if err := tx.Create(o).Error; err != nil {
			return nil, err
		}
	}
	return enter(tx, o, v.Definition.Nodes[0], 1, 1)
}

// enter 创建当前节点实例，指定人员仍具备资格时自动指派。
func enter(tx *gorm.DB, o *model.WorkOrder, n model.WorkflowNode, number, visit uint) (*model.WorkOrderStep, error) {
	s := &model.WorkOrderStep{OrderID: o.ID, Round: o.Round, StepNo: visit, Name: n.Name, DeptID: n.DeptID, Status: 1, TargetType: 1}
	if n.DeptMode == "applicant" {
		s.DeptID = o.DeptID
	}
	switch n.AssigneeMode {
	case "position":
		s.TargetType = 2
		s.TargetID = n.PositionID
	case "person":
		s.TargetType = 3
		s.TargetID = n.UserID
		s.BackupPositionID = n.BackupPositionID
		people, err := workgrant.NodeCandidates(tx, n, o.DeptID, o.ApplicantID, o.ResponsibleID)
		if err != nil {
			return nil, err
		}
		if optionContains(people, n.UserID) {
			s.AssigneeID = n.UserID
		}
	}
	if err := tx.Create(s).Error; err != nil {
		return nil, err
	}
	o.CurrentStepID = s.ID
	// 同一申请轮次可反复到达同一节点。实例序号递增以保留历史，工单指向流程中的实际节点。
	o.StepNo = number
	return s, nil
}

// advance 变更一个已锁工单的节点。当前步骤的决定以其 ID 留痕，即便下一步已激活。
func advance(tx *gorm.DB, o *model.WorkOrder, s *model.WorkOrderStep, op operation, uid uint) (*model.WorkOrderStep, error) {
	switch op.action {
	case "claim":
		s.AssigneeID = uid
	case "assign":
		candidates, err := workgrant.StepCandidates(tx, stepNode(s.DeptID, s.TargetType, s.TargetID, s.BackupPositionID, s.Name), o.DeptID, o.ApplicantID, s.AssigneeID, o.ResponsibleID)
		if err != nil {
			return nil, err
		}
		if !optionContains(candidates, op.assigneeID) {
			return nil, invalid("目标人员当前不符合节点办理条件")
		}
		if s.AssigneeID == op.assigneeID {
			return nil, invalid("目标人员已是当前经办人")
		}
		s.AssigneeID = op.assigneeID
	case "approve":
		s.Status = 2
		s.AssigneeID = uid
	case "reject":
		s.Status = 3
		s.AssigneeID = uid
	case "return":
		s.Status = 4
		o.Status = 2
		s.AssigneeID = uid
	}
	if err := tx.Save(s).Error; err != nil {
		return nil, err
	}
	if s.Status == 1 {
		return s, nil
	}
	if op.action == "return" {
		return nil, nil
	}
	v, err := workflow.LoadVersion(tx, o.TemplateVersionID)
	if err != nil {
		return nil, err
	}
	d := v.Definition
	next := o.StepNo + 1
	if op.action == "reject" {
		target, linked := workflow.RejectTarget(d, o.StepNo)
		if !linked {
			o.Status = 4
			return nil, nil
		}
		if target == 0 {
			o.Status = 2
			return nil, nil
		}
		next = target
	} else if next > uint(len(d.Nodes)) {
		o.Status = 3
		return nil, nil
	}
	return enter(tx, o, d.Nodes[next-1], next, s.StepNo+1)
}
