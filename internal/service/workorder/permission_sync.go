package workorder

import (
	"context"
	"errors"
	"strings"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

// 授权或任岗的变更和释放已失效的认领在同一事务内提交。
func init() {
	access.RegisterAssignmentReconciler(reconcileInstalledWorkOrders)
}

func reconcileInstalledWorkOrders(ctx context.Context, tx *gorm.DB, uids []uint) error {
	return ignoreUninstalledWorkOrderSchema(tx, ReconcileAssignmentsInTx(ctx, tx, uids))
}

// ignoreUninstalledWorkOrderSchema 仅在五张工单表全部未安装时兼容旧基线，部分缺表仍报告错误。
func ignoreUninstalledWorkOrderSchema(tx *gorm.DB, err error) error {
	if err == nil {
		return nil
	}
	var driverErr *mysql.MySQLError
	missing := errors.As(err, &driverErr) && driverErr.Number == 1146
	if tx.Dialector.Name() == "sqlite" {
		missing = strings.Contains(err.Error(), "no such table:")
	}
	if !missing {
		return err
	}

	// 同一候选迁移游标下可能尚未安装工单。只有五张表全部不存在时才沿用旧版权限同步。
	check := "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name IN ?"
	if tx.Dialector.Name() == "sqlite" {
		check = "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ?"
	}
	var installed int
	tables := []string{"workflow", "workflow_version", "work_order", "work_order_step", "work_order_event"}
	if failure := tx.Raw(check, tables).Scan(&installed).Error; failure != nil {
		return errors.Join(err, failure)
	}
	if installed == 0 {
		return nil
	}
	return err
}
