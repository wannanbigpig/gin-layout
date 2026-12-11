package access

import (
	"context"

	"gorm.io/gorm"

	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
)

// RunInTransaction 在同一数据库事务中执行回调，回调返回错误时回滚本次写入。
func RunInTransaction(db *gorm.DB, fn func(tx *gorm.DB) error) error {
	return db.Transaction(fn)
}

// RunPermissionTransaction 在读取授权关系前锁定权限版本，关系变更与策略重建使用同一快照。
func RunPermissionTransaction(db *gorm.DB, fn func(tx *gorm.DB) error) error {
	return runWithPermissionCallbacks(db, func(tx *gorm.DB) error {
		if err := casbinx.LockPermissionMutation(tx); err != nil {
			return err
		}
		return fn(tx)
	})
}

type permissionCallbacksKey struct{}

// AfterPermissionCommit 将站内消息的实时推送放到授权事务成功提交之后。
// 外部事务如未提供回调上下文，收件人仍可从站内信读取事务内持久化的通知。
func AfterPermissionCommit(ctx context.Context, dispatch func()) {
	if callbacks, ok := ctx.Value(permissionCallbacksKey{}).(*[]func()); ok && dispatch != nil {
		*callbacks = append(*callbacks, dispatch)
	}
}

func runWithPermissionCallbacks(db *gorm.DB, fn func(*gorm.DB) error) error {
	// 调用方已有事务时，它持有提交决定；不能在释放 savepoint 时向客户端推送。
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested {
		callbacks, ok := db.Statement.Context.Value(permissionCallbacksKey{}).(*[]func())
		if !ok {
			return db.Transaction(fn)
		}
		// 子事务使用自己的回调列表，发生错误或 panic 时随 savepoint 回滚。
		var local []func()
		ctx := context.WithValue(db.Statement.Context, permissionCallbacksKey{}, &local)
		if err := db.WithContext(ctx).Transaction(fn); err != nil {
			return err
		}
		*callbacks = append(*callbacks, local...)
		return nil
	}
	var callbacks []func()
	ctx := context.WithValue(db.Statement.Context, permissionCallbacksKey{}, &callbacks)
	if err := db.WithContext(ctx).Transaction(fn); err != nil {
		return err
	}
	for _, dispatch := range callbacks {
		dispatch()
	}
	return nil
}
