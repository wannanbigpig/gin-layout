package admin_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// watchRootNameWrites 在第一次文件状态写入附近建立时序，既允许观察旧路径交错，也允许新路径提前等待。
func watchRootNameWrites(t *testing.T, db *gorm.DB, ctx context.Context, release <-chan struct{}) (*service.FileResourceService, <-chan struct{}, <-chan struct{}) {
	t.Helper()
	pool, err := db.DB()
	require.NoError(t, err)
	worker, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
	require.NoError(t, err)
	started := make(chan struct{})
	written := make(chan struct{})
	var startOnce, writeOnce sync.Once
	isNameWrite := func(tx *gorm.DB) bool {
		changes, ok := tx.Statement.Dest.(map[string]any)
		if !ok || tx.Statement.Table != "upload_files" {
			return false
		}
		_, restoring := changes["deleted_at"]
		_, moving := changes["folder_id"]
		return restoring || moving
	}
	require.NoError(t, worker.Callback().Update().Before("gorm:update").Register("observe_root_name_write", func(tx *gorm.DB) {
		if isNameWrite(tx) {
			startOnce.Do(func() { close(started) })
		}
	}))
	require.NoError(t, worker.Callback().Update().After("gorm:update").Register("pause_root_name_write", func(tx *gorm.DB) {
		if tx.Error == nil && tx.RowsAffected > 0 && isNameWrite(tx) {
			writeOnce.Do(func() {
				close(written)
				select {
				case <-release:
				case <-ctx.Done():
					_ = tx.AddError(ctx.Err())
				}
			})
		}
	}))
	return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: worker.WithContext(ctx)}), started, written
}

func TestRootBatchesRetryDeadlockWithoutReorderingRequests(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	for _, scenario := range []string{"duplicate_id", "already_in_root"} {
		t.Run(scenario, func(t *testing.T) {
			root := model.UploadFileFolder{LogicalPath: "/"}
			leftName, rightName := uniqueTestName("root_left"), uniqueTestName("root_right")
			left := createRestoreTestFolder(t, db, leftName, "/"+leftName, 0, false)
			right := createRestoreTestFolder(t, db, rightName, "/"+rightName, 0, false)
			base := uniqueTestName("interleaved_root_name")
			x, y := base+"_x.txt", base+"_y.txt"
			leftX := createRestoreTestFile(t, db, left, x, x, false)
			leftY := createRestoreTestFile(t, db, left, y, y, false)
			rightX := createRestoreTestFile(t, db, right, x, x, false)
			rightY := createRestoreTestFile(t, db, right, y, y, false)
			leftIDs, rightIDs := []uint{leftX.ID, leftY.ID, leftX.ID}, []uint{rightY.ID, rightX.ID, rightY.ID}
			if scenario == "already_in_root" {
				leftRoot := createRestoreTestFile(t, db, root, base+"_left.txt", "left", false)
				rightRoot := createRestoreTestFile(t, db, root, base+"_right.txt", "right", false)
				leftIDs[2], rightIDs[2] = leftRoot.ID, rightRoot.ID
			}

			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			release := make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			defer resume()
			first, _, wroteFirst := watchRootNameWrites(t, db, ctx, release)
			second, enteringSecond, wroteSecond := watchRootNameWrites(t, db, ctx, release)
			firstDone, secondDone := make(chan error, 1), make(chan error, 1)
			move := func(s *service.FileResourceService, ids []uint, done chan<- error) {
				result, diff, err := s.MoveFilesWithAudit(&form.FileMove{IDs: ids})
				if err == nil && (result.Total != int64(len(ids)) || result.Moved+result.Skipped != result.Total ||
					len(diff.Before) != len(diff.After)) {
					err = fmt.Errorf("unexpected move or audit result: %+v, %+v", result, diff)
				}
				done <- err
			}
			go move(first, leftIDs, firstDone)
			awaitFileQuery(t, wroteFirst)
			go move(second, rightIDs, secondDone)
			awaitFileQuery(t, enteringSecond)
			// 两笔保序移动由不同源目录进入根目录，先各自占用不同的名称。
			select {
			case <-wroteSecond:
			case <-time.After(200 * time.Millisecond):
			}
			resume()
			awaitFileMutation(t, firstDone)
			awaitFileMutation(t, secondDone)

			var files []model.UploadFiles
			require.NoError(t, db.Where("folder_id = 0 AND origin_name IN ?", []string{x, y}).Order("origin_name").Find(&files).Error)
			require.Len(t, files, 2)
			require.Equal(t, x, files[0].OriginName)
			require.Equal(t, y, files[1].OriginName)
			require.Equal(t, "/", files[0].LogicalPath)
			require.Equal(t, "/", files[1].LogicalPath)
		})
	}
}

