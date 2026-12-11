package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/admin"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

type attachmentBindingEndpoint struct {
	path, token, ownerType, invalidMessage string
	uid, deptID, templateID                uint
}

func newAttachmentBindingEndpoint(t *testing.T, db *gorm.DB, module string) attachmentBindingEndpoint {
	t.Helper()
	fixture := orderFixture{t, db}
	dept := fixture.dept()
	if module == "article" {
		return attachmentBindingEndpoint{
			path: "/admin/v1/article/create", token: authorization, ownerType: "article_revision",
			invalidMessage: "附件重复、不可用或已过期", uid: global.SuperAdminId, deptID: dept,
		}
	}

	applicant, reviewer := orderUser(t, db, dept), orderUser(t, db, dept)
	// 通过实际服务准备权限，避免测试夹具占用其他接口测试的任岗 HTTP 额度。
	users := admin.NewAdminUserService()
	users.SetAdminUserId(global.SuperAdminId)
	_, err := users.BindPosition(&form.UserBindPosition{
		UserPositions: form.UserPositions{UserID: applicant.id}, DeptID: dept,
		PositionIDs: []uint{fixture.position("list", "submit")},
	})
	require.NoError(t, err)
	_, err = users.BindPosition(&form.UserBindPosition{
		UserPositions: form.UserPositions{UserID: reviewer.id}, DeptID: dept,
		PositionIDs: []uint{fixture.position("list", "approve")},
	})
	require.NoError(t, err)
	definition := model.WorkflowDefinition{
		DepartmentIDs: []uint{dept},
		Nodes:         []model.WorkflowNode{{Name: "附件审核", DeptMode: "applicant", AssigneeMode: "person", UserID: reviewer.id}},
	}
	template := model.Workflow{Code: uniqueCompactTestName("attach_flow"), Name: "附件审核", Enabled: true, Version: 1, Draft: definition}
	require.NoError(t, db.Create(&template).Error)
	version := model.WorkflowVersion{WorkflowID: template.ID, Number: 1, Name: template.Name, Definition: definition}
	require.NoError(t, db.Create(&version).Error)
	require.NoError(t, db.Model(&template).Update("published_version_id", version.ID).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Delete(&version).Error)
		require.NoError(t, db.Delete(&template).Error)
	})
	return attachmentBindingEndpoint{
		path: "/admin/v1/work-order/submit", token: applicant.bearer, ownerType: "work_order_submission",
		invalidMessage: "附件必须是申请人自己的有效私有文件", uid: applicant.id, deptID: dept, templateID: template.ID,
	}
}

func (endpoint attachmentBindingEndpoint) requestBody(t *testing.T, title string, uuids ...string) string {
	t.Helper()
	fields := map[string]any{"dept_id": endpoint.deptID, "title": title, "attachment_uuids": uuids}
	if endpoint.templateID != 0 {
		fields["template_id"] = endpoint.templateID
	} else {
		fields["content"] = "附件回归正文"
	}
	return mustJSONBody(t, fields)
}

func (endpoint attachmentBindingEndpoint) submit(body string) *httptest.ResponseRecorder {
	return performRequest(http.MethodPost, endpoint.path, &body, endpoint.token)
}

func (endpoint attachmentBindingEndpoint) cleanup(t *testing.T, db *gorm.DB, id uint) {
	t.Helper()
	if endpoint.templateID != 0 {
		orderFixture{t, db}.cleanupOrder(id)
		return
	}
	t.Cleanup(func() {
		require.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleEvent{}).Error)
		require.NoError(t, db.Where("article_id = ?", id).Delete(&model.ArticleRevision{}).Error)
		require.NoError(t, db.Unscoped().Delete(&model.Article{}, id).Error)
	})
}

func bindingAttachment(t *testing.T, db *gorm.DB, uid uint, fileUUID string, expiresAt time.Time) model.UploadFiles {
	t.Helper()
	file := model.UploadFiles{
		UID: uid, UUID: fileUUID, OriginName: fileUUID + ".txt",
		UploadStatus: model.UploadStatusUploaded, StorageStatus: model.StorageStatusStored,
		ExpiresAt: utils.FormatDate{Time: expiresAt},
	}
	require.NoError(t, db.Create(&file).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Where("file_id = ?", file.ID).Delete(&model.UploadFileReference{}).Error)
		require.NoError(t, db.Unscoped().Delete(&file).Error)
	})
	return file
}

