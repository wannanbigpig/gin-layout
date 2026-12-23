package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	pkgErrors "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	dateutils "github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// uploadFileObjectInput 描述需要建档的物理文件，包括存储定位、归属和完整性信息。
type uploadFileObjectInput struct {
	StorageDriver string // 存储驱动标识，内置 local=本地文件，aliyun_oss=阿里云对象存储
	StorageBase   string // 保存对象时使用的基址，本地驱动为目录，对象存储为桶名
	Bucket        string // 对象存储的桶名
	StoragePath   string // 文件在存储驱动下的相对路径
	ObjectKey     string // 物理对象在存储桶中的键
	OwnerUID      uint   // 私有对象按所属用户 ID 隔离复用；公开对象归入共享范围 0
	IsPublic      uint8  // 文件可见性，0=私有，1=公开
	Size          uint   // 文件的字节数
	Hash          string // 文件内容的 SHA-256 摘要
	MimeType      string // 文件声明的 MIME 类型
	ETag          string // 对象存储返回的实体标签
	Status        uint8  // 物理对象状态，3=已存储，4=物理删除失败
}

// uploadSessionExpiredError 保存过期上传会话及失败原因，供事务外完成清理。
type uploadSessionExpiredError struct {
	session *model.UploadSession     // 已过期、需要在事务外清理的上传会话
	cause   *pkgErrors.BusinessError // 上传会话过期时返回的业务错误
}

// newUploadSessionExpiredError 构造附带过期会话的业务错误，使事务外可以继续清理。
func newUploadSessionExpiredError(session *model.UploadSession) *uploadSessionExpiredError {
	return &uploadSessionExpiredError{
		session: session,
		cause:   pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "upload session expired; initialize upload again"),
	}
}

// Error 返回上传会话过期的底层错误文案。
func (e *uploadSessionExpiredError) Error() string {
	return e.cause.Error()
}

// Unwrap 提供上传会话过期的底层错误，以便调用方继续匹配业务错误。
func (e *uploadSessionExpiredError) Unwrap() error {
	return e.cause
}

// findReusableFileObject 按完整去重键读取并保护当前已存储对象。
func findReusableFileObject(tx *gorm.DB, storageDriver, bucket, hash string, ownerUID uint, isPublic uint8) (*model.UploadFileObject, error) {
	bucket = normalizeFileObjectBucket(storageDriver, bucket)
	ownerUID = normalizeFileObjectOwnerUID(ownerUID, isPublic)
	var object model.UploadFileObject
	query := tx.Clauses(clauseLockForUpdate())
	if tx.Dialector.Name() == "mysql" {
		query = query.Table("`upload_file_objects` FORCE INDEX (`uniq_driver_bucket_hash_owner_scope`)")
	}
	query = query.Where("storage_driver = ? AND bucket = ? AND hash = ? AND owner_uid = ? AND is_public = ? AND status = ?",
		storageDriver, bucket, hash, ownerUID, isPublic, model.StorageStatusStored)
	if err := query.Take(&object).Error; err != nil {
		return nil, err
	}
	return &object, nil
}

// findFileObjectByID 按 ID 读取物理文件对象，零值视为不存在。
func findFileObjectByID(tx *gorm.DB, id uint) (*model.UploadFileObject, error) {
	if id == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var object model.UploadFileObject
	if err := tx.First(&object, id).Error; err != nil {
		return nil, err
	}
	return &object, nil
}

// lockFileObjectByID 按对象主键读取当前行，保护上传登记与物理删除之间的引用约束。
func lockFileObjectByID(tx *gorm.DB, id uint) (*model.UploadFileObject, error) {
	return findFileObjectByID(tx.Clauses(clauseLockForUpdate()), id)
}

// lockFileObjectForDeletion 与上传去重按相同顺序取得对象的唯一索引和主键锁。
func lockFileObjectForDeletion(tx *gorm.DB, file *model.UploadFiles) (*model.UploadFileObject, error) {
	if tx.Dialector.Name() != "mysql" {
		return lockFileObjectByID(tx, file.FileObjectID)
	}
	object, err := findFileObjectByID(tx, file.FileObjectID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// 外层旧快照可能看不到对象，但能看到本事务刚登记的逻辑文件。
		object = &model.UploadFileObject{
			StorageDriver: file.StorageDriver,
			Bucket:        file.Bucket,
			Hash:          file.Hash,
			OwnerUID:      normalizeFileObjectOwnerUID(file.UID, file.IsPublic),
			IsPublic:      file.IsPublic,
		}
	} else if err != nil {
		return nil, err
	}
	var current model.UploadFileObject
	err = tx.Table("`upload_file_objects` FORCE INDEX (`uniq_driver_bucket_hash_owner_scope`)").
		Clauses(clauseLockForUpdate()).
		Where("storage_driver = ? AND bucket = ? AND hash = ? AND owner_uid = ? AND is_public = ? AND id = ?",
			object.StorageDriver, object.Bucket, object.Hash, object.OwnerUID, object.IsPublic, file.FileObjectID).
		Take(&current).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// 若历史关联没有匹配的去重键，按原对象 ID 核对，不能删除同键重建的新对象。
		return lockFileObjectByID(tx, file.FileObjectID)
	}
	if err != nil {
		return nil, err
	}
	return &current, nil
}

