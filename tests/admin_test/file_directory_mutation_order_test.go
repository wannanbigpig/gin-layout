package admin_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// watchFileMutationWrite 在指定表的锁定读或主键写入附近建立并发测试的时序。
func watchFileMutationWrite(t *testing.T, db *gorm.DB, ctx context.Context, table string, after, pause bool) (*service.FileResourceService, <-chan struct{}, func()) {
	t.Helper()
	pool, err := db.DB()
	require.NoError(t, err)
	worker, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
	require.NoError(t, err)
	reached, release := make(chan struct{}), make(chan struct{})
	var reachedOnce, releaseOnce sync.Once
	resume := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(resume)
	mark := func(tx *gorm.DB) {
		reachedOnce.Do(func() {
			close(reached)
			if pause {
				select {
				case <-release:
				case <-ctx.Done():
					_ = tx.AddError(ctx.Err())
				}
			}
		})
	}
	query := func(tx *gorm.DB) {
		if _, locking := tx.Statement.Clauses["FOR"]; locking && tx.Statement.Table == table && tx.Error == nil {
			mark(tx)
		}
	}
	raw := func(tx *gorm.DB) {
		statement := strings.ReplaceAll(tx.Statement.SQL.String(), "`", "")
		if strings.HasPrefix(statement, "UPDATE "+table+" ") && tx.Error == nil {
			mark(tx)
		}
	}
	if after {
		require.NoError(t, worker.Callback().Query().After("gorm:query").Register("observe_file_lock", query))
		require.NoError(t, worker.Callback().Raw().After("gorm:raw").Register("observe_file_write", raw))
	} else {
		require.NoError(t, worker.Callback().Query().Before("gorm:query").Register("observe_file_lock", query))
		require.NoError(t, worker.Callback().Raw().Before("gorm:raw").Register("observe_file_write", raw))
	}
	return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: worker.WithContext(ctx)}), reached, resume
}

// TestDirectoryCascadeAndChildPromotionUseSameOrder 覆盖子目录 ID 小于祖先时的主键反序。
func TestDirectoryCascadeAndChildPromotionUseSameOrder(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	childName := uniqueTestName("cascade_child")
	rootName := uniqueTestName("cascade_root")
	child := createRestoreTestFolder(t, db, childName, "/"+childName, 0, false)
	root := createRestoreTestFolder(t, db, rootName, "/"+rootName, 0, false)
	middle := createRestoreTestFolder(t, db, "middle", root.LogicalPath+"/middle", root.ID, false)
	setup := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
	_, err = setup.MoveFolder(&form.FileFolderMove{ID: child.ID, ParentID: middle.ID}, 1)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	deleter, holdsDirectory, resume := watchFileMutationWrite(t, db, ctx, "upload_file_folders", true, true)
	defer resume()
	mover, requestsDirectory, _ := watchFileMutationWrite(t, db, ctx, "upload_file_folders", false, false)
	deleted, moved := make(chan error, 1), make(chan error, 1)
	go func() { deleted <- deleter.DeleteFolder(root.ID, 1, "cascade") }()
	awaitFileQuery(t, holdsDirectory)
	go func() {
		_, _, err := mover.MoveFolderWithAudit(&form.FileFolderMove{ID: child.ID, ParentID: root.ID}, 1)
		moved <- err
	}()
	awaitFileQuery(t, requestsDirectory)
	assertFileMutationWaits(t, moved)
	resume()
	awaitFileMutation(t, deleted)
	select {
	case err := <-moved:
		require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	case <-ctx.Done():
		t.Fatal("the move did not finish after the cascade committed")
	}
	var count int64
	require.NoError(t, db.Model(&model.UploadFileFolder{}).Where("id IN ?", []uint{root.ID, middle.ID, child.ID}).Count(&count).Error)
	require.Zero(t, count)
}

