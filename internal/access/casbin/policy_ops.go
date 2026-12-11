package casbinx

import (
	"errors"
	"fmt"
	"slices"

	"github.com/casbin/casbin/v3"
	"gorm.io/gorm"
)

// newEnforcerFromDBFunc 可替换的 Enforcer 构建函数，测试时注入 mock。
var newEnforcerFromDBFunc = newEnforcerFromDB

// execute 使用共享 Enforcer 或事务级 Enforcer 执行 Casbin 操作。
func (e *CasbinEnforcer) execute(tx *gorm.DB, fn func(enforcer casbin.IEnforcer) error) error {
	if tx == nil {
		tx = e.tx
	}
	if tx == nil {
		if e.policyState != nil {
			e.policyState.mu.Lock()
			defer e.policyState.mu.Unlock()
			if e.policyState.reloadErr != nil {
				return fmt.Errorf("casbin policy unavailable after reload failure: %w", e.policyState.reloadErr)
			}
		}
		return fn(e.Enforcer)
	}
	if !isInTransaction(tx) {
		return errors.New("请先通过 GORM 开启事务")
	}

	if e.txEnforcerCache != nil {
		if cached, ok := e.txEnforcerCache[tx]; ok {
			return fn(cached)
		}
	}

	txEnforcer, err := newEnforcerFromDBFunc(e.model, tx)
	if err != nil {
		return err
	}

	// 该缓存的生命周期绑定到当前 enforcer 实例：事务级调用应经 SetDB(tx) 取一次性 wrapper，
	// 用完即随 wrapper 回收，故不会随事务无限增长。切勿在长生命周期的全局单例上直接传入裸 tx，
	// 否则条目无人清理会泄漏（参见 user_permission_sync.go 统一走 SetDB(tx)）。
	if e.txEnforcerCache == nil {
		e.txEnforcerCache = make(map[*gorm.DB]*casbin.Enforcer)
	}
	e.txEnforcerCache[tx] = txEnforcer

	return fn(txEnforcer)
}

// EditPolicyPermissions 编辑策略权限
func (e *CasbinEnforcer) EditPolicyPermissions(user string, policy [][]string, tx ...*gorm.DB) error {
	if execTx := firstTxOrBound(tx, e.tx); execTx != nil {
		if !isInTransaction(execTx) {
			return errors.New("请先通过 GORM 开启事务")
		}
		return replacePermissionsInDB(execTx, map[string][][]string{user: policy})
	}
	return e.execute(firstTx(tx), func(enforcer casbin.IEnforcer) error {
		return replacePermissions(enforcer, user, policy)
	})
}

// EditPolicyPermissionsBatch 批量覆盖多个 subject 的权限策略。
func (e *CasbinEnforcer) EditPolicyPermissionsBatch(subjectPolicies map[string][][]string, tx ...*gorm.DB) error {
	if execTx := firstTxOrBound(tx, e.tx); execTx != nil {
		if !isInTransaction(execTx) {
			return errors.New("请先通过 GORM 开启事务")
		}
		return replacePermissionsInDB(execTx, subjectPolicies)
	}
	return e.execute(firstTx(tx), func(enforcer casbin.IEnforcer) error {
		for subject, policy := range subjectPolicies {
			if err := replacePermissions(enforcer, subject, policy); err != nil {
				return err
			}
		}
		return nil
	})
}

// WithTransaction 在指定事务下执行 Casbin 操作。
func (e *CasbinEnforcer) WithTransaction(tx *gorm.DB, fn func(enforcer casbin.IEnforcer) error) error {
	return e.execute(tx, fn)
}

// firstTx 返回可选事务切片中的第一个事务。
func firstTx(tx []*gorm.DB) *gorm.DB {
	if len(tx) == 0 {
		return nil
	}
	return tx[0]
}

// firstTxOrBound 优先使用调用方传入的事务，未提供时复用已绑定的连接。
func firstTxOrBound(tx []*gorm.DB, bound *gorm.DB) *gorm.DB {
	if execTx := firstTx(tx); execTx != nil {
		return execTx
	}
	return bound
}