// createFileObject 将规范化后的物理对象元数据写入数据库。
func createFileObject(tx *gorm.DB, input uploadFileObjectInput) (*model.UploadFileObject, error) {
	status := input.Status
	if status == 0 {
		status = model.StorageStatusStored
	}
	bucket := normalizeFileObjectBucket(input.StorageDriver, input.Bucket)
	ownerUID := normalizeFileObjectOwnerUID(input.OwnerUID, input.IsPublic)
	object := &model.UploadFileObject{
		StorageDriver: input.StorageDriver,
		StorageBase:   input.StorageBase,
		Bucket:        bucket,
		StoragePath:   firstNonEmpty(input.StoragePath, input.ObjectKey),
		ObjectKey:     firstNonEmpty(input.ObjectKey, input.StoragePath),
		OwnerUID:      ownerUID,
		IsPublic:      input.IsPublic,
		Size:          input.Size,
		Hash:          input.Hash,
		MimeType:      input.MimeType,
		ETag:          input.ETag,
		Status:        status,
	}
	if err := tx.Create(object).Error; err != nil {
		return nil, err
	}
	return object, nil
}

// ensureFileObject 在可见性和所有者范围内查找或创建物理对象，并返回是否复用。
func ensureFileObject(tx *gorm.DB, input uploadFileObjectInput) (*model.UploadFileObject, bool, error) {
	createDB := tx
	if input.Hash != "" {
		// 由唯一键裁定并发创建。MySQL 冲突时直接取得排他锁，既不用锁住空查询，也不用把重复键共享锁升级为排他锁。
		createDB = tx.Clauses(clause.OnConflict{DoNothing: true})
	}
	object, err := createFileObject(createDB, input)
	if err != nil || input.Hash == "" || object.ID != 0 {
		return object, false, err
	}
	// 无修改的冲突分支不会回填自增主键。即使连接报告命中行数，也要读取已有记录以判断能否复用。
	existing, err := findReusableFileObject(tx, input.StorageDriver, input.Bucket, input.Hash, input.OwnerUID, input.IsPublic)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, gorm.ErrDuplicatedKey
	}
	return existing, err == nil, err
}

// ensureUploadRegistrationObject 在独立的 MySQL 上传事务中优先复用已存在的对象，避免重复键写入持有索引间隙锁。
func ensureUploadRegistrationObject(tx *gorm.DB, input uploadFileObjectInput) (*model.UploadFileObject, bool, error) {
	// runUploadTransaction 自己开启的 MySQL 事务使用 READ COMMITTED，空查后仍由唯一键裁定并发创建。
	// 外层事务可能是 REPEATABLE READ，沿用原路径，避免先锁空查范围再插入对象。
	if uploadRegistrationReadsCurrent(tx) && input.Hash != "" {
		object, err := findReusableFileObject(tx, input.StorageDriver, input.Bucket, input.Hash, input.OwnerUID, input.IsPublic)
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return object, err == nil, err
		}
		object, reused, err := ensureFileObject(tx, input)
		if err == nil && reused {
			// 空查后有其他事务抢先创建。先回滚释放重复键间隙锁，再按已有对象的路径获取记录锁。
			return nil, false, errUploadObjectCreatedConcurrently
		}
		return object, reused, err
	}
	return ensureFileObject(tx, input)
}

// uploadSessionInput 描述上传会话绑定的目标文件、期望元数据及有效期。
type uploadSessionInput struct {
	UploadType    uint8     // 会话类型，2=普通直传，3=分片上传，4=复用已有对象
	StorageDriver string    // 存储驱动标识，内置 local=本地文件，aliyun_oss=阿里云对象存储
	StorageBase   string    // 保存对象时使用的基址，本地驱动为目录，对象存储为桶名
	Bucket        string    // 对象存储的桶名
	StoragePath   string    // 文件在存储驱动下的相对路径
	ObjectKey     string    // 物理对象在存储桶中的键
	UploadID      string    // 存储供应商返回的分片上传标识
	FileObjectID  uint      // 复用或关联的物理文件对象 ID
	OwnerUID      uint      // 发起上传的管理员 ID，完成时须与当前用户一致
	FolderID      uint      // 文件所在逻辑目录 ID，0=根目录
	OriginName    string    // 客户端上传的原始文件名
	Size          uint      // 文件的字节数
	Hash          string    // 文件内容的 SHA-256 摘要
	MimeType      string    // 文件声明的 MIME 类型
	ETag          string    // 对象存储返回的实体标签
	IsPublic      uint8     // 文件可见性，0=私有，1=公开
	UploadScene   string    // 发起上传的业务场景标识
	ExpiresAt     time.Time // 完成上传会话的最后时刻
}

