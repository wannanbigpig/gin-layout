package admin_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"mime/multipart"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestFileUploadReuseQueuesOnlyForMatchingRow 验证同名复用等待目标文件，同目录其他文件可以独立登记。
func TestFileUploadReuseQueuesOnlyForMatchingRow(t *testing.T) {
	db := fileUploadReuseTestDB(t)
	name := uniqueTestName("upload_reuse")
	otherContent, numberedContent, reusableContent := fileUploadContentsInSameHashGap(t, db, name)
	cleanFileUploadReuseRows(t, db, reusableContent, otherContent, numberedContent)
	reusableHeader := schemaReviewUploadHeader(t, name+".txt", reusableContent)
	otherHeader := schemaReviewUploadHeader(t, name+"_other.txt", otherContent)
	numberedHeader := schemaReviewUploadHeader(t, name+".txt", numberedContent)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	original, err := uploadFileForReuseTest(db.WithContext(ctx), reusableHeader)
	require.NoError(t, err)
	holder := db.WithContext(ctx).Begin()
	require.NoError(t, holder.Error)
	defer holder.Rollback()
	var heldID uint
	require.NoError(t, holder.Raw("SELECT id FROM upload_files FORCE INDEX (PRIMARY) WHERE id = ? FOR SHARE", original.ID).Scan(&heldID).Error)
	require.Equal(t, original.ID, heldID)

	observed := observedUploadReuseTestDB(t, db)
	candidateRead := make(chan struct{})
	var reached sync.Once
	require.NoError(t, observed.Callback().Query().After("gorm:query").Register("observe_upload_reuse_candidate", func(tx *gorm.DB) {
		if tx.Error == nil && tx.Statement.Table == "upload_files" {
			reached.Do(func() { close(candidateRead) })
		}
	}))

	workerFinished := make(chan struct{})
	defer func() {
		cancel()
		<-workerFinished
	}()
	reused := make(chan error, 1)
	go func() {
		defer close(workerFinished)
		result, err := uploadFileForReuseTest(observed.WithContext(ctx), reusableHeader)
		if err == nil && (result.ID != original.ID || result.UUID != original.UUID) {
			err = fmt.Errorf("upload did not reuse file %d: %+v", original.ID, result)
		}
		reused <- err
	}()
	awaitFileQuery(t, candidateRead)
	assertFileMutationWaits(t, reused)

	other, err := uploadFileForReuseTest(db.WithContext(ctx), otherHeader)
	require.NoError(t, err)
	require.NotEqual(t, original.ID, other.ID)
	require.NotEqual(t, original.FileObjectID, other.FileObjectID)
	require.Equal(t, name+"_other.txt", other.OriginName)
	require.Less(t, other.Hash, original.Hash)
	numbered, err := uploadFileForReuseTest(db.WithContext(ctx), numberedHeader)
	require.NoError(t, err)
	require.NotEqual(t, original.ID, numbered.ID)
	require.NotEqual(t, original.FileObjectID, numbered.FileObjectID)
	require.Equal(t, name+" (1).txt", numbered.OriginName)
	require.Less(t, numbered.Hash, original.Hash)
	require.NoError(t, holder.Commit().Error)
	awaitFileMutation(t, reused)
}

