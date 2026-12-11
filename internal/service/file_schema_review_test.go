package service

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

// TestSchemaReviewAutoNumberRespectsFilenameCapacity 文件名已达列长度上限时，自动编号保留后缀并限制新名称的长度。
func TestSchemaReviewAutoNumberRespectsFilenameCapacity(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	original := strings.Repeat("文", 251) + ".txt"
	for _, name := range []string{original, strings.Repeat("a", 251) + ".txt"} {
		candidate, err := nextAvailableFileName(db, 0, name)
		if err != nil {
			t.Fatal(err)
		}
		if !utf8.ValidString(candidate) || utf8.RuneCountInString(candidate) > 255 || !strings.HasSuffix(candidate, " (1).txt") {
			t.Fatalf("auto-numbered name does not fit the column: length=%d name=%q", utf8.RuneCountInString(candidate), candidate)
		}
	}
}

// TestSchemaReviewAutoNumberUsesDatabaseCollation 自动编号按数据库排序规则识别重名，跳过已经占用的名称。
func TestSchemaReviewAutoNumberUsesDatabaseCollation(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	for _, name := range []string{"report (1).txt", "REPORT (2).txt"} {
		file := model.UploadFiles{OriginName: name, UUID: name}
		if err := db.Create(&file).Error; err != nil {
			t.Fatal(err)
		}
	}
	got, err := nextAvailableFileName(db, 0, "REPORT.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got != "REPORT (3).txt" {
		t.Fatalf("expected collision-free name, got %q", got)
	}
}

// TestSchemaReviewRestoreRenamesRecreatedAncestor 恢复文件时，旧祖先目录遇到重名会重新命名，并按原目录关系更新文件路径。
func TestSchemaReviewRestoreRenamesRecreatedAncestor(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	if err := db.Exec("CREATE UNIQUE INDEX schema_review_folder_active ON upload_file_folders(parent_id, name) WHERE deleted_at = 0").Error; err != nil {
		t.Fatal(err)
	}
	old := model.UploadFileFolder{Name: "archive", LogicalPath: "/archive"}
	old.DeletedAt = 1
	if err := db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	current := model.UploadFileFolder{Name: "archive", LogicalPath: "/archive"}
	if err := db.Create(&current).Error; err != nil {
		t.Fatal(err)
	}
	child := model.UploadFileFolder{
		ParentID:    old.ID,
		Name:        "sub",
		LogicalPath: "/archive/sub",
	}
	child.DeletedAt = 1
	if err := db.Create(&child).Error; err != nil {
		t.Fatal(err)
	}
	newChild := model.UploadFileFolder{
		ParentID:    current.ID,
		Name:        "sub",
		LogicalPath: "/archive/sub",
	}
	if err := db.Create(&newChild).Error; err != nil {
		t.Fatal(err)
	}
	file := model.UploadFiles{
		FolderID:    child.ID,
		LogicalPath: child.LogicalPath,
		OriginName:  "report.txt",
		UUID:        "restore-recreated-ancestor",
	}
	file.DeletedAt = 1
	if err := db.Create(&file).Error; err != nil {
		t.Fatal(err)
	}
	if err := NewFileResourceServiceWithDeps(FileResourceServiceDeps{DB: db}).Restore(file.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&old, old.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&file, file.ID).Error; err != nil {
		t.Fatal(err)
	}
	if old.Name != "archive (1)" || old.LogicalPath != "/archive (1)" || file.LogicalPath != "/archive (1)/sub" {
		t.Fatalf("restored hierarchy did not preserve its identity and path: folder=%+v file=%+v", old, file)
	}
	if err := db.First(&newChild, newChild.ID).Error; err != nil {
		t.Fatal(err)
	}
	if newChild.LogicalPath != "/archive/sub" {
		t.Fatalf("new directory with the same old path was modified: %+v", newChild)
	}
}

// TestSchemaReviewFileCommitRejectsDeletedFolder 目标文件夹已软删时，拒绝提交文件记录。
func TestSchemaReviewFileCommitRejectsDeletedFolder(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	folder := model.UploadFileFolder{Name: "removed", LogicalPath: "/removed"}
	if err := db.Create(&folder).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&folder).Error; err != nil {
		t.Fatal(err)
	}
	_, _, err := NewFileResourceService().createUploadFileWithConflict(db, folder.ID, "report.txt", "hash", 1, 1, 0, true, func(r *uploadFileConflictResult) *model.UploadFiles {
		return &model.UploadFiles{
			FolderID:   folder.ID,
			OriginName: r.FinalName,
			UUID:       "deleted-parent",
		}
	})
	if err == nil {
		t.Fatal("file was committed into a deleted directory")
	}
}