func bindingAttachmentTestDB(t *testing.T, db *gorm.DB) *gorm.DB {
	t.Helper()
	pool, err := db.DB()
	require.NoError(t, err)
	isolated, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true})
	require.NoError(t, err)
	return isolated
}

// TestAttachmentBindingPreservesOrderAndStopsAtMissingUUID 验证实际入口保留附件顺序，并在找不到 UUID 时立即回滚。
func TestAttachmentBindingPreservesOrderAndStopsAtMissingUUID(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	for _, module := range []string{"work_order", "article"} {
		t.Run(module, func(t *testing.T) {
			endpoint := newAttachmentBindingEndpoint(t, db, module)
			group := fmt.Sprintf("%x", [16]byte(uuid.New()))[:30]
			first := bindingAttachment(t, db, endpoint.uid, group+"10", time.Time{})
			last := bindingAttachment(t, db, endpoint.uid, group+"60", time.Time{})

			title := uniqueCompactTestName("attach_order")
			result := decodeResult(t, endpoint.submit(endpoint.requestBody(t, title, last.UUID, first.UUID)))
			require.Zero(t, result.Code, result.Msg)
			endpoint.cleanup(t, db, uint(result.Data.(map[string]any)["id"].(float64)))
			var refs []model.UploadFileReference
			query := func() *gorm.DB {
				return db.Where("owner_type = ? AND file_id IN ?", endpoint.ownerType, []uint{first.ID, last.ID}).Order("id")
			}
			require.NoError(t, query().Find(&refs).Error)
			require.Len(t, refs, 2)
			require.Equal(t, []string{last.UUID, first.UUID}, []string{refs[0].UUID, refs[1].UUID})
			require.Equal(t, []uint{last.ID, first.ID}, []uint{refs[0].FileID, refs[1].FileID})

			// 请求把被占用的附件放在首位，按 UUID 排序后应先发现缺失项并结束事务。
			blocker := db.Begin()
			require.NoError(t, blocker.Error)
			defer blocker.Rollback()
			require.NoError(t, blocker.Exec("UPDATE upload_files FORCE INDEX (PRIMARY) SET id = id WHERE id = ?", last.ID).Error)
			missing := group + "30"
			failureTitle := uniqueCompactTestName("attach_invalid")
			failedBody := endpoint.requestBody(t, failureTitle, last.UUID, missing, first.UUID)
			failed := make(chan *httptest.ResponseRecorder, 1)
			go func() { failed <- endpoint.submit(failedBody) }()
			select {
			case rec := <-failed:
				result = decodeResult(t, rec)
				require.Equal(t, e.InvalidParameter, result.Code, result.Msg)
				require.Equal(t, endpoint.invalidMessage, result.Msg)
			case <-time.After(5 * time.Second):
				t.Fatal("缺失附件的请求不应等待后续 UUID 解锁")
			}
			var count int64
			if module == "work_order" {
				require.NoError(t, db.Model(&model.WorkOrder{}).Where("title = ?", failureTitle).Count(&count).Error)
			} else {
				require.NoError(t, db.Model(&model.ArticleRevision{}).Where("title = ?", failureTitle).Count(&count).Error)
			}
			require.Zero(t, count)
			var remaining []model.UploadFileReference
			require.NoError(t, query().Find(&remaining).Error)
			require.Equal(t, refs, remaining)
			if module == "article" {
				denied := bindingAttachment(t, db, endpoint.uid+1000, group+"20", time.Time{})
				mixed := endpoint.requestBody(t, failureTitle, denied.UUID, missing)
				result = decodeResult(t, endpoint.submit(mixed))
				require.Equal(t, e.InvalidParameter, result.Code, result.Msg)
				require.Equal(t, endpoint.invalidMessage, result.Msg)
				result = decodeResult(t, endpoint.submit(endpoint.requestBody(t, failureTitle, denied.UUID)))
				require.Equal(t, e.FileAccessDenied, result.Code, result.Msg)
			}

			// 同一个有效批次等待被锁附件时，UUID 覆盖读和已持有的主键锁不能阻塞相邻 UUID 上传。
			waiting := make(chan struct{})
			var primaryChecks atomic.Int32
			const hook = "test:observe_waiting_attachment_batch"
			require.NoError(t, db.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
				locking, ok := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
				if ok && locking.Strength == "UPDATE" && tx.Statement.Table == "upload_files" && primaryChecks.Add(1) == 2 {
					close(waiting)
				}
			}))
			pending := make(chan *httptest.ResponseRecorder, 1)
			finished := make(chan struct{})
			validBody := endpoint.requestBody(t, uniqueCompactTestName("attach_waiting"), last.UUID, first.UUID)
			go func() {
				defer close(finished)
				pending <- endpoint.submit(validBody)
			}()
			defer func() {
				_ = blocker.Rollback().Error
				<-finished
				require.NoError(t, db.Callback().Query().Remove(hook))
			}()
			awaitFileQuery(t, waiting)
			select {
			case rec := <-pending:
				t.Fatalf("附件绑定应等待同批文件释放主键锁：%s", rec.Body.String())
			case <-time.After(100 * time.Millisecond):
			}

			uploadDB := bindingAttachmentTestDB(t, db)
			otherUUID := group + "40"
			require.NoError(t, uploadDB.Callback().Create().Before("gorm:create").Register("test:adjacent_attachment_uuid", func(tx *gorm.DB) {
				if tx.Statement.Table == "upload_files" {
					tx.Statement.SetColumn("UUID", otherUUID)
				}
			}))
			base := t.TempDir()
			cfg := filestorage.DefaultConfig()
			driver := filestorage.NewLocalDriver(cfg.Local, filepath.Join(base, "public"), filepath.Join(base, "private"))
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			uploader := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{
				DB: uploadDB.WithContext(ctx),
				ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
					return driver, cfg, model.StorageDriverLocal, nil
				},
			})
			filename := otherUUID + ".txt"
			other, err := uploader.UploadPrivateAttachment(ctx, endpoint.uid+1000, module, sameContentFileHeader(t, filename, otherUUID))
			require.NoError(t, err)
			require.Equal(t, otherUUID, other.UUID)
			t.Cleanup(func() {
				require.NoError(t, db.Unscoped().Delete(other).Error)
				require.NoError(t, db.Delete(&model.UploadFileObject{}, other.FileObjectID).Error)
			})
			require.NoError(t, blocker.Rollback().Error)
			select {
			case rec := <-pending:
				result = decodeResult(t, rec)
				require.Zero(t, result.Code, result.Msg)
				endpoint.cleanup(t, db, uint(result.Data.(map[string]any)["id"].(float64)))
			case <-time.After(5 * time.Second):
				t.Fatal("主键锁释放后附件绑定未返回")
			}
		})
	}
}

