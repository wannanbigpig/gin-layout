package admin_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

type fileRaceContextKey struct{}

// Pause after the real query has returned while its transaction still owns row locks.
func pauseFileQuery(t *testing.T, db *gorm.DB, table string) (*gorm.DB, <-chan struct{}, func()) {
	t.Helper()
	name := uniqueTestName("pause_query")
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), fileRaceContextKey{}, name), 8*time.Second)
	reached, release := make(chan struct{}), make(chan struct{})
	var pauseOnce, releaseOnce sync.Once
	resume := func() { releaseOnce.Do(func() { close(release) }) }
	if err := db.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == table && tx.Statement.Context.Value(fileRaceContextKey{}) == name && tx.Error == nil && tx.RowsAffected > 0 {
			pauseOnce.Do(func() {
				close(reached)
				select {
				case <-release:
				case <-ctx.Done():
				}
			})
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		resume()
		cancel()
		db.Callback().Query().Remove(name)
	})
	return db.WithContext(ctx), reached, resume
}

func awaitFileQuery(t *testing.T, reached <-chan struct{}) {
	t.Helper()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("query did not reach the controlled interleaving")
	}
}

func assertFileMutationWaits(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatalf("mutation bypassed the pending transaction: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
}

func awaitFileMutation(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("mutation did not finish")
	}
}

func TestFolderCreateSerializesWithAncestorMutation(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, rename := range []bool{false, true} {
		t.Run(map[bool]string{false: "delete", true: "rename"}[rename], func(t *testing.T) {
			parent := model.UploadFileFolder{Name: uniqueTestName("parent"), LogicalPath: "/parent"}
			if err := db.Create(&parent).Error; err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				db.Unscoped().Where("id = ? OR parent_id = ?", parent.ID, parent.ID).Delete(&model.UploadFileFolder{})
			})
			workerDB, reached, resume := pauseFileQuery(t, db, "upload_file_folders")
			created := make(chan *resources.FileFolderResources, 1)
			createDone := make(chan error, 1)
			go func() {
				child, err := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: workerDB}).CreateFolder(&form.FileFolderCreate{ParentID: parent.ID, Name: "child"}, 1)
				created <- child
				createDone <- err
			}()
			awaitFileQuery(t, reached)
			mutationDone := make(chan error, 1)
			go func() {
				svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
				if rename {
					_, _, err := svc.UpdateFolderWithAudit(&form.FileFolderUpdate{ID: parent.ID, Name: "renamed"}, 1)
					mutationDone <- err
				} else {
					mutationDone <- svc.DeleteFolder(parent.ID, 1, "")
				}
			}()
			assertFileMutationWaits(t, mutationDone)
			resume()
			awaitFileMutation(t, createDone)
			awaitFileMutation(t, mutationDone)
			child := <-created
			if child == nil {
				t.Fatal("created folder missing")
			}
			var stored model.UploadFileFolder
			if err := db.Unscoped().First(&stored, child.ID).Error; err != nil {
				t.Fatal(err)
			}
			if rename {
				if stored.DeletedAt != 0 || stored.LogicalPath != "/renamed/child" {
					t.Fatalf("stale child: %+v", stored)
				}
			} else if stored.DeletedAt == 0 {
				t.Fatalf("cascade missed new child: %+v", stored)
			}
		})
	}
}

