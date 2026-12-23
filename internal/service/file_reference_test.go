package service

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func TestFileDetailDistinguishesNoReferencesFromQueryFailure(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	file := model.UploadFiles{OriginName: "report.csv"}
	require.NoError(t, db.Create(&file).Error)
	svc := NewFileResourceServiceWithDeps(FileResourceServiceDeps{DB: db})
	detail, err := svc.Detail(file.ID)
	require.NoError(t, err)
	require.Empty(t, detail.(*resources.FileResourceResources).References)
	require.NoError(t, db.Migrator().DropTable(&model.UploadFileReference{}))
	detail, err = svc.Detail(file.ID)
	require.ErrorContains(t, err, "upload_file_references")
	require.Nil(t, detail)
}

// TestExtractFileUUID 验证从相对路径和完整 URL 提取文件 UUID，无效 UUID 返回空字符串。
func TestExtractFileUUID(t *testing.T) {
	uuid := "1234567890abcdef1234567890abcdef"
	cases := []string{
		"/admin/v1/file/" + uuid,
		"https://example.com/admin/v1/file/" + uuid,
	}
	for _, input := range cases {
		if got := ExtractFileUUID(input); got != uuid {
			t.Fatalf("ExtractFileUUID(%q) = %q", input, got)
		}
	}
	if got := ExtractFileUUID("/admin/v1/file/not-found"); got != "" {
		t.Fatalf("expected invalid uuid to be empty, got %q", got)
	}
}

// TestReferenceListFileIDPrefersFileID 验证 id 和 file_id 同时传入时优先使用 file_id。
func TestReferenceListFileIDPrefersFileID(t *testing.T) {
	got := referenceListFileID(&form.FileReferenceList{ID: 12, FileID: 34})
	if got != 34 {
		t.Fatalf("expected file_id to take precedence, got %d", got)
	}
}

// TestBuildFileReferenceListQuerySkipsZeroOwnerID 验证仅传 id 时用其值筛选 file_id，并省略零值 owner_id 条件。
func TestBuildFileReferenceListQuerySkipsZeroOwnerID(t *testing.T) {
	condition, args := buildFileReferenceListQuery(&form.FileReferenceList{ID: 1}).Build()
	if condition != "file_id = ?" {
		t.Fatalf("expected only file_id condition, got %q", condition)
	}
	expectedArgs := []any{uint(1)}
	if !reflect.DeepEqual(args, expectedArgs) {
		t.Fatalf("expected args %#v, got %#v", expectedArgs, args)
	}
}

// TestBuildFileReferenceListQueryAddsPositiveOwnerID 验证正数 owner_id 与 file_id 同时生效，且 SQL 参数顺序正确。
func TestBuildFileReferenceListQueryAddsPositiveOwnerID(t *testing.T) {
	condition, args := buildFileReferenceListQuery(&form.FileReferenceList{ID: 1, OwnerID: 2}).Build()
	if condition != "file_id = ? AND owner_id = ?" {
		t.Fatalf("expected file_id and owner_id conditions, got %q", condition)
	}
	expectedArgs := []any{uint(1), uint(2)}
	if !reflect.DeepEqual(args, expectedArgs) {
		t.Fatalf("expected args %#v, got %#v", expectedArgs, args)
	}
}

// TestFileReferenceUUIDFilterIsExact 验证引用列表按 UUID 精确匹配。
func TestFileReferenceUUIDFilterIsExact(t *testing.T) {
	uuid := "1234567890abcdef1234567890abcdef"
	condition, args := buildFileReferenceListQuery(&form.FileReferenceList{UUID: uuid}).Build()
	if condition != "uuid = ?" || !reflect.DeepEqual(args, []any{uuid}) {
		t.Fatalf("unexpected UUID filter: %q %#v", condition, args)
	}
}

// TestBindReferenceRejectsMissingFileAndPreservesQueryErrors 验证绑定引用时文件缺失返回 NotFound，查询故障保留数据库错误。
func TestBindReferenceRejectsMissingFileAndPreservesQueryErrors(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	fileURL := "/admin/v1/file/" + strings.Repeat("a", 32)
	err := NewFileReferenceService(db).BindReference(fileURL, "review_test", 1, "attachment")
	var businessErr *e.BusinessError
	if !errors.As(err, &businessErr) || businessErr.GetCode() != e.NotFound {
		t.Fatalf("expected missing file error, got %v", err)
	}
	if err := db.Migrator().DropTable(&model.UploadFiles{}); err != nil {
		t.Fatal(err)
	}
	err = NewFileReferenceService(db).BindReference(fileURL, "review_test", 1, "attachment")
	if err == nil || errors.As(err, &businessErr) {
		t.Fatalf("expected database query failure, got %v", err)
	}
}
