package admin_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	dateutils "github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	rolesvc "github.com/wannanbigpig/gin-layout/internal/service/role"
	"github.com/wannanbigpig/gin-layout/internal/service/sys_dict"
	"github.com/wannanbigpig/gin-layout/internal/service/taskcenter"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func TestSchemaReviewActiveUniqueKeysAllowRepeatedHistoricalValues(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		table string
		key   string
		extra map[string]any
	}{
		{"admin_user", "username", nil},
		{"api", "code", nil},
		{"department", "code", nil},
		{"role", "code", nil},
		{"sys_config", "config_key", nil},
		{"sys_dict_type", "type_code", nil},
		{"sys_dict_item", "value", map[string]any{"type_code": "schema_review"}},
		{"task_definitions", "code", nil},
		{"upload_files", "origin_name", map[string]any{"folder_id": 0}},
		{"upload_file_folders", "name", map[string]any{"parent_id": 0}},
	} {
		t.Run(tc.table, func(t *testing.T) {
			value := uniqueCompactTestName("uk")
			t.Cleanup(func() { db.Table(tc.table).Where(tc.key+" = ?", value).Delete(map[string]any{}) })
			row := func(i int) map[string]any {
				values := map[string]any{tc.key: value, "deleted_at": 0}
				for key, val := range tc.extra {
					values[key] = val
				}
				if tc.table == "upload_files" {
					values["uuid"] = fmt.Sprintf("%s%d", value, i)
				}
				return values
			}
			stamp := time.Now().Unix()
			for i := 0; i < 2; i++ {
				if err := db.Table(tc.table).Create(row(i)).Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Table(tc.table).Where(tc.key+" = ? AND deleted_at = 0", value).Update("deleted_at", stamp).Error; err != nil {
					t.Fatalf("same-second historical value could not be retained: %v", err)
				}
			}
			if err := db.Table(tc.table).Create(row(2)).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Table(tc.table).Create(row(3)).Error; err == nil {
				t.Fatal("duplicate active business value was accepted")
			}
		})
	}
}

func TestSchemaReviewLoginLocksAtConfiguredFailureCount(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	username := uniqueCompactTestName("lock")
	t.Cleanup(func() { db.Where("username = ?", username).Delete(&model.LoginSecurityState{}) })
	state := model.NewLoginSecurityState()
	state.SetDB(db)
	for i := 1; i <= 5; i++ {
		if err := state.IncrementFailCount(username, 5, 15); err != nil {
			t.Fatal(err)
		}
		var stored model.LoginSecurityState
		if err := db.Where("username = ?", username).First(&stored).Error; err != nil {
			t.Fatal(err)
		}
		if stored.FailCount != uint(i) || (stored.LockUntil != nil) != (i == 5) {
			t.Fatalf("failure %d: count=%d lock=%v", i, stored.FailCount, stored.LockUntil)
		}
	}
}

func TestSchemaReviewMySQLFieldCapacity(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("animation", func(t *testing.T) {
		menu := model.Menu{Code: uniqueCompactTestName("anim"), AnimateDuration: 1.5}
		t.Cleanup(func() { db.Unscoped().Delete(&menu) })
		if err := db.Create(&menu).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.First(&menu, menu.ID).Error; err != nil || menu.AnimateDuration != 1.5 {
			t.Fatalf("animation duration lost: duration=%v err=%v", menu.AnimateDuration, err)
		}
	})
	t.Run("long_cron", func(t *testing.T) {
		recorder := taskcenter.NewRecorderWithDB(db)
		run, err := recorder.Start(context.Background(), taskcenter.RunStart{
			TaskCode: uniqueCompactTestName("long"),
			Kind:     model.TaskKindCron,
			Source:   model.TaskSourceCron,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			db.Where("run_id = ?", run.ID).Delete(&model.TaskRunEvent{})
			db.Delete(&model.TaskRun{}, run.ID)
			db.Where("task_code = ?", run.TaskCode).Delete(&model.TaskRunStat{})
			db.Where("task_code = ?", run.TaskCode).Delete(&model.CronTaskState{})
		})
		started := time.Now().Add(-21 * time.Minute)
		run.StartedAt = &dateutils.FormatDate{Time: started}
		if err := db.Model(&model.TaskRun{}).Where("id = ?", run.ID).Update("started_at", started).Error; err != nil {
			t.Fatal(err)
		}
		if err := recorder.Finish(context.Background(), run, taskcenter.RunFinish{}); err != nil {
			t.Fatal(err)
		}
		var stored model.TaskRun
		if err := db.First(&stored, run.ID).Error; err != nil || stored.Status != model.TaskRunStatusSuccess || stored.DurationMS < 1_200_000 {
			t.Fatalf("long task completion lost: %+v err=%v", stored, err)
		}
	})
}

