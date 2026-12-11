package admin_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	pkgErrors "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func TestAuditedFolderMoveUsesWriteGuardAndUpdatesPaths(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	prefix := uniqueTestName("folder_move")
	source := model.UploadFileFolder{Name: prefix + "_source", LogicalPath: "/" + prefix + "_source"}
	target := model.UploadFileFolder{Name: prefix + "_target", LogicalPath: "/" + prefix + "_target"}
	child := model.UploadFileFolder{Name: "child", LogicalPath: source.LogicalPath + "/child"}
	var grandchild model.UploadFileFolder
	t.Cleanup(func() {
		if err := db.Unscoped().Where("id IN ?", []uint{grandchild.ID, child.ID, source.ID, target.ID}).Delete(&model.UploadFileFolder{}).Error; err != nil {
			t.Error(err)
		}
	})
	for _, folder := range []*model.UploadFileFolder{&source, &target, &child} {
		if folder == &child {
			child.ParentID = source.ID
		}
		if err := db.Create(folder).Error; err != nil {
			t.Fatal(err)
		}
	}
	file := model.UploadFiles{FolderID: child.ID, UUID: strings.ReplaceAll(uuid.NewString(), "-", ""), OriginName: "example.txt", LogicalPath: child.LogicalPath}
	if err := db.Create(&file).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Unscoped().Delete(&file).Error; err != nil {
			t.Error(err)
		}
	})
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	observedDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	concurrentService := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(ctx)})
	lockingReads := 0
	var directoryPlans [][]any
	auditReads := 0
	fileWriteBeforeDirectoryGuards := false
	var createdInGap bool
	var createErr error
	if err := observedDB.Callback().Raw().Before("gorm:raw").Register("count_folder_move_directory_guards", func(tx *gorm.DB) {
		query := tx.Statement.SQL.String()
		if !strings.HasPrefix(query, "UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id") {
			return
		}
		if !createdInGap {
			createdInGap = true
			// 无锁预查结束、保护主键前，另一事务创建后代，移动必须重新发现范围。
			created, err := concurrentService.CreateFolder(&form.FileFolderCreate{ParentID: child.ID, Name: "grandchild"}, 1)
			createErr = err
			if err == nil {
				grandchild.ID = created.ID
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := observedDB.Callback().Raw().After("gorm:raw").Register("capture_folder_move_directory_guards", func(tx *gorm.DB) {
		if tx.Error == nil && strings.HasPrefix(tx.Statement.SQL.String(), "UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id") {
			directoryPlans = append(directoryPlans, slices.Clone(tx.Statement.Vars))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := observedDB.Callback().Row().After("gorm:row").Register("count_folder_move_raw_locking_reads", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "FOR UPDATE") {
			lockingReads++
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := observedDB.Callback().Update().Before("gorm:update").Register("check_folder_move_file_write_order", func(tx *gorm.DB) {
		if tx.Statement.Table == "upload_files" && (len(directoryPlans) == 0 || !slices.Contains(directoryPlans[len(directoryPlans)-1], any(grandchild.ID))) {
			fileWriteBeforeDirectoryGuards = true
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := observedDB.Callback().Query().After("gorm:query").Register("count_folder_move_locking_reads", func(tx *gorm.DB) {
		query := tx.Statement.SQL.String()
		if tx.Statement.Table == "upload_file_folders" && strings.Contains(query, "FOR UPDATE") {
			lockingReads++
		}
		if _, auditRead := tx.Statement.Dest.(*service.FileFolderAuditSnapshot); auditRead && tx.Error == nil {
			auditReads++
		}
	}); err != nil {
		t.Fatal(err)
	}

	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: observedDB.WithContext(ctx)})
	moved, diff, err := svc.MoveFolderWithAudit(&form.FileFolderMove{ID: source.ID, TargetParentID: target.ID}, 1)
	if !createdInGap || createErr != nil {
		t.Fatalf("concurrent create after scope discovery failed: attempted=%t err=%v", createdInGap, createErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	require.Equal(t, [][]any{
		{source.ID, target.ID, child.ID},
		{source.ID, target.ID, child.ID, grandchild.ID},
	}, directoryPlans)
	if lockingReads != 0 || auditReads != 2 {
		t.Fatalf("expected one scope replan before audit reads: locking reads=%d audit reads=%d", lockingReads, auditReads)
	}
	if fileWriteBeforeDirectoryGuards {
		t.Fatal("file paths were updated before the descendant directory rows were locked")
	}
	wantPath := target.LogicalPath + "/" + source.Name
	if moved.ParentID != target.ID || moved.LogicalPath != wantPath ||
		diff.Before.ParentID != 0 || diff.Before.LogicalPath != source.LogicalPath ||
		diff.After.ParentID != target.ID || diff.After.LogicalPath != wantPath {
		t.Fatalf("unexpected move or audit diff: moved=%+v before=%+v after=%+v", moved, diff.Before, diff.After)
	}
	if err := db.First(&child, child.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&grandchild, grandchild.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&file, file.ID).Error; err != nil {
		t.Fatal(err)
	}
	if child.ParentID != source.ID || child.LogicalPath != wantPath+"/child" || file.LogicalPath != child.LogicalPath {
		t.Fatalf("unexpected descendant paths: child=%+v file=%+v", child, file)
	}
	if grandchild.ParentID != child.ID || grandchild.LogicalPath != child.LogicalPath+"/grandchild" {
		t.Fatalf("unexpected concurrent descendant path: %+v", grandchild)
	}
}

// TestFolderMovePreservesTimestampWhenDescendantLeavesScope 验证初始计划中的目录已移出范围时保留其路径和时间戳。
func TestFolderMovePreservesTimestampWhenDescendantLeavesScope(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	for _, tc := range []struct {
		name  string
		stamp any
	}{
		{name: "existing_timestamp", stamp: time.Date(2025, 7, 5, 6, 7, 8, 0, time.Local)},
		{name: "null_timestamp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			create := func(label string, parent model.UploadFileFolder) model.UploadFileFolder {
				t.Helper()
				name := uniqueTestName(label)
				folder := model.UploadFileFolder{Name: name, ParentID: parent.ID, LogicalPath: parent.LogicalPath + "/" + name}
				require.NoError(t, db.Create(&folder).Error)
				t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&folder).Error) })
				return folder
			}
			source := create("source", model.UploadFileFolder{})
			target := create("target", model.UploadFileFolder{})
			outside := create("outside", model.UploadFileFolder{})
			child := create("child", source)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			observedDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
			require.NoError(t, err)
			other := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(ctx)})
			var reparentOnce sync.Once
			var reparentErr error
			require.NoError(t, observedDB.Callback().Raw().Before("gorm:raw").Register("reparent_after_folder_scope_discovery", func(tx *gorm.DB) {
				if !strings.HasPrefix(tx.Statement.SQL.String(), "UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id") {
					return
				}
				reparentOnce.Do(func() {
					_, reparentErr = other.MoveFolder(&form.FileFolderMove{ID: child.ID, TargetParentID: outside.ID}, 1)
					if reparentErr == nil {
						reparentErr = db.WithContext(ctx).Model(&child).UpdateColumn("updated_at", tc.stamp).Error
					}
				})
			}))
			var plannedChild bool
			require.NoError(t, observedDB.Callback().Raw().After("gorm:raw").Register("observe_folder_move_old_child", func(tx *gorm.DB) {
				if tx.Error == nil && strings.HasPrefix(tx.Statement.SQL.String(), "UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id") {
					plannedChild = plannedChild || slices.Contains(tx.Statement.Vars, any(child.ID))
				}
			}))
			mover := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: observedDB.WithContext(ctx)})
			_, _, err = mover.MoveFolderWithAudit(&form.FileFolderMove{ID: source.ID, TargetParentID: target.ID}, 1)
			require.NoError(t, reparentErr)
			require.NoError(t, err)
			require.True(t, plannedChild)
			var stored model.UploadFileFolder
			require.NoError(t, db.First(&stored, child.ID).Error)
			require.Equal(t, outside.ID, stored.ParentID)
			require.Equal(t, outside.LogicalPath+"/"+child.Name, stored.LogicalPath)
			var timestamp sql.NullTime
			require.NoError(t, db.Raw("SELECT updated_at FROM upload_file_folders WHERE id = ?", child.ID).Row().Scan(&timestamp))
			want, hasTimestamp := tc.stamp.(time.Time)
			require.Equal(t, hasTimestamp, timestamp.Valid)
			if hasTimestamp {
				require.True(t, timestamp.Time.Equal(want))
			}
		})
	}
}

