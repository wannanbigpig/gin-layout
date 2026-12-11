package service

import (
	"errors"
	"fmt"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	c "github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/pkg/utils"
)

// defaultUploadSubDir 是未指定分类时使用的默认上传子目录。
const defaultUploadSubDir = "default"

// buildFileURL 使用配置的服务地址和文件 UUID 构造文件访问入口。
func buildFileURL(uuid string) string {
	if uuid == "" {
		return ""
	}
	baseURL := strings.TrimSuffix(c.GetConfig().BaseURL, "/")
	if baseURL == "" {
		return "/admin/v1/file/" + uuid
	}
	return baseURL + "/admin/v1/file/" + uuid
}

// buildFileVariantURL 在文件访问地址上附加所需的变体参数。
func buildFileVariantURL(uuid string, variant string) string {
	base := buildFileURL(uuid)
	variant = strings.TrimSpace(variant)
	if base == "" || variant == "" {
		return base
	}
	return base + "?variant=" + url.QueryEscape(variant)
}

// buildFileThumbnailURL 使用文件 UUID 生成缩略图的访问地址。
func buildFileThumbnailURL(uuid string) string {
	return buildFileVariantURL(uuid, "thumb")
}

// setFileFailure 将单个文件标记为上传失败，记录原因并传回原始错误。
func setFileFailure(info *utils.FileInfo, reason string, err error) (*utils.FileInfo, error) {
	info.FailureReason = reason
	info.Status = utils.UploadResultFailed
	return info, err
}

// visibilityFlag 将布尔可见性转换为文件模型中的公开标志。
func visibilityFlag(isPublic bool) uint8 {
	if isPublic {
		return global.Yes
	}
	return global.No
}

// storageBasePath 根据文件可见性选择应用的公开或私有存储目录。
func storageBasePath(isPublic bool) string {
	cfg := c.GetConfig()
	if isPublic {
		return filepath.Join(cfg.BasePath, "storage/public")
	}
	return filepath.Join(cfg.BasePath, "storage/private")
}

// storageBaseForDriver 根据存储驱动返回本地根目录或对象存储桶名。
func storageBaseForDriver(driverName string, isPublic bool, bucket string) string {
	if driverName == model.StorageDriverLocal {
		return storageBasePath(isPublic)
	}
	return bucket
}

// normalizeUploadPath 规范化上传子目录，使用默认值或拒绝越界路径。
func normalizeUploadPath(path string) (string, error) {
	normalized := strings.TrimSpace(path)
	if normalized == "" {
		return defaultUploadSubDir, nil
	}
	normalized = strings.ReplaceAll(normalized, "\\", "/")
	cleaned := filepath.Clean(normalized)
	if cleaned == "." || cleaned == string(filepath.Separator) {
		return defaultUploadSubDir, nil
	}
	if filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("upload path must be relative")
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("upload path escapes storage root")
	}
	return cleaned, nil
}

// resolveUploadDestination 在指定的存储根目录下解析上传目录，并检查目标路径边界。
func resolveUploadDestination(basePath, uploadPath string) (string, error) {
	absBase, err := filepath.Abs(basePath)
	if err != nil {
		return "", fmt.Errorf("resolve storage base path: %w", err)
	}

	targetPath := filepath.Join(absBase, uploadPath)
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return "", fmt.Errorf("resolve upload target path: %w", err)
	}

	if absTarget != absBase && !strings.HasPrefix(absTarget, absBase+string(filepath.Separator)) {
		return "", fmt.Errorf("upload target escapes storage root")
	}
	return absTarget, nil
}

// fillFileInfoFromModel 用数据库记录中的文件元数据填充上传响应。
func fillFileInfoFromModel(fileInfo *utils.FileInfo, uploadFile *model.UploadFiles) {
	fileInfo.Path = uploadFile.Path
	fileInfo.Name = uploadFile.Name
	fileInfo.Size = int64(uploadFile.Size)
	fileInfo.Ext = uploadFile.Ext
	fileInfo.Sha256 = uploadFile.Hash
	fileInfo.UUID = uploadFile.UUID
	fileInfo.MimeType = uploadFile.MimeType
	fileInfo.URL = buildFileURL(uploadFile.UUID)
	fileInfo.Status = utils.UploadResultSuccess
}

