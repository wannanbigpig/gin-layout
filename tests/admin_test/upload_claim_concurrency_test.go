package admin_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/model"
	businesserrors "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// uploadCompletionDriver 在读取已合并对象前运行测试钩子，其他存储操作由本地驱动执行。
type uploadCompletionDriver struct {
	*filestorage.LocalDriver
	beforeOpen func() error
}

// Open 在首次读取时运行钩子，然后打开真实的本地对象。
func (d *uploadCompletionDriver) Open(ctx context.Context, bucket, objectKey string) (io.ReadCloser, error) {
	if d.beforeOpen != nil {
		beforeOpen := d.beforeOpen
		d.beforeOpen = nil
		if err := beforeOpen(); err != nil {
			return nil, err
		}
	}
	return d.LocalDriver.Open(ctx, bucket, objectKey)
}

// TestMultipartCompleteInOuterSnapshot 验证旧快照中的待确认会话按实际收尾状态完成，并保留过期提示优先级。
func TestMultipartCompleteInOuterSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name    string
		used    bool
		expired bool
		message string
	}{
		{name: "complete"},
		{name: "already_used", used: true, message: "complete_token is already used"},
		{name: "expired_before_already_used", used: true, expired: true, message: "upload session expired; initialize upload again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, token, session := createUploadClaimSession(t)
			content := "completed multipart " + token
			cleanFileUploadReuseRows(t, db, content)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			db = db.WithContext(ctx)
			key := "uploads/" + token + ".txt"
			dir := t.TempDir()
			local := filestorage.NewLocalDriver(filestorage.LocalConfig{}, dir, dir)
			_, err := local.Put(ctx, filestorage.PutInput{ObjectKey: key, Reader: strings.NewReader(content)})
			require.NoError(t, err)
			require.NoError(t, db.Model(&session).UpdateColumns(map[string]any{
				"storage_driver": local.Name(), "bucket": "", "object_key": key,
				"origin_name": token + ".txt", "size": len(content), "mime_type": "text/plain",
				"hash": fmt.Sprintf("%x", sha256.Sum256([]byte(content))),
			}).Error)

			var wantFileID, wantObjectID uint
			require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
				var snapshot model.UploadSession
				require.NoError(t, tx.First(&snapshot, session.ID).Error)
				require.Equal(t, model.UploadSessionStatusPending, snapshot.Status)
				driver := &uploadCompletionDriver{LocalDriver: local, beforeOpen: func() error {
					// 认领和收尾共用外层事务。另一连接不能在存储校验期间抢走会话。
					probe := db.Begin()
					require.NoError(t, probe.Error)
					defer probe.Rollback()
					var locked *mysqlDriver.MySQLError
					err := probe.Raw("SELECT id FROM upload_sessions WHERE id = ? FOR UPDATE NOWAIT", session.ID).Row().Scan(new(uint))
					require.ErrorAs(t, err, &locked)
					require.EqualValues(t, 3572, locked.Number)
					if !tc.used {
						return nil
					}
					// 用同一外层事务模拟收尾前已用及过期状态，直接覆盖两个提示的判定顺序。
					updates := map[string]any{"status": model.UploadSessionStatusCompleted}
					if tc.expired {
						updates["expires_at"] = time.Now().Add(-time.Minute)
					}
					return tx.Model(&session).UpdateColumns(updates).Error
				}}
				svc := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{
					DB: tx,
					StorageDriverResolver: func(context.Context, string) (filestorage.Driver, filestorage.Config, error) {
						return driver, filestorage.Config{}, nil
					},
				})
				result, err := svc.MultipartCompleteWithContext(ctx, &form.FileMultipartComplete{CompleteToken: token}, session.OwnerUID)
				if tc.message != "" {
					var businessErr *businesserrors.BusinessError
					require.ErrorAs(t, err, &businessErr)
					require.Equal(t, businesserrors.InvalidParameter, businessErr.GetCode())
					require.Equal(t, tc.message, businessErr.GetMessage())
					require.Nil(t, result)
				} else {
					require.NoError(t, err)
					require.NotNil(t, result)
					require.NotZero(t, result.ID)
					require.NotZero(t, result.FileObjectID)
					wantFileID, wantObjectID = result.ID, result.FileObjectID
				}
				return nil
			}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}))

			var persisted model.UploadSession
			require.NoError(t, db.First(&persisted, session.ID).Error)
			require.Equal(t, model.UploadSessionStatusCompleted, persisted.Status)
			require.Equal(t, wantFileID, persisted.FileID)
			require.Equal(t, wantObjectID, persisted.FileObjectID)
		})
	}
}