// TestRootBatchesUseSameNameWriteOrder 复现两批交叉占用名称并核对恢复和移入的最终结果。
func TestRootBatchesUseSameNameWriteOrder(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	root := model.UploadFileFolder{LogicalPath: "/"}
	for _, scenario := range []struct {
		name       string
		move       bool
		suffix     bool
		moveStarts bool
	}{
		{name: "restore_and_restore"},
		{name: "restore_and_move", move: true},
		{name: "move_and_restore", move: true, moveStarts: true},
		{name: "restore_and_move_numbered_name", move: true, suffix: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			base := uniqueTestName("root_name_order")
			first, second := base+"_a.txt", base+"_z.txt"
			original := first
			if scenario.suffix {
				// 在名称索引中，编号名排在第二个名称前，而原名排在第二个名称后。
				original, first, second = base+".txt", base+" (1).txt", base+"!.txt"
				createRestoreTestFile(t, db, root, original, original, false)
			}
			otherFolder := root
			if scenario.move {
				otherFolder = createRestoreTestFolder(t, db, base, "/"+base, 0, false)
			}
			aFirst := createRestoreTestFile(t, db, root, original, original, true)
			bSecond := createRestoreTestFile(t, db, otherFolder, second, second, !scenario.move)
			aSecond := createRestoreTestFile(t, db, root, second, second, true)
			bFirst := createRestoreTestFile(t, db, otherFolder, first, first, !scenario.move)

			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			release := make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			defer resume()
			serviceA, startedA, writtenA := watchRootNameWrites(t, db, ctx, release)
			serviceB, startedB, writtenB := watchRootNameWrites(t, db, ctx, release)
			doneA, doneB := make(chan error, 1), make(chan error, 1)
			restore := func() { doneA <- serviceA.BatchRestore([]uint{aFirst.ID, aSecond.ID}) }
			var moved, skipped int64
			other := func() {
				ids := []uint{bSecond.ID, bFirst.ID}
				if !scenario.move {
					doneB <- serviceB.BatchRestore(ids)
					return
				}
				result, _, err := serviceB.MoveFilesWithAudit(&form.FileMove{IDs: ids})
				if err == nil {
					moved, skipped = result.Moved, result.Skipped
				}
				doneB <- err
			}
			startedSecond, writtenSecond := startedB, writtenB
			if scenario.moveStarts {
				go other()
				awaitFileQuery(t, writtenB)
				go restore()
				startedSecond, writtenSecond = startedA, writtenA
			} else {
				go restore()
				awaitFileQuery(t, writtenA)
				go other()
			}
			awaitFileQuery(t, startedSecond)
			// 旧顺序下第二笔已持另一名称，新顺序下它要等第一笔释放首个名称。
			select {
			case <-writtenSecond:
			case <-time.After(200 * time.Millisecond):
			}
			resume()
			awaitFileMutation(t, doneA)
			awaitFileMutation(t, doneB)

			var movedFiles int64
			for _, pair := range [][2]model.UploadFiles{{aFirst, bFirst}, {aSecond, bSecond}} {
				var a, b model.UploadFiles
				require.NoError(t, db.First(&a, pair[0].ID).Error)
				require.NoError(t, db.First(&b, pair[1].ID).Error)
				require.Zero(t, a.FolderID)
				require.Equal(t, "/", a.LogicalPath)
				base := strings.TrimSuffix(pair[0].OriginName, ".txt")
				target := pair[1].OriginName
				numbered := base + " (1).txt"
				if scenario.suffix && pair[0].ID == aFirst.ID {
					numbered = base + " (2).txt"
				}
				if scenario.move {
					require.Equal(t, target, b.OriginName)
					if b.FolderID == 0 {
						require.Equal(t, "/", b.LogicalPath)
						require.Equal(t, numbered, a.OriginName)
						movedFiles++
					} else {
						require.Equal(t, otherFolder.ID, b.FolderID)
						require.Equal(t, otherFolder.LogicalPath, b.LogicalPath)
						require.Equal(t, target, a.OriginName)
					}
				} else {
					require.Zero(t, b.FolderID)
					require.Equal(t, "/", b.LogicalPath)
					require.ElementsMatch(t, []string{target, numbered}, []string{a.OriginName, b.OriginName})
				}
			}
			if scenario.move {
				require.Equal(t, movedFiles, moved)
				require.Equal(t, int64(2)-movedFiles, skipped)
			}
			if scenario.moveStarts {
				require.EqualValues(t, 2, movedFiles)
			}
		})
	}
}

// TestRootRestoreKeepsOriginalSuffixAllocation 覆盖名称等价及原名与自动编号结果重叠。
func TestRootRestoreKeepsOriginalSuffixAllocation(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	root := model.UploadFileFolder{LogicalPath: "/"}
	base := uniqueTestName("café_restore")
	upper := strings.ToUpper(base)
	createRestoreTestFile(t, db, root, strings.Replace(base, "é", "e", 1)+".txt", base, false)
	first := createRestoreTestFile(t, db, root, upper+".TXT", upper+".TXT", true)
	next := createRestoreTestFile(t, db, root, upper+" (1).TXT", "自定义显示名", true)
	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(t.Context())})
	require.NoError(t, svc.BatchRestore([]uint{next.ID, first.ID}))
	var stored model.UploadFiles
	require.NoError(t, db.First(&stored, first.ID).Error)
	require.Equal(t, upper+" (1).TXT", stored.OriginName)
	require.Equal(t, stored.OriginName, stored.DisplayName)
	stored = model.UploadFiles{}
	require.NoError(t, db.First(&stored, next.ID).Error)
	require.Equal(t, upper+" (1) (1).TXT", stored.OriginName)
	require.Equal(t, "自定义显示名", stored.DisplayName)
}