// TestAttachmentBindingUsesStoredUUIDCase 验证接口按文件实际 UUID 和 ID 保存，大小写混用仍按同一文件判重。
func TestAttachmentBindingUsesStoredUUIDCase(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	for _, module := range []string{"work_order", "article"} {
		t.Run(module, func(t *testing.T) {
			endpoint := newAttachmentBindingEndpoint(t, db, module)
			group := "a" + fmt.Sprintf("%x", [16]byte(uuid.New()))[:29]
			lower := bindingAttachment(t, db, endpoint.uid, group+"10", time.Time{})
			upper := bindingAttachment(t, db, endpoint.uid, strings.ToUpper(group+"60"), time.Time{})
			query := func() *gorm.DB {
				return db.Where("owner_type = ? AND uuid IN ?", endpoint.ownerType, []string{lower.UUID, upper.UUID}).Order("id")
			}
			var refs []model.UploadFileReference
			t.Cleanup(func() { require.NoError(t, query().Delete(&model.UploadFileReference{}).Error) })

			duplicate := endpoint.requestBody(t, uniqueCompactTestName("attach_case_dup"), lower.UUID, strings.ToUpper(lower.UUID))
			result := decodeResult(t, endpoint.submit(duplicate))
			require.Equal(t, e.InvalidParameter, result.Code, result.Msg)
			require.Equal(t, endpoint.invalidMessage, result.Msg)
			require.NoError(t, query().Find(&refs).Error)
			require.Empty(t, refs)

			// 逆序提交两个大小写与库内不同的 UUID，实际引用仍按请求顺序写入。
			body := endpoint.requestBody(t, uniqueCompactTestName("attach_case"), strings.ToLower(upper.UUID), strings.ToUpper(lower.UUID))
			result = decodeResult(t, endpoint.submit(body))
			require.Zero(t, result.Code, result.Msg)
			endpoint.cleanup(t, db, uint(result.Data.(map[string]any)["id"].(float64)))
			require.NoError(t, query().Find(&refs).Error)
			require.Len(t, refs, 2)
			require.Equal(t, []uint{upper.ID, lower.ID}, []uint{refs[0].FileID, refs[1].FileID})
			require.Equal(t, []string{upper.UUID, lower.UUID}, []string{refs[0].UUID, refs[1].UUID})
		})
	}
}

