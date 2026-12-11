package admin_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func createRestoreTestFolder(t *testing.T, db *gorm.DB, name, path string, parentID uint, deleted bool) model.UploadFileFolder {
	t.Helper()
	folder := model.UploadFileFolder{Name: name, LogicalPath: path, ParentID: parentID}
	if deleted {
		folder.DeletedAt = 1
	}
	require.NoError(t, db.Create(&folder).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&folder).Error) })
	return folder
}

func createRestoreTestFile(t *testing.T, db *gorm.DB, folder model.UploadFileFolder, name, displayName string, deleted bool) model.UploadFiles {
	t.Helper()
	file := model.UploadFiles{
		FolderID: folder.ID, LogicalPath: folder.LogicalPath, OriginName: name, DisplayName: displayName,
		UUID: fmt.Sprintf("%x", [16]byte(uuid.New())),
	}
	if deleted {
		file.DeletedAt = 1
	}
	require.NoError(t, db.Create(&file).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&file).Error) })
	return file
}

// TestRestoreFileNameUsesCurrentOccupancy 验证外层旧快照中的文件不会与自己重名，新提交的同名文件仍参与编号。
func TestRestoreFileNameUsesCurrentOccupancy(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	for _, tc := range []struct {
		name           string
		deletedBy      uint
		displayName    string
		occupied       []string
		releaseOldName bool
		wantName       string
		wantDisplay    string
	}{
		{name: "only_self", deletedBy: 17, displayName: "notes.txt", wantName: "notes.txt", wantDisplay: "notes.txt"},
		{name: "only_self_deleted_without_operator", displayName: "notes.txt", wantName: "notes.txt", wantDisplay: "notes.txt"},
		{name: "original_and_first_suffix_occupied", deletedBy: 17, displayName: "notes.txt", occupied: []string{"NOTES.TXT", "NOTES (1).TXT"}, wantName: "notes (2).txt", wantDisplay: "notes (2).txt"},
		{name: "custom_display_name", deletedBy: 17, displayName: "会议纪要", occupied: []string{"notes.txt"}, wantName: "notes (1).txt", wantDisplay: "会议纪要"},
		{name: "name_released_after_snapshot", deletedBy: 17, displayName: "notes.txt", releaseOldName: true, wantName: "notes.txt", wantDisplay: "notes.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := uniqueTestName("restore_name")
			folder := createRestoreTestFolder(t, db, name, "/"+name, 0, false)
			target := createRestoreTestFile(t, db, folder, "notes.txt", tc.displayName, false)
			other := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(t.Context())})
			oldOccupantID := target.ID
			if tc.releaseOldName {
				require.NoError(t, other.Delete(target.ID, tc.deletedBy, "restore fixture", false))
				oldOccupant := createRestoreTestFile(t, db, folder, target.OriginName, target.OriginName, false)
				oldOccupantID = oldOccupant.ID
			}
			reader, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
			require.NoError(t, err)
			fileLockReads := 0
			require.NoError(t, reader.Callback().Query().Before("gorm:query").Register("count_restore_file_lock_reads", func(tx *gorm.DB) {
				if _, locking := tx.Statement.Clauses["FOR"]; locking && tx.Statement.Table == target.TableName() {
					fileLockReads++
				}
			}))
			err = reader.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
				var snapshot model.UploadFiles
				require.NoError(t, tx.First(&snapshot, oldOccupantID).Error)
				require.Zero(t, snapshot.DeletedAt)
				require.NoError(t, other.Delete(oldOccupantID, tc.deletedBy, "restore fixture", false))
				for _, occupiedName := range tc.occupied {
					createRestoreTestFile(t, db, folder, occupiedName, occupiedName, false)
				}
				var snapshotIDs []uint
				require.NoError(t, tx.Model(&model.UploadFiles{}).Where("folder_id = ?", folder.ID).Pluck("id", &snapshotIDs).Error)
				require.Equal(t, []uint{oldOccupantID}, snapshotIDs)
				return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx}).Restore(target.ID)
			}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
			require.NoError(t, err)
			if tc.deletedBy == 0 {
				require.Equal(t, 1, fileLockReads)
			} else {
				require.Zero(t, fileLockReads)
			}
			var restored model.UploadFiles
			require.NoError(t, db.First(&restored, target.ID).Error)
			require.Equal(t, tc.wantName, restored.OriginName)
			require.Equal(t, tc.wantDisplay, restored.DisplayName)
			require.Equal(t, folder.LogicalPath, restored.LogicalPath)
			require.Zero(t, restored.DeletedBy)
			require.Empty(t, restored.DeletedReason)
		})
	}
}

