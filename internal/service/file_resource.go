package service

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"uuid"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// FileResourceService 文件资源管理服务。
type FileResourceService struct {
	Base                                                                                                // 当前请求上下文及操作管理员身份
	db                    *gorm.DB                                                                      // 文件资源查询和写入的数据库连接
	storageDriverResolver func(context.Context, string) (filestorage.Driver, filestorage.Config, error) // 按驱动名称解析文件存储实现
	activeStorageResolver func(context.Context) (filestorage.Driver, filestorage.Config, string, error) // 取得当前启用的存储配置及驱动
}

// FileReferencedDeleteError 表示文件仍被业务数据引用，删除需要返回引用来源给前端。
type FileReferencedDeleteError struct {
	businessErr *e.BusinessError                    // 文件仍被引用时返回的业务错误
	References  []*resources.FileReferenceResources // 仍占用文件的业务引用，用于向发起人说明阻止删除的原因
}

// FileBatchDeleteResult 按文件汇总批量移入回收站的成功数和失败明细。
type FileBatchDeleteResult struct {
	Total    int                       `json:"total"`              // 本次批量移入回收站的目标文件数
	Deleted  int                       `json:"deleted"`            // 成功移入回收站的文件数
	Failed   int                       `json:"failed"`             // 移入回收站失败的文件数
	Failures []*FileBatchDeleteFailure `json:"failures,omitempty"` // 逐个文件的失败信息
}

// FileBatchDeleteFailure 保存单个文件无法移入回收站的原因及相关业务引用。
type FileBatchDeleteFailure struct {
	ID         uint                                `json:"id"`                   // 本次操作失败的文件记录 ID
	Code       int                                 `json:"code,omitempty"`       // 该文件操作失败的业务错误码
	Message    string                              `json:"message"`              // 该文件移入回收站失败的原因
	References []*resources.FileReferenceResources `json:"references,omitempty"` // 阻止删除的业务引用记录
}

// FileBatchDestroyResult 汇总批量永久删除文件的结果。
type FileBatchDestroyResult struct {
	Total     int                        `json:"total"`              // 本次批量永久删除的目标文件数
	Destroyed int                        `json:"destroyed"`          // 成功永久删除的文件数
	Failed    int                        `json:"failed"`             // 永久删除失败的文件数
	Failures  []*FileBatchDestroyFailure `json:"failures,omitempty"` // 逐个文件的永久删除失败信息
}

// FileBatchDestroyFailure 保存单个文件永久删除失败的原因及可能阻止删除的引用。
type FileBatchDestroyFailure struct {
	References []*resources.FileReferenceResources `json:"references,omitempty"` // 阻止删除的业务引用记录
	ID         uint                                `json:"id"`                   // 本次操作失败的文件记录 ID
	Code       int                                 `json:"code,omitempty"`       // 该文件操作失败的业务错误码
	Message    string                              `json:"message"`              // 该文件永久删除失败的原因
}

// NewFileReferencedDeleteError 创建携带业务引用明细的删除冲突错误。
func NewFileReferencedDeleteError(references []*resources.FileReferenceResources) *FileReferencedDeleteError {
	return &FileReferencedDeleteError{
		businessErr: e.NewBusinessError(e.FileReferenced),
		References:  references,
	}
}

// Error 返回文件因仍被引用而无法删除的错误文案。
func (err *FileReferencedDeleteError) Error() string {
	if err == nil || err.businessErr == nil {
		return ""
	}
	return err.businessErr.Error()
}

// Unwrap 暴露文件引用冲突对应的底层业务错误。
func (err *FileReferencedDeleteError) Unwrap() error {
	if err == nil {
		return nil
	}
	return err.businessErr
}

// BusinessError 返回文件仍被引用时的业务错误，供接口层生成响应。
func (err *FileReferencedDeleteError) BusinessError() *e.BusinessError {
	if err == nil {
		return nil
	}
	return err.businessErr
}

// FileResourceServiceDeps 描述 FileResourceService 可注入依赖。
type FileResourceServiceDeps struct {
	DB                    *gorm.DB                                                                      // 注入的文件资源数据库连接
	StorageDriverResolver func(context.Context, string) (filestorage.Driver, filestorage.Config, error) // 按历史文件记录中的驱动名打开对应存储
	ActiveStorageResolver func(context.Context) (filestorage.Driver, filestorage.Config, string, error) // 返回当前用于新上传的驱动及配置
}

// FileAuditSnapshot 仅包含文件变更审计所需的稳定业务字段。
type FileAuditSnapshot struct {
	ID          uint   `json:"id"`           // 发生变更的文件记录 ID
	OriginName  string `json:"origin_name"`  // 上传时的原始文件名
	FolderID    uint   `json:"folder_id"`    // 逻辑目录 ID，0=根目录
	LogicalPath string `json:"logical_path"` // 文件管理界面中的目录路径，供变更记录展示
}

// FileFolderAuditSnapshot 仅包含目录变更审计所需的稳定业务字段。
type FileFolderAuditSnapshot struct {
	ID          uint   `json:"id"`           // 发生变更的逻辑目录 ID
	ParentID    uint   `json:"parent_id"`    // 上级逻辑目录 ID，0=根目录
	Name        string `json:"name"`         // 逻辑目录名
	LogicalPath string `json:"logical_path"` // 文件管理界面中的目录路径，供变更记录展示
}

// NewFileResourceService 使用默认依赖创建文件资源服务。
func NewFileResourceService() *FileResourceService {
	return NewFileResourceServiceWithDeps(FileResourceServiceDeps{})
}

// NewFileResourceServiceWithDeps 使用注入的数据库及存储驱动解析函数创建文件资源服务。
func NewFileResourceServiceWithDeps(deps FileResourceServiceDeps) *FileResourceService {
	return &FileResourceService{db: deps.DB, storageDriverResolver: deps.StorageDriverResolver, activeStorageResolver: deps.ActiveStorageResolver}
}

