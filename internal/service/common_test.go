package service

import (
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	c "github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	dateutils "github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/pkg/utils"
)

// TestVisibilityFlag 验证公开与私有上传分别使用 Yes 和 No 标记。
func TestVisibilityFlag(t *testing.T) {
	assert.Equal(t, uint8(global.Yes), visibilityFlag(true))
	assert.Equal(t, uint8(global.No), visibilityFlag(false))
}

// TestStorageBasePath 验证公开和私有文件分别存入项目的 storage/public 和 storage/private。
func TestStorageBasePath(t *testing.T) {
	originBasePath := c.Config.BasePath
	t.Cleanup(func() {
		c.Config.BasePath = originBasePath
	})

	c.Config.BasePath = "/tmp/go-layout"

	assert.Equal(t, filepath.Join("/tmp/go-layout", "storage/public"), storageBasePath(true))
	assert.Equal(t, filepath.Join("/tmp/go-layout", "storage/private"), storageBasePath(false))
}

// TestNormalizeUploadPath 验证空目录使用 default，指定 avatar 时保留目录名。
func TestNormalizeUploadPath(t *testing.T) {
	path, err := normalizeUploadPath("")
	assert.NoError(t, err)
	assert.Equal(t, "default", path)

	path, err = normalizeUploadPath("avatar")
	assert.NoError(t, err)
	assert.Equal(t, "avatar", path)
}

// TestNormalizeUploadPathRejectsTraversal 验证上传目录拒绝绝对路径和使用两种斜杠的上级目录跳转。
func TestNormalizeUploadPathRejectsTraversal(t *testing.T) {
	invalidPaths := []string{"../secret", "../../tmp", "/tmp/uploads", `..\\escape`}
	for _, input := range invalidPaths {
		if _, err := normalizeUploadPath(input); err == nil {
			t.Fatalf("expected path %q to be rejected", input)
		}
	}
}

// TestNormalizeUploadPathKeepsRelativeSubdirs 验证上传目录保留合法的多级相对路径。
func TestNormalizeUploadPathKeepsRelativeSubdirs(t *testing.T) {
	path, err := normalizeUploadPath("avatars/admin")
	if err != nil {
		t.Fatalf("expected valid relative path, got %v", err)
	}
	if path != "avatars/admin" {
		t.Fatalf("unexpected normalized path: %q", path)
	}
}

// TestBuildFileURL 验证配置 BaseURL 时生成完整文件链接，未配置时使用相对路径，空 UUID 返回空链接。
func TestBuildFileURL(t *testing.T) {
	originBaseURL := c.Config.BaseURL
	t.Cleanup(func() {
		c.Config.BaseURL = originBaseURL
	})

	c.Config.BaseURL = "https://example.com/"
	assert.Equal(t, "https://example.com/admin/v1/file/abc123", buildFileURL("abc123"))

	c.Config.BaseURL = ""
	assert.Equal(t, "/admin/v1/file/abc123", buildFileURL("abc123"))
	assert.Equal(t, "", buildFileURL(""))
}

// TestBuildFileThumbnailURL 验证缩略图链接使用 variant=thumb，空 UUID 返回空链接。
func TestBuildFileThumbnailURL(t *testing.T) {
	originBaseURL := c.Config.BaseURL
	t.Cleanup(func() {
		c.Config.BaseURL = originBaseURL
	})

	c.Config.BaseURL = ""
	assert.Equal(t, "/admin/v1/file/abc123?variant=thumb", buildFileThumbnailURL("abc123"))
	assert.Equal(t, "", buildFileThumbnailURL(""))
}

