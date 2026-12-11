package admin_test

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/service"
)

// TestAttachmentUUIDPointChecksReadCurrentFiles 验证附件点查在外层旧快照中仍按当前状态校验。
func TestAttachmentUUIDPointChecksReadCurrentFiles(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	prefix := "a" + fmt.Sprintf("%x", [16]byte(uuid.New()))[1:30]
	files := []model.UploadFiles{
		{UUID: prefix + "10", UID: 1, OriginName: prefix + "10", UploadStatus: model.UploadStatusUploaded, StorageStatus: model.StorageStatusStored},
		{UUID: prefix + "20", UID: 1, OriginName: prefix + "20", UploadStatus: model.UploadStatusUploaded, StorageStatus: model.StorageStatusStored},
		{UUID: prefix + "30", UID: 1, OriginName: prefix + "30", UploadStatus: model.UploadStatusUploaded, StorageStatus: model.StorageStatusStored},
	}
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("uuid LIKE ?", prefix+"%").Delete(&model.UploadFiles{}).Error)
	})
	unchanged, removed, added := &files[0], &files[1], &files[2]
	existing := files[:2]
	require.NoError(t, db.Create(&existing).Error)

	outer := db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	require.NoError(t, outer.Error)
	defer outer.Rollback()
	var snapshot model.UploadFiles
	require.NoError(t, outer.First(&snapshot, removed.ID).Error)
	require.NoError(t, db.Delete(removed).Error)
	require.NoError(t, db.Create(added).Error)
	require.NoError(t, outer.First(&snapshot, removed.ID).Error)
	require.ErrorIs(t, outer.Where("id = ?", added.ID).Take(&model.UploadFiles{}).Error, gorm.ErrRecordNotFound)

	requested := []string{added.UUID, unchanged.UUID}
	current, err := service.LockAttachmentFilesByUUID(outer.Where("uid = ? AND is_public = 0", unchanged.UID), requested)
	require.NoError(t, err)
	require.Len(t, current, 2)
	require.Equal(t, added.ID, current[0].ID)
	require.Equal(t, unchanged.ID, current[1].ID)
	require.Equal(t, []string{added.UUID, unchanged.UUID}, requested)

	current, err = service.LockAttachmentFilesByUUID(outer, []string{removed.UUID})
	require.NoError(t, err)
	require.Empty(t, current)
	current, err = service.LockAttachmentFilesByUUID(outer, []string{unchanged.UUID, strings.ToUpper(unchanged.UUID)})
	require.NoError(t, err)
	require.Empty(t, current)
}
