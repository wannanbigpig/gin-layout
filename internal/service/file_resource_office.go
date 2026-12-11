package service

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	pkgErrors "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	fileutils "github.com/wannanbigpig/gin-layout/pkg/utils"
)

// officeUploadMIME 只确定待验证的 Office 类型；最终仍必须由文件内容确认。
func officeUploadMIME(declaredMIME, filename string) string {
	clean := normalizeUploadMimeType(declaredMIME, "", false)
	switch clean {
	case fileutils.MIMEOfficeXLSX, fileutils.MIMEOfficeDOCX:
		return clean
	case "", "application/octet-stream":
		switch strings.ToLower(filepath.Ext(filename)) {
		case ".xlsx":
			return fileutils.MIMEOfficeXLSX
		case ".docx":
			return fileutils.MIMEOfficeDOCX
		}
	}
	return ""
}

// canonicalOfficeUploadMIME 为可识别的 Office 文件返回规范 MIME，其余使用原声明类型。
func canonicalOfficeUploadMIME(declaredMIME, filename string) string {
	if officeMIME := officeUploadMIME(declaredMIME, filename); officeMIME != "" {
		return officeMIME
	}
	return declaredMIME
}

// sniffOfficeArchive 检查 ZIP 中的 Office 包结构以确定 MIME 类型。末尾的中央目录需要随机读取，因此先将受大小限制的输入流写入临时文件。
func sniffOfficeArchive(ctx context.Context, reader io.Reader, maxSizeMB int, declaredSize uint) (string, error) {
	if maxSizeMB <= 0 {
		maxSizeMB = 10
	}
	maxBytes := int64(math.MaxInt64 - 1)
	if uint64(maxSizeMB) <= uint64(maxBytes/(1<<20)) {
		maxBytes = int64(maxSizeMB) * (1 << 20)
	}
	readLimit := maxBytes
	if declaredSize > 0 && uint64(declaredSize) < uint64(readLimit) {
		readLimit = int64(declaredSize)
	}
	file, err := os.CreateTemp("", "office-sniff-*")
	if err != nil {
		return "", fmt.Errorf("create Office inspection file: %w", err)
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}()
	count, err := io.Copy(file, io.LimitReader(officeContextReader{ctx: ctx, reader: reader}, readLimit+1))
	if err != nil {
		return "", fmt.Errorf("read Office archive: %w", err)
	}
	if count > maxBytes {
		return "", pkgErrors.NewBusinessError(pkgErrors.FileTooLarge)
	}
	if declaredSize > 0 && uint64(count) != uint64(declaredSize) {
		return "", pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "actual file size does not match declared size")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return fileutils.DetectOfficeMIME(file, count)
}

// officeContextReader 在读取 Office 文件内容时响应调用方的上下文取消。
type officeContextReader struct {
	ctx    context.Context // 用于在复制文件数据时感知取消的上下文
	reader io.Reader       // 提供待检查 Office 文件内容的数据流
}

// Read 在每次读取文件内容前检查上下文，取消后立即返回相应错误。
func (r officeContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