// TestFillFileInfoFromModel 验证从已存文件记录回填文件属性、UUID 和上传成功状态。
func TestFillFileInfoFromModel(t *testing.T) {
	fileInfo := &utils.FileInfo{OriginName: "origin.png"}
	uploadFile := &model.UploadFiles{
		Name:     "stored.png",
		Path:     "avatar/stored.png",
		Size:     12,
		Ext:      ".png",
		Hash:     "hash",
		UUID:     "uuid123",
		MimeType: "image/png",
	}

	fillFileInfoFromModel(fileInfo, uploadFile)

	assert.Equal(t, "stored.png", fileInfo.Name)
	assert.Equal(t, "avatar/stored.png", fileInfo.Path)
	assert.Equal(t, int64(12), fileInfo.Size)
	assert.Equal(t, ".png", fileInfo.Ext)
	assert.Equal(t, "hash", fileInfo.Sha256)
	assert.Equal(t, "uuid123", fileInfo.UUID)
	assert.Equal(t, "image/png", fileInfo.MimeType)
	assert.Equal(t, utils.UploadResultSuccess, fileInfo.Status)
}

// TestFillFileInfoFromUploadResult 验证从上传结果回填文件属性、UUID 和上传成功状态。
func TestFillFileInfoFromUploadResult(t *testing.T) {
	fileInfo := &utils.FileInfo{OriginName: "origin.png"}
	result := &utils.FileInfo{
		Name:     "stored.png",
		Path:     "avatar/stored.png",
		Size:     12,
		Ext:      ".png",
		Sha256:   "hash",
		UUID:     "uuid123",
		MimeType: "image/png",
	}

	fillFileInfoFromUploadResult(fileInfo, result)

	assert.Equal(t, "stored.png", fileInfo.Name)
	assert.Equal(t, "avatar/stored.png", fileInfo.Path)
	assert.Equal(t, int64(12), fileInfo.Size)
	assert.Equal(t, ".png", fileInfo.Ext)
	assert.Equal(t, "hash", fileInfo.Sha256)
	assert.Equal(t, "uuid123", fileInfo.UUID)
	assert.Equal(t, "image/png", fileInfo.MimeType)
	assert.Equal(t, utils.UploadResultSuccess, fileInfo.Status)
}

// TestSummarizeImageUploadResults 验证部分图片上传失败时保留全部结果，并返回部分失败错误。
func TestSummarizeImageUploadResults(t *testing.T) {
	filesInfo := []*utils.FileInfo{
		{Status: utils.UploadResultSuccess},
		{Status: utils.UploadResultFailed},
	}

	result, err := summarizeImageUploadResults(filesInfo, []error{nil, e.NewBusinessError(e.FileMimeTypeNotAllowed)})
	assert.Len(t, result, 2)
	assert.Error(t, err)
	assert.True(t, IsPartialImageUploadError(err))
}

// TestSummarizeImageUploadResultsAllFailed 验证所有图片均因 MIME 类型被拒时，返回对应的业务错误码。
func TestSummarizeImageUploadResultsAllFailed(t *testing.T) {
	filesInfo := []*utils.FileInfo{
		{Status: utils.UploadResultFailed},
		{Status: utils.UploadResultFailed},
	}

	_, err := summarizeImageUploadResults(filesInfo, []error{
		e.NewBusinessError(e.FileMimeTypeNotAllowed),
		e.NewBusinessError(e.FileMimeTypeNotAllowed),
	})
	assert.Error(t, err)
	assert.False(t, IsPartialImageUploadError(err))
	code, ok := ImageUploadErrorCode(err)
	assert.True(t, ok)
	assert.Equal(t, e.FileMimeTypeNotAllowed, code)
}

// TestSummarizeImageUploadResultsTechnicalFailureIsServerError 验证底层存储连接错误归为 ServerErr。
func TestSummarizeImageUploadResultsTechnicalFailureIsServerError(t *testing.T) {
	filesInfo := []*utils.FileInfo{{Status: utils.UploadResultFailed}}

	_, err := summarizeImageUploadResults(filesInfo, []error{errors.New("driver: bad connection")})
	code, ok := ImageUploadErrorCode(err)
	assert.True(t, ok)
	assert.Equal(t, e.ServerErr, code)
}

// TestSummarizeImageUploadResultsRejectsEmptyUpload 验证空上传批次返回 InvalidParameter。
func TestSummarizeImageUploadResultsRejectsEmptyUpload(t *testing.T) {
	_, err := summarizeImageUploadResults(nil, nil)
	code, ok := ImageUploadErrorCode(err)
	assert.True(t, ok)
	assert.Equal(t, e.InvalidParameter, code)
}

