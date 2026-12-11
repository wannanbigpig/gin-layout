package admin_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service"
)

func TestFileDeleteWaitsForConcurrentReferenceCommit(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	file := model.UploadFiles{UUID: fmt.Sprintf("%032x", time.Now().UnixNano()), OriginName: uniqueTestName("reference_lock"), StorageDriver: model.StorageDriverLocal, StorageStatus: model.StorageStatusStored}
	if err := db.Create(&file).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Where("file_id = ?", file.ID).Delete(&model.UploadFileReference{}).Error; err != nil {
			t.Error(err)
		}
		if err := db.Unscoped().Delete(&model.UploadFiles{}, file.ID).Error; err != nil {
			t.Error(err)
		}
	})
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := service.NewFileReferenceService(tx).BindReference("/admin/v1/file/"+file.UUID, "review_test", file.ID, "attachment"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db}).Delete(file.ID, 1, "", false)
	}()
	select {
	case err := <-done:
		t.Fatalf("delete must wait for pending reference transaction, got %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		var referenced *service.FileReferencedDeleteError
		if !errors.As(err, &referenced) {
			t.Fatalf("expected committed reference to prevent deletion, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("delete did not finish after reference commit")
	}
	var stored model.UploadFiles
	if err := db.First(&stored, file.ID).Error; err != nil {
		t.Fatalf("referenced file disappeared: %v", err)
	}

	releaseTx := db.Begin()
	if releaseTx.Error != nil {
		t.Fatal(releaseTx.Error)
	}
	defer releaseTx.Rollback()
	if err := service.NewFileReferenceService(releaseTx).ReplaceReference("/admin/v1/file/"+file.UUID, "", "review_test", file.ID, "attachment"); err != nil {
		t.Fatal(err)
	}
	go func() {
		done <- service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db}).Delete(file.ID, 1, "", false)
	}()
	select {
	case err := <-done:
		t.Fatalf("delete must wait for pending reference removal, got %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := releaseTx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected deletion after release commit, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("delete did not finish after reference release")
	}
}

// TestTrashDestroyWaitsForReferenceReleaseBeforeFirstRead 验证独立事务不会在解绑提交前建立引用读取快照。
func TestTrashDestroyWaitsForReferenceReleaseBeforeFirstRead(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	file := model.UploadFiles{UUID: fmt.Sprintf("%x", [16]byte(uuid.New())), OriginName: uniqueTestName("trash_unbind")}
	require.NoError(t, db.Create(&file).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Where("file_id = ?", file.ID).Delete(&model.UploadFileReference{}).Error)
		require.NoError(t, db.Unscoped().Delete(&file).Error)
	})
	fileURL := "/admin/v1/file/" + file.UUID
	require.NoError(t, service.NewFileReferenceService(db).BindReference(fileURL, "review_test", file.ID, "attachment"))
	require.NoError(t, db.Delete(&file).Error)
	released := db.Begin()
	require.NoError(t, released.Error)
	defer released.Rollback()
	require.NoError(t, service.NewFileReferenceService(released).ReleaseReference(fileURL, "review_test", file.ID, "attachment"))
	pool, err := db.DB()
	require.NoError(t, err)
	worker, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	require.NoError(t, err)
	started := make(chan struct{})
	require.NoError(t, worker.Callback().Update().Before("gorm:update").Register("test:trash_wait_for_unbind", func(tx *gorm.DB) {
		if tx.Statement.Table == "upload_file_references" {
			close(started)
		}
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: worker.WithContext(ctx)}).
			DestroyFromTrash(file.ID)
	}()
	awaitFileQuery(t, started)
	assertFileMutationWaits(t, done)
	require.NoError(t, released.Commit().Error)
	awaitFileMutation(t, done)
	require.ErrorIs(t, db.Unscoped().First(&model.UploadFiles{}, file.ID).Error, gorm.ErrRecordNotFound)
}

// TestFileDeletionReturnsCurrentReferencesInOuterTransaction 验证外层旧快照不会漏掉刚提交的业务引用。
func TestFileDeletionReturnsCurrentReferencesInOuterTransaction(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	for _, tc := range []struct {
		name      string
		trashOnly bool
	}{
		{name: "soft_delete"},
		{name: "destroy_from_trash", trashOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := model.UploadFiles{UUID: fmt.Sprintf("%x", [16]byte(uuid.New())), OriginName: uniqueTestName(tc.name)}
			require.NoError(t, db.Create(&file).Error)
			t.Cleanup(func() {
				require.NoError(t, db.Where("file_id = ?", file.ID).Delete(&model.UploadFileReference{}).Error)
				require.NoError(t, db.Unscoped().Delete(&file).Error)
			})
			if !tc.trashOnly {
				require.NoError(t, db.Delete(&file).Error)
			}
			var referenced *service.FileReferencedDeleteError
			err := db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
				refs, err := service.NewFileReferenceService(tx).ReferencesByFileID(file.ID)
				require.NoError(t, err)
				require.Empty(t, refs)
				writer := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(t.Context())})
				binder := service.NewFileReferenceService(db.WithContext(t.Context()))
				if !tc.trashOnly {
					require.NoError(t, writer.Restore(file.ID))
				}
				require.NoError(t, binder.BindReference("/admin/v1/file/"+file.UUID, "review_test", file.ID, "attachment"))
				deleter := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx})
				if tc.trashOnly {
					require.NoError(t, writer.Delete(file.ID, 1, "", true))
					return deleter.DestroyFromTrash(file.ID)
				}
				return deleter.Delete(file.ID, 1, "", false)
			}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
			require.ErrorAs(t, err, &referenced)
			require.Len(t, referenced.References, 1)
			require.Equal(t, file.ID, referenced.References[0].FileID)
			require.Equal(t, file.ID, referenced.References[0].OwnerID)
			var current model.UploadFiles
			require.NoError(t, db.Unscoped().First(&current, file.ID).Error)
			require.Equal(t, tc.trashOnly, current.DeletedAt != 0)
		})
	}
}