// createUploadSession 为上传创建完成令牌并持久化会话，数据库中仅保存令牌哈希。
func createUploadSession(tx *gorm.DB, input uploadSessionInput) (string, *model.UploadSession, error) {
	if tx == nil {
		return "", nil, gorm.ErrInvalidDB
	}
	completeToken, tokenHash, err := newUploadCompleteToken()
	if err != nil {
		return "", nil, err
	}
	status := model.UploadSessionStatusPending
	expiresAt := input.ExpiresAt
	if expiresAt.IsZero() {
		expiresAt = time.Now().Add(defaultUploadSessionTTL)
	}
	session := &model.UploadSession{
		CompleteTokenHash: tokenHash,
		UploadType:        input.UploadType,
		Status:            status,
		StorageDriver:     input.StorageDriver,
		StorageBase:       input.StorageBase,
		Bucket:            normalizeFileObjectBucket(input.StorageDriver, input.Bucket),
		StoragePath:       firstNonEmpty(input.StoragePath, input.ObjectKey),
		ObjectKey:         firstNonEmpty(input.ObjectKey, input.StoragePath),
		UploadID:          input.UploadID,
		FileObjectID:      input.FileObjectID,
		OwnerUID:          input.OwnerUID,
		FolderID:          input.FolderID,
		OriginName:        input.OriginName,
		Size:              input.Size,
		Hash:              input.Hash,
		MimeType:          input.MimeType,
		ETag:              input.ETag,
		IsPublic:          input.IsPublic,
		UploadScene:       input.UploadScene,
		ExpiresAt:         dateutils.FormatDate{Time: expiresAt},
	}
	if err := tx.Create(session).Error; err != nil {
		return "", nil, err
	}
	return completeToken, session, nil
}

// findPendingUploadSession 当前读复核令牌及会话状态，已知候选主键时直接保护该行。
func findPendingUploadSession(tx *gorm.DB, completeToken string, uploadType uint8, ownerUID, candidateID uint) (*model.UploadSession, error) {
	if tx == nil {
		return nil, gorm.ErrInvalidDB
	}
	tokenHash := uploadCompleteTokenHash(completeToken)
	if tokenHash == "" {
		return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "complete_token is required")
	}
	query := tx.Clauses(clauseLockForUpdate()).
		Where("complete_token_hash = ? AND owner_uid = ? AND upload_type = ?", tokenHash, ownerUID, uploadType)
	if candidateID != 0 {
		query = query.Where("id = ?", candidateID)
		if tx.Dialector.Name() == "mysql" {
			query = query.Table("`upload_sessions` FORCE INDEX (`PRIMARY`)")
		}
	}
	var session model.UploadSession
	if err := query.First(&session).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "upload session not found")
		}
		return nil, err
	}
	if (session.Status == model.UploadSessionStatusPending || session.Status == model.UploadSessionStatusCompleting || session.Status == model.UploadSessionStatusExpired) &&
		!session.ExpiresAt.IsZero() && time.Now().After(session.ExpiresAt.Time) {
		return nil, newUploadSessionExpiredError(&session)
	}
	if session.Status != model.UploadSessionStatusPending {
		return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "upload session is not pending")
	}
	// 旧版先按客户端 hash 复用的 pending session 无法证明上传者持有内容，必须重新初始化。
	if session.FileObjectID > 0 {
		return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "upload session must be initialized again")
	}
	return &session, nil
}

// claimPendingUploadSession 先尝试按候选主键原子认领，条件不成立时复核当前会话并返回实际错误。
// validate 只读取会话元数据，候选已变化时会用当前记录重新校验。
func claimPendingUploadSession(tx *gorm.DB, token string, uploadType uint8, uid uint, validate func(*model.UploadSession) error) (*model.UploadSession, error) {
	if tx == nil {
		return nil, gorm.ErrInvalidDB
	}
	tokenHash := uploadCompleteTokenHash(token)
	if tokenHash == "" {
		return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "complete_token is required")
	}
	var candidate model.UploadSession
	err := tx.Where("complete_token_hash = ? AND owner_uid = ? AND upload_type = ?", tokenHash, uid, uploadType).First(&candidate).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err == nil && candidate.Status == model.UploadSessionStatusPending && candidate.FileObjectID == 0 &&
		(candidate.ExpiresAt.IsZero() || time.Now().Before(candidate.ExpiresAt.Time)) && validate(&candidate) == nil {
		claimed, err := tryClaimUploadSession(tx, &candidate)
		if err != nil {
			return nil, err
		}
		if claimed {
			return &candidate, nil
		}
	}

	// 旧快照可能看不到刚提交的令牌，此时仍需按令牌当前读。
	session, err := findPendingUploadSession(tx, token, uploadType, uid, candidate.ID)
	if err != nil {
		return nil, err
	}
	if err := validate(session); err != nil {
		return nil, err
	}
	if err := claimUploadSessionCompleting(tx, session); err != nil {
		return nil, err
	}
	return session, nil
}