// TestFolderMoveReadsCurrentTargetInOuterTransaction 验证外层事务已有快照时，移动仍使用目标目录的新路径。
func TestFolderMoveReadsCurrentTargetInOuterTransaction(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	prefix := uniqueTestName("folder_move_snapshot")
	source := model.UploadFileFolder{Name: prefix + "_source", LogicalPath: "/" + prefix + "_source"}
	target := model.UploadFileFolder{Name: prefix + "_target", LogicalPath: "/" + prefix + "_target"}
	for _, folder := range []*model.UploadFileFolder{&source, &target} {
		if err := db.Create(folder).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Unscoped().Delete(folder).Error; err != nil {
				t.Error(err)
			}
		})
	}
	renamed := prefix + "_renamed"
	var movedPath, afterPath string
	err = db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		var snapshot model.UploadFileFolder
		if err := tx.First(&snapshot, target.ID).Error; err != nil {
			return err
		}
		other := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(t.Context())})
		if _, _, err := other.UpdateFolderWithAudit(&form.FileFolderUpdate{ID: target.ID, Name: renamed}, 1); err != nil {
			return err
		}
		mover := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx})
		moved, diff, err := mover.MoveFolderWithAudit(&form.FileFolderMove{ID: source.ID, TargetParentID: target.ID}, 1)
		if err == nil {
			movedPath, afterPath = moved.LogicalPath, diff.After.LogicalPath
		}
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	want := "/" + renamed + "/" + source.Name
	if movedPath != want || afterPath != want {
		t.Fatalf("expected moved and audited path %q, got %q and %q", want, movedPath, afterPath)
	}
	rollback := errors.New("rollback outer folder move")
	err = db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		var snapshot model.UploadFileFolder
		require.NoError(t, tx.First(&snapshot, source.ID).Error)
		mover := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx})
		moved, _, err := mover.MoveFolderWithAudit(&form.FileFolderMove{ID: source.ID}, 1)
		require.NoError(t, err)
		require.Equal(t, "/"+source.Name, moved.LogicalPath)
		return rollback
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	require.ErrorIs(t, err, rollback)
	var stored model.UploadFileFolder
	require.NoError(t, db.First(&stored, source.ID).Error)
	require.Equal(t, want, stored.LogicalPath)
}

