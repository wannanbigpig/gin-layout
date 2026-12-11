package workorder

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/workflow"
	"github.com/wannanbigpig/gin-layout/internal/service/workgrant"
)

// CheckApplication 预检当前用户选择的申请部门和办理链。提交时仍须重新校验。
func (s *Service) CheckApplication(ctx context.Context, actor access.DataScopeInput, templateID, deptID uint) (*resources.WorkOrderReadiness, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		version, err := loadApplicantWorkflow(tx, actor.UID, templateID, deptID)
		if err != nil {
			return err
		}
		return verifyApplicationNodes(tx, version.Definition.Nodes, deptID, actor.UID)
	})
	if err == nil {
		return &resources.WorkOrderReadiness{Ready: true}, nil
	}
	var businessErr *e.BusinessError
	if errors.As(err, &businessErr) {
		switch businessErr.GetCode() {
		case e.InvalidParameter, e.AuthorizationErr, e.NotFound:
			if businessErr.HasExplicitMessage() {
				return &resources.WorkOrderReadiness{Reason: businessErr.GetMessage()}, nil
			}
			return &resources.WorkOrderReadiness{}, nil
		}
	}
	return nil, err
}

// loadApplicantWorkflow 核实申请人可通过该部门发起，并锁定可用于申请的发布版本。
func loadApplicantWorkflow(tx *gorm.DB, applicantID, templateID, deptID uint) (*model.WorkflowVersion, error) {
	allowed, err := allowedMember(tx, applicantID, deptID, "submit")
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, denial()
	}
	return workflow.LoadPublished(tx, templateID, deptID)
}

// verifyApplicationNodes 排除申请人并检查每一步是否有可达的办理方式。
func verifyApplicationNodes(tx *gorm.DB, nodes []model.WorkflowNode, applicantDeptID, applicantID uint, extraApplicants ...uint) error {
	if len(nodes) == 0 {
		return invalid("流程尚未配置办理步骤")
	}
	for _, node := range nodes {
		people, err := workgrant.NodeCandidates(tx, node, applicantDeptID, applicantID, extraApplicants...)
		if err != nil {
			return err
		}
		if len(people) == 0 {
			return invalid("节点「" + node.Name + "」无符合资格的办理人")
		}
		deptID := node.DeptID
		if node.DeptMode == "applicant" {
			deptID = applicantDeptID
		}
		reachable, err := workgrant.PoolReachable(tx, deptID, people, node.UserID)
		if err != nil {
			return err
		}
		if !reachable {
			return invalid("节点「" + node.Name + "」没有可认领的审批人，且受理部门无人同时具有部门队列查看和指派权限")
		}
	}
	return nil
}