// TestDirectoryCascadeDoesNotReverseIndexOrder 覆盖级联扫描与子目录、文件写入之间的索引反序。
func TestDirectoryCascadeDoesNotReverseIndexOrder(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	// 填充不相干的根目录和文件，避免小表全扫掩盖原实现的二级索引加锁顺序。
	seed := uniqueTestName("cascade_index")
	folders := make([]model.UploadFileFolder, 64)
	files := make([]model.UploadFiles, 200)
	for i := range folders {
		name := fmt.Sprintf("%s_dir_%03d", seed, i)
		folders[i] = model.UploadFileFolder{Name: name, LogicalPath: "/" + name}
	}
	for i := range files {
		files[i] = model.UploadFiles{UUID: fmt.Sprintf("%x", [16]byte(uuid.New())), OriginName: fmt.Sprintf("%s_file_%03d", seed, i)}
	}
	require.NoError(t, db.Create(&folders).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&folders).Error) })
	require.NoError(t, db.Create(&files).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&files).Error) })

	for _, name := range []string{"move_out", "rename", "create_child", "soft_delete"} {
		t.Run(name, func(t *testing.T) {
			rootName := uniqueTestName("cascade_root")
			childName := uniqueTestName("cascade_child")
			targetName := uniqueTestName("cascade_target")
			child := createRestoreTestFolder(t, db, childName, "/"+childName, 0, false)
			root := createRestoreTestFolder(t, db, rootName, "/"+rootName, 0, false)
			target := createRestoreTestFolder(t, db, targetName, "/"+targetName, 0, false)
			setup := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
			_, err := setup.MoveFolder(&form.FileFolderMove{ID: child.ID, ParentID: root.ID}, 1)
			require.NoError(t, err)
			child.ParentID, child.LogicalPath = root.ID, root.LogicalPath+"/"+childName
			file := createRestoreTestFile(t, db, child, "child.txt", "child.txt", false)

			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			table := "upload_file_folders"
			if name == "soft_delete" {
				table = "upload_files"
			}
			editor, holdsRow, resume := watchFileMutationWrite(t, db, ctx, table, true, true)
			defer resume()
			deleter, requestsRow, _ := watchFileMutationWrite(t, db, ctx, table, false, false)
			edited, deleted := make(chan error, 1), make(chan error, 1)
			createdName := uniqueTestName("cascade_new")
			go func() {
				var err error
				switch name {
				case "move_out":
					_, _, err = editor.MoveFolderWithAudit(&form.FileFolderMove{ID: child.ID, ParentID: target.ID}, 1)
				case "rename":
					_, _, err = editor.UpdateFolderWithAudit(&form.FileFolderUpdate{ID: child.ID, Name: childName + "_new"}, 1)
				case "create_child":
					_, err = editor.CreateFolder(&form.FileFolderCreate{ParentID: child.ID, Name: createdName}, 1)
				case "soft_delete":
					err = editor.Delete(file.ID, 1, "single file", false)
				}
				edited <- err
			}()
			awaitFileQuery(t, holdsRow)
			go func() { deleted <- deleter.DeleteFolder(root.ID, 1, "cascade") }()
			awaitFileQuery(t, requestsRow)
			assertFileMutationWaits(t, deleted)
			resume()
			awaitFileMutation(t, edited)
			awaitFileMutation(t, deleted)
			var stored model.UploadFileFolder
			require.NoError(t, db.Unscoped().First(&stored, child.ID).Error)
			var storedFile model.UploadFiles
			require.NoError(t, db.Unscoped().First(&storedFile, file.ID).Error)
			if name == "move_out" {
				require.Zero(t, stored.DeletedAt)
				require.Equal(t, target.ID, stored.ParentID)
				require.Zero(t, storedFile.DeletedAt)
				require.Equal(t, stored.LogicalPath, storedFile.LogicalPath)
			} else {
				require.NotZero(t, stored.DeletedAt)
				require.NotZero(t, storedFile.DeletedAt)
			}
			if name == "create_child" {
				var created model.UploadFileFolder
				require.NoError(t, db.Unscoped().Where("parent_id = ? AND name = ?", child.ID, createdName).First(&created).Error)
				t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&created).Error) })
				require.NotZero(t, created.DeletedAt)
			}
			if name == "soft_delete" {
				require.Equal(t, "single file", storedFile.DeletedReason)
			}
		})
	}
}

