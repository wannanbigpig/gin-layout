package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestAttachmentBindingUsesBatchFilePrimaryKeyOrder 验证 UUID 顺序和主键顺序相反时，附件绑定和批量文件操作共享锁序。
func TestAttachmentBindingUsesBatchFilePrimaryKeyOrder(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	for _, module := range []string{"article", "work_order"} {
		t.Run(module, func(t *testing.T) {
			endpoint := newAttachmentBindingEndpoint(t, db, module)
			for _, action := range []string{"rename_folder", "move_folder", "move_files", "batch_delete"} {
				t.Run(action, func(t *testing.T) {
					verifyConcurrentAttachmentBinding(t, db, endpoint, action)
				})
			}
		})
	}
}

func verifyConcurrentAttachmentBinding(t *testing.T, db *gorm.DB, endpoint attachmentBindingEndpoint, action string) {
	t.Helper()
	folderName := uniqueCompactTestName("attach_order_dir")
	folder := createRestoreTestFolder(t, db, folderName, "/"+folderName, 0, false)
	target := createRestoreTestFolder(t, db, folderName+"_target", "/"+folderName+"_target", 0, false)
	prefix := fmt.Sprintf("%x", [16]byte(uuid.New()))[:30]
	lowerID := bindingAttachment(t, db, endpoint.uid, prefix+"60", time.Time{})
	higherID := bindingAttachment(t, db, endpoint.uid, prefix+"10", time.Time{})
	require.Less(t, lowerID.ID, higherID.ID)
	ids := []uint{higherID.ID, lowerID.ID}
	require.NoError(t, db.Model(&model.UploadFiles{}).Where("id IN ?", ids).
		Updates(map[string]any{"folder_id": folder.ID, "logical_path": folder.LogicalPath}).Error)

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	secondPoint, releaseSecond := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(releaseSecond) })
	var queries atomic.Int32
	const queryHook = "test:pause_second_attachment_point"
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(queryHook, func(tx *gorm.DB) {
		if tx.Statement.Table != "upload_files" || !fileQueryTakesExclusiveLock(tx) || queries.Add(1) != 2 {
			return
		}
		close(secondPoint)
		select {
		case <-releaseSecond:
		case <-ctx.Done():
			_ = tx.AddError(ctx.Err())
		}
	}))
	var workers sync.WaitGroup
	defer func() {
		resume()
		cancel()
		workers.Wait()
		require.NoError(t, db.Callback().Query().Remove(queryHook))
	}()

	mutationStarted := make(chan struct{})
	signalMutation := sync.OnceFunc(func() { close(mutationStarted) })
	workerDB := bindingAttachmentTestDB(t, db).WithContext(ctx)
	// 目录改名、移动和移入用主键写保护，批量软删用锁定读。分别在实际 SQL 入口观察。
	require.NoError(t, workerDB.Callback().Raw().Before("gorm:raw").Register("test:observe_file_batch_guard", func(tx *gorm.DB) {
		if strings.HasPrefix(tx.Statement.SQL.String(), "UPDATE upload_files FORCE INDEX (PRIMARY) SET id = id WHERE id IN") {
			signalMutation()
		}
	}))
	require.NoError(t, workerDB.Callback().Query().Before("gorm:query").Register("test:observe_file_batch_delete", func(tx *gorm.DB) {
		if tx.Statement.Table == "upload_files" && fileQueryTakesExclusiveLock(tx) {
			signalMutation()
		}
	}))

	body := endpoint.requestBody(t, uniqueCompactTestName("attach_batch_order"), lowerID.UUID, higherID.UUID)
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, endpoint.path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", endpoint.token)
	bound := make(chan *httptest.ResponseRecorder, 1)
	workers.Go(func() {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		bound <- response
	})
	awaitFileQuery(t, secondPoint)

	worker := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: workerDB})
	mutated := make(chan error, 1)
	var deletion *service.FileBatchDeleteResult
	expectedFolderID, expectedPath := folder.ID, folder.LogicalPath
	workers.Go(func() {
		var err error
		switch action {
		case "rename_folder":
			rename := folderName + "_renamed"
			expectedPath = "/" + rename
			_, _, err = worker.UpdateFolderWithAudit(&form.FileFolderUpdate{ID: folder.ID, Name: rename}, endpoint.uid)
		case "move_folder":
			expectedPath = target.LogicalPath + "/" + folderName
			_, _, err = worker.MoveFolderWithAudit(&form.FileFolderMove{ID: folder.ID, TargetParentID: target.ID}, endpoint.uid)
		case "move_files":
			expectedFolderID, expectedPath = target.ID, target.LogicalPath
			_, _, err = worker.MoveFilesWithAudit(&form.FileMove{FolderID: target.ID, IDs: ids})
		case "batch_delete":
			deletion, err = worker.BatchDelete(ids, endpoint.uid, "", false)
		}
		mutated <- err
	})
	awaitFileQuery(t, mutationStarted)
	assertFileMutationWaits(t, mutated)
	resume()

	select {
	case response := <-bound:
		result := decodeResult(t, response)
		require.Zero(t, result.Code, result.Msg)
		endpoint.cleanup(t, db, uint(result.Data.(map[string]any)["id"].(float64)))
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	awaitFileMutation(t, mutated)

	var files []model.UploadFiles
	require.NoError(t, db.Where("id IN ?", ids).Find(&files).Error)
	require.Len(t, files, 2)
	for _, file := range files {
		require.Equal(t, expectedFolderID, file.FolderID)
		require.Equal(t, expectedPath, file.LogicalPath)
	}
	var references []model.UploadFileReference
	require.NoError(t, db.Where("file_id IN ? AND owner_type = ?", ids, endpoint.ownerType).Order("id ASC").Find(&references).Error)
	require.Len(t, references, 2)
	require.Equal(t, lowerID.ID, references[0].FileID)
	require.Equal(t, higherID.ID, references[1].FileID)
	if action == "batch_delete" {
		require.NotNil(t, deletion)
		require.Zero(t, deletion.Deleted)
		require.Equal(t, 2, deletion.Failed)
		for _, failure := range deletion.Failures {
			require.Equal(t, e.FileReferenced, failure.Code)
			require.Len(t, failure.References, 1)
		}
	}
}

func fileQueryTakesExclusiveLock(tx *gorm.DB) bool {
	lock, ok := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
	return ok && lock.Strength == "UPDATE"
}
