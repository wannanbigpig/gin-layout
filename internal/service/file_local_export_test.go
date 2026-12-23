package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
)

func newLocalExportFixture(t *testing.T) (*FileResourceService, filestorage.Config) {
	t.Helper()
	db := newFileResourceSQLiteDB(t)
	t.Cleanup(config.UpdateConfigForTesting(func(c *config.Conf) { c.BasePath = t.TempDir() }))
	DefaultFileAccessAggregator()
	t.Cleanup(SetFileAccessAggregatorForTesting(nil))
	cfg := filestorage.DefaultConfig()
	cfg.Local.PrivateBasePath = t.TempDir()
	cfg.Local.PublicBasePath = t.TempDir()
	driver := filestorage.NewLocalDriver(cfg.Local, "", "")
	return NewFileResourceServiceWithDeps(FileResourceServiceDeps{
		DB: db,
		ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
			return driver, cfg, model.StorageDriverLocal, nil
		},
	}), cfg
}

const localExportBody = "id,name\n1,example\n"

func createLocalExport(t *testing.T, svc *FileResourceService, uid uint, public uint8) *model.UploadFiles {
	t.Helper()
	file, err := svc.CreateFromReader(context.Background(), ServerGeneratedFileInput{
		UID: uid, OriginName: "report.csv", MimeType: "text/csv", UploadScene: ExportUploadScene,
		IsPublic: public, Reader: strings.NewReader(localExportBody),
	})
	require.NoError(t, err)
	return file
}

func TestLocalExportReusesOnlyWithinVisibilityScope(t *testing.T) {
	svc, _ := newLocalExportFixture(t)
	first := createLocalExport(t, svc, 7, global.No)
	again := createLocalExport(t, svc, 7, global.No)
	other := createLocalExport(t, svc, 8, global.No)
	public := createLocalExport(t, svc, 7, global.Yes)
	shared := createLocalExport(t, svc, 8, global.Yes)
	require.NotEqual(t, first.ID, again.ID)
	require.NotEqual(t, first.UUID, again.UUID)
	require.Equal(t, first.FileObjectID, again.FileObjectID)
	require.NotEqual(t, first.FileObjectID, other.FileObjectID)
	require.NotEqual(t, first.FileObjectID, public.FileObjectID)
	require.Equal(t, public.FileObjectID, shared.FileObjectID)
	require.Empty(t, first.Bucket)
	require.Empty(t, public.Bucket)
	require.NoError(t, svc.Destroy(first.ID))
	require.FileExists(t, filepath.Join(again.StorageBase, again.ObjectKey))
}

func TestLocalExportUsesConfiguredDirectoryForDownloadAndRemoval(t *testing.T) {
	svc, cfg := newLocalExportFixture(t)
	for public, base := range map[uint8]string{global.No: cfg.Local.PrivateBasePath, global.Yes: cfg.Local.PublicBasePath} {
		file := createLocalExport(t, svc, 7, public)
		path := filepath.Join(base, file.ObjectKey)
		require.FileExists(t, path)
		require.Equal(t, base, file.StorageBase)
		access, err := NewCommonService().SetDB(svc.db).GetFileAccessPath(file.UUID, "", true, 7)
		require.NoError(t, err)
		require.Equal(t, path, access.LocalPath)
		require.NoError(t, svc.Destroy(file.ID))
		require.NoFileExists(t, path)
	}
}

func TestLocalExportCleansPublicFileWhenRegistrationFails(t *testing.T) {
	svc, cfg := newLocalExportFixture(t)
	_, err := svc.CreateFromReader(context.Background(), ServerGeneratedFileInput{
		UID: 7, FolderID: 999, OriginName: "report.csv", MimeType: "text/csv", UploadScene: ExportUploadScene,
		IsPublic: global.Yes, Reader: strings.NewReader(localExportBody),
	})
	require.Error(t, err)
	files, err := filepath.Glob(filepath.Join(cfg.Local.PublicBasePath, "uploads", "*", "*.csv"))
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestLegacyLocalExportRetainsDownloadAndDeletionAfterNewExport(t *testing.T) {
	svc, cfg := newLocalExportFixture(t)
	db := svc.db
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, db.Exec("CREATE TABLE sys_storage_config (id integer primary key, config text, deleted_at integer default 0)").Error)
	require.NoError(t, db.Exec("INSERT INTO sys_storage_config (config) VALUES (?)", string(raw)).Error)

	old := createLocalExport(t, svc, 7, global.No)
	// 旧版在本地写入自定义目录，却在逻辑文件和对象上都记录了默认目录和 private 桶。
	legacy := map[string]any{"storage_base": storageBasePath(false), "bucket": "private"}
	require.NoError(t, db.Model(old).Updates(legacy).Error)
	require.NoError(t, db.Model(&model.UploadFileObject{}).Where("id = ?", old.FileObjectID).Updates(legacy).Error)
	path := filepath.Join(cfg.Local.PrivateBasePath, old.ObjectKey)
	common := NewCommonService().SetDB(db)
	assertReadable := func(uuid string) {
		t.Helper()
		access, err := common.GetFileAccessPath(uuid, "", true, 7)
		require.NoError(t, err)
		body, err := os.ReadFile(access.LocalPath)
		require.NoError(t, err)
		require.Equal(t, localExportBody, string(body))
	}
	assertReadable(old.UUID)
	_, err = common.GetFileAccessPath(old.UUID, "", true, 8)
	require.Error(t, err)
	again := createLocalExport(t, svc, 7, global.No)
	require.Empty(t, again.Bucket)
	assertReadable(old.UUID)
	assertReadable(again.UUID)
	// 配置可能已经换过目录。相对路径相同但内容不同的文件不能被读出或销毁。
	require.NoError(t, os.WriteFile(path, []byte("different content"), 0o600))
	_, err = common.GetFileAccessPath(old.UUID, "", true, 7)
	require.Error(t, err)
	require.Error(t, svc.Destroy(old.ID))
	require.FileExists(t, path)
	require.NoError(t, os.WriteFile(path, []byte(localExportBody), 0o600))
	assertReadable(old.UUID)
	require.NoError(t, svc.Destroy(old.ID))
	require.NoFileExists(t, path)
	assertReadable(again.UUID)
	require.NoError(t, svc.Destroy(again.ID))
}
