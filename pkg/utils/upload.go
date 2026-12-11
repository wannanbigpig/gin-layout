package utils

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"uuid"

	"github.com/h2non/filetype"
)

const (
	UploadResultSuccess uint8 = 3 // 上传成功
	UploadResultFailed  uint8 = 4 // 上传失败
)

// FileInfo 描述上传文件的存储结果和对外展示字段。
type FileInfo struct {
	FileID        uint   `json:"-"`              // 文件ID（数据库ID，不返回给前端）
	Sha256        string `json:"sha256"`         // 文件SHA256哈希值（用于去重）
	UUID          string `json:"uuid"`           // 文件UUID（用于URL访问，32位十六进制字符串）
	Name          string `json:"name"`           // 存储的文件名（UUID+扩展名）
	OriginName    string `json:"origin_name"`    // 原始文件名
	Size          int64  `json:"size"`           // 文件大小（字节）
	Path          string `json:"path"`           // 文件路径
	Ext           string `json:"ext"`            // 文件扩展名
	MimeType      string `json:"mime_type"`      // MIME类型
	DetectedMIME  string `json:"-"`              // 根据实际内容识别的 MIME，供上传限制校验使用
	URL           string `json:"url"`            // 文件访问完整URL
	FailureReason string `json:"failure_reason"` // 失败原因
	Status        uint8  `json:"status"`         // 3=上传成功，4=上传失败，失败原因见 FailureReason。
}

// fileHeaderSampleSize 识别上传内容类型时最多保留的文件头字节数。
const fileHeaderSampleSize = 512

// uploadBufferSize 流式复制上传内容时每次读取的缓冲区大小。
const uploadBufferSize = 32 * 1024

// ErrInvalidImageType 表示上传文件不是允许的图片类型。
var ErrInvalidImageType = errors.New("uploaded file is not an allowed image")

// UploadFile 接收上传文件并保存到目标目录。
func UploadFile(fileHeader *multipart.FileHeader, path ...string) (fileInfo *FileInfo, err error) {
	uploadSubDir := "default"
	if len(path) > 0 && path[0] != "" {
		uploadSubDir = path[0]
	}

	absolutePath, err := resolveUploadDir(uploadSubDir)
	if err != nil {
		return nil, err
	}
	return SaveUploadedFileWithUUID(fileHeader, absolutePath)
}

// SaveUploadedFileWithUUID 保存文件、计算摘要并生成 UUID 文件名。
func SaveUploadedFileWithUUID(fileHeader *multipart.FileHeader, uploadDir string) (*FileInfo, error) {
	return saveUploadedFile(fileHeader, uploadDir, false)
}

// SaveUploadedImageWithUUID 保存图片文件，拒绝非允许图片类型。
func SaveUploadedImageWithUUID(fileHeader *multipart.FileHeader, uploadDir string) (*FileInfo, error) {
	return saveUploadedFile(fileHeader, uploadDir, true)
}

// EnsureAbsPath 将相对路径转换为绝对路径。
func EnsureAbsPath(path string, baseDir ...string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}

	var base string
	if len(baseDir) > 0 && baseDir[0] != "" {
		base = baseDir[0]
	} else {
		// 默认使用二进制文件所在目录
		var err error
		base, err = GetCurrentAbPathByExecutable()
		if err != nil {
			return "", fmt.Errorf("获取执行文件目录失败: %w", err)
		}
	}
	return filepath.Join(base, path), nil
}

// GetFileSha256AndSizeFromHeader 计算文件的 SHA-256 和大小。
func GetFileSha256AndSizeFromHeader(file io.ReadSeeker) (string, int64, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", 0, fmt.Errorf("指针重置失败: %w", err)
	}

	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return "", 0, fmt.Errorf("计算SHA-256失败: %w", err)
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", 0, fmt.Errorf("指针重置失败: %w", err)
	}

	return hex.EncodeToString(hash.Sum(nil)), size, nil
}

// IsAllowedImage 判断文件头是否匹配允许的图片类型。
func IsAllowedImage(file io.ReadSeeker) (string, bool, error) {
	return IsAllowedImageMIME(file, map[string]bool{
		"image/jpeg": true,
		"image/png":  true,
		"image/gif":  true,
		"image/webp": true,
	})
}