// TestAuditedFileMoveWaitsForRestore 验证审计前的条件写入会等候回收站恢复提交。
func TestAuditedFileMoveWaitsForRestore(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	name := uniqueTestName("file_audit_restore")
	target := model.UploadFileFolder{Name: name, LogicalPath: "/" + name}
	require.NoError(t, db.Create(&target).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&target).Error) })
	file := model.UploadFiles{UUID: strings.ReplaceAll(uuid.NewString(), "-", ""), OriginName: name + ".txt", LogicalPath: "/"}
	require.NoError(t, db.Create(&file).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&file).Error) })
	require.NoError(t, db.Delete(&file).Error)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	restoreTx := db.WithContext(ctx).Begin()
	require.NoError(t, restoreTx.Error)
	defer restoreTx.Rollback()
	restorer := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: restoreTx})
	require.NoError(t, restorer.Restore(file.ID))

	started := make(chan struct{})
	done := make(chan error, 1)
	var diff service.FileAuditDiff[[]service.FileAuditSnapshot]
	var moved int64
	go func() {
		done <- db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			mover := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx})
			close(started)
			result, fileDiff, err := mover.MoveFilesWithAudit(&form.FileMove{IDs: []uint{file.ID, file.ID + 1000000}, FolderID: target.ID})
			if err == nil {
				moved, diff = result.Moved, fileDiff
			}
			return err
		}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	}()
	awaitFileQuery(t, started)
	assertFileMutationWaits(t, done)
	require.NoError(t, restoreTx.Commit().Error)
	awaitFileMutation(t, done)
	require.EqualValues(t, 1, moved)
	require.Len(t, diff.Before, 1)
	require.Equal(t, "/", diff.Before[0].LogicalPath)
	require.Len(t, diff.After, 1)
	require.Equal(t, target.ID, diff.After[0].FolderID)
	require.Equal(t, target.LogicalPath, diff.After[0].LogicalPath)
}