// tryClaimUploadSession 仅在用于校验和存储操作的会话字段未变化时写入认领状态。
func tryClaimUploadSession(tx *gorm.DB, session *model.UploadSession) (bool, error) {
	now := time.Now()
	query := tx.Model(&model.UploadSession{})
	if tx.Dialector.Name() == "mysql" {
		query = query.Table("`upload_sessions` FORCE INDEX (`PRIMARY`)")
	}
	query = query.Where("id = ? AND complete_token_hash = ? AND owner_uid = ? AND upload_type = ?", session.ID, session.CompleteTokenHash, session.OwnerUID, session.UploadType).
		Where("status = ? AND file_object_id = 0 AND folder_id = ? AND size = ? AND is_public = ?", model.UploadSessionStatusPending, session.FolderID, session.Size, session.IsPublic).
		Where("HEX(storage_driver) = HEX(?) AND HEX(origin_name) = HEX(?) AND HEX(hash) = HEX(?) AND HEX(mime_type) = HEX(?)", session.StorageDriver, session.OriginName, session.Hash, session.MimeType).
		Where("HEX(bucket) = HEX(?) AND HEX(object_key) = HEX(?) AND HEX(upload_id) = HEX(?)", session.Bucket, session.ObjectKey, session.UploadID)
	if session.ExpiresAt.IsZero() {
		query = query.Where("expires_at IS NULL")
	} else {
		query = query.Where("expires_at = ? AND expires_at > ?", session.ExpiresAt.Time, now)
	}
	result := query.Updates(map[string]any{"status": model.UploadSessionStatusCompleting, "updated_at": now})
	if result.Error != nil || result.RowsAffected == 0 {
		return false, result.Error
	}
	// 等待条件更新取得行锁时，会话可能过期。返回错误，由调用方回滚此次认领。
	if !session.ExpiresAt.IsZero() && !time.Now().Before(session.ExpiresAt.Time) {
		return false, newUploadSessionExpiredError(session)
	}
	session.Status = model.UploadSessionStatusCompleting
	return true, nil
}

// findCompletingUploadSession 保护已认领的会话，检查它是否仍可收尾。
func findCompletingUploadSession(tx *gorm.DB, sessionID uint, uid uint, uploadType uint8) (*model.UploadSession, error) {
	if tx == nil {
		return nil, gorm.ErrInvalidDB
	}
	if tx.Dialector.Name() == "mysql" {
		// 会话 ID 由已成功的认领取得。独立的登记事务先取得写锁，再读该行的已提交版本。
		if err := tx.Exec(`UPDATE upload_sessions SET id = id
			WHERE id = ? AND owner_uid = ? AND upload_type = ?`, sessionID, uid, uploadType).Error; err != nil {
			return nil, err
		}
	}
	// 若调用方已有事务，认领在同一事务里写过会话，普通读仍可见本事务的更新。
	var session model.UploadSession
	if err := tx.Where("id = ? AND owner_uid = ? AND upload_type = ?", sessionID, uid, uploadType).
		First(&session).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "upload session not found")
		}
		return nil, err
	}
	if !session.ExpiresAt.IsZero() && !time.Now().Before(session.ExpiresAt.Time) {
		return nil, newUploadSessionExpiredError(&session)
	}
	if session.Status != model.UploadSessionStatusCompleting {
		return nil, pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "complete_token is already used")
	}
	return &session, nil
}

// markUploadSessionCompleted 将有效的待完成或处理中会话置为完成，并关联最终文件和物理对象。
func markUploadSessionCompleted(tx *gorm.DB, session *model.UploadSession, fileID uint, objectID uint) error {
	if tx == nil || session == nil {
		return nil
	}
	now := time.Now()
	res := tx.Model(&model.UploadSession{}).
		Where("id = ? AND status IN ? AND (expires_at IS NULL OR expires_at > ?)", session.ID,
			[]any{model.UploadSessionStatusPending, model.UploadSessionStatusCompleting}, now).
		Updates(map[string]any{
			"status":         model.UploadSessionStatusCompleted,
			"file_id":        fileID,
			"file_object_id": objectID,
			"completed_at":   now,
			"updated_at":     now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		if !session.ExpiresAt.IsZero() && !now.Before(session.ExpiresAt.Time) {
			return newUploadSessionExpiredError(session)
		}
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "complete_token is already used")
	}
	return nil
}

