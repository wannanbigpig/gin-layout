package taskoutbox

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

func newOutboxDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if ok, err := Available(db); err != nil || ok {
		t.Fatalf("old schema available=%v err=%v", ok, err)
	}
	if err := db.AutoMigrate(&struct {
		model.TaskOutbox
		ID uint `gorm:"primaryKey;autoIncrement"`
	}{}); err != nil {
		t.Fatal(err)
	}
	if ok, err := Available(db); err != nil || !ok {
		t.Fatalf("migrated schema available=%v err=%v", ok, err)
	}
	return db
}

func putItem(t *testing.T, db *gorm.DB, kind, key string) model.TaskOutbox {
	t.Helper()
	item := model.TaskOutbox{RunID: 12, Kind: kind, DedupeKey: key, Payload: `{"event":42}`}
	if inserted, err := Put(db, &item); err != nil || !inserted || item.ID == 0 || item.Status != Pending {
		t.Fatalf("inserted=%v item=%+v err=%v", inserted, item, err)
	}
	return item
}

func readItem(t *testing.T, db *gorm.DB, id uint) model.TaskOutbox {
	t.Helper()
	var item model.TaskOutbox
	if err := db.First(&item, id).Error; err != nil {
		t.Fatal(err)
	}
	return item
}

func TestPutRollsBackAndRetainsSentReceipt(t *testing.T) {
	db := newOutboxDB(t)
	rollback := errors.New("rollback")
	if err := db.Transaction(func(tx *gorm.DB) error {
		putItem(t, tx, Publish, "same")
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	publish := putItem(t, db, Publish, "same")
	resolved := putItem(t, db, Resolved, "same")
	if err := Dispatch(t.Context(), db, publish.ID, func(_ context.Context, item model.TaskOutbox) error {
		if item.Status != Pending || item.Attempts != 1 || item.LeaseUntil == nil {
			t.Fatalf("claim=%+v", item)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := StopPublish(db, publish.RunID); err != nil {
		t.Fatal(err)
	}
	duplicate := model.TaskOutbox{RunID: 99, Kind: Publish, DedupeKey: "same", Payload: "different"}
	if inserted, err := Put(db, &duplicate); err != nil || inserted || duplicate.ID != publish.ID ||
		duplicate.RunID != publish.RunID || duplicate.Status != Sent || duplicate.Payload != publish.Payload || duplicate.NextAttemptAt != nil {
		t.Fatalf("duplicate=%+v inserted=%v err=%v", duplicate, inserted, err)
	}
	if item := readItem(t, db, resolved.ID); item.Status != Pending {
		t.Fatalf("unrelated notification was stopped: %+v", item)
	}
}

func TestStopPublishPreventsDeliveryAndLateAcknowledgement(t *testing.T) {
	db := newOutboxDB(t)
	ready := putItem(t, db, Publish, "queued")
	sending := putItem(t, db, Publish, "in-flight")
	notification := putItem(t, db, Resolved, "listener")
	rollback := errors.New("rejected cancellation")
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := StopPublish(tx, ready.RunID); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) || readItem(t, db, ready.ID).Status != Pending {
		t.Fatalf("cancellation was not rolled back: %v", err)
	}
	if err := Dispatch(t.Context(), db, sending.ID, func(ctx context.Context, item model.TaskOutbox) error {
		// 只有一个数据库连接，回调必须在认领事务提交后才能停止投递。
		return StopPublish(db.WithContext(ctx), item.RunID)
	}); err != nil {
		t.Fatal(err)
	}
	if err := Drain(t.Context(), db, func(_ context.Context, item model.TaskOutbox) error {
		if item.ID != notification.ID {
			t.Fatalf("canceled publish was sent: %+v", item)
		}
		return ErrStopped
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint{ready.ID, sending.ID, notification.ID} {
		if item := readItem(t, db, id); item.Status != Stopped || item.LeaseUntil != nil {
			t.Fatalf("expected stopped: %+v", item)
		}
	}
}

func TestExpiredFinalClaimDoesNotRetryAndListenerPanicIsIsolated(t *testing.T) {
	db := newOutboxDB(t)
	expired := putItem(t, db, Publish, "expired")
	if err := db.Model(&expired).Updates(map[string]any{
		"attempts": maxAttempts, "lease_until": time.Now().Add(-time.Minute),
	}).Error; err != nil {
		t.Fatal(err)
	}
	bad := putItem(t, db, Resolved, "panicking")
	good := putItem(t, db, Resolved, "other")
	err := Drain(t.Context(), db, func(_ context.Context, item model.TaskOutbox) error {
		switch item.ID {
		case expired.ID:
			t.Fatal("sent after the last permitted attempt")
		case bad.ID:
			panic("sensitive listener data")
		}
		return nil
	})
	if err == nil || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("unreported or unredacted panic: %v", err)
	}
	if item := readItem(t, db, expired.ID); item.Status != Failed || item.LeaseUntil != nil || item.LastError == "" {
		t.Fatalf("expired claim=%+v", item)
	}
	if item := readItem(t, db, bad.ID); item.Status != Pending || item.NextAttemptAt == nil || strings.Contains(item.LastError, "sensitive") {
		t.Fatalf("panicking listener=%+v", item)
	}
	if item := readItem(t, db, good.ID); item.Status != Sent {
		t.Fatalf("other listener=%+v", item)
	}
}

func TestDrainIsolatesFailuresAndCapsRetries(t *testing.T) {
	db := newOutboxDB(t)
	bad := putItem(t, db, Resolved, "a")
	good := putItem(t, db, Resolved, "b")
	failure := errors.New("sensitive delivery details")
	calls := 0
	send := func(_ context.Context, item model.TaskOutbox) error {
		if item.ID == good.ID {
			return nil
		}
		calls++
		return failure
	}
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err := Drain(t.Context(), db, send)
		if !errors.Is(err, failure) || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("expected a redacted failure, got %v", err)
		}
		item := readItem(t, db, bad.ID)
		if item.Attempts != attempt || item.LeaseUntil != nil || item.LastError == "" || strings.Contains(item.LastError, "sensitive") {
			t.Fatalf("attempt %d: %+v", attempt, item)
		}
		if err := Dispatch(t.Context(), db, bad.ID, send); err != nil || calls != attempt {
			t.Fatalf("unexpected immediate retry: calls=%d err=%v", calls, err)
		}
		if attempt < maxAttempts {
			if item.Status != Pending || item.NextAttemptAt == nil || !item.NextAttemptAt.After(time.Now()) {
				t.Fatalf("missing backoff: %+v", item)
			}
			if err := db.Model(&bad).Update("next_attempt_at", nil).Error; err != nil {
				t.Fatal(err)
			}
		} else if item.Status != Failed || item.NextAttemptAt != nil {
			t.Fatalf("exhausted item=%+v", item)
		}
	}
	if item := readItem(t, db, good.ID); item.Status != Sent || item.Attempts != 1 {
		t.Fatalf("healthy notification was blocked or duplicated: %+v", item)
	}
}

func TestConcurrentDispatchAndExpiredClaim(t *testing.T) {
	db := newOutboxDB(t)
	item := putItem(t, db, Publish, "lease")
	claimed, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- Dispatch(t.Context(), db, item.ID, func(ctx context.Context, _ model.TaskOutbox) error {
			close(claimed)
			select {
			case <-release:
				return ErrStopped
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case <-claimed:
	case err := <-done:
		t.Fatalf("dispatch did not claim: %v", err)
	}
	calls := 0
	send := func(context.Context, model.TaskOutbox) error { calls++; return nil }
	if err := Dispatch(t.Context(), db, item.ID, send); err != nil || calls != 0 {
		t.Fatalf("active lease reused: calls=%d err=%v", calls, err)
	}
	if err := db.Model(&item).Update("lease_until", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if err := Drain(t.Context(), db, send); err != nil || calls != 1 {
		t.Fatalf("expired lease not reclaimed: calls=%d err=%v", calls, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if final := readItem(t, db, item.ID); final.Status != Sent || final.Attempts != 2 || final.LeaseUntil != nil {
		t.Fatalf("late sender replaced current result: %+v", final)
	}
}
