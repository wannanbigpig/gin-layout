package workgrant

import (
	"net/http"
	"slices"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

// routePrefix 指向工单业务动作目录。
const routePrefix = "/admin/v1/work-order/"

// Members 返回在某一所属部门拥有指定工单权限的账号，可追加 wo_member.dept_id、wo_user.id 等条件。
// 查询使用调用方的事务，使表单预览、办理和离岗释放均能看到相同的有效任岗。
func Members(db *gorm.DB, action string) *gorm.DB {
	return membersWithPermissions(db, action)
}

// QueueDispatchers 返回同一办理部门内既能查看部门队列又能指派的主管。
func QueueDispatchers(db *gorm.DB) *gorm.DB {
	return membersWithPermissions(db, "department-list", "assign")
}

// membersWithPermissions 逐项检查同一条部门成员记录的权限，每项均可来自不同的有效角色。
func membersWithPermissions(db *gorm.DB, actions ...string) *gorm.DB {
	members := db.Table("admin_user_department_map wo_member").
		Joins("JOIN admin_user wo_user ON wo_user.id=wo_member.uid AND wo_user.status=1 AND wo_user.deleted_at=0").
		Joins("JOIN department wo_dept ON wo_dept.id=wo_member.dept_id AND wo_dept.deleted_at=0")
	for _, action := range actions {
		members = members.Where("(wo_user.id=? OR wo_user.is_super_admin=1 OR EXISTS (?))", global.SuperAdminId, memberRoles(db, action))
	}
	return members
}

// memberRoles 查找能为外层部门成员授予指定动作的角色，任岗角色按该成员的部门匹配。
func memberRoles(db *gorm.DB, action string) *gorm.DB {
	method := http.MethodPost
	if action == "department-list" || action == "detail" {
		method = http.MethodGet
	}
	roles := db.Table("role wr").Select("1").
		Joins("JOIN role_menu_map wrm ON wrm.role_id=wr.id").
		Joins("JOIN menu wm ON wm.id=wrm.menu_id AND wm.status=1 AND wm.deleted_at=0").
		Joins("JOIN menu_api_map wma ON wma.menu_id=wm.id").
		Joins("JOIN api wa ON wa.id=wma.api_id AND wa.is_auth=? AND wa.is_effective=1 AND wa.deleted_at=0", global.ApiAuthModeAuth).
		Where("wr.status=1 AND wr.deleted_at=0 AND wa.method=? AND wa.route=?", method, routePrefix+action)
	// 仅本人角色可处理本人申请的提交/重提。审批人不能将“仅本人”的范围用于他人的工单。
	roles = roles.Where(`(wr.data_scope IN ? OR (wr.data_scope=? AND ?) OR
        (wr.data_scope=? AND EXISTS (SELECT 1 FROM role_data_scope_dept wd WHERE wd.role_id=wr.id AND wd.dept_id=wo_member.dept_id)))`, []int{int(access.DataScopeAll), int(access.DataScopeDeptAndChildren), int(access.DataScopeDept)}, access.DataScopeSelf, action == "submit" || action == "resubmit" || action == "detail", access.DataScopeCustom)
	return roles.Where(`(EXISTS (SELECT 1 FROM admin_user_role_map wur WHERE wur.uid=wo_user.id AND wur.role_id=wr.id)
        OR EXISTS (SELECT 1 FROM admin_user_department_map member_dept
           JOIN department granted_dept ON granted_dept.id=member_dept.dept_id AND granted_dept.deleted_at=0
           JOIN department_role_map wdr ON wdr.dept_id=member_dept.dept_id
           WHERE member_dept.uid=wo_user.id AND wdr.role_id=wr.id)
        OR EXISTS (SELECT 1 FROM admin_user_position_map wup
           JOIN position wp ON wp.id=wup.position_id AND wp.status=1 AND wp.deleted_at=0
           JOIN position_role_map wpr ON wpr.position_id=wup.position_id
           WHERE wup.uid=wo_user.id AND wup.dept_id=wo_member.dept_id AND wpr.role_id=wr.id))`)
}

// stepPosition 是候选人当前仍担任该部门岗位的查验条件。
const stepPosition = `EXISTS (SELECT 1 FROM admin_user_position_map node_job
    JOIN position node_pos ON node_pos.id=node_job.position_id AND node_pos.status=1 AND node_pos.deleted_at=0
    WHERE node_job.uid=wo_user.id AND node_job.dept_id=wo_member.dept_id AND node_job.position_id=`

// CurrentCandidates 返回外层工单 o 和节点 s 的实时合格人员。指名人员复岗不能抢回已由替补接手的办理权。
func CurrentCandidates(db *gorm.DB, action string) *gorm.DB {
	base := func() *gorm.DB {
		return Members(db, action).Select("1").Where("wo_member.dept_id=s.dept_id AND wo_user.id<>o.applicant_id AND wo_user.id<>o.responsible_id")
	}
	primary := base().Where("wo_user.id=s.target_id")
	// 当前已认领的合法替补一直保有该步的资格。外层随后按 assignee_id 筛选个人待办，
	// 所以主人员复岗后也不能查看或办理正在由替补处理的内容。
	backup := "(" + stepPosition + "s.backup_position_id) AND (wo_user.id=s.assignee_id OR NOT EXISTS (?)))"
	person := "(wo_user.id=s.target_id OR (s.backup_position_id<>0 AND " + backup + "))"
	condition := "(s.target_type=1 OR (s.target_type=2 AND " + stepPosition + "s.target_id)) OR (s.target_type=3 AND " + person + "))"
	return base().Where(condition, primary)
}

// acquisitionRoutes 查询办理部门内能自行认领的账号，以及能从部门队列派单的主管。
func acquisitionRoutes(db *gorm.DB, deptCondition string, args ...any) (claimers, dispatchers *gorm.DB) {
	return Members(db, "claim").Select("wo_user.id").Where(deptCondition, args...),
		QueueDispatchers(db).Select("1").Where(deptCondition, args...)
}

// CurrentReachableCandidates 为在途阻塞检查返回当前确实能接到本节点的审批人。
// 所有部门子查询仅关联工单节点 s，避免内层 wo_user 覆盖候选人的账号别名。
func CurrentReachableCandidates(db *gorm.DB) *gorm.DB {
	claimers, dispatchers := acquisitionRoutes(db, "wo_member.dept_id=s.dept_id")
	return CurrentCandidates(db, "approve").Where(`(wo_user.id=s.assignee_id OR
		(s.target_type=3 AND wo_user.id=s.target_id) OR wo_user.id IN (?) OR EXISTS (?))`, claimers, dispatchers)
}

// CandidatePool 查询组织和操作权限合格的主、备人员。先保留完整集合，供同页多张工单按各自申请人与经办人筛选。
func CandidatePool(db *gorm.DB, node model.WorkflowNode, applicantDeptID uint) ([]resources.WorkOrderOption, error) {
	dept := node.DeptID
	if node.DeptMode == "applicant" {
		dept = applicantDeptID
	}
	q := Members(db, "approve").Where("wo_member.dept_id=?", dept)
	switch node.AssigneeMode {
	case "person":
		if node.BackupPositionID == 0 {
			q = q.Where("wo_user.id=?", node.UserID)
		} else {
			q = q.Where("(wo_user.id=? OR "+stepPosition+"?))", node.UserID, node.BackupPositionID)
		}
	case "position":
		q = q.Where(stepPosition+"?)", node.PositionID)
	case "department":
	default:
		q = q.Where("1=0")
	}
	rows := []resources.WorkOrderOption{}
	claimers, dispatchers := acquisitionRoutes(db, "wo_member.dept_id=?", dept)
	err := q.Select("wo_user.id,wo_user.nickname AS name,wo_user.id IN (?) AS can_claim,EXISTS (?) AS has_dispatcher", claimers, dispatchers).Order("wo_user.id").Scan(&rows).Error
	return rows, err
}

// PoolReachable 判断已排除自审的候选人是否至少有一人能接单。有效主审和现经办人无需认领，
// 其他候选人可以自行认领或接受本部门指派。预演备用路径时可排除预计缺席的主管。
func PoolReachable(db *gorm.DB, deptID uint, candidates []resources.WorkOrderOption, automaticID uint, excludedManagers ...uint) (bool, error) {
	hasDispatcher := false
	for _, p := range candidates {
		if p.ID == automaticID || p.CanClaim {
			return true, nil
		}
		hasDispatcher = p.HasDispatcher
	}
	if !hasDispatcher || len(excludedManagers) == 0 {
		return hasDispatcher, nil
	}
	var found bool
	query := QueueDispatchers(db).Select("1").Where("wo_member.dept_id=? AND wo_user.id NOT IN ?", deptID, excludedManagers)
	err := db.Raw("SELECT EXISTS (?)", query).Scan(&found).Error
	return found, err
}

// ResolveCandidates 排除自审，并在主人员可办理时限制派单；已有合格替补可继续完成自己的工作。
func ResolveCandidates(pool []resources.WorkOrderOption, primary, applicant, incumbent uint, extraApplicants ...uint) []resources.WorkOrderOption {
	var principal, retained resources.WorkOrderOption
	candidates := make([]resources.WorkOrderOption, 0, len(pool))
	for _, p := range pool {
		if p.ID == applicant || slices.Contains(extraApplicants, p.ID) {
			continue
		}
		candidates = append(candidates, p)
		if p.ID == primary {
			principal = p
		}
		if p.ID == incumbent && p.ID != primary {
			retained = p
		}
	}
	if principal.ID != 0 {
		if retained.ID != 0 {
			return []resources.WorkOrderOption{retained}
		}
		return []resources.WorkOrderOption{principal}
	}
	return candidates
}

// StepCandidates 为进入或办理中的节点实时解析组织候选，保留已经接手的合法替补。
func StepCandidates(db *gorm.DB, node model.WorkflowNode, applicantDeptID, applicantID, incumbent uint, extraApplicants ...uint) ([]resources.WorkOrderOption, error) {
	pool, err := CandidatePool(db, node, applicantDeptID)
	if err != nil {
		return nil, err
	}
	return ResolveCandidates(pool, node.UserID, applicantID, incumbent, extraApplicants...), nil
}

// NodeCandidates 提供申请预检、预览和发布校验的初始合格候选集合。
func NodeCandidates(db *gorm.DB, node model.WorkflowNode, applicantDeptID, applicantID uint, extraApplicants ...uint) ([]resources.WorkOrderOption, error) {
	return StepCandidates(db, node, applicantDeptID, applicantID, 0, extraApplicants...)
}