// TestFolderDeleteWaitsForReferenceRelease 验证目录删除返回原引用明细，并等待正在提交的解绑。
func TestFolderDeleteWaitsForReferenceRelease(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	for _, mode := range []string{"fresh", "old_snapshot"} {
		t.Run(mode, func(t *testing.T) {
			name := uniqueTestName("folder_ref")
			folder := model.UploadFileFolder{Name: name, LogicalPath: "/" + name}
			require.NoError(t, db.Create(&folder).Error)
			t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&folder).Error) })
			file := model.UploadFiles{FolderID: folder.ID, UUID: strings.ReplaceAll(uuid.NewString(), "-", ""), OriginName: "report.txt", LogicalPath: folder.LogicalPath}
			require.NoError(t, db.Create(&file).Error)
			t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&file).Error) })
			refs := []model.UploadFileReference{
				{FileID: file.ID, UUID: file.UUID, OwnerType: "folder_test", OwnerID: 1, OwnerField: "attachment"},
				{FileID: file.ID, UUID: file.UUID, OwnerType: "folder_test", OwnerID: 2, OwnerField: "attachment"},
			}
			require.NoError(t, db.Create(&refs).Error)
			t.Cleanup(func() {
				require.NoError(t, db.Where("file_id = ?", file.ID).Delete(&model.UploadFileReference{}).Error)
			})
			svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
			var referenced *service.FileReferencedDeleteError
			require.ErrorAs(t, svc.DeleteFolder(folder.ID, 1, "test"), &referenced)
			require.Len(t, referenced.References, 2)
			require.Equal(t, refs[0].ID, referenced.References[0].ID)
			require.Equal(t, refs[1].ID, referenced.References[1].ID)

			releaseTx := db.WithContext(t.Context()).Begin()
			require.NoError(t, releaseTx.Error)
			defer releaseTx.Rollback()
			for _, ref := range refs {
				require.NoError(t, service.NewFileReferenceService(releaseTx).ReleaseReferencesByOwner(ref.OwnerType, ref.OwnerID, ref.OwnerField))
			}
			workerDB, reached, resume := pauseFileQuery(t, db, "upload_files")
			done := make(chan error, 1)
			go func() {
				deleteFolder := func(tx *gorm.DB) error {
					return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx}).DeleteFolder(folder.ID, 1, "test")
				}
				if mode == "fresh" {
					done <- deleteFolder(workerDB)
					return
				}
				done <- workerDB.Transaction(func(tx *gorm.DB) error {
					var count int64
					if err := tx.Model(&model.UploadFileReference{}).Where("file_id = ?", file.ID).Count(&count).Error; err != nil {
						return err
					}
					if count != 2 {
						return errors.New("expected both references in the original snapshot")
					}
					return deleteFolder(tx)
				}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
			}()
			awaitFileQuery(t, reached)
			resume()
			assertFileMutationWaits(t, done)
			require.NoError(t, releaseTx.Commit().Error)
			awaitFileMutation(t, done)
			require.ErrorIs(t, db.First(&folder, folder.ID).Error, gorm.ErrRecordNotFound)
			require.ErrorIs(t, db.First(&file, file.ID).Error, gorm.ErrRecordNotFound)
		})
	}
}

