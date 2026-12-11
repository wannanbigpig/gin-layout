package casbinx

import (
	"github.com/casbin/casbin/v3"
	"github.com/casbin/casbin/v3/model"
	"github.com/casbin/casbin/v3/persist"
	gormadapter "github.com/casbin/gorm-adapter/v3"
	"gorm.io/gorm"
)

// newEnforcerFromDB 使用数据库策略适配器创建执行器，并开启策略变更自动保存。
func newEnforcerFromDB(m model.Model, db *gorm.DB) (*casbin.Enforcer, error) {
	adapter, err := newPolicyAdapter(db)
	if err != nil {
		return nil, err
	}

	enforcer, err := casbin.NewEnforcer(m, adapter)
	if err != nil {
		return nil, err
	}
	enforcer.EnableAutoSave(true)
	return enforcer, nil
}

// newPolicyAdapter 创建复用指定数据库连接的策略适配器，表结构由项目迁移维护。
func newPolicyAdapter(db *gorm.DB) (persist.Adapter, error) {
	gormadapter.TurnOffAutoMigrate(db)
	return gormadapter.NewAdapterByDB(db)
}