type uploadClaimDeleteDriver struct {
	filestorage.Driver
	deleteObject func(context.Context, string, string) error
}

func (d uploadClaimDeleteDriver) Delete(ctx context.Context, bucket, objectKey string) error {
	return d.deleteObject(ctx, bucket, objectKey)
}

func newUploadClaimService(db *gorm.DB, driver uploadClaimDeleteDriver) *service.FileResourceService {
	return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{
		DB: db,
		StorageDriverResolver: func(context.Context, string) (filestorage.Driver, filestorage.Config, error) {
			return driver, filestorage.Config{}, nil
		},
	})
}

func createUploadClaimSession(t *testing.T) (*gorm.DB, string, model.UploadSession) {
	t.Helper()
	requireWritableDB(t)
	db, err := model.GetDB()
	if err != nil {
		t.Fatal(err)
	}
	token := uniqueTestName("upload_claim")
	session := model.UploadSession{
		CompleteTokenHash: fmt.Sprintf("%x", sha256.Sum256([]byte(token))),
		UploadType:        model.UploadSessionTypeMultipart,
		Status:            model.UploadSessionStatusPending,
		StorageDriver:     model.StorageDriverAliyunOSS,
		Bucket:            "test-bucket",
		ObjectKey:         "uploads/candidate.txt",
		OwnerUID:          9,
		ExpiresAt:         utils.FormatDate{Time: time.Now().Add(time.Minute)},
	}
	if err := db.Create(&session).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Delete(&session).Error; err != nil {
			t.Error(err)
		}
	})
	return db, token, session
}

