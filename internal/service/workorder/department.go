package workorder

import (
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// ProtectReferencedDepartment 在持有权限版本写锁时阻止删除未完结工单所需的部门。
func ProtectReferencedDepartment(tx *gorm.DB, deptID uint) error {
	// 发起所需部门在重提时仍需使用，当前节点也可能已保存实际经办部门。
	active := tx.Model(&model.WorkOrder{}).Where("work_order.status IN (1, 2)")
	current := tx.Model(&model.WorkOrderStep{}).Select("1").
		Where("work_order_step.id = work_order.current_step_id AND work_order_step.order_id = work_order.id AND work_order_step.dept_id = ?", deptID)
	references := active.Session(&gorm.Session{}).Select("1").Where("(work_order.dept_id = ? OR EXISTS (?))", deptID, current)
	var referenced bool
	if err := tx.Raw("SELECT EXISTS (?)", references).Scan(&referenced).Error; err != nil {
		return ignoreUninstalledWorkOrderSchema(tx, err)
	}
	if !referenced {
		// 尚未进入的节点仍取自发起时固定的版本。退回重提会从首个节点重新开始。
		var versions []model.WorkflowVersion
		if err := tx.Select("definition").Where("id IN (?)", active.Select("template_version_id")).Find(&versions).Error; err != nil {
			return ignoreUninstalledWorkOrderSchema(tx, err)
		}
		for _, version := range versions {
			for _, node := range version.Definition.Nodes {
				if node.DeptMode == "fixed" && node.DeptID == deptID {
					return e.NewBusinessError(e.DepartmentCannotDelete, "部门仍被未完结工单使用")
				}
			}
		}
		return nil
	}
	return e.NewBusinessError(e.DepartmentCannotDelete, "部门仍被未完结工单使用")
}