// FileAuditSnapshots 批量读取文件元数据，生成文件变更审计所需的快照。
func (s *FileResourceService) FileAuditSnapshots(ids []uint) ([]FileAuditSnapshot, error) {
	if len(ids) == 0 {
		return []FileAuditSnapshot{}, nil
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	result := make([]FileAuditSnapshot, 0, len(ids))
	if err := db.Model(&model.UploadFiles{}).
		Select("id", "origin_name", "folder_id", "logical_path").
		Where("id IN ?", ids).
		Order("id ASC").
		Scan(&result).Error; err != nil {
		return nil, err
	}
	return result, nil
}

// FileFolderAuditSnapshot 读取指定目录并生成目录变更审计所需的快照。
func (s *FileResourceService) FileFolderAuditSnapshot(id uint) (*FileFolderAuditSnapshot, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	result := new(FileFolderAuditSnapshot)
	if err := db.Model(&model.UploadFileFolder{}).
		Select("id", "parent_id", "name", "logical_path").
		Where("id = ?", id).
		Take(result).Error; err != nil {
		return nil, err
	}
	return result, nil
}

// UploadOptions 返回上传流程需要的最小公开配置，不暴露存储凭证、bucket 或 endpoint。
func (s *FileResourceService) UploadOptions(ctx context.Context) (*resources.FileUploadOptionsResources, error) {
	driver, cfg, activeDriver, err := s.activeStorageDriver(ctx)
	if err != nil {
		return nil, err
	}
	maxFileSizeMB := cfg.MaxFileSizeMB
	if maxFileSizeMB <= 0 {
		maxFileSizeMB = 10
	}
	_, supportsMultipart := driver.(filestorage.MultipartCapable)
	_, supportsDirect := driver.(filestorage.DirectUploadCapable)
	return &resources.FileUploadOptionsResources{
		ActiveDriver:            activeDriver,
		MaxUploadBodyMB:         config.UploadBodyLimitMB(),
		MaxFileSizeMB:           maxFileSizeMB,
		AllowedExtensions:       append([]string(nil), cfg.AllowedExtensions...),
		AllowedMimeTypes:        append([]string(nil), cfg.AllowedMimeTypes...),
		SupportsDirectUpload:    supportsDirect,
		SupportsMultipartUpload: supportsMultipart,
	}, nil
}

// CheckHiddenFoldersPermission 检查普通管理员是否已获授查看隐藏目录的按钮权限。
func (s *FileResourceService) CheckHiddenFoldersPermission(ctx context.Context, uid uint) error {
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	db = db.WithContext(ctx)
	menuIDs, err := access.NewPermissionSyncCoordinator().AccessibleMenuIDs(uid, false, db)
	if err != nil {
		return err
	}
	var count int64
	err = db.Model(&model.Menu{}).
		Where("id IN ? AND code = ? AND type = ? AND status = ? AND is_auth = ?", menuIDs, global.FileShowHiddenPermission, model.BUTTON, global.Yes, global.Yes).
		Count(&count).Error
	if err != nil {
		return err
	}
	if count == 0 {
		return e.NewBusinessErrorWithKey(e.AuthorizationErr, e.MsgKeyAuthAPIOperationDenied)
	}
	return nil
}

// List 分页查询文件资源列表。
func (s *FileResourceService) List(params *form.FileResourceList) (*resources.Collection, error) {
	condition, args, err := s.buildFileResourceFilter(params)
	if err != nil {
		return nil, err
	}

	transformer := resources.NewFileResourceTransformer()
	total, collection, err := s.listUploadFiles(params, condition, args)
	if err != nil {
		log.Logger.Error("查询文件资源列表失败", zap.Error(err))
		return nil, err
	}
	result := transformer.ToCollection(params.Page, params.PerPage, total, collection)
	s.fillUploaderNames(result)
	return result, nil
}

// buildFileResourceFilter 是文件列表与导出的共同筛选入口。
func (s *FileResourceService) buildFileResourceFilter(params *form.FileResourceList) (string, []any, error) {
	if params == nil {
		params = &form.FileResourceList{}
	}
	query := query_builder.New().
		AddLike("origin_name", params.OriginName).
		AddEq("uuid", params.UUID).
		AddLike("mime_type", params.MimeType)
	if types := params.FileType; len(types) > 1 {
		query.AddCondition("file_type IN ?", types)
	} else if len(types) == 1 {
		query.AddEq("file_type", types[0])
	}
	query.AddEq("is_public", params.IsPublic).
		AddEq("storage_driver", params.StorageDriver)
	if params.StorageStatus != 0 {
		query.AddEq("storage_status", params.StorageStatus)
	}
	if params.UID > 0 {
		query.AddEq("uid", params.UID)
	}
	if params.AttachmentOwnerID > 0 {
		query.AddCondition("(uid = ? OR is_public = ?) AND upload_status = ? AND storage_status = ? AND (expires_at IS NULL OR expires_at > ?)",
			params.AttachmentOwnerID, global.Yes, model.UploadStatusUploaded, model.StorageStatusStored, time.Now())
	}
	if params.FolderID != nil {
		if params.IncludeSubfolder == global.Yes {
			folderIDs, err := s.descendantFolderIDs(*params.FolderID)
			if err != nil {
				return "", nil, err
			}
			folderIDs = append(folderIDs, *params.FolderID)
			query.AddCondition("folder_id IN ?", folderIDs)
		} else {
			query.AddEq("folder_id", *params.FolderID)
		}
	}
	if params.IsReferenced != nil {
		if *params.IsReferenced == global.Yes {
			query.AddCondition("EXISTS (SELECT 1 FROM upload_file_references WHERE upload_file_references.file_id = upload_files.id)")
		} else {
			query.AddCondition("NOT EXISTS (SELECT 1 FROM upload_file_references WHERE upload_file_references.file_id = upload_files.id)")
		}
	}
	if t, ok := utils.ParseTimeBoundary(params.StartTime); ok {
		query.AddCondition("created_at >= ?", t)
	}
	if t, ok := utils.ParseTimeBoundary(params.EndTime); ok {
		query.AddCondition("created_at <= ?", t)
	}
	if params.IncludeHidden == nil || *params.IncludeHidden != global.Yes {
		query.AddCondition("COALESCE(upload_files.folder_id, 0) NOT IN (" + hiddenFileFolderIDs + ")")
	}
	condition, args := query.Build()
	return condition, args, nil
}

// Detail 查询文件资源详情。
func (s *FileResourceService) Detail(id uint) (any, error) {
	uploadFile, err := s.findByID(id)
	if err != nil {
		return nil, err
	}
	refs, _ := NewFileReferenceService(s.db).ReferencesByFileID(uploadFile.ID)
	uploadFile.ReferenceCount = int64(len(refs))
	s.fillObjectReuseCounts([]*model.UploadFiles{uploadFile})
	result := resources.NewFileResourceTransformer().ToStruct(uploadFile)
	if data := result; data != nil {
		items := make([]any, 0, len(refs))
		transformer := resources.NewFileReferenceTransformer()
		for _, ref := range refs {
			items = append(items, transformer.ToStruct(ref))
		}
		data.References = items
		s.fillSingleUploaderName(data)
	}
	return result, nil
}

// UpdateFile 更新文件展示名称，不移动或重命名底层存储对象。
func (s *FileResourceService) UpdateFile(params *form.FileUpdate) (any, error) {
	name, err := normalizeFileDisplayName(params.OriginName)
	if err != nil {
		return nil, err
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	var updated model.UploadFiles
	err = access.RunInTransaction(db, func(tx *gorm.DB) error {
		var uploadFile model.UploadFiles
		if err := tx.First(&uploadFile, params.ID).Error; err != nil {
			return e.NewBusinessError(e.NotFound)
		}
		if err := ensureFileNameUnique(tx, uploadFile.ID, uploadFile.FolderID, name); err != nil {
			return err
		}
		updates := map[string]any{
			"origin_name":  name,
			"display_name": name,
			"ext":          strings.TrimPrefix(filepath.Ext(name), "."),
		}
		if err := tx.Model(&uploadFile).Updates(updates).Error; err != nil {
			if isUploadNameDuplicateErr(err) {
				return e.NewBusinessError(e.FileNameExists)
			}
			return err
		}
		if err := tx.First(&updated, uploadFile.ID).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := resources.NewFileResourceTransformer().ToStruct(&updated)
	if result != nil {
		s.fillSingleUploaderName(result)
	}
	return result, nil
}

// normalizeFileDisplayName 清理文件显示名称并拒绝空名、路径分隔符和特殊路径名。
func normalizeFileDisplayName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "\\") || name == "." || name == ".." {
		return "", e.NewBusinessError(e.FileNameInvalid)
	}
	return name, nil
}

// ensureFileNameUnique 检查当前文件以外的同目录有效文件是否占用该显示名称。
func ensureFileNameUnique(tx *gorm.DB, currentID, folderID uint, name string) error {
	var count int64
	if err := tx.Model(&model.UploadFiles{}).
		Where("folder_id = ? AND origin_name = ? AND deleted_at = 0 AND id <> ?", folderID, name, currentID).
		Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return e.NewBusinessError(e.FileNameExists)
	}
	return nil
}

// Delete 软删除文件。强制删除仅移入回收站，保留引用供恢复与永久删除保护。
func (s *FileResourceService) Delete(id uint, deletedBy uint, reason string, force bool) error {
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	return access.RunInTransaction(db, func(tx *gorm.DB) error {
		var file model.UploadFiles
		if err := tx.Clauses(clauseLockForUpdate()).First(&file, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.NotFound)
			}
			return err
		}
		refQuery, err := referenceRowsForFileDeletion(tx, []uint{id}, !nested, fileDeletionReferenceOrder)
		if err != nil {
			return err
		}
		refs, err := NewFileReferenceService(refQuery).ReferencesByFileID(id)
		if err != nil {
			return err
		}
		if len(refs) > 0 && !force {
			return NewFileReferencedDeleteError(buildFileReferenceResources(refs))
		}
		if err := tx.Model(&file).Updates(map[string]any{"deleted_by": deletedBy, "deleted_reason": reason}).Error; err != nil {
			return err
		}
		return tx.Delete(&file).Error
	})
}