// IsAllowedImageMIME 判断文件头是否匹配指定图片 MIME 白名单。
func IsAllowedImageMIME(file io.ReadSeeker, allowedMIMETypes map[string]bool) (string, bool, error) {
	head := make([]byte, fileHeaderSampleSize)
	n, err := file.Read(head)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", false, fmt.Errorf("读取文件头失败: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", false, fmt.Errorf("重置文件指针失败: %w", err)
	}
	if n == 0 {
		return "", false, nil
	}

	ext, allowed, _, err := detectAllowedImageMIME(head[:n], allowedMIMETypes)
	if err != nil {
		return "", false, fmt.Errorf("检测文件类型失败: %w", err)
	}
	return ext, allowed, nil
}

// getMimeTypeByExt 根据扩展名获取MIME类型
func getMimeTypeByExt(ext string) string {
	extMap := map[string]string{
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".png":  "image/png",
		".gif":  "image/gif",
		".webp": "image/webp",
		".pdf":  "application/pdf",
		".doc":  "application/msword",
		".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		".xls":  "application/vnd.ms-excel",
		".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		".zip":  "application/zip",
		".txt":  "text/plain",
	}
	if mime, ok := extMap[strings.ToLower(ext)]; ok {
		return mime
	}
	return "application/octet-stream"
}

// resolveUploadDir 解析上传目录的绝对路径，并确保目标目录存在。
func resolveUploadDir(uploadSubDir string) (string, error) {
	if filepath.IsAbs(uploadSubDir) {
		if err := ensureUploadDir(uploadSubDir); err != nil {
			return "", err
		}
		return uploadSubDir, nil
	}

	baseDir, err := GetCurrentAbPathByExecutable()
	if err != nil {
		return "", fmt.Errorf("获取执行文件目录失败: %w", err)
	}
	absolutePath := filepath.Join(baseDir, "storage", uploadSubDir)
	if err := ensureUploadDir(absolutePath); err != nil {
		return "", err
	}
	return absolutePath, nil
}

// ensureUploadDir 创建上传目录所需的各级父目录。
func ensureUploadDir(uploadDir string) error {
	if err := os.MkdirAll(uploadDir, os.ModePerm); err != nil {
		return fmt.Errorf("创建上传目录失败: %w", err)
	}
	return nil
}

// saveUploadedFile 将上传内容暂存到本地，校验文件类型后保存并返回文件元数据。
func saveUploadedFile(fileHeader *multipart.FileHeader, uploadDir string, imagesOnly bool) (*FileInfo, error) {
	if err := ensureUploadDir(uploadDir); err != nil {
		return nil, err
	}

	src, err := fileHeader.Open()
	if err != nil {
		return nil, fmt.Errorf("打开上传文件失败: %w", err)
	}
	defer src.Close()

	tempFile, err := os.CreateTemp(uploadDir, "upload-*")
	if err != nil {
		return nil, fmt.Errorf("创建临时文件失败: %w", err)
	}
	tempPath := tempFile.Name()
	keepTemp := false
	defer func() {
		_ = tempFile.Close()
		if !keepTemp {
			_ = os.Remove(tempPath)
		}
	}()

	headerBytes, size, sum, err := copyUploadedContent(tempFile, src)
	if err != nil {
		return nil, err
	}

	detectedExt, mimeType, err := detectMimeType(headerBytes)
	if err != nil {
		return nil, fmt.Errorf("检测文件类型失败: %w", err)
	}
	originalExt := strings.ToLower(filepath.Ext(fileHeader.Filename))
	// Office 名称和头部启发式识别都必须由包结构确认；普通 ZIP 保持原有上传行为。
	if !imagesOnly && (mimeType == MIMEOfficeXLSX || mimeType == MIMEOfficeDOCX || originalExt == ".xlsx" || originalExt == ".docx") {
		officeMIME, err := DetectOfficeMIME(tempFile, size)
		if err != nil {
			return nil, err
		}
		switch officeMIME {
		case MIMEOfficeXLSX:
			detectedExt, mimeType = "xlsx", officeMIME
		case MIMEOfficeDOCX:
			detectedExt, mimeType = "docx", officeMIME
		default:
			detectedExt, mimeType = "zip", "application/zip"
		}
	}
	if imagesOnly {
		if _, allowed, detectedMime, detectErr := detectAllowedImage(headerBytes); detectErr != nil {
			return nil, fmt.Errorf("检测文件类型失败: %w", detectErr)
		} else if !allowed {
			return nil, ErrInvalidImageType
		} else if detectedMime != "" {
			mimeType = detectedMime
		}
	}

	detectedMIME := mimeType
	if detectedMIME == "" {
		detectedMIME = http.DetectContentType(headerBytes)
	}
	ext := filepath.Ext(fileHeader.Filename)
	if detectedExt != "" {
		ext = "." + detectedExt
	}
	if mimeType == "" {
		mimeType = getMimeTypeByExt(ext)
	}

	fileUUID := uuid.New()
	fileUUIDStr := strings.ReplaceAll(fileUUID.String(), "-", "")
	newFilename := fileUUID.String() + ext
	savePath := filepath.Join(uploadDir, newFilename)

	if err := tempFile.Chmod(0644); err != nil {
		return nil, fmt.Errorf("设置文件权限失败: %w", err)
	}
	if err := tempFile.Close(); err != nil {
		return nil, fmt.Errorf("关闭临时文件失败: %w", err)
	}
	// 临时文件与目标文件位于同一目录，校验和写入均完成后才通过重命名发布成品。
	if err := os.Rename(tempPath, savePath); err != nil {
		return nil, fmt.Errorf("重命名文件失败: %w", err)
	}
	keepTemp = true

	return &FileInfo{
		OriginName:   fileHeader.Filename,
		Name:         newFilename,
		Path:         savePath,
		Size:         size,
		Sha256:       sum,
		UUID:         fileUUIDStr,
		Ext:          ext,
		MimeType:     mimeType,
		DetectedMIME: detectedMIME,
		Status:       UploadResultSuccess,
	}, nil
}