func TestLocalUploadKeepsObjectWhileTrashDestroyWaits(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	previousBase := config.Config.BasePath
	base := t.TempDir()
	config.Config.BasePath = base
	t.Cleanup(func() { config.Config.BasePath = previousBase })
	newService := func(db *gorm.DB) *service.FileResourceService {
		return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{
			DB: db,
			ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
				cfg := filestorage.DefaultConfig()
				return filestorage.NewLocalDriver(cfg.Local, filepath.Join(base, "storage/public"), filepath.Join(base, "storage/private")), cfg, model.StorageDriverLocal, nil
			},
		})
	}
	content := uniqueTestName("object_content")
	header := func(name string) *multipart.FileHeader {
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		part, err := writer.CreateFormFile("files", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest(http.MethodPost, "/", &buf)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		if err := req.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { req.MultipartForm.RemoveAll() })
		return req.MultipartForm.File["files"][0]
	}
	first, err := newService(db).UploadLocal([]*multipart.FileHeader{header(uniqueTestName("old") + ".txt")}, &form.FileLocalUpload{IsPublic: global.Yes}, 1)
	if err != nil {
		t.Fatal(err)
	}
	old := first.Items[0]
	t.Cleanup(func() {
		db.Unscoped().Where("file_object_id = ?", old.FileObjectID).Delete(&model.UploadFiles{})
		db.Delete(&model.UploadFileObject{}, old.FileObjectID)
	})
	if err := newService(db).Delete(old.ID, 1, "", false); err != nil {
		t.Fatal(err)
	}
	workerDB, reached, resume := pauseFileQuery(t, db, "upload_file_objects")
	newHeader := header(uniqueTestName("new") + ".txt")
	uploaded := make(chan *resources.FileLocalUploadBatchResult, 1)
	uploadDone := make(chan error, 1)
	go func() {
		result, err := newService(workerDB).UploadLocal([]*multipart.FileHeader{newHeader}, &form.FileLocalUpload{IsPublic: global.Yes}, 2)
		uploaded <- result
		uploadDone <- err
	}()
	awaitFileQuery(t, reached)
	destroyDone := make(chan error, 1)
	go func() { destroyDone <- newService(db).DestroyFromTrash(old.ID) }()
	assertFileMutationWaits(t, destroyDone)
	resume()
	awaitFileMutation(t, uploadDone)
	awaitFileMutation(t, destroyDone)
	result := <-uploaded
	if result == nil || len(result.Items) != 1 {
		t.Fatal("new upload missing")
	}
	item := result.Items[0]
	if item.FileObjectID != old.FileObjectID {
		t.Fatal("expected physical object reuse")
	}
	var object model.UploadFileObject
	if err := db.First(&object, item.FileObjectID).Error; err != nil {
		t.Fatalf("object disappeared: %v", err)
	}
	if _, err := os.Stat(filepath.Join(object.StorageBase, filepath.FromSlash(object.ObjectKey))); err != nil {
		t.Fatalf("physical file disappeared: %v", err)
	}
}

func TestTrashDestroyRouteRejectsActiveReferencedFile(t *testing.T) {
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	file := model.UploadFiles{
		OriginName: uniqueTestName("active"),
		UUID:       uniqueCompactTestName("active"),
	}
	if err := db.Create(&file).Error; err != nil {
		t.Fatal(err)
	}
	ref := model.UploadFileReference{
		FileID:     file.ID,
		UUID:       file.UUID,
		OwnerType:  "review_test",
		OwnerID:    1,
		OwnerField: "attachment",
	}
	if err := db.Create(&ref).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("file_id = ?", file.ID).Delete(&model.UploadFileReference{})
		db.Unscoped().Delete(&file)
	})
	body := mustJSONBody(t, map[string]any{"id": file.ID})
	resp := postRequest("/admin/v1/system/file/trash/destroy", &body)
	if resp.Code != http.StatusBadRequest || decodeResult(t, resp).Code != e.FileNotInTrash {
		t.Fatalf("active file accepted: %s", resp.Body.String())
	}
	if err := db.First(&ref, ref.ID).Error; err != nil {
		t.Fatal("business reference was deleted")
	}
}

type pausedGeneratedFileDriver struct {
	filestorage.Driver
	beforePut func()
}

func (d pausedGeneratedFileDriver) Put(ctx context.Context, input filestorage.PutInput) (filestorage.PutResult, error) {
	d.beforePut()
	return d.Driver.Put(ctx, input)
}

