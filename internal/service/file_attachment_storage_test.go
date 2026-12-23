package service

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

func TestArticleAttachmentUsesConfiguredPrivateRootAndOwnerScopedReuse(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	cfg := filestorage.DefaultConfig()
	cfg.Local.PrivateBasePath = t.TempDir()
	cfg.Local.PublicBasePath = t.TempDir()
	driver := filestorage.NewLocalDriver(cfg.Local, "", "")
	ctx := context.Background()
	store := NewFileResourceServiceWithDeps(FileResourceServiceDeps{
		DB: db,
		ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
			return driver, cfg, model.StorageDriverLocal, nil
		},
	})
	body := []byte("article attachment in a custom private folder")
	upload := func(uid uint) *model.UploadFiles {
		t.Helper()
		header := newMultipartFileHeader(t, "memo.txt", body)
		file, err := store.UploadPrivateAttachment(ctx, uid, "article", header)
		require.NoError(t, err)
		require.Zero(t, file.IsPublic)
		require.True(t, file.ExpiresAt.IsZero())
		require.Equal(t, cfg.Local.PrivateBasePath, file.StorageBase)
		return file
	}

	first := upload(11)
	again := upload(11)
	other := upload(12)
	require.Equal(t, first.FileObjectID, again.FileObjectID)
	require.NotEqual(t, first.FileObjectID, other.FileObjectID)
	require.NotEqual(t, first.UUID, other.UUID)
	onDisk, err := os.ReadFile(filepath.Join(cfg.Local.PrivateBasePath, first.ObjectKey))
	require.NoError(t, err)
	require.Equal(t, body, onDisk)
	_, err = os.Stat(filepath.Join(cfg.Local.PublicBasePath, first.ObjectKey))
	require.ErrorIs(t, err, os.ErrNotExist)

	ref := model.UploadFileReference{FileID: first.ID, UUID: first.UUID, OwnerType: "article_revision", OwnerField: "attachments", OwnerID: 102}
	require.NoError(t, db.Create(&ref).Error)
	references := NewFileReferenceService(db)
	reader, err := references.Open(ctx, ref.OwnerType, ref.OwnerID, ref.OwnerField, ref.UUID)
	require.NoError(t, err)
	data, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	require.Equal(t, body, data)

	_, err = references.Open(ctx, ref.OwnerType, 103, ref.OwnerField, ref.UUID)
	var denied *e.BusinessError
	require.ErrorAs(t, err, &denied)
	require.Equal(t, e.NotFound, denied.GetCode())
}

func TestPrivateCSVAttachmentHonorsCSVOnlyPolicy(t *testing.T) {
	cfg := filestorage.Config{
		Local:             filestorage.LocalConfig{PrivateBasePath: t.TempDir()},
		AllowedExtensions: []string{"csv"}, AllowedMimeTypes: []string{"text/csv"},
	}
	store := NewFileResourceServiceWithDeps(FileResourceServiceDeps{
		DB: newFileResourceSQLiteDB(t),
		ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
			return filestorage.NewLocalDriver(cfg.Local, "", ""), cfg, model.StorageDriverLocal, nil
		},
	})
	for _, scene := range []string{"article", "work_order"} {
		header := newMultipartFileHeader(t, scene+".csv", []byte("id,name\n1,example\n"))
		header.Header.Set("Content-Type", "text/csv; charset=utf-8")
		file, err := store.UploadPrivateAttachment(context.Background(), 7, scene, header)
		require.NoError(t, err)
		require.Equal(t, "text/csv", file.MimeType)
	}
	header := newMultipartFileHeader(t, "bad.csv", []byte("<html>invalid</html>"))
	header.Header.Set("Content-Type", "text/csv")
	_, err := store.UploadPrivateAttachment(context.Background(), 7, "article", header)
	var reject *e.BusinessError
	require.ErrorAs(t, err, &reject)
	require.Equal(t, e.FileMimeTypeNotAllowed, reject.GetCode())
}
