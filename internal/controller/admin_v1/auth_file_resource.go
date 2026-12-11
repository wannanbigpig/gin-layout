package admin_v1

import (
	"context"
	stderrors "errors"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/jobs"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	pkgErrors "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// FileResourceController 文件资源管理控制器。
type FileResourceController struct {
	controller.Api // 复用管理接口的响应和身份读取方法。
}

// fileAuditMutationService 文件控制器写入资源并取得前后审计快照所需的服务接口。
type fileAuditMutationService interface {
	// UpdateFileWithAudit 修改文件属性，并返回更新结果及审计用的前后快照。
	UpdateFileWithAudit(params *form.FileUpdate) (any, service.FileAuditDiff[[]service.FileAuditSnapshot], error)
	// UpdateFolderWithAudit 更新目录属性，并返回目录详情及审计用的前后快照。
	UpdateFolderWithAudit(params *form.FileFolderUpdate, uid uint) (*resources.FileFolderResources, service.FileAuditDiff[*service.FileFolderAuditSnapshot], error)
	// MoveFolderWithAudit 将目录移至目标父目录，同时提供变更前后的目录快照。
	MoveFolderWithAudit(params *form.FileFolderMove, uid uint) (*resources.FileFolderResources, service.FileAuditDiff[*service.FileFolderAuditSnapshot], error)
	// MoveFilesWithAudit 批量移动文件，并返回移动结果及前后文件快照。
	MoveFilesWithAudit(params *form.FileMove) (*resources.FileMoveResult, service.FileAuditDiff[[]service.FileAuditSnapshot], error)
}

// newFileAuditMutationService 为文件和文件夹的编辑、移动操作创建能返回审计差异的服务。
var newFileAuditMutationService = func() fileAuditMutationService {
	return service.NewFileResourceService()
}

// newFileMultipartInitService 创建用于初始化分片上传的文件资源服务。
var newFileMultipartInitService = func() *service.FileResourceService {
	return service.NewFileResourceService()
}

// FolderStats 查询目录统计信息（文件数和子目录数）。
func (api FileResourceController) FolderStats(c *gin.Context) {
	query := form.NewFileFolderStatsForm()
	if err := validator.CheckQueryParams(c, &query); err != nil {
		return
	}
	result, err := service.NewFileResourceService().FolderStats(query.ID)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// NewFileResourceController 创建管理文件、目录及上传操作的控制器。
func NewFileResourceController() *FileResourceController {
	return &FileResourceController{}
}

// setFileAuditResult 将文件操作名称和执行结果写入当前请求的审计差异。
func setFileAuditResult(c *gin.Context, action string, result any) {
	middleware.SetAuditChangeDiff(c, nil, gin.H{
		"action": action,
		"result": result,
	})
}

// setFileAuditChange 将文件操作前后的快照写入当前请求的审计差异。
func setFileAuditChange(c *gin.Context, action string, before any, after any) {
	middleware.SetAuditChangeDiff(c,
		gin.H{"action": action, "value": before},
		gin.H{"action": action, "value": after},
	)
}

// fileAuditSummary 从文件资源中提取标识、名称、目录和可见性供审计记录使用。
func fileAuditSummary(file *resources.FileResourceResources) gin.H {
	if file == nil {
		return gin.H{}
	}
	return gin.H{
		"id":           file.ID,
		"uuid":         file.UUID,
		"display_name": file.DisplayName,
		"folder_id":    file.FolderID,
		"is_public":    file.IsPublic,
	}
}

// fileAuditBatchSummary 汇总本地批量上传的成功数、失败数及文件 ID。
func fileAuditBatchSummary(result *resources.FileLocalUploadBatchResult) gin.H {
	if result == nil {
		return gin.H{}
	}
	ids := make([]uint, 0, len(result.Items))
	for _, item := range result.Items {
		if item != nil {
			ids = append(ids, item.ID)
		}
	}
	return gin.H{"total": result.Total, "success": result.Success, "failed": result.Failed, "file_ids": ids}
}

// fileAuditCompleteBatchSummary 汇总批量直传确认结果和已生成的文件 ID。
func fileAuditCompleteBatchSummary(result *resources.FileUploadCompleteBatchResult) gin.H {
	if result == nil {
		return gin.H{}
	}
	ids := make([]uint, 0, len(result.Items))
	for _, item := range result.Items {
		if item != nil && item.Data != nil {
			ids = append(ids, item.Data.ID)
		}
	}
	return gin.H{"total": result.Total, "success": result.Success, "failed": result.Failed, "file_ids": ids}
}

// List 分页查询文件资源列表。
func (api FileResourceController) List(c *gin.Context) {
	params := form.NewFileResourceListQuery()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	if !api.allowHiddenFolders(c, params.IncludeHidden) {
		return
	}
	if params.ArticleAttachable == global.Yes {
		user := api.GetCurrentAdminUserSnapshot(c)
		if user == nil {
			api.FailCode(c, pkgErrors.NotLogin)
			return
		}
		params.AttachmentOwnerID = user.ID
		params.IsDeleted = new(uint8)
	}

	result, err := service.NewFileResourceService().List(params)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// allowHiddenFolders 在显式请求包含隐藏目录时校验额外权限，失败时写入错误响应。
func (api FileResourceController) allowHiddenFolders(c *gin.Context, includeHidden *uint8) bool {
	if includeHidden == nil || *includeHidden != global.Yes {
		return true
	}
	user := api.GetCurrentAdminUserSnapshot(c)
	if user == nil {
		api.FailCode(c, pkgErrors.NotLogin)
		return false
	}
	if user.ID == global.SuperAdminId || user.IsSuperAdmin == global.Yes {
		return true
	}
	if err := service.NewFileResourceService().CheckHiddenFoldersPermission(c.Request.Context(), user.ID); err != nil {
		api.Err(c, err)
		return false
	}
	return true
}

// UploadOptions 返回当前用户执行上传所需的最小能力配置。
func (api FileResourceController) UploadOptions(c *gin.Context) {
	result, err := service.NewFileResourceService().UploadOptions(c.Request.Context())
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// Export 异步导出文件资源 CSV，提交到队列后返回任务信息。
func (api FileResourceController) Export(c *gin.Context) {
	params := form.NewFileResourceListQuery()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	if !api.allowHiddenFolders(c, params.IncludeHidden) {
		return
	}
	payload := map[string]any{
		"origin_name":       params.OriginName,
		"uuid":              params.UUID,
		"mime_type":         params.MimeType,
		"file_type":         params.FileType,
		"is_public":         params.IsPublic,
		"folder_id":         params.FolderID,
		"include_subfolder": params.IncludeSubfolder,
		"include_hidden":    params.IncludeHidden,
		"storage_driver":    params.StorageDriver,
		"storage_status":    params.StorageStatus,
		"is_referenced":     params.IsReferenced,
		"is_deleted":        params.IsDeleted,
		"uid":               params.UID,
		"start_time":        params.StartTime,
		"end_time":          params.EndTime,
		"limit":             params.Limit,
	}

	submitAsyncExport(api.Api, c, asyncExportRequest{
		taskCode:  jobs.TypeExportFileList,
		queueName: jobs.ExportFileListQueue,
		payload:   payload,
		hasRows: func(ctx context.Context) (bool, error) {
			return service.NewFileResourceService().HasFileListExportRows(ctx, params)
		},
	})
}

// Detail 查询文件资源详情。
func (api FileResourceController) Detail(c *gin.Context) {
	query := form.NewFileResourceIDForm()
	if err := validator.CheckQueryParams(c, &query); err != nil {
		return
	}

	detail, err := service.NewFileResourceService().Detail(query.ID)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, detail)
}

// Update 更新文件资源展示信息。
func (api FileResourceController) Update(c *gin.Context) {
	params := form.NewFileUpdateForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}

	result, diff, err := newFileAuditMutationService().UpdateFileWithAudit(params)
	if err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditChange(c, "update_file", diff.Before, diff.After)
	api.Success(c, result)
}

// Delete 删除文件资源。
func (api FileResourceController) Delete(c *gin.Context) {
	params := form.NewFileDeleteForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}

	if err := service.NewFileResourceService().Delete(
		params.ID, api.GetCurrentUserID(c), params.DeletedReason, params.Force == 1,
	); err != nil {
		api.respondFileOperationError(c, err)
		return
	}
	setFileAuditResult(c, "delete_file", gin.H{
		"id":             params.ID,
		"deleted_reason": params.DeletedReason,
		"force":          params.Force,
	})
	api.Success(c, nil)
}

// BatchDelete 将指定文件批量移入回收站，并记录操作结果。
func (api FileResourceController) BatchDelete(c *gin.Context) {
	params := form.NewFileBatchDeleteForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}

	result, err := service.NewFileResourceService().BatchDelete(
		params.IDs, api.GetCurrentUserID(c), params.DeletedReason, params.Force == 1,
	)
	if err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditResult(c, "batch_delete_files", result)
	api.Success(c, result)
}