// fillFileInfoFromUploadResult 将存储成功后的文件信息复制到本次上传结果。
func fillFileInfoFromUploadResult(fileInfo *utils.FileInfo, result *utils.FileInfo) {
	fileInfo.Path = result.Path
	fileInfo.Name = result.Name
	fileInfo.Size = result.Size
	fileInfo.Ext = result.Ext
	fileInfo.Sha256 = result.Sha256
	fileInfo.UUID = result.UUID
	fileInfo.MimeType = result.MimeType
	fileInfo.URL = buildFileURL(result.UUID)
	fileInfo.Status = utils.UploadResultSuccess
}

// classifyUploadFileType 根据 MIME 类型将文件归入图片、文档等业务类别。
func classifyUploadFileType(mimeType string) uint8 {
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return model.FileTypeImage
	case mimeType == "application/pdf":
		return model.FileTypePDF
	case strings.Contains(mimeType, "word") || strings.Contains(mimeType, "wordprocessingml"):
		return model.FileTypeWord
	case strings.Contains(mimeType, "excel") || strings.Contains(mimeType, "spreadsheetml"):
		return model.FileTypeExcel
	case strings.Contains(mimeType, "powerpoint") || strings.Contains(mimeType, "presentation"):
		return model.FileTypePPT
	case strings.Contains(mimeType, "zip") || strings.Contains(mimeType, "rar") || strings.Contains(mimeType, "7z") || strings.Contains(mimeType, "gzip") || strings.Contains(mimeType, "tar"):
		return model.FileTypeArchive
	case strings.HasPrefix(mimeType, "text/") || mimeType == "application/json" || mimeType == "application/xml" || mimeType == "application/yaml":
		return model.FileTypeText
	case strings.HasPrefix(mimeType, "audio/"):
		return model.FileTypeAudio
	case strings.HasPrefix(mimeType, "video/"):
		return model.FileTypeVideo
	default:
		return model.FileTypeOther
	}
}

// cleanupStoredUpload 尝试移除已写入的本地上传文件。
func cleanupStoredUpload(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
}

// summarizeImageUploadResults 汇总逐文件上传结果，区分全部成功、部分失败和全部失败。
func summarizeImageUploadResults(filesInfo []*utils.FileInfo, uploadErrs []error) ([]*utils.FileInfo, error) {
	if len(filesInfo) == 0 {
		return filesInfo, e.NewBusinessError(e.InvalidParameter, "请至少上传一个文件")
	}

	successCount := 0
	for _, item := range filesInfo {
		if item != nil && item.Status == utils.UploadResultSuccess {
			successCount++
		}
	}

	switch {
	case successCount == len(filesInfo):
		return filesInfo, nil
	case hasTechnicalUploadError(uploadErrs):
		return filesInfo, e.NewBusinessError(e.ServerErr)
	case successCount == 0:
		for _, err := range uploadErrs {
			var businessErr *e.BusinessError
			if errors.As(err, &businessErr) {
				return filesInfo, businessErr
			}
		}
		return filesInfo, e.NewBusinessError(e.InvalidParameter)
	default:
		return filesInfo, e.NewBusinessError(e.FileUploadPartialFail)
	}
}

// hasTechnicalUploadError 判断上传错误中是否包含非业务错误。
func hasTechnicalUploadError(uploadErrs []error) bool {
	for _, err := range uploadErrs {
		if err == nil {
			continue
		}
		var businessErr *e.BusinessError
		if !errors.As(err, &businessErr) {
			return true
		}
	}
	return false
}

// ImageUploadErrorCode 返回上传聚合错误的安全业务码；原始技术错误不会从这里透传。
func ImageUploadErrorCode(err error) (int, bool) {
	var businessErr *e.BusinessError
	if !errors.As(err, &businessErr) {
		return 0, false
	}
	return businessErr.GetCode(), true
}

// IsPartialImageUploadError 判断是否属于部分图片上传失败错误。
func IsPartialImageUploadError(err error) bool {
	code, ok := ImageUploadErrorCode(err)
	return ok && code == e.FileUploadPartialFail
}

// initUploadResult 根据 multipart 文件头初始化单个文件的上传结果。
func initUploadResult(fileHeader *multipart.FileHeader) *utils.FileInfo {
	return &utils.FileInfo{
		OriginName: fileHeader.Filename,
		Size:       fileHeader.Size,
		Ext:        filepath.Ext(fileHeader.Filename),
		Status:     utils.UploadResultFailed,
	}
}