// claimUploadSessionCompleting 将符合条件的上传会话置为完成处理中，避免重复认领。
func claimUploadSessionCompleting(tx *gorm.DB, session *model.UploadSession) error {
	if tx == nil || session == nil {
		return nil
	}
	now := time.Now()
	res := tx.Model(&model.UploadSession{}).
		Where("id = ? AND status = ? AND (expires_at IS NULL OR expires_at > ?)", session.ID, model.UploadSessionStatusPending, now).
		Updates(map[string]any{
			"status":     model.UploadSessionStatusCompleting,
			"updated_at": now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		if !session.ExpiresAt.IsZero() && !now.Before(session.ExpiresAt.Time) {
			return newUploadSessionExpiredError(session)
		}
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "complete_token is already used")
	}
	session.Status = model.UploadSessionStatusCompleting
	return nil
}

// restoreUploadSessionPending 将完成流程可重试的上传会话从处理中恢复到待完成状态。
func restoreUploadSessionPending(ctx context.Context, db *gorm.DB, sessionID uint) {
	if db == nil || sessionID == 0 {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := db.WithContext(ctx).Model(&model.UploadSession{}).
		Where("id = ? AND status = ?", sessionID, model.UploadSessionStatusCompleting).
		Updates(map[string]any{
			"status":     model.UploadSessionStatusPending,
			"updated_at": time.Now(),
		}).Error; err != nil {
		log.Logger.Warn("恢复上传会话为 pending 状态失败", zap.Uint("session_id", sessionID), zap.Error(err))
	}
}

// expireUploadSession 尝试将仍待完成或正在完成的上传会话标记为过期。
func expireUploadSession(ctx context.Context, db *gorm.DB, sessionID uint) {
	if db == nil || sessionID == 0 {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := db.WithContext(ctx).Model(&model.UploadSession{}).
		Where("id = ? AND status IN ?", sessionID, []any{model.UploadSessionStatusPending, model.UploadSessionStatusCompleting}).
		Updates(map[string]any{
			"status":     model.UploadSessionStatusExpired,
			"updated_at": time.Now(),
		}).Error; err != nil {
		log.Logger.Warn("更新上传会话为 expired 状态失败", zap.Uint("session_id", sessionID), zap.Error(err))
	}
}

// validateDirectCompleteSession 核对直传完成请求声明的文件元数据与服务端会话。
func validateDirectCompleteSession(session *model.UploadSession, params *form.FileUploadComplete, uid uint) error {
	if session == nil || params == nil {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "complete_token is invalid")
	}
	if session.OwnerUID != uid {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "complete_token owner mismatch")
	}
	if err := validateSessionCommonFields(session, params.FolderID, params.OriginName, params.Size, params.Hash, params.MimeType, params.IsPublic); err != nil {
		return err
	}
	if driver := firstNonEmpty(params.StorageDriver, params.Driver); strings.TrimSpace(driver) != "" && driver != session.StorageDriver {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "storage driver does not match upload session")
	}
	if strings.TrimSpace(params.Bucket) != "" && normalizeFileObjectBucket(session.StorageDriver, params.Bucket) != session.Bucket {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "bucket does not match upload session")
	}
	if strings.TrimSpace(params.ObjectKey) != "" && strings.TrimSpace(params.ObjectKey) != session.ObjectKey {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "object_key does not match upload session")
	}
	if params.FileObjectID > 0 && params.FileObjectID != session.FileObjectID {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "file_object_id does not match upload session")
	}
	return nil
}

// validateMultipartCompleteSession 核对分片完成请求的上传标识及文件元数据是否匹配会话。
func validateMultipartCompleteSession(session *model.UploadSession, params *form.FileMultipartComplete, uid uint) error {
	if session == nil || params == nil {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "complete_token is invalid")
	}
	if session.OwnerUID != uid {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "complete_token owner mismatch")
	}
	if err := validateSessionCommonFields(session, params.FolderID, params.OriginName, params.Size, params.Hash, params.MimeType, params.IsPublic); err != nil {
		return err
	}
	if strings.TrimSpace(params.Driver) != "" && strings.TrimSpace(params.Driver) != session.StorageDriver {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "storage driver does not match upload session")
	}
	if strings.TrimSpace(params.Bucket) != "" && normalizeFileObjectBucket(session.StorageDriver, params.Bucket) != session.Bucket {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "bucket does not match upload session")
	}
	if strings.TrimSpace(params.ObjectKey) != "" && strings.TrimSpace(params.ObjectKey) != session.ObjectKey {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "object_key does not match upload session")
	}
	if strings.TrimSpace(session.UploadID) != "" && strings.TrimSpace(params.UploadID) != "" && strings.TrimSpace(params.UploadID) != session.UploadID {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "upload_id does not match upload session")
	}
	if params.FileObjectID > 0 && params.FileObjectID != session.FileObjectID {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "file_object_id does not match upload session")
	}
	return nil
}

