package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/model"
	pkgerrors "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// TestUploadConflictPreservesOwnerAndVisibility 同名同内容文件只有归属和可见性都相同才复用，否则以新名称登记。
func TestUploadConflictPreservesOwnerAndVisibility(t *testing.T) {
	for _, tc := range []struct {
		name      string
		uid       uint
		public    uint8
		oldPublic uint8
		reuse     bool
	}{
		{"same private owner", 1, 0, 0, true}, {"other private owner", 2, 0, 0, false},
		{"visibility change", 1, 1, 0, false}, {"other public owner", 2, 1, 1, false},
		{"public to other private owner", 2, 0, 1, false}, {"same public owner", 1, 1, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newFileResourceSQLiteDB(t)
			old := model.UploadFiles{UID: 1, OriginName: "report.csv", Hash: "hash", UUID: "old", IsPublic: tc.oldPublic}
			if err := db.Create(&old).Error; err != nil {
				t.Fatal(err)
			}
			got, reused, err := NewFileResourceService().createUploadFileWithConflict(db, 0, "report.csv", "hash", tc.uid, tc.public, 0, true, func(r *uploadFileConflictResult) *model.UploadFiles {
				return &model.UploadFiles{UID: tc.uid, OriginName: r.FinalName, Hash: "hash", UUID: "new", IsPublic: tc.public}
			})
			if err != nil {
				t.Fatal(err)
			}
			if reused != tc.reuse || got.UID != tc.uid || got.IsPublic != tc.public {
				t.Fatalf("reused=%v file=%+v", reused, got)
			}
			if !tc.reuse && (got.ID == old.ID || got.OriginName != "report (1).csv") {
				t.Fatalf("expected independent renamed file: %+v", got)
			}
		})
	}
}

// TestUploadConflictKeepsNameSelection 验证无冲突沿用原名、可复用返回原文件、导出文件重名时编号。
func TestUploadConflictKeepsNameSelection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		seed      *model.UploadFiles
		wantName  string
		wantReuse bool
	}{
		{name: "空查", wantName: "report.csv"},
		{
			name:      "普通文件复用",
			seed:      &model.UploadFiles{UID: 1, Hash: "hash", OriginName: "report.csv", UUID: "reusable"},
			wantName:  "report.csv",
			wantReuse: true,
		},
		{
			name:     "导出文件独占",
			seed:     &model.UploadFiles{UID: 1, Hash: "hash", OriginName: "report.csv", UUID: "exported", UploadSource: model.UploadSourceSystem, UploadScene: ExportUploadScene},
			wantName: "report (2).csv",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newFileResourceSQLiteDB(t)
			if tc.seed != nil {
				files := []*model.UploadFiles{tc.seed, {OriginName: "report (1).csv", UUID: "taken-number"}}
				if err := db.Create(files).Error; err != nil {
					t.Fatal(err)
				}
			}
			var lockingReads int
			if err := db.Callback().Query().After("gorm:query").Register("test:upload_name_locks", func(tx *gorm.DB) {
				if tx.Statement.Table == "upload_files" {
					if _, ok := tx.Statement.Clauses["FOR"]; ok {
						lockingReads++
					}
				}
			}); err != nil {
				t.Fatal(err)
			}
			got, reused, err := NewFileResourceService().createUploadFileWithConflict(db, 0, "report.csv", "hash", 1, 0, 0, true, func(r *uploadFileConflictResult) *model.UploadFiles {
				return &model.UploadFiles{OriginName: r.FinalName, UID: 1, Hash: "hash", UUID: "new"}
			})
			if err != nil || got.OriginName != tc.wantName || reused != tc.wantReuse {
				t.Fatalf("file=%+v reused=%v err=%v", got, reused, err)
			}
			if tc.wantReuse && got.ID != tc.seed.ID {
				t.Fatalf("reuse returned another file: %+v", got)
			}
			if lockingReads != 0 {
				t.Fatalf("unexpected filename locking reads: %d", lockingReads)
			}
		})
	}
}