// TestRestoreKeepsNotFoundInOuterSnapshot 验证旧快照仍显示的回收站文件已恢复或已彻底删除时，恢复返回原错误。
func TestRestoreKeepsNotFoundInOuterSnapshot(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	name := uniqueTestName("restore_not_found")
	folder := createRestoreTestFolder(t, db, name, "/"+name, 0, false)
	restored := createRestoreTestFile(t, db, folder, "restored.txt", "restored.txt", true)
	removed := createRestoreTestFile(t, db, folder, "removed.txt", "removed.txt", true)
	other := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(t.Context())})
	require.NoError(t, db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		var snapshot []model.UploadFiles
		require.NoError(t, tx.Unscoped().Where("folder_id = ? AND deleted_at <> 0", folder.ID).Find(&snapshot).Error)
		require.Len(t, snapshot, 2)
		require.NoError(t, other.Restore(restored.ID))
		require.NoError(t, other.DestroyFromTrash(removed.ID))
		svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx})
		for _, id := range []uint{restored.ID, removed.ID} {
			var missing *e.BusinessError
			require.ErrorAs(t, svc.Restore(id), &missing)
			require.Equal(t, e.NotFound, missing.GetCode())
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}))
}

// TestRestoreRollsBackWhenNumberedNamesAreExhausted 验证编号用尽时，外层提交也不会清掉原删除信息。
func TestRestoreRollsBackWhenNumberedNamesAreExhausted(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	name := uniqueTestName("restore_exhausted")
	folder := createRestoreTestFolder(t, db, name, "/"+name, 0, false)
	target := createRestoreTestFile(t, db, folder, "notes.txt", "notes.txt", false)
	other := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(t.Context())})
	require.NoError(t, other.Delete(target.ID, 17, "original reason", false))
	var before model.UploadFiles
	require.NoError(t, db.Unscoped().First(&before, target.ID).Error)

	occupied := make([]model.UploadFiles, 0, 101)
	for i := 0; i <= 100; i++ {
		fileName := "notes.txt"
		if i > 0 {
			fileName = fmt.Sprintf("notes (%d).txt", i)
		}
		occupied = append(occupied, model.UploadFiles{
			FolderID: folder.ID, LogicalPath: folder.LogicalPath, OriginName: fileName, DisplayName: fileName,
			UUID: fmt.Sprintf("%x", [16]byte(uuid.New())),
		})
	}
	require.NoError(t, db.Create(&occupied).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("folder_id = ? AND id <> ?", folder.ID, target.ID).Delete(&model.UploadFiles{}).Error)
	})

	require.NoError(t, db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		var snapshot model.UploadFiles
		require.NoError(t, tx.Unscoped().First(&snapshot, target.ID).Error)
		var nameError *e.BusinessError
		svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx})
		require.ErrorAs(t, svc.Restore(target.ID), &nameError)
		require.Equal(t, e.FileNameExists, nameError.GetCode())
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}))
	var after model.UploadFiles
	require.NoError(t, db.Unscoped().First(&after, target.ID).Error)
	require.Equal(t, before.DeletedAt, after.DeletedAt)
	require.Equal(t, before.DeletedBy, after.DeletedBy)
	require.Equal(t, before.DeletedReason, after.DeletedReason)
	require.Equal(t, before.OriginName, after.OriginName)
}