// validateSessionCommonFields 将请求提供的目录、文件元数据及可见性与会话中保存的值核对。
func validateSessionCommonFields(session *model.UploadSession, folderID uint, originName string, size uint, hash string, mimeType string, isPublic uint8) error {
	if folderID > 0 && folderID != session.FolderID {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "folder_id does not match upload session")
	}
	if value := strings.TrimSpace(originName); value != "" && value != session.OriginName {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "origin_name does not match upload session")
	}
	if size > 0 && size != session.Size {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "size does not match upload session")
	}
	if value := strings.TrimSpace(hash); value != "" && value != session.Hash {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "hash does not match upload session")
	}
	if value := strings.TrimSpace(mimeType); value != "" && value != session.MimeType {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "mime_type does not match upload session")
	}
	if isPublic != session.IsPublic {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "is_public does not match upload session")
	}
	return nil
}

// requireUploadSessionObject 检查上传会话是否具备后续操作所需的存储驱动和对象键。
func requireUploadSessionObject(session *model.UploadSession) error {
	if session == nil {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "complete_token is invalid")
	}
	if strings.TrimSpace(session.StorageDriver) == "" {
		return fmt.Errorf("storage driver is required")
	}
	if strings.TrimSpace(session.ObjectKey) == "" {
		return fmt.Errorf("object_key is required")
	}
	return nil
}

// validateFileObjectMatchesSession 比对物理对象记录与上传会话的存储位置、哈希、大小、MIME 类型、可见性及归属。
func validateFileObjectMatchesSession(object *model.UploadFileObject, session *model.UploadSession) error {
	if object == nil || session == nil {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "file object does not match upload session")
	}
	if object.StorageDriver != session.StorageDriver {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "file object storage driver mismatch")
	}
	if normalizeFileObjectBucket(object.StorageDriver, object.Bucket) != session.Bucket {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "file object bucket mismatch")
	}
	if strings.TrimSpace(object.ObjectKey) != session.ObjectKey {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "file object key mismatch")
	}
	if object.Hash != session.Hash || object.Size != session.Size || object.MimeType != session.MimeType {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "file object metadata mismatch")
	}
	if object.IsPublic != session.IsPublic {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "file object visibility mismatch")
	}
	if normalizeFileObjectOwnerUID(object.OwnerUID, object.IsPublic) != normalizeFileObjectOwnerUID(session.OwnerUID, session.IsPublic) {
		return pkgErrors.NewBusinessError(pkgErrors.InvalidParameter, "file object owner mismatch")
	}
	return nil
}

// defaultUploadSessionTTL 是未显式指定过期时间时上传会话的有效期。
const defaultUploadSessionTTL = 15 * time.Minute

// newUploadCompleteToken 生成随机上传完成令牌，同时返回可持久化的 SHA-256 摘要。
func newUploadCompleteToken() (string, string, error) {
	randomBytes := make([]byte, 32)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(randomBytes)
	return token, uploadCompleteTokenHash(token), nil
}

// uploadCompleteTokenHash 计算完成令牌的 SHA-256 摘要供会话查询使用。
func uploadCompleteTokenHash(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// clauseLockForUpdate 返回 GORM 行级排他锁子句，用于上传事务的读后更新。
func clauseLockForUpdate() clause.Locking {
	return clause.Locking{Strength: "UPDATE"}
}

// normalizeFileObjectBucket 规范化物理对象的存储桶，本地驱动使用空桶名。
func normalizeFileObjectBucket(storageDriver, bucket string) string {
	if storageDriver == model.StorageDriverLocal {
		return ""
	}
	return bucket
}

// localExportBase 兼容旧导出错记默认目录的情况。只在原文件缺失时核验同一可见性目录下的对象，不改写历史记录。
func localExportBase(db *gorm.DB, file *model.UploadFiles, base, bucket, key string) (string, error) {
	if file.UploadSource != model.UploadSourceSystem || file.UploadScene != ExportUploadScene ||
		bucket != bucketForDriver(model.StorageDriverLocal, filestorage.Config{}, file.IsPublic) {
		return base, nil
	}
	recorded, err := resolveUploadDestination(base, key)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(recorded); !errors.Is(err, os.ErrNotExist) {
		return base, err
	}
	settings, err := NewStorageConfigService().getWithDB(true, db)
	if err != nil {
		return "", err
	}
	local := filestorage.NewLocalDriver(settings.Config.Local, storageBasePath(true), storageBasePath(false))
	if local.BasePath(bucket) == base {
		return base, nil
	}
	reader, err := local.Open(db.Statement.Context, bucket, key)
	if errors.Is(err, os.ErrNotExist) {
		return base, nil
	}
	if err != nil {
		return "", err
	}
	defer reader.Close()
	// 存储配置可以变更，不能仅凭相同的相对路径读取或删除其他内容。
	hash := sha256.New()
	if _, err := io.Copy(hash, reader); err != nil {
		return "", err
	}
	if !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), file.Hash) {
		return "", errors.New("legacy local export content does not match its stored SHA-256")
	}
	return local.BasePath(bucket), nil
}