func TestUploadClaimConcurrentAbortPreservesPendingStateError(t *testing.T) {
	db, token, session := createUploadClaimSession(t)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	observedDB, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	var lockingReads atomic.Int32
	if err := observedDB.Callback().Query().Before("gorm:query").Register("observe_upload_claim_locking_read", func(tx *gorm.DB) {
		if tx.Statement.Table == "upload_sessions" {
			if _, locking := tx.Statement.Clauses["FOR"]; locking {
				lockingReads.Add(1)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	start := make(chan struct{})
	enteredStorage := make(chan struct{}, 2)
	unblockStorage := make(chan struct{})
	driver := uploadClaimDeleteDriver{deleteObject: func(ctx context.Context, _, _ string) error {
		enteredStorage <- struct{}{}
		select {
		case <-unblockStorage:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	svc := newUploadClaimService(observedDB, driver)
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			results <- svc.MultipartAbort(ctx, &form.FileMultipartAbort{CompleteToken: token}, session.OwnerUID)
		}()
	}
	close(start)
	select {
	case <-enteredStorage:
	case <-ctx.Done():
		t.Fatal("no request claimed the upload session")
	}
	select {
	case err := <-results:
		var businessErr *businesserrors.BusinessError
		if !errors.As(err, &businessErr) || businessErr.GetCode() != businesserrors.InvalidParameter ||
			businessErr.GetMessage() != "upload session is not pending" {
			t.Fatalf("concurrent claim returned %v, want original pending state error", err)
		}
	case <-enteredStorage:
		t.Fatal("both requests claimed one upload session")
	case <-ctx.Done():
		t.Fatal("concurrent claim did not return while the first request was in storage")
	}
	close(unblockStorage)
	if err := <-results; err != nil {
		t.Fatalf("successful claim could not complete: %v", err)
	}
	if got := lockingReads.Load(); got != 1 {
		t.Fatalf("locking reads = %d, want only the unsuccessful claim to lock and verify its error", got)
	}
	if err := db.First(&session, session.ID).Error; err != nil {
		t.Fatal(err)
	}
	if session.Status != model.UploadSessionStatusExpired {
		t.Fatalf("session status = %d, want expired", session.Status)
	}
}

func TestUploadClaimWithOlderMySQLSnapshotUsesCurrentObjectKey(t *testing.T) {
	db, token, session := createUploadClaimSession(t)
	var deletedKey string
	driver := uploadClaimDeleteDriver{deleteObject: func(_ context.Context, _, objectKey string) error {
		deletedKey = objectKey
		return nil
	}}
	const currentKey = "uploads/Candidate.txt"
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var snapshot model.UploadSession
		if err := tx.First(&snapshot, session.ID).Error; err != nil {
			return err
		}
		// 模拟存储对象键在读快照建立后提交变化。MySQL 默认排序规则不区分这种大小写变化。
		if err := db.WithContext(ctx).Model(&model.UploadSession{}).Where("id = ?", session.ID).
			UpdateColumn("object_key", currentKey).Error; err != nil {
			return err
		}
		return newUploadClaimService(tx, driver).MultipartAbort(ctx, &form.FileMultipartAbort{CompleteToken: token}, session.OwnerUID)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	if deletedKey != currentKey {
		t.Fatalf("abort used object key %q, want current key %q", deletedKey, currentKey)
	}
}

// TestUploadClaimFindsSessionOutsideOuterSnapshot 验证上传会话晚于外层快照时仍按当前状态认领或报错。
func TestUploadClaimFindsSessionOutsideOuterSnapshot(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	for _, tc := range []struct {
		name    string
		status  uint8
		ttl     time.Duration
		message string
	}{
		{name: "pending", status: model.UploadSessionStatusPending, ttl: time.Minute},
		{name: "already_used", status: model.UploadSessionStatusCompleting, ttl: time.Minute, message: "upload session is not pending"},
		{name: "expired", status: model.UploadSessionStatusExpired, ttl: -time.Minute, message: "upload session expired; initialize upload again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			token := uniqueTestName("upload_claim_late")
			session := model.UploadSession{
				BaseModel:         model.BaseModel{UpdatedAt: utils.FormatDate{Time: time.Now().Add(-2 * time.Minute)}},
				CompleteTokenHash: fmt.Sprintf("%x", sha256.Sum256([]byte(token))),
				UploadType:        model.UploadSessionTypeMultipart,
				Status:            tc.status,
				StorageDriver:     model.StorageDriverAliyunOSS,
				ObjectKey:         "uploads/late.txt",
				OwnerUID:          9,
				ExpiresAt:         utils.FormatDate{Time: time.Now().Add(tc.ttl)},
			}
			t.Cleanup(func() { require.NoError(t, db.Delete(&session).Error) })
			var deleted []string
			driver := uploadClaimDeleteDriver{deleteObject: func(_ context.Context, _, objectKey string) error {
				deleted = append(deleted, objectKey)
				return nil
			}}
			require.NoError(t, db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				var snapshot model.UploadSession
				require.ErrorIs(t, tx.Where("complete_token_hash = ?", session.CompleteTokenHash).Take(&snapshot).Error, gorm.ErrRecordNotFound)
				require.NoError(t, db.WithContext(ctx).Create(&session).Error)
				err := newUploadClaimService(tx, driver).MultipartAbort(ctx, &form.FileMultipartAbort{CompleteToken: token}, session.OwnerUID)
				if tc.message == "" {
					require.NoError(t, err)
				} else {
					var businessErr *businesserrors.BusinessError
					require.ErrorAs(t, err, &businessErr)
					require.Equal(t, businesserrors.InvalidParameter, businessErr.GetCode())
					require.Equal(t, tc.message, businessErr.GetMessage())
				}
				return nil
			}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}))
			if tc.status == model.UploadSessionStatusCompleting {
				require.Empty(t, deleted)
			} else {
				require.Equal(t, []string{session.ObjectKey}, deleted)
			}
		})
	}
}

// TestUploadCleanupTakesTokenBeforePrimary 验证过期删除与旧快照下按令牌的当前读使用同一索引顺序。
func TestUploadCleanupTakesTokenBeforePrimary(t *testing.T) {
	db, expiredToken, expired := createUploadClaimSession(t)
	_, neighborToken, neighbor := createUploadClaimSession(t)
	require.NoError(t, db.Model(&expired).UpdateColumn("expires_at", time.Now().Add(-time.Minute)).Error)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	atStorage, releaseStorage := make(chan struct{}), make(chan struct{})
	driver := uploadClaimDeleteDriver{deleteObject: func(ctx context.Context, _, _ string) error {
		close(atStorage)
		select {
		case <-releaseStorage:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	cleaned := make(chan error, 1)
	go func() { cleaned <- newUploadClaimService(db, driver).CleanupExpiredUploadSessions(ctx) }()
	awaitFileQuery(t, atStorage)

	guard := db.WithContext(ctx).Begin()
	require.NoError(t, guard.Error)
	defer guard.Rollback()
	var id uint
	require.NoError(t, guard.Raw("SELECT id FROM upload_sessions WHERE id = ? FOR UPDATE", expired.ID).Row().Scan(&id))
	tokenLock := func() error {
		probe := db.WithContext(ctx).Begin()
		if probe.Error != nil {
			return probe.Error
		}
		defer probe.Rollback()
		var id uint
		return probe.Raw(`SELECT id FROM upload_sessions FORCE INDEX (uniq_complete_token_hash)
			WHERE complete_token_hash = ? FOR SHARE NOWAIT`, expired.CompleteTokenHash).Row().Scan(&id)
	}
	// 覆盖索引读不必等主键，直到清理尝试删除时才会等令牌索引。
	require.NoError(t, tokenLock())
	close(releaseStorage)
	require.Eventually(t, func() bool {
		var unavailable *mysqlDriver.MySQLError
		return errors.As(tokenLock(), &unavailable) && unavailable.Number == 3572
	}, 2*time.Second, 10*time.Millisecond, "cleanup waiting on PRIMARY must already own the token index")

	noStorageWait := uploadClaimDeleteDriver{deleteObject: func(context.Context, string, string) error {
		return nil
	}}
	adjacent := newUploadClaimService(db, noStorageWait)
	neighborCtx, cancelNeighbor := context.WithTimeout(ctx, time.Second)
	defer cancelNeighbor()
	require.NoError(t, adjacent.MultipartAbort(neighborCtx, &form.FileMultipartAbort{CompleteToken: neighborToken}, neighbor.OwnerUID))

	// 已拿到主键的当前认领不会回头等待清理占住的令牌索引。
	expiredParams := &form.FileMultipartAbort{CompleteToken: expiredToken}
	var expiredErr *businesserrors.BusinessError
	require.ErrorAs(t, newUploadClaimService(guard, noStorageWait).MultipartAbort(ctx, expiredParams, expired.OwnerUID), &expiredErr)
	require.Equal(t, businesserrors.InvalidParameter, expiredErr.GetCode())
	require.Equal(t, "upload session expired; initialize upload again", expiredErr.GetMessage())
	require.NoError(t, guard.Commit().Error)
	select {
	case err := <-cleaned:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.ErrorIs(t, db.First(&model.UploadSession{}, expired.ID).Error, gorm.ErrRecordNotFound)
	var missingErr *businesserrors.BusinessError
	require.ErrorAs(t, adjacent.MultipartAbort(ctx, expiredParams, expired.OwnerUID), &missingErr)
	require.Equal(t, businesserrors.InvalidParameter, missingErr.GetCode())
	require.Equal(t, "upload session not found", missingErr.GetMessage())
}