// Use the same database collation and indexed equality as production uploads.
func schemaReviewDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestSchemaReviewRoleDeleteRevokesConcurrentBinding(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	user := model.AdminUser{Username: uniqueCompactTestName("grant"), Status: 1}
	role := model.Role{
		Code:      uniqueCompactTestName("grantrole"),
		Name:      "schema review",
		Status:    1,
		DataScope: access.DataScopeDept,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&role).Error; err != nil {
		t.Fatal(err)
	}
	menu := findMenuByCode(t, "dashboard:overview")
	if err := db.Create(&model.RoleMenuMap{RoleId: role.ID, MenuId: menu.ID}).Error; err != nil {
		t.Fatal(err)
	}
	subject := access.NewUserPermissionSyncService().UserKey(user.ID)
	t.Cleanup(func() {
		db.Exec("DELETE FROM casbin_rule WHERE v0 = ?", subject)
		db.Where("uid = ?", user.ID).Delete(&model.AdminUserRoleMap{})
		db.Where("role_id = ?", role.ID).Delete(&model.RoleMenuMap{})
		db.Unscoped().Delete(&role)
		db.Unscoped().Delete(&user)
	})
	workerDB, reached, resume := pauseFileQuery(t, db, "permission_policy_versions")
	bound := make(chan error, 1)
	go func() {
		coordinator := access.NewPermissionSyncCoordinator()
		bound <- coordinator.RunAfterCommitWithCode(workerDB, 0, func(tx *gorm.DB) error {
			if err := tx.Create(&model.AdminUserRoleMap{Uid: user.ID, RoleId: role.ID}).Error; err != nil {
				return err
			}
			return coordinator.SyncUser(user.ID, tx)
		})
	}()
	awaitFileQuery(t, reached)
	deleted := make(chan error, 1)
	go func() { deleted <- rolesvc.NewRoleService().Delete(role.ID) }()
	assertFileMutationWaits(t, deleted)
	resume()
	awaitFileMutation(t, bound)
	awaitFileMutation(t, deleted)
	var count int64
	if err := db.Table("casbin_rule").Where("ptype = ? AND v0 = ?", "p", subject).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("deleted role left %d stale permissions for the concurrently bound user", count)
	}
}

func TestSchemaReviewDictionaryDeleteCannotOrphanConcurrentItem(t *testing.T) {
	db := schemaReviewDB(t)
	kind := model.SysDictType{TypeCode: uniqueCompactTestName("dict")}
	if err := db.Create(&kind).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		var ids []uint
		db.Unscoped().Model(&model.SysDictItem{}).Where("type_code = ?", kind.TypeCode).Pluck("id", &ids)
		if len(ids) > 0 {
			db.Where("dict_item_id IN ?", ids).Delete(&model.SysDictItemI18n{})
		}
		db.Unscoped().Where("type_code = ?", kind.TypeCode).Delete(&model.SysDictItem{})
		db.Unscoped().Delete(&kind)
	})
	reached, release := make(chan struct{}), make(chan struct{})
	var paused atomic.Bool
	callback := uniqueCompactTestName("dictpause")
	if err := db.Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
		if _, locked := tx.Statement.Clauses["FOR"]; !locked || tx.Statement.Table != "sys_dict_type" || tx.Error != nil {
			return
		}
		for _, value := range tx.Statement.Vars {
			if value == kind.TypeCode && paused.CompareAndSwap(false, true) {
				close(reached)
				<-release
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Callback().Query().Remove(callback) })
	var value form.DictItemValue
	if err := value.UnmarshalParam("one"); err != nil {
		t.Fatal(err)
	}
	created := make(chan error, 1)
	go func() {
		created <- sys_dict.NewSysDictService().CreateItem(&form.CreateSysDictItem{SysDictItemPayload: form.SysDictItemPayload{
			TypeCode:  kind.TypeCode,
			Value:     &value,
			LabelI18n: map[string]string{"zh-CN": "一个"},
		}})
	}()
	awaitFileQuery(t, reached)
	deleted := make(chan error, 1)
	go func() { deleted <- sys_dict.NewSysDictService().DeleteType(kind.ID) }()
	var deleteErr error
	deleteFinished := false
	select {
	case deleteErr = <-deleted:
		deleteFinished = true
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	awaitFileMutation(t, created)
	if !deleteFinished {
		deleteErr = <-deleted
	}
	var count int64
	if err := db.Model(&model.SysDictType{}).Where("id = ?", kind.ID).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if deleteErr == nil || count != 1 {
		t.Fatalf("concurrent type deletion orphaned its new item: type_count=%d delete_error=%v", count, deleteErr)
	}
}