// replacePermissions 清除主体在执行器中的旧权限，再写入新的规则；空列表表示清空权限。
func replacePermissions(enforcer casbin.IEnforcer, subject string, policy [][]string) error {
	if _, err := enforcer.DeletePermissionsForUser(subject); err != nil {
		return err
	}

	policies := toSubjectPolicies(subject, policy)
	if len(policies) == 0 {
		return nil
	}

	ok, err := enforcer.AddPolicies(policies)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("添加权限失败")
	}
	return nil
}

// toSubjectPolicies 给非空权限条目添加主体前缀，组成 Casbin 可接收的策略列表。
func toSubjectPolicies(subject string, policy [][]string) [][]string {
	policies := make([][]string, 0, len(policy))
	for _, item := range policy {
		if len(item) > 0 {
			policies = append(policies, append([]string{subject}, item...))
		}
	}
	return policies
}

// casbinPolicyRule 对应 Casbin 规则表中的策略类型和位置参数。
type casbinPolicyRule struct {
	Ptype string `gorm:"column:ptype"` // 策略类型，本服务维护 p=接口授权规则
	V0    string `gorm:"column:v0"`    // sub，管理员主体格式为 adminUser:<用户 ID>
	V1    string `gorm:"column:v1"`    // obj，声明的接口路由路径
	V2    string `gorm:"column:v2"`    // act，接口的 HTTP 请求方法
	V3    string `gorm:"column:v3"`    // 第四个策略参数，当前接口授权模型未使用
	V4    string `gorm:"column:v4"`    // 第五个策略参数，当前接口授权模型未使用
	V5    string `gorm:"column:v5"`    // 第六个策略参数，当前接口授权模型未使用
}

// TableName 指定 Casbin 策略规则使用的数据库表名。
func (casbinPolicyRule) TableName() string {
	return "casbin_rule"
}

// 单条规则绑定七个字段，分批控制 INSERT 和 IN 查询的占位符数。
const policyWriteBatchSize = 1000

// replacePermissionsInDB 在给定事务内分批替换各主体的 p 规则并推进策略版本。
func replacePermissionsInDB(tx *gorm.DB, subjectPolicies map[string][][]string) error {
	subjects := make([]string, 0, len(subjectPolicies))
	for subject := range subjectPolicies {
		if subject != "" {
			subjects = append(subjects, subject)
		}
	}
	if len(subjects) == 0 {
		return nil
	}
	// 先锁定版本行，规则替换与版本推进在同一事务内提交，其他写入者据此排队。
	targetVersion, err := defaultPolicyVersionStore.beginMutation(tx)
	if err != nil {
		return err
	}
	for batch := range slices.Chunk(subjects, policyWriteBatchSize) {
		if err := tx.Where("ptype = ? AND v0 IN ?", "p", batch).Delete(&casbinPolicyRule{}).Error; err != nil {
			return err
		}
	}

	rows := make([]casbinPolicyRule, 0)
	seen := make(map[[7]string]struct{})
	for subject, policy := range subjectPolicies {
		for _, row := range buildCasbinPolicyRows(subject, policy) {
			key := [7]string{row.Ptype, row.V0, row.V1, row.V2, row.V3, row.V4, row.V5}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			rows = append(rows, row)
		}
	}
	// 清空权限同样推进版本，让其他实例及时丢弃已撤销的旧规则。
	if len(rows) == 0 {
		return defaultPolicyVersionStore.finishMutation(tx, targetVersion)
	}
	if err := tx.CreateInBatches(&rows, policyWriteBatchSize).Error; err != nil {
		return err
	}
	return defaultPolicyVersionStore.finishMutation(tx, targetVersion)
}

// buildCasbinPolicyRows 把主体及其权限条目转换为 casbin_rule 的 p 规则行，跳过空条目。
func buildCasbinPolicyRows(subject string, policy [][]string) []casbinPolicyRule {
	if subject == "" {
		return nil
	}
	rows := make([]casbinPolicyRule, 0, len(policy))
	for _, item := range policy {
		if len(item) == 0 {
			continue
		}
		row := casbinPolicyRule{Ptype: "p", V0: subject}
		if len(item) > 0 {
			row.V1 = item[0]
		}
		if len(item) > 1 {
			row.V2 = item[1]
		}
		if len(item) > 2 {
			row.V3 = item[2]
		}
		if len(item) > 3 {
			row.V4 = item[3]
		}
		if len(item) > 4 {
			row.V5 = item[4]
		}
		rows = append(rows, row)
	}
	return rows
}