// TestUploadConflictRejectsDeletedFileUUID 验证回收站文件的 UUID 也会阻止创建，且不会触发重命名。
func TestUploadConflictRejectsDeletedFileUUID(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	if err := db.Exec("CREATE UNIQUE INDEX idx_uuid ON upload_files(uuid)").Error; err != nil {
		t.Fatal(err)
	}
	original := model.UploadFiles{OriginName: "original.csv", UUID: "in-trash"}
	original.DeletedAt = 1
	if err := db.Create(&original).Error; err != nil {
		t.Fatal(err)
	}
	attempts := 0
	file, reused, err := NewFileResourceService().createUploadFileWithConflict(db, 0, "new.csv", "hash", 1, 0, 0, true, func(r *uploadFileConflictResult) *model.UploadFiles {
		attempts++
		return &model.UploadFiles{OriginName: r.FinalName, UUID: original.UUID}
	})
	if err == nil || isUploadNameDuplicateErr(err) || file != nil || reused || attempts != 1 {
		t.Fatalf("file=%+v reused=%v attempts=%d err=%v", file, reused, attempts, err)
	}
	var count int64
	if err := db.Unscoped().Model(&model.UploadFiles{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("file count=%d err=%v", count, err)
	}
}

// TestUploadNameConflictRetriesOwningTransaction 验证重名时整笔回滚，名称解析从新的上传事务开始。
func TestUploadNameConflictRetriesOwningTransaction(t *testing.T) {
	for _, tc := range []struct {
		name      string
		conflicts int
		attempts  int
		wantError bool
	}{
		{name: "首次冲突后恢复", conflicts: 1, attempts: 2},
		{name: "重试达到上限", conflicts: 5, attempts: 5, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newFileResourceSQLiteDB(t)
			inserts := 0
			if err := db.Callback().Create().Before("gorm:create").Register("test:upload_name_conflict", func(tx *gorm.DB) {
				if tx.Statement.Table == "upload_files" {
					inserts++
					if inserts <= tc.conflicts {
						_ = tx.AddError(&mysqlDriver.MySQLError{Number: 1062, Message: "Duplicate entry for key 'uniq_folder_name_active'"})
					}
				}
			}); err != nil {
				t.Fatal(err)
			}
			transactions := 0
			err := runUploadTransaction(db, func(tx *gorm.DB) error {
				transactions++
				object := model.NewUploadFileObject()
				object.ID = 1
				object.Status = model.StorageStatusStored
				if err := tx.Create(object).Error; err != nil {
					return err
				}
				_, _, err := NewFileResourceService().createUploadFileWithConflict(tx, 0, "report.csv", "hash", 1, 0, object.ID, true, func(r *uploadFileConflictResult) *model.UploadFiles {
					return &model.UploadFiles{OriginName: r.FinalName, UUID: "new"}
				})
				return err
			})
			if (err != nil) != tc.wantError || transactions != tc.attempts || inserts != tc.attempts {
				t.Fatalf("transactions=%d inserts=%d err=%v", transactions, inserts, err)
			}
		})
	}
}

