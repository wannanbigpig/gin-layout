package workorder

import (
	"context"
	"errors"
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

// Service 负责工单实例与当前节点的业务操作。
type Service struct{}

// NewService 创建工单服务。
func NewService() *Service { return &Service{} }

// denial 生成无当前工单操作权限的错误。
func denial() error { return e.NewBusinessError(e.AuthorizationErr) }

// missing 将查询不到的工单转换为业务错误。
func missing(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return e.NewBusinessError(e.NotFound)
	}
	return err
}

// invalid 返回可向操作者展示的业务冲突原因。
func invalid(msg string) error { return e.NewBusinessError(e.InvalidParameter, msg) }

// joined 连接工单和其实际当前步骤，以审批部门独立于申请部门进行鉴权。
func joined(db *gorm.DB) *gorm.DB {
	return db.Table("work_order o").
		Joins("JOIN work_order_step s ON s.id=o.current_step_id AND s.order_id=o.id").
		Joins("JOIN workflow_version v ON v.id=o.template_version_id").
		Joins("LEFT JOIN department d ON d.id=o.dept_id").Joins("LEFT JOIN department h ON h.id=s.dept_id").
		Joins("LEFT JOIN admin_user u ON u.id=o.applicant_id").
		Joins("LEFT JOIN admin_user resp ON resp.id=COALESCE(NULLIF(o.responsible_id,0),o.applicant_id)").
		Joins("LEFT JOIN admin_user p ON p.id=s.assignee_id")
}

// rowColumns 定义列表与详情共用的当前展示字段。
const rowColumns = `o.id,o.template_id,v.name AS template_name,o.dept_id,d.name AS dept_name,o.applicant_id,u.nickname AS applicant_name,
 COALESCE(NULLIF(o.responsible_id,0),o.applicant_id) AS responsible_id,COALESCE(resp.nickname,'') AS responsible_name,
 o.title,o.round,o.step_no,s.name AS step_name,s.dept_id AS handling_dept_id,h.name AS handling_dept_name,
 s.target_type,s.target_id,s.backup_position_id,s.assignee_id,COALESCE(p.nickname,'') AS assignee_name,o.status,o.version,o.updated_at`

// itemRow 附带当前节点未公开的候选配置，供计算动态可操作项。
type itemRow struct {
	resources.WorkOrderItem       // 返回前端的摘要
	TargetType              uint8 // 节点类型，1=部门，2=岗位，3=人
	TargetID                uint  // 限定岗位或指定人员 ID
	BackupPositionID        uint  // 指定人员的可选备用岗位 ID
}

// supervisor 返回是否在当前办理部门有对应管理权限的子查询。
func supervisor(db *gorm.DB, uid uint, action string) *gorm.DB {
	return workgrant.Members(db, action).Select("1").Where("wo_member.dept_id=s.dept_id AND wo_user.id=?", uid)
}

// pendingScope 返回本人具备当前候选资格且已经指派给本人或仍可认领的工单条件。
func pendingScope(db *gorm.DB, uid uint) (string, []any) {
	candidate := workgrant.CurrentCandidates(db, "approve").Where("wo_user.id=?", uid)
	claimed := workgrant.CurrentCandidates(db, "approve").Where("wo_user.id=s.assignee_id")
	canClaim := supervisor(db, uid, "claim")
	return `(o.status=1 AND EXISTS (?) AND (s.assignee_id=? OR (NOT EXISTS (?) AND ((s.target_type=3 AND s.target_id=?) OR EXISTS (?)))))`, []any{candidate, uid, claimed, uid, canClaim}
}

// visibleScope 控制包括附件在内的当前详情可见性，曾办理过仅赋予已办摘要。
func visibleScope(db *gorm.DB, actor access.DataScopeInput) (string, []any) {
	if actor.IsSuperAdmin {
		return "1=1", nil
	}
	pending, args := pendingScope(db, actor.UID)
	return "(COALESCE(NULLIF(o.responsible_id,0),o.applicant_id)=? OR " + pending + " OR EXISTS (?) OR (o.status=1 AND EXISTS (?)) OR (o.status IN (1,2) AND EXISTS (?)))",
		append(append([]any{actor.UID}, args...), supervisor(db, actor.UID, "department-list"), supervisor(db, actor.UID, "assign"), transferSupervisor(db, actor.UID))
}