// TestConcurrentRestoreFilesFromOuterSnapshots 验证两个旧快照都没看到活动文件时，仍由唯一索引裁定原名并为另一份编号。
func TestConcurrentRestoreFilesFromOuterSnapshots(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	name := uniqueTestName("restore_outer_race")
	folder := createRestoreTestFolder(t, db, name, "/"+name, 0, false)
	first := createRestoreTestFile(t, db, folder, "notes.txt", "notes.txt", true)
	second := createRestoreTestFile(t, db, folder, "notes.txt", "notes.txt", true)
	ids := []uint{first.ID, second.ID}
	require.NoError(t, db.Unscoped().Model(&model.UploadFiles{}).Where("id IN ?", ids).UpdateColumn("deleted_by", 17).Error)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready := make(chan struct{}, len(ids))
	start := make(chan struct{})
	results := make(chan error, len(ids))
	for _, id := range ids {
		go func() {
			results <- db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				var active int64
				if err := tx.Model(&model.UploadFiles{}).Where("folder_id = ?", folder.ID).Count(&active).Error; err != nil {
					return err
				}
				if active != 0 {
					return fmt.Errorf("expected no active files in the snapshot, got %d", active)
				}
				ready <- struct{}{}
				select {
				case <-start:
				case <-ctx.Done():
					return ctx.Err()
				}
				return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx}).Restore(id)
			}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		}()
	}
	for range ids {
		select {
		case <-ready:
		case err := <-results:
			t.Fatalf("failed to establish both snapshots: %v", err)
		case <-ctx.Done():
			t.Fatal("did not establish both snapshots")
		}
	}
	close(start)
	for range ids {
		select {
		case err := <-results:
			require.NoError(t, err)
		case <-ctx.Done():
			t.Fatal("both restores did not finish")
		}
	}
	var files []model.UploadFiles
	require.NoError(t, db.Where("id IN ?", ids).Find(&files).Error)
	require.Len(t, files, 2)
	require.ElementsMatch(t, []string{"notes.txt", "notes (1).txt"}, []string{files[0].OriginName, files[1].OriginName})
	for _, file := range files {
		require.Equal(t, file.OriginName, file.DisplayName)
	}
}