// TestLogicalPathRenameTreatsWildcardsLiterally 重命名含 SQL 通配符或转义符的路径时，仅更新真正属于该目录的后代。
func TestLogicalPathRenameTreatsWildcardsLiterally(t *testing.T) {
	for _, name := range []string{"a_b", "a%b", "a!b"} {
		t.Run(name, func(t *testing.T) {
			db := newFileResourceSQLiteDB(t)
			root := model.UploadFileFolder{Name: name, LogicalPath: "/" + name}
			child := model.UploadFileFolder{Name: "child", LogicalPath: "/" + name + "/child"}
			other := model.UploadFileFolder{Name: "other", LogicalPath: "/acb/child"}
			for _, f := range []*model.UploadFileFolder{&root, &child, &other} {
				if err := db.Create(f).Error; err != nil {
					t.Fatal(err)
				}
			}
			for i, f := range []*model.UploadFileFolder{&child, &other} {
				file := model.UploadFiles{FolderID: f.ID, OriginName: "file", LogicalPath: f.LogicalPath, UUID: strings.Repeat(string(rune('a'+i)), 32)}
				if err := db.Create(&file).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := updateLogicalPathSnapshots(db, root.ID, root.LogicalPath, "/renamed", nil); err != nil {
				t.Fatal(err)
			}
			if err := db.First(&child, child.ID).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.First(&other, other.ID).Error; err != nil {
				t.Fatal(err)
			}
			if child.LogicalPath != "/renamed/child" || other.LogicalPath != "/acb/child" {
				t.Fatalf("child=%s other=%s", child.LogicalPath, other.LogicalPath)
			}
			var file model.UploadFiles
			if err := db.Where("folder_id = ?", other.ID).First(&file).Error; err != nil {
				t.Fatal(err)
			}
			if file.LogicalPath != "/acb/child" {
				t.Fatal(file.LogicalPath)
			}
		})
	}
}

// TestCSVSniffAcceptsPlainTextButRejectsHTML CSV 内容检测接受普通文本，拒绝识别为 HTML 的内容。
func TestCSVSniffAcceptsPlainTextButRejectsHTML(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{{"name,count\nalice,1\n", true}, {"<html><script>alert(1)</script></html>", false}, {"\x89PNG\r\n\x1a\n", false}} {
		detected := strings.Split(http.DetectContentType([]byte(tc.body)), ";")[0]
		if got := isMimeCompatible(detected, "text/csv"); got != tc.want {
			t.Fatalf("detected=%s compatible=%v", detected, got)
		}
	}
}

// TestFileResourceMimeAliasesRespectWhitelist 识别 MIME 别名时仍遵守配置的允许列表。
func TestFileResourceMimeAliasesRespectWhitelist(t *testing.T) {
	for _, tc := range []struct {
		name         string
		filename     string
		mimeType     string
		allowedMIMEs []string
		allowed      bool
	}{
		{
			name:     "JPEG alias",
			filename: "photo.jpg",
			mimeType: "image/jpg",
			allowed:  true,
		},
		{
			name:     "progressive JPEG alias",
			filename: "photo.jpeg",
			mimeType: "image/pjpeg",
			allowed:  true,
		},
		{
			name:     "PNG alias",
			filename: "photo.png",
			mimeType: "image/x-png",
			allowed:  true,
		},
		{
			name:     "alias with case and parameters",
			filename: "photo.jpg",
			mimeType: " IMAGE/PJPEG; charset=binary ",
			allowed:  true,
		},
		{
			name:         "configured alias",
			filename:     "photo.jpg",
			mimeType:     "image/jpeg",
			allowedMIMEs: []string{"image/jpg"},
			allowed:      true,
		},
		{
			name:     "JPEG alias cannot match PNG extension",
			filename: "photo.png",
			mimeType: "image/pjpeg",
		},
		{
			name:     "PNG alias cannot match JPEG extension",
			filename: "photo.jpg",
			mimeType: "image/x-png",
		},
		{
			name:         "alias cannot bypass MIME restriction",
			filename:     "photo.jpg",
			mimeType:     "image/pjpeg",
			allowedMIMEs: []string{"image/png"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := filestorage.DefaultConfig()
			if tc.allowedMIMEs != nil {
				cfg.AllowedMimeTypes = tc.allowedMIMEs
			}
			svc := NewFileResourceServiceWithDeps(FileResourceServiceDeps{
				ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
					return fakeFileResourceDriver{name: model.StorageDriverAliyunOSS}, cfg, model.StorageDriverAliyunOSS, nil
				},
			})
			err := svc.validateFileLimit(tc.filename, 12, tc.mimeType)
			if tc.allowed {
				if err != nil {
					t.Fatalf("expected compatible MIME alias to pass whitelist, got %v", err)
				}
				return
			}
			var businessErr *pkgerrors.BusinessError
			if !errors.As(err, &businessErr) || businessErr.GetCode() != pkgerrors.FileMimeTypeNotAllowed {
				t.Fatalf("expected FileMimeTypeNotAllowed, got %v", err)
			}
		})
	}
}