// TestUploadImageRejectsOversizedFileBeforeStorageDependency 验证超大图片在访问存储前即返回 FileTooLarge，并标记上传失败。
func TestUploadImageRejectsOversizedFileBeforeStorageDependency(t *testing.T) {
	fileInfo, err := NewCommonService().UploadImage(&multipart.FileHeader{
		Filename: "large.png",
		Size:     maxUploadFileSize + 1,
	}, true, "default")
	code, ok := ImageUploadErrorCode(err)
	assert.True(t, ok)
	assert.Equal(t, e.FileTooLarge, code)
	assert.Equal(t, utils.UploadResultFailed, fileInfo.Status)
}

// TestIsPartialImageUploadError 验证 nil 和普通错误均不会被识别为部分上传失败。
func TestIsPartialImageUploadError(t *testing.T) {
	assert.False(t, IsPartialImageUploadError(nil))
	assert.False(t, IsPartialImageUploadError(errors.New("plain error")))
}

// TestGetFileAccessPathReturnsThumbnailForLocalImageVariant 验证本地图片请求缩略图时返回独立文件，并限制生成图像的尺寸。
func TestGetFileAccessPathReturnsThumbnailForLocalImageVariant(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	basePath := t.TempDir()
	imageDir := filepath.Join(basePath, "images")
	assert.NoError(t, os.MkdirAll(imageDir, 0o755))

	originalPath := filepath.Join(imageDir, "poster.jpg")
	writeLargeJPEG(t, originalPath, 1200, 800)

	record := &model.UploadFiles{
		UUID:          "1234567890abcdef1234567890abcdef",
		Path:          "images/poster.jpg",
		FileType:      model.FileTypeImage,
		MimeType:      "image/jpeg",
		IsPublic:      global.Yes,
		StorageDriver: model.StorageDriverLocal,
		StorageBase:   basePath,
		StoragePath:   "images/poster.jpg",
		ObjectKey:     "images/poster.jpg",
		StorageStatus: model.StorageStatusStored,
	}
	assert.NoError(t, db.Create(record).Error)

	access, err := NewCommonService().SetDB(db).GetFileAccessPath(record.UUID, fileVariantThumb, false, 0)
	assert.NoError(t, err)
	assert.FileExists(t, access.LocalPath)
	assert.Empty(t, access.RedirectURL)
	assert.NotEqual(t, originalPath, access.LocalPath)

	imageFile, err := os.Open(access.LocalPath)
	assert.NoError(t, err)
	defer imageFile.Close()

	thumbImage, _, err := image.Decode(imageFile)
	assert.NoError(t, err)
	bounds := thumbImage.Bounds()
	assert.LessOrEqual(t, bounds.Dx(), thumbnailMaxDimension)
	assert.LessOrEqual(t, bounds.Dy(), thumbnailMaxDimension)
}

// TestGetFileAccessPathPrivateFileRequiresOwnerToken 验证私有文件分别拒绝匿名和其他用户，只向已认证的所有者返回路径。
func TestGetFileAccessPathPrivateFileRequiresOwnerToken(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	basePath := t.TempDir()
	filePath := filepath.Join(basePath, "private.txt")
	assert.NoError(t, os.WriteFile(filePath, []byte("private"), 0o600))

	record := &model.UploadFiles{
		UUID:          "1234567890abcdef1234567890abcdee",
		UID:           7,
		IsPublic:      global.No,
		StorageDriver: model.StorageDriverLocal,
		StorageBase:   basePath,
		ObjectKey:     "private.txt",
		StorageStatus: model.StorageStatusStored,
	}
	assert.NoError(t, db.Create(record).Error)
	service := NewCommonService().SetDB(db)

	_, err := service.GetFileAccessPath(record.UUID, "", false, 0)
	var businessErr *e.BusinessError
	assert.ErrorAs(t, err, &businessErr)
	assert.Equal(t, e.FilePrivateAuthNeeded, businessErr.GetCode())

	_, err = service.GetFileAccessPath(record.UUID, "", true, 8)
	assert.ErrorAs(t, err, &businessErr)
	assert.Equal(t, e.FileAccessDenied, businessErr.GetCode())

	access, err := service.GetFileAccessPath(record.UUID, "", true, 7)
	assert.NoError(t, err)
	assert.Equal(t, filePath, access.LocalPath)
}