// TrashList 按筛选条件分页返回回收站中的文件。
func (api FileResourceController) TrashList(c *gin.Context) {
	params := form.NewFileResourceListQuery()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	if !api.allowHiddenFolders(c, params.IncludeHidden) {
		return
	}
	deleted := uint8(1)
	params.IsDeleted = &deleted
	result, err := service.NewFileResourceService().List(params)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// Restore 从回收站恢复指定文件并记录审计结果。
func (api FileResourceController) Restore(c *gin.Context) {
	params := form.NewFileResourceIDForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	if err := service.NewFileResourceService().Restore(params.ID); err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditResult(c, "restore_file", gin.H{"id": params.ID})
	api.Success(c, nil)
}

// Destroy 永久删除指定回收站文件并记录审计结果。
func (api FileResourceController) Destroy(c *gin.Context) {
	params := form.NewFileResourceIDForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	if err := service.NewFileResourceService().DestroyFromTrash(params.ID); err != nil {
		api.respondFileOperationError(c, err)
		return
	}
	setFileAuditResult(c, "destroy_file", gin.H{"id": params.ID})
	api.Success(c, nil)
}

// BatchRestore 批量恢复回收站文件并返回处理结果。
func (api FileResourceController) BatchRestore(c *gin.Context) {
	params := form.NewFileBatchRestoreForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	if err := service.NewFileResourceService().BatchRestore(params.IDs); err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditResult(c, "batch_restore_files", gin.H{"ids": params.IDs})
	api.Success(c, nil)
}

// BatchDestroy 批量永久删除回收站文件并返回处理结果。
func (api FileResourceController) BatchDestroy(c *gin.Context) {
	params := form.NewFileBatchDestroyForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, err := service.NewFileResourceService().BatchDestroy(params.IDs)
	if err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditResult(c, "batch_destroy_files", result)
	api.Success(c, result)
}

// References 按文件及引用方条件分页查询业务引用记录。
func (api FileResourceController) References(c *gin.Context) {
	params := form.NewFileReferenceListQuery()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	result, err := service.NewFileResourceService().References(params)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// FolderTree 返回文件目录树，按请求选项决定是否包含隐藏目录。
func (api FileResourceController) FolderTree(c *gin.Context) {
	params := form.NewFileFolderTreeForm()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	if !api.allowHiddenFolders(c, params.IncludeHidden) {
		return
	}
	includeHidden := params.IncludeHidden != nil && *params.IncludeHidden == global.Yes
	result, err := service.NewFileResourceService().FolderTree(includeHidden)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// FolderCreate 创建文件目录并记录创建结果。
func (api FileResourceController) FolderCreate(c *gin.Context) {
	params := form.NewFileFolderCreateForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, err := service.NewFileResourceService().CreateFolder(params, api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditResult(c, "create_file_folder", result)
	api.Success(c, result)
}

// FolderUpdate 更新文件目录属性并记录变更前后的快照。
func (api FileResourceController) FolderUpdate(c *gin.Context) {
	params := form.NewFileFolderUpdateForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, diff, err := newFileAuditMutationService().UpdateFolderWithAudit(params, api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditChange(c, "update_file_folder", diff.Before, diff.After)
	api.Success(c, result)
}

// FolderDelete 删除指定目录，遇到文件引用冲突时返回引用明细。
func (api FileResourceController) FolderDelete(c *gin.Context) {
	params := form.NewFileFolderDeleteForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	if err := service.NewFileResourceService().DeleteFolder(params.ID, api.GetCurrentUserID(c), params.DeletedReason); err != nil {
		var referencedErr *service.FileReferencedDeleteError
		if stderrors.As(err, &referencedErr) {
			message := "文件存在引用，不能删除"
			businessErr := referencedErr.BusinessError()
			if businessErr != nil {
				message = businessErr.GetMessage()
			}
			api.Fail(c, pkgErrors.FileReferenced, message, gin.H{"references": referencedErr.References})
			return
		}
		api.Err(c, err)
		return
	}
	setFileAuditResult(c, "delete_file_folder", gin.H{"id": params.ID, "deleted_reason": params.DeletedReason})
	api.Success(c, nil)
}

// FolderMove 将目录移至目标父目录并记录前后快照。
func (api FileResourceController) FolderMove(c *gin.Context) {
	params := form.NewFileFolderMoveForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, diff, err := newFileAuditMutationService().MoveFolderWithAudit(params, api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditChange(c, "move_file_folder", diff.Before, diff.After)
	api.Success(c, result)
}

// Move 将指定文件移到目标目录并记录变更结果。
func (api FileResourceController) Move(c *gin.Context) {
	params := form.NewFileMoveForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, diff, err := newFileAuditMutationService().MoveFilesWithAudit(params)
	if err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditChange(c, "move_files", diff.Before, gin.H{"files": diff.After, "result": result})
	api.Success(c, result)
}

// UploadLocal 接收表单中的上传文件，单文件返回资源详情，多文件返回批量结果。
func (api FileResourceController) UploadLocal(c *gin.Context) {
	params := form.NewFileLocalUploadForm()
	if err := c.ShouldBind(params); err != nil {
		validator.ResponseError(c, err)
		return
	}
	multipartForm, err := c.MultipartForm()
	if err != nil {
		api.FailCode(c, pkgErrors.InvalidParameter)
		return
	}
	files := multipartForm.File["files"]
	result, err := service.NewFileResourceService().UploadLocal(files, params, api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditResult(c, "upload_files", fileAuditBatchSummary(result))
	if len(files) <= 1 {
		if result != nil && len(result.Items) > 0 {
			api.Success(c, result.Items[0])
			return
		}
		api.Success(c, nil)
		return
	}
	api.Success(c, result)
}

// UploadCredential 为当前用户申请单个文件的直传凭证。
func (api FileResourceController) UploadCredential(c *gin.Context) {
	params := form.NewFileUploadCredentialForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, err := service.NewFileResourceService().UploadCredential(params, api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// UploadCredentialBatch 为当前用户批量申请文件直传凭证。
func (api FileResourceController) UploadCredentialBatch(c *gin.Context) {
	params := form.NewFileUploadCredentialBatchForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, err := service.NewFileResourceService().UploadCredentialBatch(params, api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// UploadComplete 使用完成令牌确认当前用户的直传文件，并记录文件摘要。
func (api FileResourceController) UploadComplete(c *gin.Context) {
	params := form.NewFileUploadCompleteForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, err := service.NewFileResourceService().CompleteDirectUploadWithContext(c.Request.Context(), params, api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditResult(c, "complete_direct_upload", fileAuditSummary(result))
	api.Success(c, result)
}

// UploadCompleteBatch 批量确认当前用户的直传文件，并记录成功数及失败数。
func (api FileResourceController) UploadCompleteBatch(c *gin.Context) {
	params := form.NewFileUploadCompleteBatchForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, err := service.NewFileResourceService().CompleteDirectUploadBatchWithContext(c.Request.Context(), params, api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditResult(c, "complete_direct_upload_batch", fileAuditCompleteBatchSummary(result))
	api.Success(c, result)
}

// MultipartInit 分片上传初始化。
func (api FileResourceController) MultipartInit(c *gin.Context) {
	params := form.NewFileMultipartInitForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, err := newFileMultipartInitService().MultipartInit(params, api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// MultipartComplete 分片上传完成。
func (api FileResourceController) MultipartComplete(c *gin.Context) {
	params := form.NewFileMultipartCompleteForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, err := service.NewFileResourceService().MultipartCompleteWithContext(c.Request.Context(), params, api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditResult(c, "complete_multipart_upload", fileAuditSummary(result))
	api.Success(c, result)
}

// MultipartAbort 分片上传中止。
func (api FileResourceController) MultipartAbort(c *gin.Context) {
	params := form.NewFileMultipartAbortForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	if err := service.NewFileResourceService().MultipartAbort(c.Request.Context(), params, api.GetCurrentUserID(c)); err != nil {
		api.Err(c, err)
		return
	}
	setFileAuditResult(c, "abort_multipart_upload", gin.H{"status": "aborted"})
	api.Success(c, nil)
}

// respondFileOperationError 遇到文件引用冲突时附上引用明细，其他错误由统一响应处理。
func (api FileResourceController) respondFileOperationError(c *gin.Context, err error) {
	var referencedErr *service.FileReferencedDeleteError
	if stderrors.As(err, &referencedErr) {
		message := "文件存在引用，不能删除"
		businessErr := referencedErr.BusinessError()
		if businessErr != nil {
			message = businessErr.GetMessage()
		}
		api.Fail(c, pkgErrors.FileReferenced, message, gin.H{"references": referencedErr.References})
		return
	}
	api.Err(c, err)
}