// TestRestoreChildUsesCurrentParentPath 验证同事务已恢复的父目录可直接读，其他事务先恢复仍能读取最新路径。
func TestRestoreChildUsesCurrentParentPath(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	for _, tc := range []struct {
		name            string
		otherRestores   bool
		parentRefreshes int
	}{
		{name: "own_transaction"},
		{name: "other_transaction", otherRestores: true, parentRefreshes: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := uniqueTestName("restore_parent")
			parent := createRestoreTestFolder(t, db, name, "/"+name, 0, true)
			child := createRestoreTestFolder(t, db, "child", parent.LogicalPath+"/child", parent.ID, true)
			createRestoreTestFolder(t, db, name, parent.LogicalPath, 0, false)
			target := createRestoreTestFile(t, db, child, "child.txt", "", true)
			otherFile := createRestoreTestFile(t, db, parent, "parent.txt", "", true)

			reader, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
			require.NoError(t, err)
			folderLockReads, parentRefreshes := 0, 0
			wantParentPath := parent.LogicalPath + " (1)"
			var committedParent model.UploadFileFolder
			require.NoError(t, reader.Callback().Query().Before("gorm:query").Register("count_restore_folder_lock_reads", func(tx *gorm.DB) {
				if _, locking := tx.Statement.Clauses["FOR"]; locking && tx.Statement.Table == parent.TableName() {
					folderLockReads++
				}
			}))
			require.NoError(t, reader.Callback().Raw().Before("gorm:raw").Register("count_restore_parent_refreshes", func(tx *gorm.DB) {
				if strings.Contains(tx.Statement.SQL.String(), "SET updated_by = updated_by ^ 1") &&
					len(tx.Statement.Vars) == 1 && tx.Statement.Vars[0] == parent.ID {
					parentRefreshes++
				}
			}))
			err = reader.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
				var snapshot model.UploadFileFolder
				require.NoError(t, tx.Unscoped().First(&snapshot, parent.ID).Error)
				require.Equal(t, parent.DeletedAt, snapshot.DeletedAt)
				if tc.otherRestores {
					// 并行事务先恢复并改名，当前事务的普通读仍看得到原来的软删除状态。
					other := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(t.Context())})
					require.NoError(t, other.Restore(otherFile.ID))
					newParentName := name + "_current"
					_, err := other.UpdateFolder(&form.FileFolderUpdate{ID: parent.ID, Name: newParentName}, 73)
					require.NoError(t, err)
					wantParentPath = "/" + newParentName
					require.NoError(t, db.First(&committedParent, parent.ID).Error)
					require.NoError(t, tx.Unscoped().First(&snapshot, parent.ID).Error)
					require.Equal(t, parent.DeletedAt, snapshot.DeletedAt)
				}
				svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx})
				return svc.Restore(target.ID)
			}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
			require.NoError(t, err)
			require.Zero(t, folderLockReads)
			require.Equal(t, tc.parentRefreshes, parentRefreshes)
			wantPath := wantParentPath + "/child"
			var restoredFolder model.UploadFileFolder
			var restoredFile model.UploadFiles
			require.NoError(t, db.First(&restoredFolder, child.ID).Error)
			require.NoError(t, db.First(&restoredFile, target.ID).Error)
			require.Equal(t, wantPath, restoredFolder.LogicalPath)
			require.Equal(t, wantPath, restoredFile.LogicalPath)
			var otherAfter model.UploadFiles
			require.NoError(t, db.Unscoped().First(&otherAfter, otherFile.ID).Error)
			require.Equal(t, wantParentPath, otherAfter.LogicalPath)
			require.Equal(t, tc.otherRestores, otherAfter.DeletedAt == 0)
			if tc.otherRestores {
				var parentAfter model.UploadFileFolder
				require.NoError(t, db.First(&parentAfter, parent.ID).Error)
				require.Equal(t, committedParent.UpdatedBy, parentAfter.UpdatedBy)
				require.True(t, committedParent.UpdatedAt.Time.Equal(parentAfter.UpdatedAt.Time))
			}
		})
	}
}

// TestConcurrentRestoreFilesFromDeletedFolder 同目录下并发恢复两个同名文件，验证目录先写和按名保留两份文件。
func TestConcurrentRestoreFilesFromDeletedFolder(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	name := uniqueTestName("restore_same_folder")
	folder := createRestoreTestFolder(t, db, name, "/"+name, 0, true)
	createRestoreTestFolder(t, db, name, folder.LogicalPath, 0, false)
	first := createRestoreTestFile(t, db, folder, "notes.txt", "first note", true)
	second := createRestoreTestFile(t, db, folder, "notes.txt", "second note", true)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	startingDirectoryWrite := make(chan struct{}, 2)
	release := make(chan struct{})
	results := make(chan error, 2)
	var lockingReads atomic.Int32
	for _, file := range []model.UploadFiles{first, second} {
		actor, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
		require.NoError(t, err)
		require.NoError(t, actor.Callback().Query().Before("gorm:query").Register("restore_count_locking_read", func(tx *gorm.DB) {
			if _, locking := tx.Statement.Clauses["FOR"]; locking {
				lockingReads.Add(1)
			}
		}))
		directoryWriteStarted := false
		require.NoError(t, actor.Callback().Raw().Before("gorm:raw").Register("restore_wait_at_first_directory_write", func(tx *gorm.DB) {
			if directoryWriteStarted || !strings.HasPrefix(tx.Statement.SQL.String(), "UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id") {
				return
			}
			directoryWriteStarted = true
			startingDirectoryWrite <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				tx.AddError(ctx.Err())
			}
		}))
		go func() {
			svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: actor.WithContext(ctx)})
			results <- svc.Restore(file.ID)
		}()
	}
	for range 2 {
		select {
		case <-startingDirectoryWrite:
		case <-ctx.Done():
			t.Fatal("both restores did not reach the first directory write")
		}
	}
	close(release)
	for range 2 {
		select {
		case err := <-results:
			require.NoError(t, err)
		case <-ctx.Done():
			t.Fatal("both restores did not finish")
		}
	}
	require.Zero(t, lockingReads.Load())
	var restored []model.UploadFiles
	require.NoError(t, db.Where("folder_id = ?", folder.ID).Order("id ASC").Find(&restored).Error)
	require.Len(t, restored, 2)
	require.ElementsMatch(t, []string{"notes.txt", "notes (1).txt"}, []string{restored[0].OriginName, restored[1].OriginName})
	require.Equal(t, first.DisplayName, restored[0].DisplayName)
	require.Equal(t, second.DisplayName, restored[1].DisplayName)
	for _, file := range restored {
		require.Equal(t, folder.LogicalPath+" (1)", file.LogicalPath)
	}
}

