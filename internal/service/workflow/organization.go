package workflow

import (
	"context"
	"fmt"
	"slices"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/workgrant"
)

// Options 只暴露配置节点所需的名称和标识，不要求额外的账号或岗位管理权限。
func (*Service) Options(ctx context.Context, deptID uint) (*resources.WorkflowOptions, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	db = db.WithContext(ctx)
	out := resources.WorkflowOptions{Departments: []resources.WorkOrderOption{}, Positions: []resources.WorkOrderOption{}, Users: []resources.WorkflowUserOption{}}
	if err = db.Model(&model.Department{}).Select("id,name").Order("level,id").Scan(&out.Departments).Error; err != nil {
		return nil, err
	}
	if err = db.Model(&model.Position{}).Where("status=1").Select("id,name").Order("sort DESC,id").Scan(&out.Positions).Error; err != nil {
		return nil, err
	}
	members := db.Table("admin_user_department_map m").Select("a.id, a.nickname AS name, m.dept_id").
		Joins("JOIN admin_user a ON a.id=m.uid AND a.status=1 AND a.deleted_at=0").
		Joins("JOIN department d ON d.id=m.dept_id AND d.deleted_at=0")
	if deptID != 0 {
		members = members.Where("m.dept_id=?", deptID)
	}
	err = members.Order("m.dept_id,a.id").Scan(&out.Users).Error
	return &out, err
}

// Preview 展开指定发起部门的节点并查询当前具有对应工单权限的潜在人选。
func (*Service) Preview(ctx context.Context, id, deptID uint) (*resources.WorkflowPreview, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	db = db.WithContext(ctx)
	var w model.Workflow
	if err = db.First(&w, id).Error; err != nil {
		return nil, found(err)
	}
	return preview(db, w.Draft, deptID)
}

// preview 为待配置、无权限和已移除的组织目标给出具体节点说明。
func preview(tx *gorm.DB, d model.WorkflowDefinition, deptID uint) (*resources.WorkflowPreview, error) {
	out := resources.WorkflowPreview{Nodes: []resources.WorkflowPreviewNode{}, Issues: []string{}}
	var dept model.Department
	if err := tx.Select("id,name").First(&dept, deptID).Error; err != nil {
		return nil, found(err)
	}
	if len(d.DepartmentIDs) > 0 && !slices.Contains(d.DepartmentIDs, deptID) {
		out.Issues = append(out.Issues, "此部门不在流程适用范围内")
	}
	if len(d.Nodes) == 0 {
		out.Issues = append(out.Issues, "请至少配置一个节点")
	}
	for _, n := range d.Nodes {
		target := n.DeptID
		if n.DeptMode == "applicant" {
			target = deptID
		}
		row := resources.WorkflowPreviewNode{Name: n.Name, DeptID: target, Candidates: []resources.WorkOrderOption{}}
		if target == deptID {
			row.DepartmentName = dept.Name
		} else if target != 0 {
			if err := tx.Model(&model.Department{}).Select("name").Where("id=?", target).Scan(&row.DepartmentName).Error; err != nil {
				return nil, err
			}
		}
		switch issue := missingBinding(n); {
		case issue != "":
			out.Issues = append(out.Issues, issue)
		case row.DepartmentName == "":
			out.Issues = append(out.Issues, fmt.Sprintf("“%s”的受理部门已失效", n.Name))
		default:
			issues, err := previewCandidates(tx, n, deptID, &row)
			if err != nil {
				return nil, err
			}
			out.Issues = append(out.Issues, issues...)
		}
		out.Nodes = append(out.Nodes, row)
	}
	out.Ready = len(out.Issues) == 0
	return &out, nil
}

// previewCandidates 展示有审批权的人员，并检查节点实际可由谁认领或指派。
func previewCandidates(tx *gorm.DB, n model.WorkflowNode, applicantDeptID uint, row *resources.WorkflowPreviewNode) ([]string, error) {
	pool, err := workgrant.CandidatePool(tx, n, applicantDeptID)
	if err != nil {
		return nil, err
	}
	row.Candidates = workgrant.ResolveCandidates(pool, n.UserID, 0, 0)
	if n.BackupPositionID == 0 {
		if len(row.Candidates) == 0 {
			return []string{fmt.Sprintf("“%s”在%s没有具备办理权限的候选人", n.Name, row.DepartmentName)}, nil
		}
		reachable, err := workgrant.PoolReachable(tx, row.DeptID, row.Candidates, n.UserID)
		if err != nil {
			return nil, err
		}
		if !reachable {
			return []string{fmt.Sprintf("“%s”在%s的候选人均无认领权限，且该部门无人同时具有部门队列查看和指派权限", n.Name, row.DepartmentName)}, nil
		}
		return nil, nil
	}
	var issues []string
	primaryAvailable := false
	for _, p := range pool {
		if p.ID == n.UserID {
			primaryAvailable = true
		} else {
			row.BackupCandidates = append(row.BackupCandidates, p)
		}
	}
	if !primaryAvailable {
		issues = append(issues, fmt.Sprintf("“%s”的主审批人在%s没有办理资格，请重新配置后发布", n.Name, row.DepartmentName))
	}
	if len(row.BackupCandidates) == 0 {
		return append(issues, fmt.Sprintf("“%s”的备用岗位在%s没有其他具备办理资格的人员", n.Name, row.DepartmentName)), nil
	}
	// 主审离岗后可能同时失去指派资格，备用路径应能由其他人完成接手。
	reachable, err := workgrant.PoolReachable(tx, row.DeptID, row.BackupCandidates, 0, n.UserID)
	if err != nil {
		return nil, err
	}
	if !reachable {
		issues = append(issues, fmt.Sprintf("“%s”在%s的备用岗位人员均无认领权限，除主审批人外该部门无人同时具有部门队列查看和指派权限", n.Name, row.DepartmentName))
	}
	return issues, nil
}

// publishable 要求所有显式适用部门均可办理；未限制部门时至少存在一条可执行路径。
// 发起时还会逐节点排除申请人并按实际部门重新核对资格。
func publishable(tx *gorm.DB, d model.WorkflowDefinition) error {
	if err := validateDefinition(d); err != nil {
		return err
	}
	if len(d.Nodes) == 0 {
		return invalid("请至少配置一个节点")
	}
	for _, n := range d.Nodes {
		if issue := missingBinding(n); issue != "" {
			return invalid(issue)
		}
	}
	applicable := d.DepartmentIDs
	if len(applicable) == 0 {
		if err := tx.Model(&model.Department{}).Order("id").Pluck("id", &applicable).Error; err != nil {
			return err
		}
	}
	lastIssue := "没有可发起此流程的部门"
	for _, deptID := range applicable {
		path, err := preview(tx, d, deptID)
		if err != nil {
			return err
		}
		if path.Ready && len(d.DepartmentIDs) == 0 {
			return nil
		}
		if !path.Ready {
			lastIssue = path.Issues[0]
			if len(d.DepartmentIDs) > 0 {
				return invalid(lastIssue)
			}
		}
	}
	if len(d.DepartmentIDs) == 0 {
		return invalid(lastIssue)
	}
	return nil
}
