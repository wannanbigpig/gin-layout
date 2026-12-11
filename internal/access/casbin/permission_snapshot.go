package casbinx

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PermissionVersionInTx 读取当前事务的策略版本。与 LockPermissionMutation 配合可验证锁外取得的 Casbin 判定和数据范围。
func PermissionVersionInTx(tx *gorm.DB) (uint64, error) {
	var row permissionPolicyVersion
	err := tx.Select("version").First(&row, policyVersionRowID).Error
	return row.Version, err
}

// LockPermissionSnapshot 与授权变更的写锁互斥，供业务写入事务核对路由鉴权结果。
func LockPermissionSnapshot(tx *gorm.DB) (uint64, error) {
	var row permissionPolicyVersion
	err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("version").First(&row, policyVersionRowID).Error
	return row.Version, err
}