// BatchDelete 逐项将文件移入回收站，汇总成功数量和失败明细。
func (s *FileResourceService) BatchDelete(ids []uint, deletedBy uint, reason string, force bool) (*FileBatchDeleteResult, error) {
	result := &FileBatchDeleteResult{
		Total: len(ids),
	}
	if len(ids) == 0 {
		return result, nil
	}

	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}

	uniqueIDs := make([]uint, 0, len(ids))
	seen := make(map[uint]struct{}, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}
	if len(uniqueIDs) == 0 {
		for _, id := range ids {
			result.Failures = append(result.Failures, buildFileBatchDeleteFailure(id, e.NewBusinessError(e.NotFound)))
		}
		result.Failed = len(result.Failures)
		return result, nil
	}

	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	err = access.RunInTransaction(db, func(tx *gorm.DB) error {
		var files []model.UploadFiles
		if err := tx.Clauses(clauseLockForUpdate()).Where("id IN ? AND deleted_at = 0", uniqueIDs).Order("id ASC").Find(&files).Error; err != nil {
			return err
		}
		existing := make(map[uint]struct{}, len(files))
		for _, file := range files {
			existing[file.ID] = struct{}{}
		}

		refQuery, err := referenceRowsForFileDeletion(tx, uniqueIDs, !nested, fileDeletionReferenceOrder)
		if err != nil {
			return err
		}
		refsByFileID, err := NewFileReferenceService(refQuery).ReferencesByFileIDs(uniqueIDs)
		if err != nil {
			return err
		}

		deletableIDs := make([]uint, 0, len(uniqueIDs))
		for _, id := range ids {
			if _, ok := existing[id]; !ok {
				result.Failures = append(result.Failures, buildFileBatchDeleteFailure(id, e.NewBusinessError(e.NotFound)))
				continue
			}
			if refs := refsByFileID[id]; len(refs) > 0 && !force {
				result.Failures = append(result.Failures, buildFileBatchDeleteFailure(id, NewFileReferencedDeleteError(buildFileReferenceResources(refs))))
				continue
			}
			if _, ok := seen[id]; !ok {
				continue
			}
			delete(seen, id)
			deletableIDs = append(deletableIDs, id)
		}

		if len(deletableIDs) > 0 {
			if err := tx.Model(&model.UploadFiles{}).Where("id IN ? AND deleted_at = 0", deletableIDs).Updates(map[string]any{
				"deleted_by":     deletedBy,
				"deleted_reason": reason,
			}).Error; err != nil {
				return err
			}
			deleteResult := tx.Where("id IN ? AND deleted_at = 0", deletableIDs).Delete(&model.UploadFiles{})
			if deleteResult.Error != nil {
				return deleteResult.Error
			}
			result.Deleted = int(deleteResult.RowsAffected)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	result.Failed = len(result.Failures)
	return result, nil
}

// fileDeletionReferenceOrder 是单文件和批量删除返回引用明细所用的顺序。
const fileDeletionReferenceOrder = "created_at DESC, id DESC"

// referenceRowsForFileDeletion 在文件行锁之后保护引用，允许尚未建立快照的事务用普通查询返回引用明细。
func referenceRowsForFileDeletion(tx *gorm.DB, fileIDs []uint, canReadFresh bool, order string) (*gorm.DB, error) {
	if tx.Dialector.Name() != "mysql" || !canReadFresh {
		return tx.Clauses(clauseLockForUpdate()), nil
	}
	// 绑定先持有文件写锁，解绑可能只修改引用行，因此仍须等引用行上的解绑提交。
	if err := tx.Model(&model.UploadFileReference{}).Where("file_id IN ?", fileIDs).
		Order(order).UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
		return nil, err
	}
	return tx, nil
}

// Restore 恢复文件；目标目录已有同名文件时自动编号，保留两份内容。
func (s *FileResourceService) Restore(id uint) error {
	return s.BatchRestore([]uint{id})
}

// Destroy 永久删除指定文件及其业务引用，并处理底层对象清理。
func (s *FileResourceService) Destroy(id uint) error {
	return s.destroy(id, false)
}

// DestroyFromTrash 仅允许永久删除已进入回收站且没有业务引用的文件。
// 内部过期清理保留 Destroy 的语义，不通过回收站接口绕过状态保护。
func (s *FileResourceService) DestroyFromTrash(id uint) error {
	return s.destroy(id, true)
}

// destroy 永久删除指定文件，回收站入口会校验文件状态并拒绝删除仍有引用的文件。
func (s *FileResourceService) destroy(id uint, trashOnly bool) error {
	uploadFile, err := s.findByIDUnscoped(id)
	if err != nil {
		return err
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	// 物理对象查找会先建立读取快照，存在关联时仍需读取引用的最新版本。
	canReadFreshReferences := !nested && uploadFile.FileObjectID == 0

	var pendingID uint
	// 将最后一个引用与待清理对象一起提交，事务回滚时保留物理文件。
	if err := access.RunInTransaction(db, func(tx *gorm.DB) error {
		// 与上传保持对象 -> 逻辑文件的加锁顺序，避免删除最后一个引用时误删新上传。
		var object *model.UploadFileObject
		if uploadFile.FileObjectID > 0 {
			var err error
			object, err = lockFileObjectForDeletion(tx, uploadFile)
			if err != nil {
				return err
			}
		}
		if tx.Dialector.Name() == "mysql" {
			var guardErr error
			switch {
			case !nested:
				// 引用绑定先走 UUID 唯一索引，再访问文件主键。删除按同一顺序取得文件写锁。
				guardErr = tx.Exec("UPDATE upload_files FORCE INDEX (idx_uuid) SET id = id WHERE uuid = ? AND id = ?", uploadFile.UUID, id).Error
			case trashOnly:
				// 外层旧快照可能包含已删除的文件，按 UUID 更新未命中时，回滚保存点仍会留下间隙锁。
				guardErr = tx.Exec("UPDATE upload_files FORCE INDEX (PRIMARY) SET id = id WHERE id = ?", id).Error
			}
			if guardErr != nil {
				return guardErr
			}
		}
		if trashOnly {
			refs, err := trashFileReferencesForDeletion(tx, uploadFile, canReadFreshReferences)
			if err != nil {
				return err
			}
			if len(refs) > 0 {
				return NewFileReferencedDeleteError(buildFileReferenceResources(refs))
			}
		}
		// 硬删除和业务引用清理在同一事务中完成。
		result := tx.Unscoped().Delete(&model.UploadFiles{}, id)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			if !trashOnly {
				return gorm.ErrRecordNotFound
			}
			return e.NewBusinessError(e.NotFound)
		}
		if err := tx.Where("file_id = ?", id).Delete(&model.UploadFileReference{}).Error; err != nil {
			return err
		}
		pendingID, err = queueFileObjectDeletion(tx, uploadFile, object)
		return err
	}); err != nil {
		return err
	}
	// 调用方若持有外层事务，此处仅提交了保存点。清理任务要等外层真正提交。
	if pendingID == 0 || nested {
		return nil
	}
	return s.finishFileObjectDeletion(db.Statement.Context, db, pendingID)
}

// trashFileReferencesForDeletion 确认文件仍在回收站，刷新待清理文件信息并读取当前引用。
func trashFileReferencesForDeletion(tx *gorm.DB, file *model.UploadFiles, canReadFreshReferences bool) ([]*model.UploadFileReference, error) {
	id := file.ID
	var refQuery *gorm.DB
	var probeSavepoint string
	if tx.Dialector.Name() == "mysql" {
		// 调用方已取得文件写锁，回滚临时修改后仍持有该锁。
		probeSavepoint = "trash_file_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		if err := tx.SavePoint(probeSavepoint).Error; err != nil {
			return nil, err
		}
		// 临时修改非索引字段，让普通查询在已建旧快照时也能读取本事务持有的文件版本。
		statement := `UPDATE upload_files FORCE INDEX (PRIMARY) SET deleted_by = deleted_by ^ 1 WHERE id = ?`
		if canReadFreshReferences {
			statement += " AND deleted_at <> 0"
		}
		matched := tx.Exec(statement, id)
		if matched.Error != nil {
			return nil, matched.Error
		}
		if matched.RowsAffected == 0 {
			if !canReadFreshReferences {
				return nil, gorm.ErrRecordNotFound
			}
			if err := tx.Unscoped().Select("id").First(&model.UploadFiles{}, id).Error; err != nil {
				return nil, err
			}
			return nil, e.NewBusinessError(e.FileNotInTrash)
		}
		if canReadFreshReferences {
			// 已确认文件在回收站。先等解绑，再建立第一个普通快照，保留原引用错误明细。
			var err error
			refQuery, err = referenceRowsForFileDeletion(tx, []uint{id}, true, fileDeletionReferenceOrder)
			if err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Unscoped().First(file, id).Error; err != nil {
		return nil, err
	}
	if probeSavepoint != "" {
		if err := tx.RollbackTo(probeSavepoint).Error; err != nil {
			return nil, err
		}
		file.DeletedBy ^= 1
	}
	if file.DeletedAt == 0 {
		return nil, e.NewBusinessError(e.FileNotInTrash)
	}
	if refQuery == nil {
		var err error
		refQuery, err = referenceRowsForFileDeletion(tx, []uint{id}, canReadFreshReferences, fileDeletionReferenceOrder)
		if err != nil {
			return nil, err
		}
	}
	return NewFileReferenceService(refQuery).ReferencesByFileID(id)
}

// BatchRestore 在事务中批量恢复回收站文件及所需的上级目录，并处理重名冲突。
func (s *FileResourceService) BatchRestore(ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	var options []*sql.TxOptions
	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	writeFirst := db.Dialector.Name() == "mysql" && !nested
	if writeFirst {
		// 等待目录、文件写锁后，后续普通查询要读取本次语句的新快照。
		options = append(options, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	}
	for attempt := 0; attempt < maxUploadConflictRetries; attempt++ {
		err = db.Transaction(func(tx *gorm.DB) error {
			files, pathFiles, err := loadRestoreFiles(tx, ids, writeFirst)
			if err != nil {
				return err
			}
			if len(files) == 0 {
				return e.NewBusinessError(e.NotFound)
			}
			folderIDs := make([]uint, 0, len(files))
			for _, file := range files {
				folderIDs = append(folderIDs, file.FolderID)
			}
			if err := restoreFolderAncestorsForFolders(tx, folderIDs, pathFiles, !writeFirst); err != nil {
				return err
			}
			return restoreFilesWithNameOrder(tx, files, writeFirst)
		}, options...)
		if !isUploadNameDuplicateErr(err) && !isFolderNameDuplicateErr(err) && !errors.Is(err, errRestoreFolderScopeChanged) {
			return err
		}
	}
	if errors.Is(err, errRestoreFolderScopeChanged) {
		return err
	}
	return e.NewBusinessError(e.FileNameExists)
}

// restoreFile 恢复单条已保护的文件记录。旧快照分支按唯一索引的实际写入结果分配名称。
func restoreFile(tx *gorm.DB, file model.UploadFiles, useCurrentName bool) error {
	name := file.OriginName
	if !useCurrentName {
		var err error
		name, err = findRestoreFileName(tx, file)
		if err != nil {
			return err
		}
	}
	path, err := folderLogicalPathTx(tx, file.FolderID)
	if err != nil {
		if useCurrentName {
			// 目标目录不可读时，保留原来先返回名称校验错误的行为。
			if _, nameErr := findRestoreFileName(tx, file); nameErr != nil {
				return nameErr
			}
		}
		return err
	}
	err = writeRestoredFile(tx, file, name, path)
	if !useCurrentName || !isUploadNameDuplicateErr(err) {
		return err
	}
	// 保存点重试不会刷新外层快照。只对活动名称唯一索引冲突逐个尝试后缀。
	ext := filepath.Ext(file.OriginName)
	base := strings.TrimSuffix(file.OriginName, ext)
	for sequence := 1; sequence <= maxAutoRenameRetries; sequence++ {
		candidate, err := numberedResourceName(base, ext, sequence, 255)
		if err != nil {
			return err
		}
		if err := writeRestoredFile(tx, file, candidate, path); !isUploadNameDuplicateErr(err) {
			return err
		}
	}
	return e.NewBusinessError(e.FileNameExists)
}

// writeRestoredFile 按已分配的名称和目录路径恢复受保护的软删记录。
func writeRestoredFile(tx *gorm.DB, file model.UploadFiles, name, path string) error {
	updates := map[string]any{
		"deleted_at":     0,
		"deleted_by":     0,
		"deleted_reason": "",
		"logical_path":   path,
		"origin_name":    name,
	}
	if file.DisplayName == file.OriginName {
		updates["display_name"] = name
	}
	return tx.Unscoped().Model(&model.UploadFiles{}).
		Where("id = ? AND deleted_at <> 0", file.ID).Updates(updates).Error
}

// findRestoreFileName 在可见记录中查找可用名称，恢复目标自己不占用名称。
func findRestoreFileName(tx *gorm.DB, file model.UploadFiles) (string, error) {
	var existing model.UploadFiles
	err := tx.Select("id").Where("folder_id = ? AND origin_name = ? AND id <> ?", file.FolderID, file.OriginName, file.ID).
		Take(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return file.OriginName, nil
	}
	if err != nil {
		return "", err
	}
	return nextAvailableFileName(tx, file.FolderID, file.OriginName)
}

// errRestoreFolderScopeChanged 表示预查后恢复涉及的目录扩大，需要释放已有写锁并重新规划。
var errRestoreFolderScopeChanged = errors.New("file restore folder scope changed")

// loadRestoreFiles 读取本次可恢复的文件。独立 MySQL 事务先保护涉及的目录主键，再保护待恢复及待改写路径的文件主键。
func loadRestoreFiles(tx *gorm.DB, ids []uint, writeFirst bool) ([]model.UploadFiles, map[uint][]uint, error) {
	query := tx.Unscoped().Where("id IN ? AND deleted_at <> 0", ids).Order("id ASC")
	var files []model.UploadFiles
	if !writeFirst {
		if tx.Dialector.Name() == "mysql" && len(ids) == 1 && !tx.DisableNestedTransaction {
			// 单文件恢复先写一次最终要清除的删除人。实际命中时，普通读可以看到本事务写入的当前行。
			marked := tx.Exec("UPDATE upload_files SET deleted_by = 0 WHERE id = ? AND deleted_at <> 0 AND deleted_by <> 0", ids[0])
			if marked.Error != nil {
				return nil, nil, marked.Error
			}
			if marked.RowsAffected == 1 {
				err := query.Find(&files).Error
				return files, nil, err
			}
		}
		// 未命中也可能是历史记录的删除人为 0，沿用当前读判断实际可恢复的文件。
		err := query.Clauses(clauseLockForUpdate()).Find(&files).Error
		return files, nil, err
	}
	var candidates []model.UploadFiles
	if err := query.Session(&gorm.Session{}).Select("id", "folder_id").Find(&candidates).Error; err != nil {
		return nil, nil, err
	}
	scope, err := restoreFolderWriteScope(tx, candidates, false)
	if err != nil {
		return nil, nil, err
	}
	var folderIDs, subtreeIDs []uint
	for id, needsPathUpdate := range scope {
		folderIDs = append(folderIDs, id)
		if needsPathUpdate {
			subtreeIDs = append(subtreeIDs, id)
		}
	}
	// 活动父目录与待恢复子树使用和移动、改名、删除一致的主键顺序。
	if err := writeFolderPathGuard(tx, folderIDs); err != nil {
		return nil, nil, err
	}
	pathFiles := make(map[uint][]uint)
	fileIDs := append([]uint(nil), ids...)
	for batch := range slices.Chunk(subtreeIDs, folderPathWriteBatchSize) {
		var descendants []model.UploadFiles
		if err := tx.Unscoped().Select("id", "folder_id").Where("folder_id IN ?", batch).Order("id ASC").Find(&descendants).Error; err != nil {
			return nil, nil, err
		}
		for _, file := range descendants {
			pathFiles[file.FolderID] = append(pathFiles[file.FolderID], file.ID)
			fileIDs = append(fileIDs, file.ID)
		}
	}
	// 当前写覆盖所有请求 ID，等待正在提交的删除后仍可恢复刚进入回收站的文件。
	if err := writeFileRowGuard(tx, fileIDs, false); err != nil {
		return nil, nil, err
	}
	if err := query.Find(&files).Error; err != nil {
		return nil, nil, err
	}
	currentScope, err := restoreFolderWriteScope(tx, files, true)
	if err != nil {
		return nil, nil, err
	}
	for id, needsPathUpdate := range currentScope {
		if plannedPathUpdate, ok := scope[id]; !ok || needsPathUpdate && !plannedPathUpdate {
			return nil, nil, errRestoreFolderScopeChanged
		}
	}
	return files, pathFiles, nil
}

// restoreFolderWriteScope 收集读取路径或修改归属需要保护的目录，值为 true 表示也需改写该目录中的文件路径。
func restoreFolderWriteScope(tx *gorm.DB, files []model.UploadFiles, requireFolders bool) (map[uint]bool, error) {
	folderCache := make(map[uint]model.UploadFileFolder)
	restoreSet := make(map[uint]struct{})
	scope := make(map[uint]bool)
	for _, file := range files {
		if file.FolderID != 0 {
			// 建立活动名称前，先保护文件直接所属目录，避免级联删除遗漏刚恢复的文件。
			scope[file.FolderID] = false
		}
		if err := collectRestorableFolderAncestors(tx, file.FolderID, folderCache, restoreSet, requireFolders); err != nil {
			return nil, err
		}
	}
	for id := range restoreSet {
		parentID := folderCache[id].ParentID
		if _, ok := restoreSet[parentID]; ok {
			continue
		}
		if _, ok := scope[parentID]; parentID != 0 && !ok {
			scope[parentID] = false
		}
		ids, err := collectDescendantFolderIDs(tx.Unscoped(), id)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			scope[id] = true
		}
	}
	return scope, nil
}

// BatchDestroy 逐项永久删除回收站文件，汇总成功数量和失败明细。
func (s *FileResourceService) BatchDestroy(ids []uint) (*FileBatchDestroyResult, error) {
	result := &FileBatchDestroyResult{
		Total: len(ids),
	}
	if len(ids) == 0 {
		return result, nil
	}

	for _, id := range ids {
		if err := s.DestroyFromTrash(id); err != nil {
			result.Failures = append(result.Failures, buildFileBatchDestroyFailure(id, err))
			continue
		}
		result.Destroyed++
	}

	result.Failed = len(result.Failures)
	return result, nil
}

// References 按查询条件列出文件的业务引用。
func (s *FileResourceService) References(params *form.FileReferenceList) (*resources.Collection, error) {
	return NewFileReferenceService(s.db).List(params)
}

// buildFileReferenceResources 将业务引用记录转换为面向调用方的文件引用资源。
func buildFileReferenceResources(refs []*model.UploadFileReference) []*resources.FileReferenceResources {
	items := make([]*resources.FileReferenceResources, 0, len(refs))
	transformer := resources.NewFileReferenceTransformer()
	for _, ref := range refs {
		items = append(items, transformer.ToStruct(ref))
	}
	return items
}

// buildFileBatchDeleteFailure 将单个文件的删除错误转换为批量移入回收站的失败明细。
func buildFileBatchDeleteFailure(id uint, err error) *FileBatchDeleteFailure {
	genericErr := e.NewBusinessError(e.ServerErr)
	failure := &FileBatchDeleteFailure{
		ID:      id,
		Code:    genericErr.GetCode(),
		Message: genericErr.GetMessage(),
	}

	var referencedErr *FileReferencedDeleteError
	if errors.As(err, &referencedErr) {
		if businessErr := referencedErr.BusinessError(); businessErr != nil {
			failure.Code = businessErr.GetCode()
			failure.Message = businessErr.GetMessage()
		}
		failure.References = referencedErr.References
		return failure
	}

	var businessErr *e.BusinessError
	if errors.As(err, &businessErr) {
		failure.Code = businessErr.GetCode()
		failure.Message = businessErr.GetMessage()
	} else {
		log.Logger.Error("批量删除文件失败", zap.Uint("file_id", id), zap.Error(err))
	}

	return failure
}

// buildFileBatchDestroyFailure 将单个文件的永久删除错误转换为批量销毁的失败明细。
func buildFileBatchDestroyFailure(id uint, err error) *FileBatchDestroyFailure {
	genericErr := e.NewBusinessError(e.ServerErr)
	failure := &FileBatchDestroyFailure{
		ID:      id,
		Code:    genericErr.GetCode(),
		Message: genericErr.GetMessage(),
	}

	var referencedErr *FileReferencedDeleteError
	if errors.As(err, &referencedErr) {
		failure.References = referencedErr.References
	}
	var businessErr *e.BusinessError
	if errors.As(err, &businessErr) {
		failure.Code = businessErr.GetCode()
		failure.Message = businessErr.GetMessage()
	} else {
		log.Logger.Error("批量彻底删除文件失败", zap.Uint("file_id", id), zap.Error(err))
	}

	return failure
}

// restoreFolderAncestorsForFolders 恢复必要的上级目录。pathFiles 非空时只改写已保护的文件主键。
func restoreFolderAncestorsForFolders(tx *gorm.DB, folderIDs []uint, pathFiles map[uint][]uint, lockReads bool) error {
	if len(folderIDs) == 0 {
		return nil
	}
	folderCache := make(map[uint]model.UploadFileFolder)
	restoreSet := make(map[uint]struct{})
	for _, folderID := range folderIDs {
		if folderID == 0 {
			continue
		}
		if err := collectRestorableFolderAncestors(tx, folderID, folderCache, restoreSet, true); err != nil {
			return err
		}
	}
	if len(restoreSet) == 0 {
		return nil
	}
	restoreIDs := make([]uint, 0, len(restoreSet))
	for id := range restoreSet {
		restoreIDs = append(restoreIDs, id)
	}
	sort.Slice(restoreIDs, func(i, j int) bool { return restoreIDs[i] < restoreIDs[j] })
	if lockReads {
		locked, err := readCurrentFileFolders(tx, restoreIDs)
		if err != nil {
			return err
		}
		for _, folder := range locked {
			folderCache[folder.ID] = folder
		}
	}
	restoredFolders := make(map[uint]struct{}, len(restoreIDs))
	var restore func(uint) error
	restore = func(id uint) error {
		folder := folderCache[id]
		if folder.DeletedAt == 0 {
			return nil
		}
		if _, deletedParent := restoreSet[folder.ParentID]; deletedParent {
			if err := restore(folder.ParentID); err != nil {
				return err
			}
		}
		_, parentRestored := restoredFolders[folder.ParentID]
		parentPath, err := restoreFolderParentPath(tx, folder.ParentID, lockReads && !parentRestored)
		if err != nil {
			return err
		}
		name := folder.Name
		for sequence := 0; ; sequence++ {
			var count int64
			if err := tx.Model(&model.UploadFileFolder{}).
				Where("parent_id = ? AND name = ? AND id <> ?", folder.ParentID, name, id).
				Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				break
			}
			if sequence >= maxAutoRenameRetries {
				return e.NewBusinessError(e.FolderNameExists)
			}
			name, err = numberedResourceName(folder.Name, "", sequence+1, 120)
			if err != nil {
				return err
			}
		}
		newPath := joinLogicalPath(parentPath, name)
		result := tx.Unscoped().Model(&model.UploadFileFolder{}).Where("id = ?", id).
			Updates(map[string]any{
				"deleted_at":   0,
				"name":         name,
				"logical_path": newPath,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected > 0 {
			// 本事务持有已恢复目录的写锁，普通查询也能读到本次写入的路径。
			restoredFolders[id] = struct{}{}
		}
		// 按父子 ID 定位旧子树，避免误改同路径下新建目录的文件。
		descendantIDs, err := collectDescendantFolderIDs(tx.Unscoped(), id)
		if err != nil {
			return err
		}
		var descendants []model.UploadFileFolder
		if err := tx.Unscoped().Where("id IN ?", descendantIDs).Find(&descendants).Error; err != nil {
			return err
		}
		for _, child := range descendants {
			path := newPath
			if child.ID != id {
				path += strings.TrimPrefix(child.LogicalPath, folder.LogicalPath)
			}
			if err := tx.Unscoped().
				Model(&model.UploadFileFolder{}).
				Where("id = ?", child.ID).
				Update("logical_path", path).Error; err != nil {
				return err
			}
			filesInFolder := tx.Unscoped().Model(&model.UploadFiles{}).Where("folder_id = ?", child.ID)
			if pathFiles == nil {
				if err := filesInFolder.Update("logical_path", path).Error; err != nil {
					return err
				}
			} else {
				for batch := range slices.Chunk(pathFiles[child.ID], folderPathWriteBatchSize) {
					// 文件可能已先移出目录，只改写仍在原目录中的文件。
					if err := filesInFolder.Session(&gorm.Session{}).Table("`upload_files` FORCE INDEX (`PRIMARY`)").
						Where("id IN ?", batch).Update("logical_path", path).Error; err != nil {
						return err
					}
				}
			}
			child.LogicalPath = path
			if child.ID == id {
				child.DeletedAt = 0
				child.Name = name
			}
			folderCache[child.ID] = child
		}
		return nil
	}
	for _, id := range restoreIDs {
		if err := restore(id); err != nil {
			return err
		}
	}
	return nil
}

// restoreFolderParentPath 读取待恢复目录的父路径。外层 MySQL 快照通过已知父目录主键刷新当前版本。
func restoreFolderParentPath(tx *gorm.DB, parentID uint, readCurrent bool) (string, error) {
	if !readCurrent || parentID == 0 || tx.Dialector.Name() != "mysql" {
		return folderLogicalPathTx(tx, parentID)
	}
	parents, err := readCurrentFileFolders(tx, []uint{parentID})
	if err != nil {
		return "", err
	}
	if len(parents) == 0 || parents[0].DeletedAt != 0 {
		return "", gorm.ErrRecordNotFound
	}
	return parents[0].LogicalPath, nil
}

// readCurrentFileFolders 按主键顺序保护已知目录，并读取当前状态，即使调用方已经建立快照。
func readCurrentFileFolders(tx *gorm.DB, ids []uint) ([]model.UploadFileFolder, error) {
	query := tx.Unscoped().Where("id IN ?", ids).Order("id ASC")
	var folders []model.UploadFileFolder
	if tx.Dialector.Name() != "mysql" {
		err := query.Find(&folders).Error
		return folders, err
	}
	if err := writeFolderPathGuard(tx, ids); err != nil {
		return nil, err
	}
	savepoint := "current_folders_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	if err := tx.SavePoint(savepoint).Error; err != nil {
		return nil, err
	}
	// 临时改写已知目录的非索引字段，让普通查询读到本事务写入的当前版本。
	marked := tx.Exec(`UPDATE upload_file_folders FORCE INDEX (PRIMARY)
		SET updated_by = updated_by ^ 1 WHERE id IN ? ORDER BY id ASC`, ids)
	if marked.Error != nil {
		return nil, marked.Error
	}
	if marked.RowsAffected > 0 {
		if err := query.Find(&folders).Error; err != nil {
			return nil, err
		}
	}
	if err := tx.RollbackTo(savepoint).Error; err != nil {
		return nil, err
	}
	for i := range folders {
		folders[i].UpdatedBy ^= 1
	}
	return folders, nil
}

// collectRestorableFolderAncestors 收集恢复目录所需的已删除祖先，并检测目录链异常。
func collectRestorableFolderAncestors(tx *gorm.DB, folderID uint, folderCache map[uint]model.UploadFileFolder, restoreSet map[uint]struct{}, requireFolders bool) error {
	if folderID == 0 {
		return nil
	}
	seen := make(map[uint]struct{})
	for currentID := folderID; currentID > 0; {
		if _, ok := seen[currentID]; ok {
			if !requireFolders {
				// 活动文件可能不会参与恢复，预查跳过异常目录链的子树遍历，由实际恢复状态决定是否报错。
				for id := range seen {
					delete(restoreSet, id)
				}
				return nil
			}
			return errors.New("folder parent cycle detected")
		}
		seen[currentID] = struct{}{}

		folder, ok := folderCache[currentID]
		if !ok {
			if err := tx.Unscoped().First(&folder, currentID).Error; err != nil {
				if !requireFolders && errors.Is(err, gorm.ErrRecordNotFound) {
					return nil
				}
				return e.NewBusinessError(e.NotFound)
			}
			folderCache[currentID] = folder
		}
		if folder.DeletedAt != 0 {
			restoreSet[folder.ID] = struct{}{}
		}
		currentID = folder.ParentID
	}
	return nil
}

// findByID 按 ID 查询未软删除的文件资源。
func (s *FileResourceService) findByID(id uint) (*model.UploadFiles, error) {
	uploadFile := model.NewUploadFiles()
	if s.db != nil {
		uploadFile.SetDB(s.db)
	}
	if err := uploadFile.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		log.Logger.Error("查询文件资源失败", zap.Error(err), zap.Uint("id", id))
		return nil, err
	}
	if uploadFile.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	return uploadFile, nil
}

// findByIDUnscoped 按 ID 查询文件资源，同时包含回收站记录。
func (s *FileResourceService) findByIDUnscoped(id uint) (*model.UploadFiles, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	var uploadFile model.UploadFiles
	if err := db.Unscoped().Where("id = ?", id).First(&uploadFile).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	if uploadFile.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	return &uploadFile, nil
}

// storageDriverByName 使用指定驱动名解析存储实例及其配置。
func (s *FileResourceService) storageDriverByName(ctx context.Context, driverName string) (filestorage.Driver, filestorage.Config, error) {
	if s.storageDriverResolver != nil {
		return s.storageDriverResolver(ctx, driverName)
	}
	return NewStorageDriverByName(ctx, driverName)
}

// activeStorageDriver 解析当前启用的存储驱动及其配置。
func (s *FileResourceService) activeStorageDriver(ctx context.Context) (filestorage.Driver, filestorage.Config, string, error) {
	if s.activeStorageResolver != nil {
		return s.activeStorageResolver(ctx)
	}
	return NewActiveStorageDriver(ctx)
}

// descendantFolderIDs 查出指定目录下所有未删除的后代目录 ID，不包含起始目录。
func (s *FileResourceService) descendantFolderIDs(folderID uint) ([]uint, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	if folderID == 0 {
		return nil, nil
	}
	if db.Dialector.Name() == "mysql" {
		var ids []uint
		err := db.Raw(`
			WITH RECURSIVE descendants AS (
				SELECT id FROM upload_file_folders WHERE parent_id = ? AND deleted_at = 0
				UNION ALL
				SELECT f.id
				FROM upload_file_folders f
				INNER JOIN descendants d ON f.parent_id = d.id
				WHERE f.deleted_at = 0
			)
			SELECT id FROM descendants
		`, folderID).Scan(&ids).Error
		if err == nil {
			return ids, nil
		}
		log.Logger.Warn("递归查询目录子级失败，回退到逐层查询", zap.Error(err), zap.Uint("folder_id", folderID))
	}
	var ids []uint
	current := []uint{folderID}
	for len(current) > 0 {
		var children []uint
		if err := db.Model(&model.UploadFileFolder{}).Where("parent_id IN ?", current).Pluck("id", &children).Error; err != nil {
			return nil, err
		}
		if len(children) == 0 {
			break
		}
		ids = append(ids, children...)
		current = children
	}
	return ids, nil
}

// listUploadFiles 按文件筛选条件查询分页记录和总数。
func (s *FileResourceService) listUploadFiles(params *form.FileResourceList, condition string, args []any) (int64, []*model.UploadFiles, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return 0, nil, err
	}
	query := db.Model(&model.UploadFiles{})
	isDeleted := uint8(0)
	if params.IsDeleted != nil {
		isDeleted = *params.IsDeleted
	}
	if isDeleted == global.Yes {
		query = query.Unscoped().Where("upload_files.deleted_at <> 0")
	}
	if condition != "" {
		query = query.Where(condition, args...)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil || total == 0 {
		return total, nil, err
	}
	page, perPage := params.Page, params.PerPage
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = global.PerPage
	}
	var rows []*model.UploadFiles
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return total, nil, err
	}
	s.fillReferenceCounts(rows)
	s.fillObjectReuseCounts(rows)
	return total, rows, nil
}