// copyUploadedContent 流式复制上传内容，同时收集文件头样本、总大小和 SHA-256 摘要。
func copyUploadedContent(dst io.Writer, src io.Reader) ([]byte, int64, string, error) {
	hash := sha256.New()
	writer := io.MultiWriter(dst, hash)
	header := make([]byte, 0, fileHeaderSampleSize)
	buffer := make([]byte, uploadBufferSize)
	var total int64

	for {
		n, readErr := src.Read(buffer)
		if n > 0 {
			chunk := buffer[:n]
			header = appendHeaderSample(header, chunk)
			written, err := writeUploadChunk(writer, chunk)
			if err != nil {
				return nil, 0, "", err
			}
			total += int64(written)
		}

		done, err := shouldStopUploadRead(readErr)
		if !done {
			continue
		}
		if err == nil {
			return header, total, hex.EncodeToString(hash.Sum(nil)), nil
		}
		return nil, 0, "", fmt.Errorf("读取文件失败: %w", err)
	}
}

// appendHeaderSample 从新读入的数据补充文件头样本，最多保留识别类型所需的长度。
func appendHeaderSample(header []byte, chunk []byte) []byte {
	if len(header) >= fileHeaderSampleSize {
		return header
	}
	remaining := fileHeaderSampleSize - len(header)
	if remaining > len(chunk) {
		remaining = len(chunk)
	}
	return append(header, chunk[:remaining]...)
}

// writeUploadChunk 写入一段上传内容，并返回实际写入的字节数。
func writeUploadChunk(dst io.Writer, chunk []byte) (int, error) {
	written, err := dst.Write(chunk)
	if err != nil {
		return 0, fmt.Errorf("写入临时文件失败: %w", err)
	}
	return written, nil
}

// shouldStopUploadRead 区分读取结束和读取失败，供上传复制循环决定是否停止。
func shouldStopUploadRead(err error) (bool, error) {
	if err == nil {
		return false, nil
	}
	if errors.Is(err, io.EOF) {
		return true, nil
	}
	return true, err
}

// detectMimeType 根据文件头识别扩展名和 MIME 类型，识别不到时返回空值。
func detectMimeType(header []byte) (string, string, error) {
	if len(header) == 0 {
		return "", "", nil
	}
	kind, err := filetype.Match(header)
	if err != nil {
		return "", "", err
	}
	if kind == filetype.Unknown {
		return "", "", nil
	}
	return kind.Extension, kind.MIME.Value, nil
}

// detectAllowedImage 检查文件头是否属于项目默认允许的图片格式。
func detectAllowedImage(header []byte) (string, bool, string, error) {
	return detectAllowedImageMIME(header, map[string]bool{
		"image/jpeg": true,
		"image/png":  true,
		"image/gif":  true,
		"image/webp": true,
	})
}

// detectAllowedImageMIME 根据文件头识别图片，并检查其 MIME 类型是否在给定的白名单中。
func detectAllowedImageMIME(header []byte, allowedMIMETypes map[string]bool) (string, bool, string, error) {
	if len(header) == 0 {
		return "", false, "", nil
	}

	kind, err := filetype.Match(header)
	if err != nil {
		return "", false, "", err
	}
	if kind == filetype.Unknown {
		return "", false, "", nil
	}

	if allowedMIMETypes[kind.MIME.Value] {
		return kind.Extension, true, kind.MIME.Value, nil
	}
	return kind.Extension, false, kind.MIME.Value, nil
}