// normalizeFileObjectOwnerUID 将公开对象归入共享范围，私有对象保留所属用户 ID。
func normalizeFileObjectOwnerUID(ownerUID uint, isPublic uint8) uint {
	if isPublic == global.Yes {
		return 0
	}
	return ownerUID
}

// applyObjectToUploadFile 将物理对象的存储位置等元数据关联到逻辑文件记录。
func applyObjectToUploadFile(uploadFile *model.UploadFiles, object *model.UploadFileObject) {
	if uploadFile == nil || object == nil {
		return
	}
	uploadFile.FileObjectID = object.ID
	uploadFile.StorageDriver = object.StorageDriver
	uploadFile.StorageBase = object.StorageBase
	uploadFile.Bucket = object.Bucket
	uploadFile.StoragePath = object.StoragePath
	uploadFile.ObjectKey = object.ObjectKey
	uploadFile.ETag = object.ETag
	uploadFile.StorageStatus = object.Status
	if uploadFile.Path == "" {
		uploadFile.Path = object.ObjectKey
	}
	if uploadFile.Hash == "" {
		uploadFile.Hash = object.Hash
	}
	if uploadFile.Size == 0 {
		uploadFile.Size = object.Size
	}
	if uploadFile.MimeType == "" {
		uploadFile.MimeType = object.MimeType
	}
}

// deletePhysicalObject 根据删除任务中保存的驱动、桶和对象键移除存储对象。
func (s *FileResourceService) deletePhysicalObject(ctx context.Context, object *model.FileObjectDeletion) error {
	if object == nil {
		return nil
	}
	driverName := firstNonEmpty(object.StorageDriver, model.StorageDriverLocal)
	var driver filestorage.Driver
	var err error
	if driverName == model.StorageDriverLocal && object.StorageBase != "" {
		driver = filestorage.NewLocalDriver(filestorage.LocalConfig{
			PublicBasePath:  object.StorageBase,
			PrivateBasePath: object.StorageBase,
		}, object.StorageBase, object.StorageBase)
	} else {
		driver, _, err = s.storageDriverByName(ctx, driverName)
	}
	if err != nil {
		return err
	}
	if err := driver.Delete(ctx, object.Bucket, object.ObjectKey); err != nil {
		return err
	}
	if localDriver, ok := driver.(*filestorage.LocalDriver); ok {
		// 缩略图与物理对象同目录，旧版直接写入的缓存也要一起清理。
		for _, key := range []string{
			localThumbnailPath(object.ObjectKey, "image/jpeg"), localThumbnailPath(object.ObjectKey, "image/png"),
			object.ObjectKey + ".thumb.jpg", object.ObjectKey + ".thumb.png",
		} {
			if err := localDriver.Delete(ctx, object.Bucket, key); err != nil {
				return err
			}
		}
	}
	return nil
}

// queueFileObjectDeletion 在事务中登记物理对象删除任务，并返回任务 ID。
func queueFileObjectDeletion(tx *gorm.DB, file *model.UploadFiles, object *model.UploadFileObject) (uint, error) {
	deletion := model.FileObjectDeletion{
		StorageDriver: file.StorageDriver,
		StorageBase:   file.StorageBase,
		Bucket:        file.Bucket,
		ObjectKey:     firstNonEmpty(file.ObjectKey, file.StoragePath, file.Path),
	}
	if object != nil {
		// 已持有对象锁，删除时一并检查当前引用，包括回收站文件。
		references := tx.Unscoped().Model(&model.UploadFiles{}).
			Select("1").Where("file_object_id = ?", object.ID)
		result := tx.Where("NOT EXISTS (?)", references).Delete(object)
		if result.Error != nil {
			return 0, result.Error
		}
		if result.RowsAffected == 0 {
			return 0, nil
		}
		deletion.StorageDriver, deletion.StorageBase = object.StorageDriver, object.StorageBase
		deletion.Bucket, deletion.ObjectKey = object.Bucket, firstNonEmpty(object.ObjectKey, object.StoragePath)
	}
	if deletion.ObjectKey == "" {
		return 0, nil
	}
	if deletion.StorageDriver == model.StorageDriverLocal {
		base, err := localExportBase(tx, file, deletion.StorageBase, deletion.Bucket, deletion.ObjectKey)
		if err != nil {
			return 0, err
		}
		deletion.StorageBase = base
	}
	err := tx.Create(&deletion).Error
	return deletion.ID, err
}