// TestAttachmentBindingAndExpiredPurgeUseSameIndex 验证实际附件入口与过期清理对同一 UUID 只排队一次。
func TestAttachmentBindingAndExpiredPurgeUseSameIndex(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	for _, module := range []string{"work_order", "article"} {
		t.Run(module, func(t *testing.T) {
			endpoint := newAttachmentBindingEndpoint(t, db, module)
			group := fmt.Sprintf("%x", [16]byte(uuid.New()))[:30]
			expired := bindingAttachment(t, db, endpoint.uid, group+"10", time.Now().Add(-time.Hour))
			valid := bindingAttachment(t, db, endpoint.uid, group+"60", time.Time{})

			deleteDB := bindingAttachmentTestDB(t, db)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			atDelete := make(chan struct{})
			releaseDelete := make(chan struct{})
			resume := sync.OnceFunc(func() { close(releaseDelete) })
			defer resume()
			require.NoError(t, deleteDB.Callback().Delete().Before("gorm:delete").Register("test:pause_attachment_purge", func(tx *gorm.DB) {
				if tx.Statement.Table != "upload_files" {
					return
				}
				close(atDelete)
				select {
				case <-releaseDelete:
				case <-ctx.Done():
					_ = tx.AddError(ctx.Err())
				}
			}))
			atBinding := make(chan struct{})
			bindingReached := sync.OnceFunc(func() { close(atBinding) })
			const hook = "test:observe_attachment_binding"
			require.NoError(t, db.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
				if _, locking := tx.Statement.Clauses["FOR"]; tx.Statement.Table == "upload_files" && locking {
					bindingReached()
				}
			}))
			defer func() { require.NoError(t, db.Callback().Query().Remove(hook)) }()

			deleteDone := make(chan error, 1)
			go func() {
				files := service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{DB: deleteDB.WithContext(ctx)})
				deleteDone <- files.Destroy(expired.ID)
			}()
			awaitFileQuery(t, atDelete)
			bindDone := make(chan *httptest.ResponseRecorder, 1)
			body := endpoint.requestBody(t, uniqueCompactTestName("attach_expired"), valid.UUID, expired.UUID)
			go func() { bindDone <- endpoint.submit(body) }()
			awaitFileQuery(t, atBinding)
			select {
			case rec := <-bindDone:
				t.Fatalf("没有等过期清理释放同一个 UUID: %s", rec.Body.String())
			case <-time.After(100 * time.Millisecond):
			}
			resume()
			awaitFileMutation(t, deleteDone)
			select {
			case rec := <-bindDone:
				result := decodeResult(t, rec)
				require.Equal(t, e.InvalidParameter, result.Code, result.Msg)
				require.Equal(t, endpoint.invalidMessage, result.Msg)
			case <-ctx.Done():
				t.Fatal("过期清理完成后附件绑定未返回")
			}
			require.ErrorIs(t, db.Unscoped().First(&model.UploadFiles{}, expired.ID).Error, gorm.ErrRecordNotFound)
		})
	}
}