// fillReferenceCounts 批量统计业务引用数量并填充到文件列表。
func (s *FileResourceService) fillReferenceCounts(rows []*model.UploadFiles) {
	if len(rows) == 0 {
		return
	}
	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return
	}
	// 每个逻辑文件仍被业务记录引用的次数。
	type countRow struct {
		FileID uint  // 被业务引用的文件记录 ID
		Count  int64 // 指向该文件的业务引用数量
	}
	var counts []countRow
	if err := db.Model(&model.UploadFileReference{}).Select("file_id, COUNT(*) AS count").Where("file_id IN ?", ids).Group("file_id").Scan(&counts).Error; err != nil {
		return
	}
	countMap := make(map[uint]int64, len(counts))
	for _, item := range counts {
		countMap[item.FileID] = item.Count
	}
	for _, row := range rows {
		row.ReferenceCount = countMap[row.ID]
	}
}

// fillObjectReuseCounts 按物理对象统计关联的文件记录数并填充到文件列表。
func (s *FileResourceService) fillObjectReuseCounts(rows []*model.UploadFiles) {
	if len(rows) == 0 {
		return
	}
	objectIDs := make([]uint, 0, len(rows))
	seen := make(map[uint]struct{}, len(rows))
	for _, row := range rows {
		if row.FileObjectID == 0 {
			continue
		}
		if _, ok := seen[row.FileObjectID]; ok {
			continue
		}
		seen[row.FileObjectID] = struct{}{}
		objectIDs = append(objectIDs, row.FileObjectID)
	}
	if len(objectIDs) == 0 {
		return
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return
	}
	// 同一物理对象被多少条逻辑文件记录复用，计入回收站内的记录。
	type countRow struct {
		FileObjectID uint  // 被逻辑文件复用的物理对象 ID
		Count        int64 // 引用此对象的文件记录数，含回收站内记录
	}
	var counts []countRow
	if err := db.Unscoped().Model(&model.UploadFiles{}).Select("file_object_id, COUNT(*) AS count").Where("file_object_id IN ?", objectIDs).Group("file_object_id").Scan(&counts).Error; err != nil {
		return
	}
	countMap := make(map[uint]int64, len(counts))
	for _, item := range counts {
		countMap[item.FileObjectID] = item.Count
	}
	var objects []model.UploadFileObject
	if err := db.Where("id IN ?", objectIDs).Find(&objects).Error; err != nil {
		return
	}
	statusMap := make(map[uint]uint8, len(objects))
	for _, object := range objects {
		statusMap[object.ID] = object.Status
	}
	for _, row := range rows {
		row.ObjectReuseCount = countMap[row.FileObjectID]
		row.ObjectStatus = statusMap[row.FileObjectID]
	}
}