func TestFileReferenceReplacementAndBatchDeleteUseSameLockOrder(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	files := []model.UploadFiles{
		{UUID: fmt.Sprintf("%x", [16]byte(uuid.New())), OriginName: uniqueTestName("replace_old"), StorageDriver: model.StorageDriverLocal, StorageStatus: model.StorageStatusStored},
		{UUID: fmt.Sprintf("%x", [16]byte(uuid.New())), OriginName: uniqueTestName("replace_new"), StorageDriver: model.StorageDriverLocal, StorageStatus: model.StorageStatusStored},
	}
	if err := db.Create(&files).Error; err != nil {
		t.Fatal(err)
	}
	ids := []uint{files[0].ID, files[1].ID}
	t.Cleanup(func() {
		if err := db.Where("file_id IN ?", ids).Delete(&model.UploadFileReference{}).Error; err != nil {
			t.Error(err)
		}
		if err := db.Unscoped().Delete(&model.UploadFiles{}, ids).Error; err != nil {
			t.Error(err)
		}
	})

	oldURL := "/admin/v1/file/" + files[0].UUID
	newURL := "/admin/v1/file/" + files[1].UUID
	refs := service.NewFileReferenceService(db)
	if err := refs.BindReference(oldURL, "review_test", files[0].ID, "attachment"); err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	deleteDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	replaceDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	filesLocked := make(chan struct{})
	replacementLookup := make(chan struct{})
	if err := deleteDB.Callback().Query().Before("gorm:query").Register("test:batch_files_locked", func(tx *gorm.DB) {
		if tx.Statement.Table == "upload_file_references" {
			// 批量删除已锁文件，此时再让换绑进入新文件查询。
			close(filesLocked)
			select {
			case <-replacementLookup:
			case <-ctx.Done():
				_ = tx.AddError(ctx.Err())
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := replaceDB.Callback().Query().Before("gorm:query").Register("test:new_reference_file_lookup", func(tx *gorm.DB) {
		if tx.Statement.Table == "upload_files" {
			close(replacementLookup)
		}
	}); err != nil {
		t.Fatal(err)
	}

	type deleteOutcome struct {
		result *service.FileBatchDeleteResult
		err    error
	}
	deleted := make(chan deleteOutcome, 1)
	go func() {
		svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: deleteDB.WithContext(ctx)})
		result, err := svc.BatchDelete(ids, 1, "", false)
		deleted <- deleteOutcome{result: result, err: err}
	}()
	select {
	case <-filesLocked:
	case outcome := <-deleted:
		t.Fatalf("batch delete ended before checking references: %+v", outcome)
	case <-ctx.Done():
		t.Fatal("batch delete did not acquire file locks")
	}
	err = service.NewFileReferenceService(replaceDB.WithContext(ctx)).ReplaceReference(oldURL, newURL, "review_test", files[0].ID, "attachment")
	var missing *e.BusinessError
	if !errors.As(err, &missing) || missing.GetCode() != e.NotFound {
		t.Fatalf("replacement should reject the deleted target file, got %v", err)
	}
	select {
	case outcome := <-deleted:
		if outcome.err != nil || outcome.result == nil || outcome.result.Deleted != 1 || outcome.result.Failed != 1 {
			t.Fatalf("expected only the unreferenced target to be deleted: %+v, %v", outcome.result, outcome.err)
		}
	case <-ctx.Done():
		t.Fatal("batch delete did not complete")
	}
	oldRefs, err := refs.ReferencesByFileID(files[0].ID)
	if err != nil || len(oldRefs) != 1 {
		t.Fatalf("failed replacement must preserve the old reference: %+v, %v", oldRefs, err)
	}

	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
	if err := svc.Restore(files[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(files[0].ID, 1, "", true); err != nil {
		t.Fatal(err)
	}
	if err := refs.ReplaceReference(oldURL, newURL, "review_test", files[0].ID, "attachment"); err != nil {
		t.Fatal(err)
	}
	oldRefs, err = refs.ReferencesByFileID(files[0].ID)
	if err != nil || len(oldRefs) != 0 {
		t.Fatalf("replacement must release the old soft-deleted file: %+v, %v", oldRefs, err)
	}
	newRefs, err := refs.ReferencesByFileID(files[1].ID)
	if err != nil || len(newRefs) != 1 || newRefs[0].OwnerID != files[0].ID {
		t.Fatalf("replacement must bind the target to the same owner: %+v, %v", newRefs, err)
	}
}

// TestTrashDestroyAndBindReferenceUseSameFileIndexOrder 验证按 UUID 绑引用和按 ID 彻底删除只等待同一文件。
func TestTrashDestroyAndBindReferenceUseSameFileIndexOrder(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	file := model.UploadFiles{UUID: fmt.Sprintf("%x", [16]byte(uuid.New())), OriginName: uniqueTestName("trash_reference_index")}
	require.NoError(t, db.Create(&file).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Where("file_id = ?", file.ID).Delete(&model.UploadFileReference{}).Error)
		require.NoError(t, db.Unscoped().Delete(&file).Error)
	})
	require.NoError(t, db.Delete(&file).Error)

	pool, err := db.DB()
	require.NoError(t, err)
	worker, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	beforeDelete, beforeBind, allowDelete := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var resumed sync.Once
	resumeDelete := func() { resumed.Do(func() { close(allowDelete) }) }
	defer resumeDelete()
	require.NoError(t, worker.Callback().Delete().Before("gorm:delete").Register("test:before_trash_hard_delete", func(tx *gorm.DB) {
		if tx.Statement.Table == "upload_files" {
			close(beforeDelete)
			select {
			case <-allowDelete:
			case <-ctx.Done():
				_ = tx.AddError(ctx.Err())
			}
		}
	}))
	require.NoError(t, worker.Callback().Query().Before("gorm:query").Register("test:before_bind_file_uuid", func(tx *gorm.DB) {
		if _, locking := tx.Statement.Clauses["FOR"]; tx.Statement.Table == "upload_files" && locking {
			close(beforeBind)
		}
	}))

	deleteDone, bindDone := make(chan error, 1), make(chan error, 1)
	go func() {
		deleteDone <- service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: worker.WithContext(ctx)}).DestroyFromTrash(file.ID)
	}()
	awaitFileQuery(t, beforeDelete)
	go func() {
		bindDone <- service.NewFileReferenceService(worker.WithContext(ctx)).
			BindReference("/admin/v1/file/"+file.UUID, "review_test", file.ID, "attachment")
	}()
	awaitFileQuery(t, beforeBind)
	assertFileMutationWaits(t, bindDone)
	resumeDelete()
	awaitFileMutation(t, deleteDone)

	select {
	case err := <-bindDone:
		var missing *e.BusinessError
		require.ErrorAs(t, err, &missing)
		require.Equal(t, e.NotFound, missing.GetCode())
	case <-ctx.Done():
		t.Fatal("文件引用绑定未在彻底删除后结束")
	}
}