// TestGetFileAccessPathRejectsExpiredFile 验证已过期的公开文件返回 FileAccessDenied。
func TestGetFileAccessPathRejectsExpiredFile(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	record := &model.UploadFiles{
		UUID:          "abcdef1234567890abcdef1234567890",
		Path:          "expired.txt",
		IsPublic:      global.Yes,
		StorageDriver: model.StorageDriverLocal,
		StorageBase:   t.TempDir(),
		StoragePath:   "expired.txt",
		ObjectKey:     "expired.txt",
		StorageStatus: model.StorageStatusStored,
		ExpiresAt:     dateutils.FormatDate{Time: time.Now().Add(-time.Minute)},
	}
	assert.NoError(t, db.Create(record).Error)

	_, err := NewCommonService().SetDB(db).GetFileAccessPath(record.UUID, "", false, 0)
	var businessErr *e.BusinessError
	assert.ErrorAs(t, err, &businessErr)
	assert.Equal(t, e.FileAccessDenied, businessErr.GetCode())
}

func writeLargeJPEG(t *testing.T, path string, width int, height int) {
	t.Helper()
	imageData := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			imageData.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 200, A: 255})
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create image file failed: %v", err)
	}
	defer file.Close()
	if err := jpeg.Encode(file, imageData, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode image file failed: %v", err)
	}
}

func TestFileAccessSignedTTL(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name    string
		seconds int
		expires time.Time
		want    time.Duration
		denied  bool
	}{
		{"default", 0, time.Time{}, 5 * time.Minute, false},
		{"configured", 90, now.Add(time.Hour), 90 * time.Second, false},
		{"clamped", 90, now.Add(7*time.Second + time.Millisecond), 7 * time.Second, false},
		{"sub-second", 90, now.Add(time.Millisecond), 0, true},
		{"expired", 90, now, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ttl, err := fileAccessSignedTTL(tc.seconds, tc.expires, now)
			if ttl != tc.want || (err != nil) != tc.denied {
				t.Fatalf("ttl=%v err=%v", ttl, err)
			}
		})
	}
}

func TestFileAccessMetadataErrorsPreserveDatabaseFailure(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	svc := NewCommonService().SetDB(db)
	uuid := "00000000000000000000000000000001"
	_, err := svc.GetFileAccessPath(uuid, "", true, 1)
	var business *e.BusinessError
	if !errors.As(err, &business) || business.GetCode() != e.NotFound {
		t.Fatalf("missing file: %v", err)
	}
	if err := db.Exec("DROP TABLE upload_files").Error; err != nil {
		t.Fatal(err)
	}
	_, err = svc.GetFileAccessPath(uuid, "", true, 1)
	if err == nil || errors.As(err, &business) {
		t.Fatalf("database failure: %v", err)
	}
}

func TestThumbnailFailedWriteRetainsPublishedImage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "preview.jpg")
	if err := os.WriteFile(path, []byte("published"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantErr := errors.New("encoding stopped")
	err := writeThumbnailAtomically(path, 0o644, func(w io.Writer) error {
		if _, err := io.WriteString(w, "partial"); err != nil {
			return err
		}
		old, err := os.ReadFile(path)
		if err != nil || string(old) != "published" {
			t.Fatalf("reader saw incomplete preview: %q %v", old, err)
		}
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary file remains: %v / %v", entries, err)
	}
	old, err := os.ReadFile(path)
	if err != nil || string(old) != "published" {
		t.Fatalf("failed encoder replaced preview: %q %v", old, err)
	}
}