// allowedMember 判断目标人员在当前部门的有效接口权限。
func allowedMember(db *gorm.DB, uid, dept uint, action string) (bool, error) {
	var found int64
	err := workgrant.Members(db, action).Where("wo_member.dept_id=? AND wo_user.id=?", dept, uid).Count(&found).Error
	return found > 0, err
}

// stepNode 转回快照中的定向规则，供模板预览与运行时使用同一候选计算。
func stepNode(dept uint, kind uint8, target, backup uint, name string) model.WorkflowNode {
	node := model.WorkflowNode{Name: name, DeptID: dept, DeptMode: "fixed", AssigneeMode: "department"}
	switch kind {
	case 2:
		node.AssigneeMode = "position"
		node.PositionID = target
	case 3:
		node.AssigneeMode = "person"
		node.UserID = target
		node.BackupPositionID = backup
	}
	return node
}

// optionContains 判断给定节点候选列表是否仍包括某个账号。
func optionContains(options []resources.WorkOrderOption, id uint) bool {
	return slices.ContainsFunc(options, func(row resources.WorkOrderOption) bool { return row.ID == id })
}

// List 按本人、办理队列、个人已办或有权限的部门返回工单分页。
func (s *Service) List(ctx context.Context, actor access.DataScopeInput, p *form.WorkOrderList, department bool) (*resources.Collection, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	db = db.WithContext(ctx)
	q := joined(db)
	visible, args := visibleScope(db, actor)
	if department {
		if !actor.IsSuperAdmin {
			q = q.Where("(EXISTS (?) OR (o.status IN (1,2) AND EXISTS (?)))", supervisor(db, actor.UID, "department-list"), transferSupervisor(db, actor.UID))
		}
	} else {
		switch p.Scope {
		case "pending":
			cond, params := pendingScope(db, actor.UID)
			q = q.Where(cond, params...)
		case "handled":
			q = q.Where("EXISTS (SELECT 1 FROM work_order_event wh WHERE wh.order_id=o.id AND wh.actor_id=? AND wh.action IN ('approve','reject','return'))", actor.UID)
		default:
			q = q.Where("(o.responsible_id=? OR (o.responsible_id=0 AND o.applicant_id=?))", actor.UID, actor.UID)
		}
	}
	k := strings.TrimSpace(p.Keyword)
	if !department && p.Scope == "handled" && (p.Status != 0 || k != "") {
		// 已办索引不披露单据的当前状态和标题；筛选结果也应遵循相同范围。
		q = q.Where(visible, args...)
	}
	if p.Status != 0 {
		q = q.Where("o.status=?", p.Status)
	}
	if k != "" {
		q = q.Where("o.title LIKE ?", "%"+k+"%")
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return nil, err
	}
	page, limit := p.Page, p.PerPage
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 10
	}
	var rows []itemRow
	err = q.Select(rowColumns+", ("+visible+") AS can_view", args...).Order("o.id DESC").Limit(limit).Offset((page - 1) * limit).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	items := make([]resources.WorkOrderItem, 0, len(rows))
	grants := newCapabilities(db, actor)
	for i := range rows {
		r := &rows[i]
		if r.CanView {
			if err := grants.apply(r); err != nil {
				return nil, err
			}
		} else {
			// 旧经办人只能看到已办索引；新一轮标题、人员或表单可能已改变。
			r.WorkOrderItem = resources.WorkOrderItem{ID: r.ID, TemplateName: r.TemplateName, AllowedActions: []string{}}
		}
		items = append(items, r.WorkOrderItem)
	}
	return resources.ToRawCollection(page, limit, count, items), nil
}

// readRow 统一详情和下载的参与人可见条件。
func readRow(db *gorm.DB, actor access.DataScopeInput, id uint) (itemRow, error) {
	var r itemRow
	cond, args := visibleScope(db, actor)
	err := joined(db).Where("o.id=?", id).Where(cond, args...).Select(rowColumns).Take(&r).Error
	r.CanView = err == nil
	return r, missing(err)
}