// TestPermanentFileDeletionPreservesMissingRecordInOuterTransaction 验证旧快照的缺失结果和其他 UUID 的插入。
func TestPermanentFileDeletionPreservesMissingRecordInOuterTransaction(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	for _, tc := range []struct {
		name      string
		trashOnly bool
		destroy   func(*service.FileResourceService, uint) error
	}{
		{name: "expired", destroy: (*service.FileResourceService).Destroy},
		{name: "trash", trashOnly: true, destroy: (*service.FileResourceService).DestroyFromTrash},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := fmt.Sprintf("%x", [16]byte(uuid.New()))[:24]
			file := model.UploadFiles{UUID: prefix + "20000000", OriginName: uniqueTestName("destroy_old")}
			neighbor := model.UploadFiles{UUID: prefix + "80000000", OriginName: uniqueTestName("destroy_neighbor")}
			unrelated := model.UploadFiles{UUID: prefix + "50000000", OriginName: uniqueTestName("destroy_unrelated")}
			t.Cleanup(func() {
				require.NoError(t, db.Unscoped().Where("uuid IN ?", []string{file.UUID, neighbor.UUID, unrelated.UUID}).Delete(&model.UploadFiles{}).Error)
			})
			require.NoError(t, db.Create(&file).Error)
			require.NoError(t, db.Create(&neighbor).Error)
			if tc.trashOnly {
				require.NoError(t, db.Delete(&file).Error)
			}

			tx := db.WithContext(t.Context()).Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
			require.NoError(t, tx.Error)
			defer tx.Rollback()
			require.NoError(t, tx.Unscoped().First(&model.UploadFiles{}, file.ID).Error)

			writer := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
			outer := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx})
			require.NoError(t, tc.destroy(writer, file.ID))
			require.ErrorIs(t, tc.destroy(outer, file.ID), gorm.ErrRecordNotFound)
			// UUID 位于原文件和相邻文件之间，插入不能等待调用方提交旧快照。
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			require.NoError(t, db.WithContext(ctx).Create(&unrelated).Error)
			require.NoError(t, tx.Rollback().Error)

			var missing *e.BusinessError
			require.ErrorAs(t, tc.destroy(writer, file.ID), &missing)
			require.Equal(t, e.NotFound, missing.GetCode())
		})
	}
}
