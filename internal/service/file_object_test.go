package service

import (
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

func TestEnsureFileObjectConflictPreservesStoredMetadata(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	stored := uploadFileObjectInput{
		StorageDriver: model.StorageDriverLocal,
		Hash:          "same-content",
		OwnerUID:      42,
		ObjectKey:     "existing.data",
		ETag:          "original",
	}
	first, err := createFileObject(db, stored)
	if err != nil {
		t.Fatal(err)
	}

	duplicate := stored
	duplicate.ObjectKey = "fresh.data"
	duplicate.ETag = "replacement"
	object, reused, err := ensureFileObject(db, duplicate)
	if err != nil || !reused || object == nil || object.ID != first.ID ||
		object.ObjectKey != first.ObjectKey || object.ETag != first.ETag ||
		!object.UpdatedAt.Equal(first.UpdatedAt.Time) {
		t.Fatalf("object=%+v reused=%v err=%v", object, reused, err)
	}

	if err := db.Model(first).Update("status", model.StorageStatusDeleteFailed).Error; err != nil {
		t.Fatal(err)
	}
	object, reused, err = ensureFileObject(db, duplicate)
	if object != nil || reused || !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Fatalf("object=%+v reused=%v err=%v", object, reused, err)
	}
	if err := db.First(first, first.ID).Error; err != nil || first.Status != model.StorageStatusDeleteFailed {
		t.Fatalf("stored object=%+v err=%v", first, err)
	}
}

func TestEnsureFileObjectReturnsDeadlockWithoutRequery(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	deadlock := &mysql.MySQLError{Number: 1213}
	reads := 0
	if err := db.Callback().Query().Before("gorm:query").Register("count_object_reads", func(tx *gorm.DB) {
		if tx.Statement.Table == "upload_file_objects" {
			reads++
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Create().Before("gorm:create").Register("inject_object_deadlock", func(tx *gorm.DB) {
		if tx.Statement.Table == "upload_file_objects" {
			_ = tx.AddError(deadlock)
		}
	}); err != nil {
		t.Fatal(err)
	}

	object, reused, err := ensureFileObject(db, uploadFileObjectInput{StorageDriver: model.StorageDriverLocal, Hash: "unique"})
	if !errors.Is(err, deadlock) || object != nil || reused || reads != 0 {
		t.Fatalf("object=%+v reused=%v err=%v reads=%d", object, reused, err, reads)
	}
}