func TestFolderMoveUpdatesHistoricalPathsAndSkipsDeletedRecords(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	createFolder := func(name, path string, parentID uint) model.UploadFileFolder {
		t.Helper()
		folder := model.UploadFileFolder{Name: name, LogicalPath: path, ParentID: parentID}
		if err := db.Create(&folder).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Unscoped().Delete(&folder).Error; err != nil {
				t.Error(err)
			}
		})
		return folder
	}
	createFile := func(name string, folder model.UploadFileFolder) model.UploadFiles {
		t.Helper()
		file := model.UploadFiles{UUID: strings.ReplaceAll(uuid.NewString(), "-", ""), OriginName: name, FolderID: folder.ID, LogicalPath: folder.LogicalPath}
		if err := db.Create(&file).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Unscoped().Delete(&file).Error; err != nil {
				t.Error(err)
			}
		})
		return file
	}
	prefix := uniqueTestName("folder_path")
	name := prefix + "!_%é"
	oldPath := "/" + name
	source := createFolder(name, oldPath, 0)
	target := createFolder(prefix+"_target", "/"+prefix+"_target", 0)
	child := createFolder("child", oldPath+"/child", source.ID)
	legacy := createFolder("legacy", strings.ToUpper(oldPath)+"/legacy", source.ID)
	lookalike := createFolder(prefix+"_lookalike", "/"+prefix+"!xlongé/child", 0)
	deletedFolder := createFolder("archived", oldPath+"/archived", source.ID)
	first := createFile("first.txt", child)
	second := createFile("second.txt", child)
	legacyFile := createFile("legacy.txt", legacy)
	deletedFile := createFile("archived.txt", child)
	if err := db.Delete(&deletedFolder).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&deletedFile).Error; err != nil {
		t.Fatal(err)
	}

	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
	if _, err := svc.MoveFolder(&form.FileFolderMove{ID: source.ID, TargetParentID: target.ID}, 1); err != nil {
		t.Fatal(err)
	}
	newPath := target.LogicalPath + "/" + name
	for id, want := range map[uint]string{
		child.ID: newPath + "/child", legacy.ID: newPath + legacy.LogicalPath,
		lookalike.ID: lookalike.LogicalPath, deletedFolder.ID: deletedFolder.LogicalPath,
	} {
		var folder model.UploadFileFolder
		if err := db.Unscoped().First(&folder, id).Error; err != nil {
			t.Fatal(err)
		}
		if folder.LogicalPath != want {
			t.Errorf("folder %d path is %q, want %q", id, folder.LogicalPath, want)
		}
	}
	for id, want := range map[uint]string{
		first.ID: newPath + "/child", second.ID: newPath + "/child",
		legacyFile.ID: newPath + legacy.LogicalPath, deletedFile.ID: deletedFile.LogicalPath,
	} {
		var file model.UploadFiles
		if err := db.Unscoped().First(&file, id).Error; err != nil {
			t.Fatal(err)
		}
		if file.LogicalPath != want {
			t.Errorf("file %d path is %q, want %q", id, file.LogicalPath, want)
		}
	}
}