// TestBatchRestoreAndSingleRestoreUseSameOrder 覆盖跨两个活动父目录时的目录与文件写入顺序。
func TestBatchRestoreAndSingleRestoreUseSameOrder(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	nameA := uniqueTestName("batch_parent_a")
	nameB := uniqueTestName("batch_parent_b")
	parentA := createRestoreTestFolder(t, db, nameA, "/"+nameA, 0, false)
	parentB := createRestoreTestFolder(t, db, nameB, "/"+nameB, 0, false)
	folderA := createRestoreTestFolder(t, db, "trash", parentA.LogicalPath+"/trash", parentA.ID, true)
	folderB := createRestoreTestFolder(t, db, "trash", parentB.LogicalPath+"/trash", parentB.ID, true)
	first := createRestoreTestFile(t, db, folderA, "same.txt", "same.txt", true)
	second := createRestoreTestFile(t, db, folderB, "other.txt", "other.txt", true)
	single := createRestoreTestFile(t, db, folderA, "same.txt", "same.txt", true)

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	singleRestore, singleRequestsFile, resume := watchFileMutationWrite(t, db, ctx, "upload_files", false, true)
	defer resume()
	batchRestore, batchRequestsDirectory, _ := watchFileMutationWrite(t, db, ctx, "upload_file_folders", false, false)
	singleDone, batchDone := make(chan error, 1), make(chan error, 1)
	go func() { singleDone <- singleRestore.Restore(single.ID) }()
	awaitFileQuery(t, singleRequestsFile)
	go func() { batchDone <- batchRestore.BatchRestore([]uint{first.ID, second.ID}) }()
	awaitFileQuery(t, batchRequestsDirectory)
	assertFileMutationWaits(t, batchDone)
	resume()
	awaitFileMutation(t, singleDone)
	awaitFileMutation(t, batchDone)

	for _, want := range []struct {
		file model.UploadFiles
		name string
	}{
		{file: single, name: "same.txt"},
		{file: first, name: "same (1).txt"},
		{file: second, name: "other.txt"},
	} {
		var restored model.UploadFiles
		require.NoError(t, db.First(&restored, want.file.ID).Error)
		require.Equal(t, want.name, restored.OriginName)
		require.Equal(t, want.file.LogicalPath, restored.LogicalPath)
	}
}

// TestDirectoryCascadeUsesCurrentRowsInOuterSnapshot 验证级联范围和阻止删除的引用不受外层快照影响。
func TestDirectoryCascadeUsesCurrentRowsInOuterSnapshot(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	for _, tc := range []struct {
		name       string
		bindBefore bool
	}{{name: "new_descendants"}, {name: "new_references", bindBefore: true}} {
		t.Run(tc.name, func(t *testing.T) {
			rootName := uniqueTestName("cascade_snapshot")
			root := createRestoreTestFolder(t, db, rootName, "/"+rootName, 0, false)
			var child model.UploadFileFolder
			var file model.UploadFiles
			err := db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
				var count int64
				require.NoError(t, tx.Model(&model.UploadFileFolder{}).Where("parent_id = ?", root.ID).Count(&count).Error)
				require.Zero(t, count)
				child = createRestoreTestFolder(t, db, "new", root.LogicalPath+"/new", root.ID, false)
				file = createRestoreTestFile(t, db, child, "new.txt", "new.txt", false)
				if tc.bindBefore {
					binder := service.NewFileReferenceService(db)
					fileURL := "/admin/v1/file/" + file.UUID
					require.NoError(t, binder.BindReference(fileURL, "cascade_order_test", file.ID, "attachment"))
					t.Cleanup(func() {
						require.NoError(t, binder.ReleaseReference(fileURL, "cascade_order_test", file.ID, "attachment"))
					})
				}
				return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx}).DeleteFolder(root.ID, 1, "cascade")
			}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
			if tc.bindBefore {
				var referenced *service.FileReferencedDeleteError
				require.ErrorAs(t, err, &referenced)
				require.Len(t, referenced.References, 1)
				require.Equal(t, file.ID, referenced.References[0].FileID)
			} else {
				require.NoError(t, err)
			}
			for _, id := range []uint{root.ID, child.ID} {
				var current model.UploadFileFolder
				require.NoError(t, db.Unscoped().First(&current, id).Error)
				require.Equal(t, !tc.bindBefore, current.DeletedAt != 0)
			}
			var current model.UploadFiles
			require.NoError(t, db.Unscoped().First(&current, file.ID).Error)
			require.Equal(t, !tc.bindBefore, current.DeletedAt != 0)
		})
	}
}

