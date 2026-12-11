package resources

import (
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

// TestFileReferenceTransformerAddsDisplayNames 验证管理员头像的文件引用对外显示中文来源和字段名。
func TestFileReferenceTransformerAddsDisplayNames(t *testing.T) {
	result := NewFileReferenceTransformer().ToStruct(&model.UploadFileReference{
		FileID:     1,
		OwnerType:  "admin_user",
		OwnerID:    2,
		OwnerField: "avatar",
	})
	if result.SourceName != "管理员" {
		t.Fatalf("expected source_name 管理员, got %q", result.SourceName)
	}
	if result.FieldName != "头像" {
		t.Fatalf("expected field_name 头像, got %q", result.FieldName)
	}
}

// TestFileReferenceTransformerFallsBackToRawNames 验证自定义引用缺少展示名时返回原始来源和字段名。
func TestFileReferenceTransformerFallsBackToRawNames(t *testing.T) {
	result := NewFileReferenceTransformer().ToStruct(&model.UploadFileReference{
		OwnerType:  "custom_owner",
		OwnerField: "custom_field",
	})
	if result.SourceName != "custom_owner" {
		t.Fatalf("expected raw source_name, got %q", result.SourceName)
	}
	if result.FieldName != "custom_field" {
		t.Fatalf("expected raw field_name, got %q", result.FieldName)
	}
}

// TestFileResourceTransformerAddsStatusDisplayNames 验证已上传图片返回状态和来源文案，以及原图和缩略图地址。
func TestFileResourceTransformerAddsStatusDisplayNames(t *testing.T) {
	result := NewFileResourceTransformer().ToStruct(&model.UploadFiles{
		UUID:          "1234567890abcdef1234567890abcdef",
		OriginName:    "avatar.png",
		FileType:      model.FileTypeImage,
		MimeType:      "image/png",
		StorageStatus: model.StorageStatusStored,
		UploadSource:  model.UploadSourceBackend,
		UploadStatus:  model.UploadStatusUploaded,
	})
	if result.StorageStatusName != "已存储" {
		t.Fatalf("expected storage_status_name 已存储, got %q", result.StorageStatusName)
	}
	if result.UploadSourceName != "后端上传" {
		t.Fatalf("expected upload_source_name 后端上传, got %q", result.UploadSourceName)
	}
	if result.UploadStatusName != "已上传" {
		t.Fatalf("expected upload_status_name 已上传, got %q", result.UploadStatusName)
	}
	if result.URL != "/admin/v1/file/1234567890abcdef1234567890abcdef" {
		t.Fatalf("expected original url, got %q", result.URL)
	}
	if result.ThumbnailURL != "/admin/v1/file/1234567890abcdef1234567890abcdef?variant=thumb" {
		t.Fatalf("expected thumbnail url, got %q", result.ThumbnailURL)
	}
}

// TestFileResourceTransformerLeavesThumbnailURLBlankForNonImage 验证 PDF 文件的缩略图地址为空。
func TestFileResourceTransformerLeavesThumbnailURLBlankForNonImage(t *testing.T) {
	result := NewFileResourceTransformer().ToStruct(&model.UploadFiles{
		UUID:     "abcdef1234567890abcdef1234567890",
		FileType: model.FileTypePDF,
		MimeType: "application/pdf",
	})
	if result.ThumbnailURL != "" {
		t.Fatalf("expected thumbnail_url empty for non-image, got %q", result.ThumbnailURL)
	}
}