// TestRestoreWaitsForFolderDeletion 验证预查仍是活动文件时会等待删除提交，并重新取得实际需要写入的子树范围。
func TestRestoreWaitsForFolderDeletion(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	name := uniqueTestName("restore_delete_wait")
	folder := createRestoreTestFolder(t, db, name, "/"+name, 0, false)
	child := createRestoreTestFolder(t, db, "child", folder.LogicalPath+"/child", folder.ID, false)
	target := createRestoreTestFile(t, db, folder, "notes.txt", "notes.txt", false)
	other := createRestoreTestFile(t, db, child, "other.txt", "other.txt", false)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	writer := db.WithContext(ctx).Begin()
	require.NoError(t, writer.Error)
	defer writer.Rollback()
	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: writer})
	require.NoError(t, svc.DeleteFolder(folder.ID, 1, "test delete"))
	reader, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
	require.NoError(t, err)
	var directoryWrites, fileWrites atomic.Int32
	started := make(chan struct{})
	require.NoError(t, reader.Callback().Raw().Before("gorm:raw").Register("restore_observe_directory_write", func(tx *gorm.DB) {
		sql := tx.Statement.SQL.String()
		if strings.HasPrefix(sql, "UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id") {
			directoryWrites.Add(1)
		}
		if strings.HasPrefix(sql, "UPDATE upload_files FORCE INDEX (PRIMARY) SET id = id") && fileWrites.Add(1) == 1 {
			close(started)
		}
	}))
	result := make(chan error, 1)
	go func() {
		svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: reader.WithContext(ctx)})
		result <- svc.Restore(target.ID)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("restore did not reach the first file write")
	}
	select {
	case err := <-result:
		t.Fatalf("restore finished before the directory deletion committed: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	require.NoError(t, writer.Commit().Error)
	select {
	case err := <-result:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("restore did not finish after the directory deletion committed")
	}
	require.EqualValues(t, 1, directoryWrites.Load())
	require.EqualValues(t, 2, fileWrites.Load())
	var restored model.UploadFiles
	require.NoError(t, db.First(&restored, target.ID).Error)
	require.Equal(t, folder.LogicalPath, restored.LogicalPath)
	require.Zero(t, restored.DeletedBy)
	require.Empty(t, restored.DeletedReason)
	var untouched model.UploadFiles
	require.NoError(t, db.Unscoped().First(&untouched, other.ID).Error)
	require.NotZero(t, untouched.DeletedAt)
	require.Equal(t, child.LogicalPath, untouched.LogicalPath)
}

// TestRestoreInActiveFolderDoesNotWaitForAncestor 验证全活动目录链不与先锁父目录的删除事务争抢目录行。
func TestRestoreInActiveFolderDoesNotWaitForAncestor(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	childName, parentName := uniqueTestName("older_child"), uniqueTestName("newer_parent")
	child := createRestoreTestFolder(t, db, childName, "/"+childName, 0, false)
	parent := createRestoreTestFolder(t, db, parentName, "/"+parentName, 0, false)
	mover := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
	_, err = mover.MoveFolder(&form.FileFolderMove{ID: child.ID, ParentID: parent.ID}, 1)
	require.NoError(t, err)
	child.LogicalPath = parent.LogicalPath + "/" + childName
	file := createRestoreTestFile(t, db, child, "notes.txt", "notes.txt", true)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	deleter := db.WithContext(ctx).Begin()
	require.NoError(t, deleter.Error)
	defer deleter.Rollback()
	// Hold only the ancestor. The direct folder is part of the restore transaction's write scope.
	require.NoError(t, deleter.Exec("UPDATE upload_file_folders SET id = id WHERE id = ?", parent.ID).Error)
	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(ctx)})
	require.NoError(t, svc.Restore(file.ID))
	var restored model.UploadFiles
	require.NoError(t, db.First(&restored, file.ID).Error)
	require.Equal(t, child.LogicalPath, restored.LogicalPath)
	deletion := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: deleter})
	require.NoError(t, deletion.DeleteFolder(parent.ID, 1, "test delete"))
	require.NoError(t, deleter.Commit().Error)
	var removed model.UploadFiles
	require.NoError(t, db.Unscoped().First(&removed, file.ID).Error)
	require.NotZero(t, removed.DeletedAt)
}