// fillUploaderNames 批量填充列表中每条文件资源的上传人昵称/账号。
func (s *FileResourceService) fillUploaderNames(result *resources.Collection) {
	if result == nil || len(result.Data) == 0 {
		return
	}
	uidSet := make(map[uint]struct{})
	for _, item := range result.Data {
		if r, ok := item.(*resources.FileResourceResources); ok && r.UID > 0 {
			uidSet[r.UID] = struct{}{}
		}
	}
	if len(uidSet) == 0 {
		return
	}
	uids := make([]uint, 0, len(uidSet))
	for uid := range uidSet {
		uids = append(uids, uid)
	}
	nameMap := s.queryUploaderNames(uids)
	for _, item := range result.Data {
		if r, ok := item.(*resources.FileResourceResources); ok {
			if info, exists := nameMap[r.UID]; exists {
				r.UploaderName = info.Nickname
				r.UploaderUsername = info.Username
			}
		}
	}
}

// fillSingleUploaderName 填充单条文件资源详情的上传人信息。
func (s *FileResourceService) fillSingleUploaderName(r *resources.FileResourceResources) {
	if r == nil || r.UID == 0 {
		return
	}
	nameMap := s.queryUploaderNames([]uint{r.UID})
	if info, exists := nameMap[r.UID]; exists {
		r.UploaderName = info.Nickname
		r.UploaderUsername = info.Username
	}
}