// finishFileObjectDeletion 执行指定物理删除任务，删除成功后移除待处理记录。
func (s *FileResourceService) finishFileObjectDeletion(ctx context.Context, db *gorm.DB, id uint) error {
	ctx, cancel := context.WithTimeout(ctx, generatedObjectCleanupTimeout)
	defer cancel()
	var object model.FileObjectDeletion
	err := db.WithContext(ctx).First(&object, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if object.NotBefore.After(time.Now()) {
		return nil
	}
	// 对象 key 由上传时生成且不会复用。并行清理和进程重启都可安全重试幂等的 Delete。
	if err := s.deletePhysicalObject(ctx, &object); err != nil {
		return fmt.Errorf("delete physical object %d: %w", id, err)
	}
	return db.WithContext(ctx).Delete(&object).Error
}

// RetryPendingFileDeletions 分批重试待删除的物理对象，处理完后返回遇到的首个删除错误。
func (s *FileResourceService) RetryPendingFileDeletions(ctx context.Context) error {
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	var lastID uint
	var firstErr error
	now := time.Now()
	for {
		var ids []uint
		if err := db.WithContext(ctx).Model(&model.FileObjectDeletion{}).
			Where("id > ? AND (not_before IS NULL OR not_before <= ?)", lastID, now).
			Order("id ASC").Limit(100).Pluck("id", &ids).Error; err != nil {
			return errors.Join(firstErr, err)
		}
		for _, id := range ids {
			lastID = id
			if err := s.finishFileObjectDeletion(ctx, db, id); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if len(ids) < 100 {
			return firstErr
		}
	}
}

// generatedObjectCleanupTimeout 限制清理未采用的服务端生成对象的耗时。
const generatedObjectCleanupTimeout = 10 * time.Second

// cleanupUnreferencedFileObjectWithDriver 补偿清理已上传但尚未关联逻辑文件的对象。
// persistedBucket 是数据库中的去重桶名，可能与驱动实际写入的桶名不同。
// 删除失败时保留对象行并标记 delete_failed，供运维定位和对象对账处理。
func (s *FileResourceService) cleanupUnreferencedFileObjectWithDriver(
	ctx context.Context,
	db *gorm.DB,
	driver filestorage.Driver,
	object *model.UploadFileObject,
	persistedBucket string,
) error {
	if db == nil || driver == nil || object == nil || object.ID == 0 {
		return nil
	}
	var operationErr error
	txErr := access.RunInTransaction(db, func(tx *gorm.DB) error {
		target := tx.Model(&model.UploadFileObject{}).Where("id = ?", object.ID)
		if tx.Dialector.Name() == "mysql" {
			target = target.Table("`upload_file_objects` FORCE INDEX (`uniq_driver_bucket_hash_owner_scope`)").
				Where("storage_driver = ? AND bucket = ? AND hash = ? AND owner_uid = ? AND is_public = ?",
					object.StorageDriver, persistedBucket, object.Hash, object.OwnerUID, object.IsPublic)
		}
		// 先沿上传复用的唯一索引取得对象锁，再检查引用。按原 ID 限定，防止清理同键重建的对象。
		if err := target.Session(&gorm.Session{}).UpdateColumn("status", gorm.Expr("status")).Error; err != nil {
			return err
		}
		references := tx.Unscoped().Model(&model.UploadFiles{}).
			Select("1").Where("file_object_id = ?", object.ID)
		// 条件写入检查当前引用。命中时确保时间字段实际变化，以区分 MySQL 的零变更和零匹配。
		// 该时间只在事务内存在，之后删除该行、记录删除失败时间，或随事务回滚。
		claimTime := time.Now().Truncate(time.Second)
		claim := target.Where("NOT EXISTS (?)", references).
			UpdateColumn("updated_at", gorm.Expr("CASE WHEN updated_at = ? THEN ? ELSE ? END",
				claimTime, claimTime.Add(-time.Second), claimTime))
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected == 0 {
			return nil
		}
		if ctx == nil {
			ctx = context.Background()
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), generatedObjectCleanupTimeout)
		defer cancel()
		objectKey := firstNonEmpty(object.ObjectKey, object.StoragePath)
		if objectKey != "" {
			bucket := object.Bucket
			if object.StorageDriver == model.StorageDriverLocal {
				// 补偿使用原写入驱动，必须恢复目录选择标记，不能把公开对象按空桶删到私有目录。
				bucket = bucketForDriver(model.StorageDriverLocal, filestorage.Config{}, object.IsPublic)
			}
			if err := driver.Delete(cleanupCtx, bucket, objectKey); err != nil {
				markErr := tx.Model(&model.UploadFileObject{}).Where("id = ?", object.ID).Updates(map[string]any{
					"bucket":       object.Bucket,
					"storage_path": object.StoragePath,
					"object_key":   object.ObjectKey,
					"etag":         object.ETag,
					"status":       model.StorageStatusDeleteFailed,
					"updated_at":   time.Now(),
				}).Error
				operationErr = fmt.Errorf("delete generated physical object: %w", err)
				return markErr
			}
		}
		if err := tx.Delete(&model.UploadFileObject{}, object.ID).Error; err != nil {
			markErr := tx.Model(&model.UploadFileObject{}).Where("id = ?", object.ID).Updates(map[string]any{
				"status":     model.StorageStatusDeleteFailed,
				"updated_at": time.Now(),
			}).Error
			operationErr = err
			return markErr
		}
		return nil
	})
	return errors.Join(operationErr, txErr)
}