// TestFileUploadReuseRestartsAfterConcurrentObjectCreation 验证先读空、再遇到同对象创建时从新事务复用。
func TestFileUploadReuseRestartsAfterConcurrentObjectCreation(t *testing.T) {
	db := fileUploadReuseTestDB(t)
	name := uniqueTestName("upload_reuse_object_race")
	content := name + " concurrent content"
	cleanFileUploadReuseRows(t, db, content)
	header := schemaReviewUploadHeader(t, name+".txt", content)
	observed := observedUploadReuseTestDB(t, db)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	transactions := make(map[gorm.ConnPool]struct{})
	var competitor *resources.FileResourceResources
	var competitorErr error
	require.NoError(t, observed.Callback().Query().After("gorm:query").Register("create_object_after_upload_lookup_miss", func(tx *gorm.DB) {
		if _, locking := tx.Statement.Clauses["FOR"]; !locking || tx.Statement.Table != "upload_file_objects" {
			return
		}
		first := len(transactions) == 0
		transactions[tx.Statement.ConnPool] = struct{}{}
		if first && errors.Is(tx.Error, gorm.ErrRecordNotFound) {
			competitor, competitorErr = uploadFileForReuseTest(db.WithContext(ctx), header)
		}
	}))

	reused, err := uploadFileForReuseTest(observed.WithContext(ctx), header)
	require.NoError(t, competitorErr)
	require.NoError(t, err)
	require.NotNil(t, competitor)
	require.Equal(t, competitor.ID, reused.ID)
	require.Equal(t, competitor.FileObjectID, reused.FileObjectID)
	require.Len(t, transactions, 2)

	var files, objects int64
	require.NoError(t, db.Model(&model.UploadFiles{}).Where("folder_id = 0 AND origin_name = ?", name+".txt").Count(&files).Error)
	require.EqualValues(t, 1, files)
	require.NoError(t, db.Model(&model.UploadFileObject{}).
		Where("storage_driver = ? AND bucket = '' AND owner_uid = ? AND is_public = 0 AND hash = ?", model.StorageDriverLocal, 1, reused.Hash).
		Count(&objects).Error)
	require.EqualValues(t, 1, objects)
}

// TestFileUploadReuseHoldsRowUntilOuterCommit 验证服务内的保存点回滚后仍由外层事务持有复用行。
func TestFileUploadReuseHoldsRowUntilOuterCommit(t *testing.T) {
	db := fileUploadReuseTestDB(t)
	name := uniqueTestName("upload_reuse_hold")
	cleanFileUploadReuseRows(t, db, name)
	header := schemaReviewUploadHeader(t, name+".txt", name)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	db = db.WithContext(ctx)
	original, err := uploadFileForReuseTest(db, header)
	require.NoError(t, err)
	var originalStored model.UploadFiles
	require.NoError(t, db.Take(&originalStored, original.ID).Error)
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		reused, err := uploadFileForReuseTest(tx, header)
		require.NoError(t, err)
		require.Equal(t, original.ID, reused.ID)

		probe := db.Begin()
		require.NoError(t, probe.Error)
		defer probe.Rollback()
		err = probe.Clauses(clause.Locking{Strength: "SHARE", Options: "NOWAIT"}).
			Select("id").Take(&model.UploadFiles{}, original.ID).Error
		var locked *mysqlDriver.MySQLError
		require.ErrorAs(t, err, &locked)
		require.EqualValues(t, 3572, locked.Number)
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted}))

	var stored model.UploadFiles
	require.NoError(t, db.First(&stored, original.ID).Error)
	require.True(t, originalStored.UpdatedAt.Time.Equal(stored.UpdatedAt.Time))
}

// fileUploadContentsInSameHashGap 选出三个同处物理对象索引空隙且按哈希递增的上传内容。
func fileUploadContentsInSameHashGap(t *testing.T, db *gorm.DB, name string) (string, string, string) {
	t.Helper()
	var hashes []string
	require.NoError(t, db.Model(&model.UploadFileObject{}).Where("storage_driver = ? AND bucket = ''", model.StorageDriverLocal).
		Pluck("LOWER(hash)", &hashes).Error)
	slices.Sort(hashes)
	groups := make(map[int][]struct{ content, hash string })
	for i := 0; i < 3*(len(hashes)+1); i++ {
		content := fmt.Sprintf("%s content %d", name, i)
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
		position, occupied := slices.BinarySearch(hashes, hash)
		if occupied {
			continue
		}
		group := append(groups[position], struct{ content, hash string }{content, hash})
		if len(group) == 3 {
			slices.SortFunc(group, func(a, b struct{ content, hash string }) int {
				return strings.Compare(a.hash, b.hash)
			})
			return group[0].content, group[1].content, group[2].content
		}
		groups[position] = group
	}
	t.Fatal("无法在同一物理对象索引间隙构造三个测试文件")
	return "", "", ""
}