func TestGeneratedObjectBecomesReusableAfterPhysicalWrite(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	previousBase := config.Config.BasePath
	config.Config.BasePath = base
	t.Cleanup(func() { config.Config.BasePath = previousBase })
	cfg := filestorage.DefaultConfig()
	local := filestorage.NewLocalDriver(cfg.Local, filepath.Join(base, "storage/public"), filepath.Join(base, "storage/private"))
	folder := model.UploadFileFolder{Name: uniqueTestName("generated"), LogicalPath: "/generated"}
	if err := db.Create(&folder).Error; err != nil {
		t.Fatal(err)
	}
	content := uniqueTestName("generated_content")
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
	t.Cleanup(func() {
		db.Unscoped().Where("folder_id = ?", folder.ID).Delete(&model.UploadFiles{})
		db.Where("hash = ?", hash).Delete(&model.UploadFileObject{})
		db.Unscoped().Delete(&folder)
	})
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	resume := func() { once.Do(func() { close(release) }) }
	t.Cleanup(resume)
	driver := pausedGeneratedFileDriver{
		Driver: local,
		beforePut: func() {
			close(reached)
			select {
			case <-release:
			case <-time.After(5 * time.Second):
			}
		},
	}
	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{
		DB: db,
		ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
			return driver, cfg, model.StorageDriverLocal, nil
		},
	})
	done := make(chan error, 1)
	expires := time.Now().Add(time.Hour)
	go func() {
		_, err := svc.CreateFromReader(context.Background(), service.ServerGeneratedFileInput{
			UID:        1,
			FolderID:   folder.ID,
			OriginName: "report.txt",
			MimeType:   "text/plain",
			IsPublic:   global.Yes,
			Reader:     bytes.NewBufferString(content),
			ExpiresAt:  &expires,
		})
		done <- err
	}()
	awaitFileQuery(t, reached)
	var visible int64
	if err := db.Model(&model.UploadFileObject{}).Where("hash = ? AND status = ?", hash, model.StorageStatusStored).Count(&visible).Error; err != nil {
		t.Fatal(err)
	}
	if visible != 0 {
		t.Fatal("another upload can reuse the object before its physical content exists")
	}
	resume()
	awaitFileMutation(t, done)
	if err := db.Model(&model.UploadFileObject{}).Where("hash = ? AND status = ?", hash, model.StorageStatusStored).Count(&visible).Error; err != nil {
		t.Fatal(err)
	}
	if visible != 1 {
		t.Fatal("completed object was not published")
	}
	var object model.UploadFileObject
	if err := db.Where("hash = ?", hash).First(&object).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(object.StorageBase, filepath.FromSlash(object.ObjectKey))); err != nil {
		t.Fatalf("published object is unreadable: %v", err)
	}
}

func TestDeleteFolderWaitsForRenameAndMove(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"rename", "move"} {
		t.Run(op, func(t *testing.T) {
			name := uniqueTestName("source")
			folder := model.UploadFileFolder{Name: name, LogicalPath: "/" + name}
			targetName := uniqueTestName("target")
			target := model.UploadFileFolder{Name: targetName, LogicalPath: "/" + targetName}
			for _, row := range []*model.UploadFileFolder{&folder, &target} {
				if err := db.Create(row).Error; err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Unscoped().Delete(row) })
			}
			nameForCallback := uniqueTestName("wait_for_directory_write")
			ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), fileRaceContextKey{}, nameForCallback), 8*time.Second)
			defer cancel()
			workerDB := db.WithContext(ctx)
			reached, release := make(chan struct{}), make(chan struct{})
			if err := db.Callback().Raw().After("gorm:raw").Register(nameForCallback, func(tx *gorm.DB) {
				if tx.Statement.Context.Value(fileRaceContextKey{}) == nameForCallback && tx.Error == nil &&
					strings.HasPrefix(tx.Statement.SQL.String(), "UPDATE upload_file_folders FORCE INDEX (PRIMARY) SET id = id") {
					close(reached)
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
			}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Callback().Raw().Remove(nameForCallback) })
			editDone := make(chan error, 1)
			go func() {
				svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: workerDB})
				var err error
				if op == "move" {
					_, err = svc.MoveFolder(&form.FileFolderMove{ID: folder.ID, ParentID: target.ID}, 1)
				} else {
					_, err = svc.UpdateFolder(&form.FileFolderUpdate{ID: folder.ID, Name: name + "-renamed"}, 1)
				}
				editDone <- err
			}()
			awaitFileQuery(t, reached)
			deleteDone := make(chan error, 1)
			go func() {
				deleteDone <- service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db}).DeleteFolder(folder.ID, 1, "")
			}()
			assertFileMutationWaits(t, deleteDone)
			close(release)
			awaitFileMutation(t, editDone)
			awaitFileMutation(t, deleteDone)
			var stored model.UploadFileFolder
			if err := db.Unscoped().First(&stored, folder.ID).Error; err != nil || stored.DeletedAt == 0 {
				t.Fatalf("folder was not kept deleted: %+v / %v", stored, err)
			}
		})
	}
}
