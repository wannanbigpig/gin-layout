package access

import (
	"errors"
	"slices"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestPermissionCallbacksOnlyDispatchCommittedChanges(t *testing.T) {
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
	var sent []string
	queue := func(tx *gorm.DB, name string) {
		AfterPermissionCommit(tx.Statement.Context, func() { sent = append(sent, name) })
	}
	fail := errors.New("roll back")
	for _, rollback := range []bool{true, false} {
		err := runWithPermissionCallbacks(db, func(tx *gorm.DB) error {
			queue(tx, "outer")
			err := runWithPermissionCallbacks(tx, func(savepoint *gorm.DB) error { queue(savepoint, "discarded"); return fail })
			if !errors.Is(err, fail) {
				t.Fatalf("unexpected savepoint result: %v", err)
			}
			func() {
				defer func() {
					if got := recover(); got != fail {
						t.Fatalf("unexpected panic: %v", got)
					}
				}()
				_ = runWithPermissionCallbacks(tx, func(savepoint *gorm.DB) error {
					queue(savepoint, "panicked")
					panic(fail)
				})
			}()
			if err := runWithPermissionCallbacks(tx, func(savepoint *gorm.DB) error { queue(savepoint, "inner"); return nil }); err != nil {
				return err
			}
			if len(sent) != 0 {
				t.Fatalf("notified before commit: %v", sent)
			}
			if rollback {
				return fail
			}
			return nil
		})
		if rollback && (!errors.Is(err, fail) || len(sent) != 0) {
			t.Fatalf("rolled back transaction: %v %v", err, sent)
		}
		if !rollback && (err != nil || !slices.Equal(sent, []string{"outer", "inner"})) {
			t.Fatalf("committed transaction: %v %v", err, sent)
		}
	}
}