// TestBatchRestoreUsesCurrentRowsInOuterSnapshot 验证两个活动目录下刚软删的文件仍能从旧快照中恢复。
func TestBatchRestoreUsesCurrentRowsInOuterSnapshot(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	nameA := uniqueTestName("restore_snapshot_a")
	nameB := uniqueTestName("restore_snapshot_b")
	firstFolder := createRestoreTestFolder(t, db, nameA, "/"+nameA, 0, false)
	secondFolder := createRestoreTestFolder(t, db, nameB, "/"+nameB, 0, false)
	first := createRestoreTestFile(t, db, firstFolder, "same.txt", "same.txt", false)
	second := createRestoreTestFile(t, db, secondFolder, "same.txt", "same.txt", false)
	writer := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(t.Context())})
	require.NoError(t, db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		var count int64
		require.NoError(t, tx.Model(&model.UploadFiles{}).Where("id IN ?", []uint{first.ID, second.ID}).Count(&count).Error)
		require.EqualValues(t, 2, count)
		require.NoError(t, writer.Delete(first.ID, 1, "snapshot", false))
		require.NoError(t, writer.Delete(second.ID, 1, "snapshot", false))
		createRestoreTestFile(t, db, secondFolder, second.OriginName, second.DisplayName, false)
		return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: tx}).BatchRestore([]uint{second.ID, first.ID})
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}))
	for _, want := range []struct {
		id   uint
		name string
	}{{id: first.ID, name: "same.txt"}, {id: second.ID, name: "same (1).txt"}} {
		var current model.UploadFiles
		require.NoError(t, db.First(&current, want.id).Error)
		require.Equal(t, want.name, current.OriginName)
		require.Zero(t, current.DeletedBy)
		require.Empty(t, current.DeletedReason)
	}
}

// TestDirectoryCascadeWaitsForOuterRestoreCommit 验证级联删除会包含外层事务中已恢复但未提交的文件。
func TestDirectoryCascadeWaitsForOuterRestoreCommit(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	name := uniqueTestName("cascade_outer_restore")
	folder := createRestoreTestFolder(t, db, name, "/"+name, 0, false)
	file := createRestoreTestFile(t, db, folder, "trash.txt", "trash.txt", true)

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	outer := db.WithContext(ctx).Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	require.NoError(t, outer.Error)
	defer outer.Rollback()
	var snapshot model.UploadFiles
	require.NoError(t, outer.Unscoped().First(&snapshot, file.ID).Error)
	require.NotZero(t, snapshot.DeletedAt)
	require.NoError(t, service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: outer}).Restore(file.ID))

	deleter, started, _ := watchFileMutationWrite(t, db, ctx, "upload_file_folders", false, false)
	const reason = "cascade after restore"
	deleted := make(chan error, 1)
	go func() { deleted <- deleter.DeleteFolder(folder.ID, 1, reason) }()
	awaitFileQuery(t, started)
	assertFileMutationWaits(t, deleted)
	require.NoError(t, outer.Commit().Error)
	awaitFileMutation(t, deleted)

	var storedFolder model.UploadFileFolder
	require.NoError(t, db.Unscoped().First(&storedFolder, folder.ID).Error)
	require.NotZero(t, storedFolder.DeletedAt)
	var storedFile model.UploadFiles
	require.NoError(t, db.Unscoped().First(&storedFile, file.ID).Error)
	require.NotZero(t, storedFile.DeletedAt)
	require.Equal(t, folder.ID, storedFile.FolderID)
	require.Equal(t, reason, storedFile.DeletedReason)
}