// TestSchemaReviewDictionaryTypeUpdateDoesNotRestoreDeletedRow 验证并发删除先完成时，修改类型不会恢复记录或译文。
func TestSchemaReviewDictionaryTypeUpdateDoesNotRestoreDeletedRow(t *testing.T) {
	db := schemaReviewDB(t)
	kind := model.SysDictType{TypeCode: uniqueCompactTestName("dictedit")}
	require.NoError(t, db.Create(&kind).Error)
	t.Cleanup(func() {
		require.NoError(t, model.NewSysDictTypeI18n().DeleteByTypeIDs([]uint{kind.ID}, db))
		require.NoError(t, db.Unscoped().Delete(&kind).Error)
	})
	require.NoError(t, model.NewSysDictTypeI18n().UpsertTypeNames(kind.ID, map[string]string{"zh-CN": "旧名称"}, db))

	reached, release := make(chan struct{}), make(chan struct{})
	var paused atomic.Bool
	var once sync.Once
	resume := func() { once.Do(func() { close(release) }) }
	defer resume()
	callback := uniqueCompactTestName("dicteditpause")
	require.NoError(t, db.Callback().Raw().Before("gorm:raw").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.SQL.String() == "UPDATE sys_dict_type SET id = id WHERE id = ?" && paused.CompareAndSwap(false, true) {
			close(reached)
			<-release
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Raw().Remove(callback)) })

	dict := sys_dict.NewSysDictService()
	updated := make(chan error, 1)
	go func() {
		updated <- dict.UpdateType(&form.UpdateSysDictType{Id: kind.ID, SysDictTypePayload: form.SysDictTypePayload{
			TypeNameI18n: map[string]string{"en-US": "Updated"},
		}})
	}()
	awaitFileQuery(t, reached)
	deleted := make(chan error, 1)
	go func() { deleted <- dict.DeleteType(kind.ID) }()
	awaitFileMutation(t, deleted)
	resume()
	select {
	case err := <-updated:
		var business *e.BusinessError
		require.ErrorAs(t, err, &business)
		require.Equal(t, e.NotFound, business.GetCode())
	case <-time.After(5 * time.Second):
		t.Fatal("dictionary type update did not finish")
	}
	var stored model.SysDictType
	require.NoError(t, db.Unscoped().First(&stored, kind.ID).Error)
	require.NotZero(t, stored.DeletedAt)
	translations, err := model.NewSysDictTypeI18n().LocaleNameMapByTypeID(kind.ID)
	require.NoError(t, err)
	require.Empty(t, translations)
}

func schemaReviewUploadHeader(t *testing.T, name, content string) *multipart.FileHeader {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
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
	req, err := http.NewRequest(http.MethodPost, "/", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if err := req.ParseMultipartForm(1 << 20); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = req.MultipartForm.RemoveAll() })
	return req.MultipartForm.File["files"][0]
}