// uploaderInfo 保存文件列表展示所需的上传者账号名和昵称。
type uploaderInfo struct {
	Nickname string // 文件所属管理员的昵称
	Username string // 文件所属管理员的账号
}

// queryUploaderNames 批量查询上传者的用户名及昵称，供文件和目录展示使用。
func (s *FileResourceService) queryUploaderNames(uids []uint) map[uint]uploaderInfo {
	if len(uids) == 0 {
		return nil
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return nil
	}
	// 回填文件上传人时需要的管理员 ID、昵称和账号。
	type adminRow struct {
		ID       uint   // 用于关联文件所属人的管理员 ID
		Nickname string // 该管理员的显示昵称
		Username string // 该管理员的登录账号
	}
	var rows []adminRow
	if err := db.Model(&model.AdminUser{}).Where("id IN ?", uids).Find(&rows).Error; err != nil {
		return nil
	}
	result := make(map[uint]uploaderInfo, len(rows))
	for _, row := range rows {
		result[row.ID] = uploaderInfo{Nickname: row.Nickname, Username: row.Username}
	}
	return result
}

// dbOrDefault 获取文件资源服务绑定的数据库连接，未绑定时使用默认连接。
func (s *FileResourceService) dbOrDefault() (*gorm.DB, error) {
	if s.db != nil {
		return s.db, nil
	}
	return model.GetDB()
}