func TestFolderMoveUsesLatestDescendantRename(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, isolation := range []sql.IsolationLevel{sql.LevelRepeatableRead, sql.LevelReadCommitted} {
		t.Run(isolation.String(), func(t *testing.T) {
			prefix := uniqueTestName("folder_rename_race")
			parent := model.UploadFileFolder{Name: prefix + "_source", LogicalPath: "/" + prefix + "_source"}
			target := model.UploadFileFolder{Name: prefix + "_target", LogicalPath: "/" + prefix + "_target"}
			child := model.UploadFileFolder{Name: "child", LogicalPath: parent.LogicalPath + "/child"}
			t.Cleanup(func() {
				if err := db.Unscoped().Where("id IN ?", []uint{parent.ID, target.ID, child.ID}).Delete(&model.UploadFileFolder{}).Error; err != nil {
					t.Error(err)
				}
			})
			if err := db.Create(&parent).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&target).Error; err != nil {
				t.Fatal(err)
			}
			child.ParentID = parent.ID
			if err := db.Create(&child).Error; err != nil {
				t.Fatal(err)
			}
			file := model.UploadFiles{FolderID: child.ID, UUID: strings.ReplaceAll(uuid.NewString(), "-", ""), OriginName: "example.txt", LogicalPath: child.LogicalPath}
			if err := db.Create(&file).Error; err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := db.Unscoped().Delete(&file).Error; err != nil {
					t.Error(err)
				}
			})

			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			moveDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
			if err != nil {
				t.Fatal(err)
			}
			started := make(chan struct{})
			var startedOnce sync.Once
			if err := moveDB.Callback().Raw().Before("gorm:raw").Register("observe_descendant_path_write", func(tx *gorm.DB) {
				query := strings.TrimSpace(tx.Statement.SQL.String())
				if strings.HasPrefix(query, "UPDATE") && strings.Contains(query, "upload_file_folders") {
					startedOnce.Do(func() { close(started) })
				}
			}); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			renameTx := db.WithContext(ctx).Begin(&sql.TxOptions{Isolation: isolation})
			if renameTx.Error != nil {
				t.Fatal(renameTx.Error)
			}
			defer renameTx.Rollback()
			// 单独持有子目录的写锁，让移动事务走到后代路径写入才等待。
			if err := renameTx.Model(&child).UpdateColumns(map[string]any{
				"name": "renamed", "logical_path": parent.LogicalPath + "/renamed",
			}).Error; err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				done <- moveDB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
					move := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx})
					_, _, err := move.MoveFolderWithAudit(&form.FileFolderMove{ID: parent.ID, TargetParentID: target.ID}, 1)
					return err
				}, &sql.TxOptions{Isolation: isolation})
			}()
			awaitFileQuery(t, started)
			assertFileMutationWaits(t, done)
			if err := renameTx.Commit().Error; err != nil {
				t.Fatal(err)
			}
			awaitFileMutation(t, done)
			if err := db.First(&child, child.ID).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.First(&file, file.ID).Error; err != nil {
				t.Fatal(err)
			}
			want := target.LogicalPath + "/" + parent.Name + "/renamed"
			if child.Name != "renamed" || child.LogicalPath != want || file.LogicalPath != want {
				t.Fatalf("move must use the committed rename: name=%q folder=%q file=%q want=%q", child.Name, child.LogicalPath, file.LogicalPath, want)
			}
		})
	}
}