func TestSchemaReviewUploadUsesMySQLNameComparison(t *testing.T) {
	db := schemaReviewDB(t)
	previous := config.Config.BasePath
	config.Config.BasePath = t.TempDir()
	t.Cleanup(func() { config.Config.BasePath = previous })
	folder := model.UploadFileFolder{Name: uniqueCompactTestName("names"), LogicalPath: "/names"}
	if err := db.Create(&folder).Error; err != nil {
		t.Fatal(err)
	}
	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
	t.Cleanup(func() {
		var ids []uint
		db.Unscoped().Model(&model.UploadFiles{}).Where("folder_id = ?", folder.ID).Pluck("file_object_id", &ids)
		db.Unscoped().Where("folder_id = ?", folder.ID).Delete(&model.UploadFiles{})
		if len(ids) > 0 {
			db.Where("id IN ?", ids).Delete(&model.UploadFileObject{})
		}
		db.Unscoped().Delete(&folder)
	})
	for i, tc := range []struct{ name, want string }{
		{"report.txt", "report.txt"}, {"report (1).txt", "report (1).txt"}, {"REPORT.txt", "REPORT (2).txt"},
		{"café.txt", "café.txt"}, {"CAFE (1).txt", "CAFE (1).txt"}, {"cafe.txt", "cafe (2).txt"},
		{strings.Repeat("a", 251) + ".txt", strings.Repeat("a", 251) + ".txt"},
		{strings.Repeat("a", 251) + ".txt", strings.Repeat("a", 247) + " (1).txt"},
	} {
		header := schemaReviewUploadHeader(t, tc.name, fmt.Sprintf("content %d", i))
		result, err := svc.UploadLocal([]*multipart.FileHeader{header}, &form.FileLocalUpload{FolderID: folder.ID}, 1)
		if err != nil {
			t.Fatalf("upload %d failed: %v", i, err)
		}
		if result == nil || len(result.Items) != 1 || result.Items[0].OriginName != tc.want {
			t.Fatalf("unexpected upload name for %q: want %q, result=%+v", tc.name, tc.want, result)
		}
	}
}

func TestSchemaReviewFolderDeleteCannotOrphanUpload(t *testing.T) {
	db := schemaReviewDB(t)
	previous := config.Config.BasePath
	config.Config.BasePath = t.TempDir()
	t.Cleanup(func() { config.Config.BasePath = previous })
	folder := model.UploadFileFolder{Name: uniqueCompactTestName("parent"), LogicalPath: "/parent"}
	if err := db.Create(&folder).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		var ids []uint
		db.Unscoped().Model(&model.UploadFiles{}).Where("folder_id = ?", folder.ID).Pluck("file_object_id", &ids)
		db.Unscoped().Where("folder_id = ?", folder.ID).Delete(&model.UploadFiles{})
		if len(ids) > 0 {
			db.Where("id IN ?", ids).Delete(&model.UploadFileObject{})
		}
		db.Unscoped().Delete(&folder)
	})
	worker, reached, resume := pauseFileQuery(t, db, "upload_file_folders")
	header := schemaReviewUploadHeader(t, "report.txt", "concurrent upload")
	uploaded := make(chan error, 1)
	go func() {
		svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: worker})
		_, err := svc.UploadLocal([]*multipart.FileHeader{header}, &form.FileLocalUpload{FolderID: folder.ID}, 1)
		uploaded <- err
	}()
	awaitFileQuery(t, reached)
	deleted := make(chan error, 1)
	go func() {
		deleted <- service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db}).DeleteFolder(folder.ID, 1, "")
	}()
	var deletionErr error
	finished := false
	select {
	case deletionErr = <-deleted:
		finished = true
	case <-time.After(100 * time.Millisecond):
	}
	resume()
	if err := <-uploaded; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal(err)
	}
	if !finished {
		deletionErr = <-deleted
	}
	if deletionErr != nil {
		t.Fatal(deletionErr)
	}
	var active int64
	if err := db.Model(&model.UploadFiles{}).Where("folder_id = ?", folder.ID).Count(&active).Error; err != nil || active != 0 {
		t.Fatalf("active files survived deleted directory: count=%d err=%v", active, err)
	}
}