// TestRootMoveKeepsFirstRequestedAndSkipsConflict 覆盖同一批等价名称和根目录已存在的名称。
func TestRootMoveKeepsFirstRequestedAndSkipsConflict(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	root := model.UploadFileFolder{LogicalPath: "/"}
	nameA, nameB := uniqueTestName("contract_dir_a"), uniqueTestName("contract_dir_b")
	sourceA := createRestoreTestFolder(t, db, nameA, "/"+nameA, 0, false)
	sourceB := createRestoreTestFolder(t, db, nameB, "/"+nameB, 0, false)
	base, blocker := uniqueTestName("café_move"), uniqueTestName("occupied")
	first := createRestoreTestFile(t, db, sourceA, base+".txt", base, false)
	preferred := createRestoreTestFile(t, db, sourceB, strings.ToUpper(strings.Replace(base, "é", "e", 1))+".TXT", base, false)
	rejected := createRestoreTestFile(t, db, sourceB, blocker+".txt", blocker, false)
	createRestoreTestFile(t, db, root, strings.ToUpper(blocker)+".TXT", blocker, false)
	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(t.Context())})
	res, _, err := svc.MoveFilesWithAudit(&form.FileMove{IDs: []uint{preferred.ID, rejected.ID, first.ID}})
	require.NoError(t, err)
	require.EqualValues(t, 3, res.Total)
	require.EqualValues(t, 1, res.Moved)
	require.EqualValues(t, 2, res.Skipped)
	for _, want := range []struct {
		file   model.UploadFiles
		folder model.UploadFileFolder
	}{{first, sourceA}, {preferred, root}, {rejected, sourceB}} {
		var got model.UploadFiles
		require.NoError(t, db.First(&got, want.file.ID).Error)
		require.Equal(t, want.folder.ID, got.FolderID)
		require.Equal(t, want.folder.LogicalPath, got.LogicalPath)
		require.Equal(t, want.file.OriginName, got.OriginName)
	}
}

// TestRootBatchRestoreRollsBackOnSuffixExhaustion 验证后一个文件编号用尽时整批回滚。
func TestRootBatchRestoreRollsBackOnSuffixExhaustion(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	root := model.UploadFileFolder{LogicalPath: "/"}
	base := uniqueTestName("root_batch_exhausted")
	free := createRestoreTestFile(t, db, root, base+"_free.txt", base, true)
	folder := createRestoreTestFolder(t, db, base, "/"+base, 0, false)
	other := createRestoreTestFile(t, db, folder, "other.txt", "other.txt", true)
	exhausted := createRestoreTestFile(t, db, root, base+".txt", base, true)
	createRestoreTestFile(t, db, root, base+".txt", base, false)
	for i := 1; i <= 100; i++ {
		createRestoreTestFile(t, db, root, fmt.Sprintf("%s (%d).txt", base, i), base, false)
	}
	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db.WithContext(t.Context())})
	var nameError *e.BusinessError
	require.ErrorAs(t, svc.BatchRestore([]uint{exhausted.ID, free.ID, other.ID}), &nameError)
	require.Equal(t, e.FileNameExists, nameError.GetCode())
	for _, original := range []model.UploadFiles{free, other, exhausted} {
		var stored model.UploadFiles
		require.NoError(t, db.Unscoped().First(&stored, original.ID).Error)
		require.Equal(t, original.DeletedAt, stored.DeletedAt)
		require.Equal(t, original.OriginName, stored.OriginName)
	}
}

// TestRootMoveRollsBackOnWriteError 验证实际写过文件后发生技术错误仍会回滚整批。
func TestRootMoveRollsBackOnWriteError(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	base := uniqueTestName("root_move_rollback")
	source := createRestoreTestFolder(t, db, base, "/"+base, 0, false)
	first := createRestoreTestFile(t, db, source, base+"_a.txt", base, false)
	second := createRestoreTestFile(t, db, source, base+"_z.txt", base, false)
	pool, err := db.DB()
	require.NoError(t, err)
	worker, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
	require.NoError(t, err)
	writeError := errors.New("root batch move write failed")
	require.NoError(t, worker.Callback().Update().After("gorm:update").Register("fail_root_move_after_write", func(tx *gorm.DB) {
		if tx.Statement.Table == "upload_files" && tx.Error == nil && tx.RowsAffected > 0 {
			_ = tx.AddError(writeError)
		}
	}))
	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: worker.WithContext(t.Context())})
	_, _, err = svc.MoveFilesWithAudit(&form.FileMove{IDs: []uint{first.ID, second.ID}})
	require.ErrorIs(t, err, writeError)
	for _, file := range []model.UploadFiles{first, second} {
		var stored model.UploadFiles
		require.NoError(t, db.First(&stored, file.ID).Error)
		require.Equal(t, source.ID, stored.FolderID)
		require.Equal(t, source.LogicalPath, stored.LogicalPath)
	}
}