// TestRestoreWaitsForActiveParentRename 验证先等待直接父目录提交改名，然后用新路径恢复较旧的子目录。
func TestRestoreWaitsForActiveParentRename(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	childName, parentName := uniqueTestName("rename_older_child"), uniqueTestName("rename_newer_parent")
	child := createRestoreTestFolder(t, db, childName, "/"+childName, 0, false)
	parent := createRestoreTestFolder(t, db, parentName, "/"+parentName, 0, false)
	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
	_, err = svc.MoveFolder(&form.FileFolderMove{ID: child.ID, ParentID: parent.ID}, 1)
	require.NoError(t, err)
	child.LogicalPath = parent.LogicalPath + "/" + childName
	file := createRestoreTestFile(t, db, child, "notes.txt", "notes.txt", false)
	require.NoError(t, svc.DeleteFolder(child.ID, 1, "test delete"))

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	writer := db.WithContext(ctx).Begin()
	require.NoError(t, writer.Error)
	defer writer.Rollback()
	renamer := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: writer})
	newParentName := parentName + "-renamed"
	_, err = renamer.UpdateFolder(&form.FileFolderUpdate{ID: parent.ID, Name: newParentName}, 1)
	require.NoError(t, err)
	reader, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
	require.NoError(t, err)
	firstDirectoryWrite := make(chan []any, 1)
	observed := false
	require.NoError(t, reader.Callback().Raw().Before("gorm:raw").Register("restore_observe_parent_write", func(tx *gorm.DB) {
		if !observed && strings.HasPrefix(tx.Statement.SQL.String(), "UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id") {
			observed = true
			firstDirectoryWrite <- append([]any(nil), tx.Statement.Vars...)
		}
	}))
	result := make(chan error, 1)
	go func() {
		svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: reader.WithContext(ctx)})
		result <- svc.Restore(file.ID)
	}()
	select {
	case ids := <-firstDirectoryWrite:
		require.Equal(t, []any{child.ID, parent.ID}, ids)
	case <-ctx.Done():
		t.Fatal("restore did not reach the active parent write")
	}
	require.NoError(t, writer.Commit().Error)
	select {
	case err := <-result:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("restore did not finish after the parent rename committed")
	}
	var restored model.UploadFiles
	require.NoError(t, db.First(&restored, file.ID).Error)
	require.Equal(t, "/"+newParentName+"/"+childName, restored.LogicalPath)
}
