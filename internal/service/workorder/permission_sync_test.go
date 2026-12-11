package workorder

import (
	"context"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// 旧候选基准使用相同游标。未安装模块的库可继续任岗，只安装了一部分的库必须报告错误。
func TestReconcileUninstalledAndPartialWorkflowSchema(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = raw.Close() })
	run := func() error {
		return db.Transaction(func(tx *gorm.DB) error {
			return reconcileInstalledWorkOrders(context.Background(), tx, []uint{8})
		})
	}
	if err := run(); err != nil {
		t.Fatalf("legacy schema: %v", err)
	}
	if err := db.Exec("CREATE TABLE workflow (id INTEGER PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	if err := run(); err == nil {
		t.Fatal("partially installed workflow must not suppress missing-table errors")
	}
}
