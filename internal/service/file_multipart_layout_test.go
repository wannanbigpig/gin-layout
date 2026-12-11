package service

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

type ossMultipartRecorder struct {
	fakeFileResourceDriver
	initialized bool
	parts       []filestorage.MultipartPartInput
}

func (d *ossMultipartRecorder) ValidateMultipartLayout(size, chunkSize int64, count int) error {
	return new(filestorage.AliyunOSSDriver).ValidateMultipartLayout(size, chunkSize, count)
}

func (d *ossMultipartRecorder) InitMultipartUpload(ctx context.Context, input filestorage.MultipartUploadInput) (filestorage.MultipartUploadResult, error) {
	d.initialized = true
	return d.fakeFileResourceDriver.InitMultipartUpload(ctx, input)
}

func (d *ossMultipartRecorder) PresignMultipartPart(_ context.Context, input filestorage.MultipartPartInput) (filestorage.MultipartPartResult, error) {
	d.parts = append(d.parts, input)
	return filestorage.MultipartPartResult{PartNumber: input.PartNumber}, nil
}

// TestOSSFileMultipartInitChecksLayoutAndSharesDeadline 按管理端实际布局发起分片，核对所有签名参数和持久化期限。
func TestOSSFileMultipartInitChecksLayoutAndSharesDeadline(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	driver := &ossMultipartRecorder{fakeFileResourceDriver: fakeFileResourceDriver{name: filestorage.DriverAliyunOSS}}
	cfg := filestorage.Config{MaxFileSizeMB: 100, SignedURLTTLSeconds: 120, AliyunOSS: filestorage.AliyunOSSConfig{Bucket: "test"}}
	svc := NewFileResourceServiceWithDeps(FileResourceServiceDeps{
		DB: db,
		ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
			return driver, cfg, driver.Name(), nil
		},
		StorageDriverResolver: func(context.Context, string) (filestorage.Driver, filestorage.Config, error) {
			return driver, cfg, nil
		},
	})
	const chunk = 5 * 1024 * 1024
	params := form.FileMultipartInit{Hash: strings.Repeat("a", 64), OriginName: "report.txt", MimeType: "text/plain", Size: 4*chunk + 1, ChunkSize: chunk, PartCount: 4}
	_, err := svc.MultipartInit(&params, 21)
	var business *e.BusinessError
	require.ErrorAs(t, err, &business)
	require.Equal(t, e.InvalidParameter, business.GetCode())
	require.False(t, driver.initialized)

	params.PartCount = 5
	out, err := svc.MultipartInit(&params, 21)
	require.NoError(t, err)
	require.Len(t, out.Parts, 5)
	var session model.UploadSession
	require.NoError(t, db.Where("owner_uid = ?", 21).First(&session).Error)
	require.Len(t, driver.parts, 5)
	for _, part := range driver.parts {
		require.True(t, session.ExpiresAt.Time.Equal(part.ExpiresAt))
		require.Positive(t, part.TTL)
	}

	params.PartCount = 0 // 旧调用方只传 chunk_size 时，仍按单片上传整个文件。
	out, err = svc.MultipartInit(&params, 22)
	require.NoError(t, err)
	require.Len(t, out.Parts, 1)
}
