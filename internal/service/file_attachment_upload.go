package service

import (
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	fileutils "github.com/wannanbigpig/gin-layout/pkg/utils"
)

// UploadPrivateAttachment 将业务表单的附件持久保存到当前存储驱动。公开性由引用它的业务决定。
func (s *FileResourceService) UploadPrivateAttachment(ctx context.Context, uid uint, scene string, header *multipart.FileHeader) (*model.UploadFiles, error) {
	if header == nil || header.Size == 0 {
		return nil, e.NewBusinessError(e.InvalidParameter, "请选择非空文件")
	}
	name := filepath.Base(header.Filename)
	declared := normalizeUploadMimeType(header.Header.Get("Content-Type"), filepath.Ext(name), true)
	if err := s.validateFileLimit(name, header.Size, declared); err != nil {
		return nil, err
	}
	file, err := header.Open()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var prefix [mimeSniffHeaderSize]byte
	n, err := file.ReadAt(prefix[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	detected := normalizeUploadMimeType(http.DetectContentType(prefix[:n]), "", false)
	if office := officeUploadMIME(declared, name); office != "" {
		detected, err = fileutils.DetectOfficeMIME(file, header.Size)
		if err != nil || detected != office {
			return nil, e.NewBusinessError(e.FileMimeTypeNotAllowed)
		}
	}
	if declared != "" && declared != "application/octet-stream" && !isMimeCompatible(detected, declared) {
		return nil, e.NewBusinessError(e.FileMimeTypeNotAllowed)
	}
	if declared == "text/csv" {
		detected = normalizeDetectedCSV(name, detected)
	}
	if err := s.validateFileLimit(name, header.Size, detected); err != nil {
		return nil, err
	}
	return s.createFromReader(ctx, ServerGeneratedFileInput{
		UID: uid, OriginName: name, MimeType: detected, UploadScene: scene, Reader: file,
	}, model.UploadSourceBackend)
}
