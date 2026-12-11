package admin_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func TestReciprocalFileMovesSkipConflictsWithoutDeadlock(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	leftName, rightName := uniqueTestName("move_left"), uniqueTestName("move_right")
	left := createRestoreTestFolder(t, db, leftName, "/"+leftName, 0, false)
	right := createRestoreTestFolder(t, db, rightName, "/"+rightName, 0, false)
	leftX := createRestoreTestFile(t, db, left, "x.txt", "x.txt", false)
	leftY := createRestoreTestFile(t, db, left, "y.txt", "y.txt", false)
	rightX := createRestoreTestFile(t, db, right, "x.txt", "x.txt", false)
	rightY := createRestoreTestFile(t, db, right, "y.txt", "y.txt", false)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()

	release := make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	first, _, firstConflict := watchMoveConflict(t, db, ctx, release)
	second, secondStarted, secondConflict := watchMoveConflict(t, db, ctx, release)
	move := func(s *service.FileResourceService, target uint, ids []uint, done chan<- error) {
		result, diff, err := s.MoveFilesWithAudit(&form.FileMove{IDs: ids, FolderID: target})
		if err == nil && (result.Total != 2 || result.Moved != 0 || result.Skipped != 2 ||
			len(diff.Before) != 2 || len(diff.After) != 2 || diff.Before[0] != diff.After[0] ||
			diff.Before[1] != diff.After[1]) {
			err = fmt.Errorf("expected two unchanged skipped files, got %+v, diff %+v", result, diff)
		}
		done <- err
	}
	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	go move(first, left.ID, []uint{rightX.ID, rightY.ID}, firstDone)
	awaitFileQuery(t, firstConflict)
	go move(second, right.ID, []uint{leftY.ID, leftX.ID}, secondDone)
	awaitFileQuery(t, secondStarted)
	// 旧实现会使两边各自持有一个同名索引锁。统一锁序后第二笔在进入文件写操作之前等待。
	select {
	case <-secondConflict:
	case <-time.After(200 * time.Millisecond):
	}
	resume()
	awaitFileMutation(t, firstDone)
	awaitFileMutation(t, secondDone)

	for _, original := range []model.UploadFiles{leftX, leftY, rightX, rightY} {
		var current model.UploadFiles
		require.NoError(t, db.First(&current, original.ID).Error)
		require.Equal(t, original.FolderID, current.FolderID)
		require.Equal(t, original.LogicalPath, current.LogicalPath)
	}
}

// watchMoveConflict 暂停第一条落在活动文件名索引上的冲突写入，便于控制相向移动的事务时序。
func watchMoveConflict(t *testing.T, db *gorm.DB, ctx context.Context, release <-chan struct{}) (*service.FileResourceService, <-chan struct{}, <-chan struct{}) {
	t.Helper()
	pool, err := db.DB()
	require.NoError(t, err)
	worker, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
	require.NoError(t, err)
	started, reached := make(chan struct{}), make(chan struct{})
	var startOnce, conflictOnce sync.Once
	require.NoError(t, worker.Callback().Raw().Before("gorm:raw").Register("observe_reciprocal_move_start", func(tx *gorm.DB) {
		if strings.HasPrefix(tx.Statement.SQL.String(), "UPDATE upload_file_folders FORCE INDEX (PRIMARY)") {
			startOnce.Do(func() { close(started) })
		}
	}))
	require.NoError(t, worker.Callback().Update().After("gorm:update").Register("observe_reciprocal_move_conflict", func(tx *gorm.DB) {
		var conflict *mysqldriver.MySQLError
		if tx.Statement.Table == "upload_files" && errors.As(tx.Error, &conflict) && conflict.Number == 1062 {
			conflictOnce.Do(func() {
				close(reached)
				select {
				case <-release:
				case <-ctx.Done():
				}
			})
		}
	}))
	return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: worker.WithContext(ctx)}), started, reached
}