// Detail 加载当前表单、事件和每一轮的附件快照。
func (s *Service) Detail(ctx context.Context, actor access.DataScopeInput, id uint) (*resources.WorkOrderDetail, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	db = db.WithContext(ctx)
	var out resources.WorkOrderDetail
	err = db.Transaction(func(tx *gorm.DB) error {
		row, err := readRow(tx, actor, id)
		if err != nil {
			return err
		}
		if err := newCapabilities(tx, actor).apply(&row); err != nil {
			return err
		}
		out.WorkOrderItem = row.WorkOrderItem
		var order model.WorkOrder
		if err := tx.First(&order, id).Error; err != nil {
			return err
		}
		var version model.WorkflowVersion
		if err := tx.First(&version, order.TemplateVersionID).Error; err != nil {
			return err
		}
		if slices.Contains(out.AllowedActions, "reject") {
			if target, linked := workflow.RejectTarget(version.Definition, order.StepNo); linked {
				if target == 0 {
					out.RejectToApplicant = true
				} else {
					out.RejectToNode = version.Definition.Nodes[target-1].Name
				}
			}
		}
		out.Fields = version.Definition.Fields
		out.FormData = order.FormData
		out.Attachments = []resources.ArticleAttachment{}
		if err := tx.Table("work_order_event ev").Joins("JOIN work_order_step hs ON hs.id=ev.step_id AND hs.order_id=ev.order_id").
			Joins("LEFT JOIN department hd ON hd.id=hs.dept_id").Joins("LEFT JOIN admin_user handler ON handler.id=ev.assignee_id").
			Where("ev.order_id=?", id).Select("ev.*,hs.step_no,hs.name AS step_name,hs.dept_id AS handling_dept_id,COALESCE(hd.name,'') AS handling_dept_name,COALESCE(handler.nickname,'') AS assignee_name").
			Order("ev.id").Scan(&out.History).Error; err != nil {
			return err
		}
		byEvent, err := attachments(tx, id)
		if err != nil {
			return err
		}
		for i := range out.History {
			ev := &out.History[i]
			ev.Attachments = byEvent[ev.ID]
			if ev.Attachments == nil {
				ev.Attachments = []resources.ArticleAttachment{}
			}
			if ev.Round == order.Round && (ev.Action == "submit" || ev.Action == "resubmit") {
				out.Attachments = ev.Attachments
			}
		}
		return nil
	})
	return &out, err
}

// Candidates 在独立指派权限下列出当前节点的合格经办人。
func (s *Service) Candidates(ctx context.Context, actor access.DataScopeInput, id uint) (*resources.WorkOrderCandidates, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	db = db.WithContext(ctx)
	var row itemRow
	err = joined(db).Where("o.id=? AND o.status=1", id).Where("EXISTS (?)", supervisor(db, actor.UID, "assign")).Select(rowColumns).Take(&row).Error
	if err != nil {
		return nil, missing(err)
	}
	users, err := workgrant.StepCandidates(db, stepNode(row.HandlingDeptID, row.TargetType, row.TargetID, row.BackupPositionID, row.StepName), row.DeptID, row.ApplicantID, row.AssigneeID, row.ResponsibleID)
	return &resources.WorkOrderCandidates{Users: users}, err
}

// Options 返回本人的发起部门和对这些部门实际开放的发布模板。
func (s *Service) Options(ctx context.Context, actor access.DataScopeInput) (*resources.WorkOrderOptions, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	db = db.WithContext(ctx)
	result := resources.WorkOrderOptions{Departments: []resources.WorkOrderOption{}, Templates: []resources.WorkOrderTemplateOption{}}
	err = workgrant.Members(db, "submit").Where("wo_user.id=?", actor.UID).Select("wo_dept.id,wo_dept.name").Order("wo_dept.id").Scan(&result.Departments).Error
	if err != nil || len(result.Departments) == 0 {
		return &result, err
	}
	var versions []model.WorkflowVersion
	err = db.Table("workflow_version").Joins("JOIN workflow ON workflow.published_version_id=workflow_version.id AND workflow.enabled=1 AND workflow.deleted_at=0").Order("workflow.id").Select("workflow_version.*").Find(&versions).Error
	if err != nil {
		return nil, err
	}
	for _, v := range versions {
		if len(v.Definition.DepartmentIDs) > 0 && !slices.ContainsFunc(result.Departments, func(d resources.WorkOrderOption) bool { return slices.Contains(v.Definition.DepartmentIDs, d.ID) }) {
			continue
		}
		result.Templates = append(result.Templates, resources.WorkOrderTemplateOption{WorkOrderOption: resources.WorkOrderOption{ID: v.WorkflowID, Name: v.Name}, Definition: v.Definition})
	}
	return &result, nil
}