func TestFolderMoveAndRenameDoNotReverseDirectoryIndexLocks(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	for _, name := range []string{"b-renamed", "z-renamed"} {
		t.Run(name, func(t *testing.T) {
			create := func(label string, parent model.UploadFileFolder) model.UploadFileFolder {
				t.Helper()
				folder := model.UploadFileFolder{Name: label, ParentID: parent.ID, LogicalPath: parent.LogicalPath + "/" + label}
				require.NoError(t, db.Create(&folder).Error)
				t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&folder).Error) })
				return folder
			}
			source := create(uniqueTestName("move_rename_source"), model.UploadFileFolder{})
			target := create(uniqueTestName("move_rename_target"), model.UploadFileFolder{})
			create("a-before", source)
			grandchild := create("older-child", source)
			child := create("x-old", source)
			create("y-after", source)
			grandchildPath := child.LogicalPath + "/" + grandchild.Name
			require.NoError(t, db.Model(&grandchild).UpdateColumns(map[string]any{"parent_id": child.ID, "logical_path": grandchildPath}).Error)
			file := model.UploadFiles{FolderID: grandchild.ID, UUID: strings.ReplaceAll(uuid.NewString(), "-", ""), OriginName: "notes.txt", LogicalPath: grandchildPath}
			require.NoError(t, db.Create(&file).Error)
			t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&file).Error) })

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			renameDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
			require.NoError(t, err)
			moveDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
			require.NoError(t, err)
			renameReady, moveReady, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			require.NoError(t, renameDB.Callback().Update().Before("gorm:update").Register("pause_before_folder_name_write", func(tx *gorm.DB) {
				if tx.Statement.Table == "upload_file_folders" {
					close(renameReady)
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
			}))
			var waitOnce sync.Once
			require.NoError(t, moveDB.Callback().Raw().Before("gorm:raw").Register("observe_folder_move_child_primary", func(tx *gorm.DB) {
				query := tx.Statement.SQL.String()
				if strings.HasPrefix(query, "UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id") &&
					slices.Contains(tx.Statement.Vars, any(child.ID)) {
					waitOnce.Do(func() { close(moveReady) })
				}
			}))
			renameDone, moveDone := make(chan error, 1), make(chan error, 1)
			go func() {
				svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: renameDB.WithContext(ctx)})
				_, _, err := svc.UpdateFolderWithAudit(&form.FileFolderUpdate{ID: child.ID, Name: name}, 1)
				renameDone <- err
			}()
			awaitFileQuery(t, renameReady)
			go func() {
				svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: moveDB.WithContext(ctx)})
				_, _, err := svc.MoveFolderWithAudit(&form.FileFolderMove{ID: source.ID, TargetParentID: target.ID}, 1)
				moveDone <- err
			}()
			awaitFileQuery(t, moveReady)
			assertFileMutationWaits(t, moveDone)
			close(release)
			awaitFileMutation(t, renameDone)
			awaitFileMutation(t, moveDone)
			want := target.LogicalPath + source.LogicalPath + "/" + name
			require.NoError(t, db.First(&child, child.ID).Error)
			require.NoError(t, db.First(&grandchild, grandchild.ID).Error)
			require.NoError(t, db.First(&file, file.ID).Error)
			require.Equal(t, want, child.LogicalPath)
			require.Equal(t, want+"/"+grandchild.Name, grandchild.LogicalPath)
			require.Equal(t, grandchild.LogicalPath, file.LogicalPath)
		})
	}
}

func TestConcurrentFolderMovesCannotCreateCycle(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	prefix := uniqueTestName("folder_cycle")
	a := model.UploadFileFolder{Name: prefix + "_a", LogicalPath: "/" + prefix + "_a"}
	b := model.UploadFileFolder{Name: prefix + "_b", LogicalPath: "/" + prefix + "_b"}
	if err := db.Create(&a).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Unscoped().Where("id IN ?", []uint{a.ID, b.ID}).Delete(&model.UploadFileFolder{}).Error; err != nil {
			t.Error(err)
		}
	})
	if err := db.Create(&b).Error; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, pair := range [][2]uint{{a.ID, b.ID}, {b.ID, a.ID}} {
		go func(source, target uint) {
			<-start
			svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(ctx)})
			_, _, err := svc.MoveFolderWithAudit(&form.FileFolderMove{ID: source, TargetParentID: target}, 1)
			results <- err
		}(pair[0], pair[1])
	}
	close(start)
	succeeded := 0
	for range 2 {
		err := <-results
		if err == nil {
			succeeded++
			continue
		}
		var invalidMove *pkgErrors.BusinessError
		if !errors.As(err, &invalidMove) || invalidMove.GetCode() != pkgErrors.FolderMoveInvalid {
			t.Fatalf("expected concurrent cycle to fail with FolderMoveInvalid, got %v", err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("expected exactly one valid move, got %d", succeeded)
	}
	if err := db.First(&a, a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&b, b.ID).Error; err != nil {
		t.Fatal(err)
	}
	if a.ParentID == b.ID && b.ParentID == a.ID {
		t.Fatal("concurrent moves formed a cycle")
	}
}
