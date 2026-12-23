package workorder

import (
	"context"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/workflow"
	"github.com/wannanbigpig/gin-layout/internal/service/workgrant"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// Transfer 移交仍未办结的申请责任，保留原始申请身份、流程版本及已完成的节点。
func (s *Service) Transfer(ctx context.Context, actor access.DataScopeInput, p *form.WorkOrderTransfer) (*resources.WorkOrderMutation, error) {
	reason := strings.TrimSpace(p.Reason)
	if reason == "" {
		return nil, invalid("请填写移交原因")
	}
	return change(ctx, actor, operation{id: p.ID, version: p.Version, action: "transfer", assigneeID: p.ResponsibleID, reason: reason})
}

// TransferOptions 返回发起部门内具备接手资格且不会阻断剩余流程的成员。
func (s *Service) TransferOptions(ctx context.Context, actor access.DataScopeInput, id uint) (*resources.WorkOrderCandidates, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	out := &resources.WorkOrderCandidates{Users: []resources.WorkOrderOption{}}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q := tx.Table("work_order o").Where("o.id = ? AND o.status IN (1,2)", id)
		if !actor.IsSuperAdmin {
			q = q.Where("EXISTS (?)", transferSupervisor(tx, actor.UID))
		}
		var order model.WorkOrder
		if err := q.Take(&order).Error; err != nil {
			return missing(err)
		}
		var step *model.WorkOrderStep
		if order.Status == 1 {
			step = new(model.WorkOrderStep)
			if err := tx.First(step, order.CurrentStepID).Error; err != nil {
				return err
			}
		}
		out.Users, err = transferTargets(tx, &order, step, 0)
		return err
	})
	return out, err
}

// transferSupervisor 判断操作者是否可在外层工单的发起部门执行移交。
func transferSupervisor(db *gorm.DB, uid uint) *gorm.DB {
	return workgrant.Members(db, "transfer").Select("1").Where("wo_member.dept_id = o.dept_id AND wo_user.id = ?", uid)
}

// transferResponsibility 在事务持有工单和权限版本锁时复核目标的接手资格。
func transferResponsibility(tx *gorm.DB, order *model.WorkOrder, current *model.WorkOrderStep, id uint) error {
	targets, err := transferTargets(tx, order, current, id)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return invalid("该人员无法接手申请，请选择具备原部门补充权限且能保持剩余流程可办理的人员")
	}
	order.ResponsibleID = id
	return nil
}

// transferNode 保存不随接手人变化的候选名单，并保留当前经办人连续办理。
type transferNode struct {
	deptID    uint                        // 实际处理部门
	primary   uint                        // 配置的指定人员
	incumbent uint                        // 已关联的当前经办人，未来节点为 0
	pool      []resources.WorkOrderOption // 尚未排除申请人与接手人的候选
}

// transferTargets 枚举本部门具备详情和重提权限的成员，并排除导致当前或未来节点无法继续的目标。
func transferTargets(tx *gorm.DB, order *model.WorkOrder, current *model.WorkOrderStep, targetID uint) ([]resources.WorkOrderOption, error) {
	detail := workgrant.Members(tx, "detail").Select("wo_user.id").Where("wo_member.dept_id = ?", order.DeptID)
	query := workgrant.Members(tx, "resubmit").Where("wo_member.dept_id = ? AND wo_user.id <> ? AND wo_user.id IN (?)", order.DeptID, order.ApplicantResponsibility(), detail)
	if current != nil && current.AssigneeID != 0 {
		query = query.Where("wo_user.id <> ?", current.AssigneeID)
	}
	if targetID != 0 {
		query = query.Where("wo_user.id = ?", targetID)
	}
	var users []resources.WorkOrderOption
	if err := query.Select("wo_user.id, wo_user.nickname AS name").Order("wo_user.id").Scan(&users).Error; err != nil {
		return nil, err
	}
	out := make([]resources.WorkOrderOption, 0, len(users))
	if len(users) == 0 {
		return out, nil
	}
	nodes, err := transferNodes(tx, order, current)
	if err != nil {
		return nil, err
	}
	for _, user := range users {
		allowed := true
		for _, node := range nodes {
			people := workgrant.ResolveCandidates(node.pool, node.primary, order.ApplicantID, node.incumbent, user.ID)
			if len(people) == 0 {
				allowed = false
				break
			}
			automatic := node.incumbent
			if !optionContains(people, automatic) {
				automatic = node.primary
			}
			allowed, err = workgrant.PoolReachable(tx, node.deptID, people, automatic)
			if err != nil {
				return nil, err
			}
			if !allowed {
				break
			}
		}
		if allowed {
			out = append(out, user)
		}
	}
	return out, nil
}

// transferNodes 为退回后重提检查整条流程，流转中检查当前和仍可到达的节点。
func transferNodes(tx *gorm.DB, order *model.WorkOrder, current *model.WorkOrderStep) ([]transferNode, error) {
	version, err := workflow.LoadVersion(tx, order.TemplateVersionID)
	if err != nil {
		return nil, err
	}
	nodes := slices.Clone(version.Definition.Nodes)
	if len(nodes) == 0 {
		return nil, invalid("流程尚未配置办理步骤")
	}
	if current != nil {
		if order.StepNo == 0 || order.StepNo > uint(len(nodes)) {
			return nil, invalid("当前办理步骤无效")
		}
		// 从末尾反向扩展，包含驳回后可重新到达的节点；退回申请后重提从首节点开始。
		first := order.StepNo
		for i := uint(len(nodes)); i >= first; i-- {
			if target, linked := workflow.RejectTarget(version.Definition, i); linked {
				first = min(first, max(target, 1))
			}
		}
		nodes = append(nodes[order.StepNo-1:], nodes[first-1:order.StepNo-1]...)
		nodes[0] = stepNode(current.DeptID, current.TargetType, current.TargetID, current.BackupPositionID, current.Name)
	}
	out := make([]transferNode, 0, len(nodes))
	for i, node := range nodes {
		deptID := node.DeptID
		if node.DeptMode == "applicant" {
			deptID = order.DeptID
		}
		pool, err := workgrant.CandidatePool(tx, node, order.DeptID)
		if err != nil {
			return nil, err
		}
		entry := transferNode{deptID: deptID, primary: node.UserID, pool: pool}
		if current != nil && i == 0 {
			entry.incumbent = current.AssigneeID
		}
		out = append(out, entry)
	}
	return out, nil
}

// ProtectAccountWithOpenOrders 由已持有权限版本写锁的删账号事务调用，只报告是否仍有待移交或转派的工单。
func ProtectAccountWithOpenOrders(tx *gorm.DB, uid uint) error {
	responsible := tx.Table("work_order o").Select("1").Where("o.status IN (1,2) AND (o.responsible_id = ? OR (o.responsible_id = 0 AND o.applicant_id = ?))", uid, uid)
	assigned := tx.Table("work_order_step s").Select("1").
		Joins("JOIN work_order o ON o.id = s.order_id AND o.current_step_id = s.id AND o.status = 1").
		Where("s.status = 1 AND s.assignee_id = ?", uid)
	var open bool
	if err := tx.Raw("SELECT (EXISTS (?) OR EXISTS (?))", responsible, assigned).Scan(&open).Error; err != nil {
		return ignoreUninstalledWorkOrderSchema(tx, err)
	}
	if open {
		return e.NewBusinessError(e.UserHasOpenWorkOrders)
	}
	return nil
}