// TestFileUploadReuseChecksCurrentRowInOuterTransaction 验证旧快照中的同名候选仍按当前行决定复用、原名和编号。
func TestFileUploadReuseChecksCurrentRowInOuterTransaction(t *testing.T) {
	db := fileUploadReuseTestDB(t)
	for _, name := range []string{"renamed", "deleted", "no_longer_reusable", "updated_metadata"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			base := uniqueTestName("upload_reuse_snapshot")
			originalName := base + ".txt"
			content := base + " same content"
			cleanFileUploadReuseRows(t, db, content)
			header := schemaReviewUploadHeader(t, originalName, content)
			outside := db.WithContext(ctx)
			original, err := uploadFileForReuseTest(outside, header)
			require.NoError(t, err)
			var result *resources.FileResourceResources
			err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				var snapshot model.UploadFiles
				if err := tx.Take(&snapshot, original.ID).Error; err != nil {
					return err
				}
				require.Equal(t, originalName, snapshot.OriginName)
				svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: outside})
				switch name {
				case "renamed":
					_, err = svc.UpdateFile(&form.FileUpdate{ID: original.ID, OriginName: base + "_renamed.txt"})
				case "deleted":
					err = svc.Delete(original.ID, 1, "snapshot reuse", false)
				case "no_longer_reusable":
					err = outside.Model(&model.UploadFiles{}).Where("id = ?", original.ID).UpdateColumns(map[string]any{
						"upload_source": model.UploadSourceSystem,
						"upload_scene":  service.ExportUploadScene,
					}).Error
				case "updated_metadata":
					err = outside.Model(&model.UploadFiles{}).Where("id = ?", original.ID).UpdateColumns(map[string]any{
						"display_name": "current display name",
						"deleted_by":   9,
						"origin_name":  strings.ToUpper(originalName),
					}).Error
				}
				if err != nil {
					return err
				}
				result, err = uploadFileForReuseTest(tx, header)
				return err
			}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
			require.NoError(t, err)
			if name == "updated_metadata" {
				require.Equal(t, original.ID, result.ID)
				require.Equal(t, "current display name", result.DisplayName)
				require.EqualValues(t, 9, result.DeletedBy)
				require.Equal(t, strings.ToUpper(originalName), result.OriginName)
				var committed model.UploadFiles
				require.NoError(t, db.Take(&committed, original.ID).Error)
				require.EqualValues(t, 9, committed.DeletedBy)
			} else {
				require.NotEqual(t, original.ID, result.ID)
				expectedName := originalName
				if name == "no_longer_reusable" {
					expectedName = base + " (1).txt"
				}
				require.Equal(t, expectedName, result.OriginName)
			}
			require.Equal(t, original.FileObjectID, result.FileObjectID)
		})
	}
}

// fileUploadReuseTestDB 返回专用测试库连接，并隔离本次测试的本地上传存储。
func fileUploadReuseTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	previousBasePath := config.Config.BasePath
	config.Config.BasePath = t.TempDir()
	t.Cleanup(func() { config.Config.BasePath = previousBasePath })
	return db
}

// observedUploadReuseTestDB 在同一测试连接池中隔离本地上传的观察回调。
func observedUploadReuseTestDB(t *testing.T, db *gorm.DB) *gorm.DB {
	t.Helper()
	pool, err := db.DB()
	require.NoError(t, err)
	observed, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	require.NoError(t, err)
	return observed
}

// cleanFileUploadReuseRows 按此次测试的唯一内容清理逻辑文件和物理对象。
func cleanFileUploadReuseRows(t *testing.T, db *gorm.DB, contents ...string) {
	t.Helper()
	hashes := make([]string, 0, len(contents))
	for _, content := range contents {
		hashes = append(hashes, fmt.Sprintf("%x", sha256.Sum256([]byte(content))))
	}
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Where("hash IN ?", hashes).Delete(&model.UploadFiles{}).Error)
		require.NoError(t, db.Where("hash IN ?", hashes).Delete(&model.UploadFileObject{}).Error)
	})
}

// uploadFileForReuseTest 通过真实本地上传入口登记一个根目录文件。
func uploadFileForReuseTest(db *gorm.DB, header *multipart.FileHeader) (*resources.FileResourceResources, error) {
	svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: db})
	result, err := svc.UploadLocal([]*multipart.FileHeader{header}, &form.FileLocalUpload{}, 1)
	if err != nil {
		return nil, err
	}
	if len(result.Items) != 1 {
		return nil, fmt.Errorf("upload did not register one file: %+v", result)
	}
	return result.Items[0], nil
}
