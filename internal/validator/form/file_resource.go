package form

import "encoding/json"

// FileTypeFilter 支持列表接口按一个或多个数字文件分类筛选。
type FileTypeFilter []int

// UnmarshalJSON 解析单个分类编号或分类编号数组，查询字符串使用逗号分隔。
func (f *FileTypeFilter) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '[' {
		return json.Unmarshal(data, (*[]int)(f))
	}
	var value *int
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if value == nil {
		*f = nil
	} else {
		*f = FileTypeFilter{*value}
	}
	return nil
}

// FileResourceList 文件资源列表查询参数。
type FileResourceList struct {
	Paginate                         // 查询页码和每页条数
	OriginName        string         `form:"origin_name" json:"origin_name" binding:"omitempty"`                                       // 上传文件的原始名称
	UUID              string         `form:"uuid" json:"uuid" binding:"omitempty"`                                                     // 逻辑文件的访问标识
	MimeType          string         `form:"mime_type" json:"mime_type" binding:"omitempty"`                                           // 文件的 MIME 类型
	FileType          FileTypeFilter `form:"file_type" json:"file_type" collection_format:"csv" binding:"omitempty,dive,min=1,max=10"` // 文件类型可用逗号分隔多个值，1=图片，2=PDF 文档，3=文字文档，4=电子表格，5=演示文稿，6=压缩包，7=文本，8=音频，9=视频，10=其他
	IsPublic          *uint8         `form:"is_public" json:"is_public" binding:"omitempty,oneof=0 1"`                                 // 文件可见性，0=私有，1=公开
	FolderID          *uint          `form:"folder_id" json:"folder_id" binding:"omitempty"`                                           // 按所属目录筛选，0=根目录；省略时不按目录筛选
	IncludeSubfolder  uint8          `form:"include_subfolder" json:"include_subfolder" binding:"omitempty,oneof=0 1"`                 // 目录范围，0=仅当前目录，1=包含子目录
	StorageDriver     string         `form:"storage_driver" json:"storage_driver" binding:"omitempty,max=20,storage_driver"`           // 存储驱动注册名，内置 local=本地存储，aliyun_oss=阿里云 OSS
	StorageStatus     uint8          `form:"storage_status" json:"storage_status" binding:"omitempty,oneof=3 4"`                       // 按存储状态筛选，0=不限，3=已存储，4=物理删除失败
	IncludeHidden     *uint8         `form:"include_hidden" json:"include_hidden" binding:"omitempty,oneof=0 1"`                       // 隐藏目录，0=排除，1=包含
	IsReferenced      *uint8         `form:"is_referenced" json:"is_referenced" binding:"omitempty,oneof=0 1"`                         // 业务引用，0=无引用，1=有引用
	IsDeleted         *uint8         `form:"is_deleted" json:"is_deleted" binding:"omitempty,oneof=0 1"`                               // 记录范围，0=正常文件，1=回收站文件
	UID               uint           `form:"uid" json:"uid" binding:"omitempty,gt=0"`                                                  // 按上传者的管理员 ID 筛选
	ArticleAttachable uint8          `form:"article_attachable" json:"article_attachable" binding:"omitempty,oneof=1"`                 // 1=仅查询当前用户可新绑定到文章的文件
	AttachmentOwnerID uint           `form:"-" json:"-"`                                                                               // 服务端注入的当前用户 ID，仅文章附件选择器使用
	StartTime         string         `form:"start_time" json:"start_time" binding:"omitempty"`                                         // 筛选时间范围的起点
	EndTime           string         `form:"end_time" json:"end_time" binding:"omitempty"`                                             // 筛选时间范围的终点
	// Limit 仅在导出场景生效，控制单次导出最多记录数。
	Limit int `form:"limit" json:"limit" binding:"omitempty,min=1,max=50000"`
}

// NewFileResourceListQuery 创建文件资源列表的筛选参数。
func NewFileResourceListQuery() *FileResourceList {
	return &FileResourceList{}
}

// FileResourceID 文件资源 ID 参数。
type FileResourceID struct {
	ID            uint   `form:"id" json:"id" binding:"required,gt=0"`                             // 文件 ID
	DeletedReason string `form:"deleted_reason" json:"deleted_reason" binding:"omitempty,max=255"` // 移入回收站时记录的删除原因
}

// NewFileResourceIDForm 创建按文件资源 ID 定位记录的请求参数。
func NewFileResourceIDForm() *FileResourceID {
	return &FileResourceID{}
}

// FileDelete 软删除文件，force=1 时允许保留业务引用并移入回收站。
type FileDelete struct {
	FileResourceID       // 要删除的逻辑文件 ID 及删除原因
	Force          uint8 `form:"force" json:"force" binding:"omitempty,oneof=0 1"` // 有关联引用时的删除策略，0=拒绝删除，1=保留引用并移入回收站
}

// NewFileDeleteForm 创建将单个文件移入回收站的请求表单。
func NewFileDeleteForm() *FileDelete { return &FileDelete{} }

// FileBatchDelete 将多条文件资源移入回收站的请求。
type FileBatchDelete struct {
	Force         uint8  `form:"force" json:"force" binding:"omitempty,oneof=0 1"`                 // 有关联引用时的删除策略，0=拒绝删除，1=保留引用并移入回收站
	IDs           []uint `form:"ids" json:"ids" binding:"required,min=1,dive,gt=0"`                // 操作涉及的记录 ID 列表
	DeletedReason string `form:"deleted_reason" json:"deleted_reason" binding:"omitempty,max=255"` // 移入回收站时记录的删除原因
}

// NewFileBatchDeleteForm 创建按文件 ID 批量移入回收站的请求表单。
func NewFileBatchDeleteForm() *FileBatchDelete {
	return &FileBatchDelete{}
}

// FileFolderCreate 在指定父目录下创建文件目录的请求。
type FileFolderCreate struct {
	ParentID uint   `form:"parent_id" json:"parent_id" binding:"omitempty"` // 上级目录 ID，0=根目录
	Name     string `form:"name" json:"name" binding:"required,max=120"`    // 文件目录名称
}

// NewFileFolderCreateForm 创建新增文件目录的请求表单。
func NewFileFolderCreateForm() *FileFolderCreate {
	return &FileFolderCreate{}
}

// FileFolderUpdate 修改文件目录名称的请求。
type FileFolderUpdate struct {
	ID   uint   `form:"id" json:"id" binding:"required,gt=0"`        // 文件目录 ID
	Name string `form:"name" json:"name" binding:"required,max=120"` // 文件目录名称
}

// NewFileFolderUpdateForm 创建更新文件目录属性的请求表单。
func NewFileFolderUpdateForm() *FileFolderUpdate {
	return &FileFolderUpdate{}
}

// FileFolderDelete 确认删除指定文件目录并记录删除原因的请求。
type FileFolderDelete struct {
	ID            uint   `form:"id" json:"id" binding:"required,gt=0"`                             // 文件目录 ID
	DeletedReason string `form:"deleted_reason" json:"deleted_reason" binding:"omitempty,max=255"` // 移入回收站时记录的删除原因
	Confirm       uint8  `form:"confirm" json:"confirm" binding:"required,oneof=1"`                // 删除确认，1=确认删除目录
}

// NewFileFolderDeleteForm 创建删除文件目录的请求表单。
func NewFileFolderDeleteForm() *FileFolderDelete {
	return &FileFolderDelete{}
}

// FileFolderStats 查询指定文件目录统计数据的请求。
type FileFolderStats struct {
	ID uint `form:"id" json:"id" binding:"required,gt=0"` // 文件目录 ID
}

// NewFileFolderStatsForm 创建查询指定文件目录统计信息的参数。
func NewFileFolderStatsForm() *FileFolderStats {
	return &FileFolderStats{}
}

// FileFolderMove 将文件目录迁移到新父目录的请求。
type FileFolderMove struct {
	ID             uint `form:"id" json:"id" binding:"required,gt=0"`                         // 文件目录 ID
	ParentID       uint `form:"parent_id" json:"parent_id" binding:"omitempty"`               // 上级目录 ID，0=根目录
	TargetParentID uint `form:"target_parent_id" json:"target_parent_id" binding:"omitempty"` // 移动后所属的上级目录 ID，0=根目录
}

// NewFileFolderMoveForm 创建将文件目录移动到目标父目录的请求表单。
func NewFileFolderMoveForm() *FileFolderMove {
	return &FileFolderMove{}
}

// FileUpdate 修改文件资源显示名称的请求。
type FileUpdate struct {
	ID         uint   `form:"id" json:"id" binding:"required,gt=0"`                      // 文件 ID
	OriginName string `form:"origin_name" json:"origin_name" binding:"required,max=255"` // 上传文件的原始名称
}

// NewFileUpdateForm 创建修改文件展示信息的请求表单。
func NewFileUpdateForm() *FileUpdate {
	return &FileUpdate{}
}

// FileMove 将指定文件资源移入目标目录的请求。
type FileMove struct {
	IDs      []uint `form:"ids" json:"ids" binding:"required,dive,gt=0"`    // 操作涉及的记录 ID 列表
	FolderID uint   `form:"folder_id" json:"folder_id" binding:"omitempty"` // 所属目录 ID，0=根目录
}

// NewFileMoveForm 创建将指定文件移到目标目录的请求表单。
func NewFileMoveForm() *FileMove {
	return &FileMove{}
}

// FileFolderTree 文件目录树查询参数。
type FileFolderTree struct {
	IncludeHidden *uint8 `form:"include_hidden" json:"include_hidden" binding:"omitempty,oneof=0 1"` // 隐藏目录，0=排除，1=包含
}

// NewFileFolderTreeForm 创建查询文件目录树及隐藏目录的参数。
func NewFileFolderTreeForm() *FileFolderTree {
	return &FileFolderTree{}
}

// FileLocalUpload 随本地上传文件提交的目录、可见性和业务场景。
type FileLocalUpload struct {
	FolderID    uint   `form:"folder_id" json:"folder_id" binding:"omitempty"`              // 所属目录 ID，0=根目录
	IsPublic    uint8  `form:"is_public" json:"is_public" binding:"omitempty,oneof=0 1"`    // 文件可见性，0=私有，1=公开
	UploadScene string `form:"upload_scene" json:"upload_scene" binding:"omitempty,max=60"` // 随文件记录保存的业务场景标识
}

// NewFileLocalUploadForm 创建本地上传表单，文件可见性默认为私有。
func NewFileLocalUploadForm() *FileLocalUpload {
	return &FileLocalUpload{IsPublic: 0}
}

// FileUploadCredential 初始化单个直传会话，申请凭证时声明文件属性和目标位置。
type FileUploadCredential struct {
	FolderID    uint   `form:"folder_id" json:"folder_id" binding:"omitempty"`                        // 所属目录 ID，0=根目录
	FileName    string `form:"file_name" json:"file_name" binding:"omitempty,max=255"`                // 文件名称
	OriginName  string `form:"origin_name" json:"origin_name" binding:"required,max=255"`             // 上传文件的原始名称
	MimeType    string `form:"mime_type" json:"mime_type" binding:"required,max=100"`                 // 申请上传时声明的 MIME 类型
	Size        int64  `form:"size" json:"size" binding:"required,gt=0"`                              // 文件大小，单位为字节
	Hash        string `form:"hash" json:"hash" binding:"required,len=64"`                            // 客户端声明的文件 SHA-256 摘要，用于服务端核验文件内容
	IsPublic    uint8  `form:"is_public" json:"is_public" binding:"omitempty,oneof=0 1"`              // 文件可见性，0=私有，1=公开
	UploadScene string `form:"upload_scene" json:"upload_scene" binding:"omitempty,max=60"`           // 写入本次直传会话的业务场景标识
	Driver      string `form:"driver" json:"driver" binding:"omitempty,max=20,storage_direct_driver"` // 需选支持直传的注册驱动，内置 aliyun_oss=阿里云 OSS
}

// NewFileUploadCredentialForm 创建申请单个文件直传凭证的表单，默认私有。
func NewFileUploadCredentialForm() *FileUploadCredential {
	return &FileUploadCredential{IsPublic: 0}
}

// FileUploadCredentialBatch 为多份文件申请直传凭证，提供整批默认参数。
type FileUploadCredentialBatch struct {
	IsPublic    uint8                           `form:"is_public" json:"is_public" binding:"omitempty,oneof=0 1"`              // 文件可见性，0=私有，1=公开
	UploadScene string                          `form:"upload_scene" json:"upload_scene" binding:"omitempty,max=60"`           // 批次默认场景，单项可单独指定
	Driver      string                          `form:"driver" json:"driver" binding:"omitempty,max=20,storage_direct_driver"` // 需选支持直传的注册驱动，内置 aliyun_oss=阿里云 OSS
	Items       []FileUploadCredentialBatchItem `form:"items" json:"items" binding:"required,min=1,dive"`                      // 每个待申请上传凭证的文件参数
}

// FileUploadCredentialBatchItem 单个文件的直传凭证申请，用客户端标识关联批量结果。
type FileUploadCredentialBatchItem struct {
	ClientID    string `form:"client_id" json:"client_id" binding:"required,max=100"`                 // 调用方提供的条目标识，批量处理结果会回传
	FolderID    uint   `form:"folder_id" json:"folder_id" binding:"omitempty"`                        // 所属目录 ID，0=根目录
	FileName    string `form:"file_name" json:"file_name" binding:"omitempty,max=255"`                // 文件名称
	OriginName  string `form:"origin_name" json:"origin_name" binding:"required,max=255"`             // 上传文件的原始名称
	MimeType    string `form:"mime_type" json:"mime_type" binding:"required,max=100"`                 // 申请上传时声明的 MIME 类型
	Size        int64  `form:"size" json:"size" binding:"required,gt=0"`                              // 文件大小，单位为字节
	Hash        string `form:"hash" json:"hash" binding:"required,len=64"`                            // 客户端声明的文件 SHA-256 摘要，用于服务端核验文件内容
	IsPublic    *uint8 `form:"is_public" json:"is_public" binding:"omitempty,oneof=0 1"`              // 文件可见性，0=私有，1=公开
	UploadScene string `form:"upload_scene" json:"upload_scene" binding:"omitempty,max=60"`           // 当前文件的场景，省略时沿用批次默认值
	Driver      string `form:"driver" json:"driver" binding:"omitempty,max=20,storage_direct_driver"` // 需选支持直传的注册驱动，内置 aliyun_oss=阿里云 OSS
}

// NewFileUploadCredentialBatchForm 创建批量申请直传凭证的表单，默认私有。
func NewFileUploadCredentialBatchForm() *FileUploadCredentialBatch {
	return &FileUploadCredentialBatch{IsPublic: 0}
}

// FileUploadComplete 使用服务端签发的完成令牌确认一次直传上传。
type FileUploadComplete struct {
	CompleteToken string `form:"complete_token" json:"complete_token" binding:"required,max=128"`                       // 服务端签发的上传会话凭证，用于核对会话和文件元数据
	FolderID      uint   `form:"folder_id" json:"folder_id" binding:"omitempty"`                                        // 兼容客户端的目录字段，完成上传时采用服务端会话指定的目录
	Reuse         bool   `form:"reuse" json:"reuse" binding:"omitempty"`                                                // 兼容字段，是否复用物理对象由服务端会话决定
	FileObjectID  uint   `form:"file_object_id" json:"file_object_id" binding:"omitempty,gt=0"`                         // 兼容字段，复用的物理对象 ID 取自服务端会话
	OriginName    string `form:"origin_name" json:"origin_name" binding:"omitempty,max=255"`                            // 兼容字段，原始名称以直传会话记录为准
	DisplayName   string `form:"display_name" json:"display_name" binding:"omitempty,max=255"`                          // 可选展示名称，省略时使用处理重名后的原始名称
	Name          string `form:"name" json:"name" binding:"omitempty,max=255"`                                          // 可选文件记录名，省略时取对象键的末段
	Size          uint   `form:"size" json:"size" binding:"omitempty"`                                                  // 兼容字段，实际字节数按服务端会话和存储对象核验
	Ext           string `form:"ext" json:"ext" binding:"omitempty,max=20"`                                             // 可选展示扩展名，省略时从文件名或对象键推断
	Hash          string `form:"hash" json:"hash" binding:"omitempty,len=64"`                                           // 兼容字段，完成上传采用服务端会话记录的文件哈希
	UUID          string `form:"uuid" json:"uuid" binding:"omitempty,len=32"`                                           // 可选的 32 字符文件标识，省略时由服务端生成
	MimeType      string `form:"mime_type" json:"mime_type" binding:"omitempty,max=100"`                                // 兼容字段，服务端使用会话记录并校验文件内容类型
	FileType      uint8  `form:"file_type" json:"file_type" binding:"omitempty,oneof=1 2 3 4 5 6 7 8 9 10"`             // 1=图片，2=PDF 文档，3=文字文档，4=电子表格，5=演示文稿，6=压缩包，7=文本，8=音频，9=视频，10=其他
	IsPublic      uint8  `form:"is_public" json:"is_public" binding:"omitempty,oneof=0 1"`                              // 兼容字段，0=私有，1=公开；完成上传时以服务端会话为准
	StorageDriver string `form:"storage_driver" json:"storage_driver" binding:"omitempty,max=20,storage_direct_driver"` // 兼容字段，实际驱动取自服务端会话
	Driver        string `form:"driver" json:"driver" binding:"omitempty,max=20,storage_direct_driver"`                 // 需选支持直传的注册驱动，内置 aliyun_oss=阿里云 OSS
	Bucket        string `form:"bucket" json:"bucket" binding:"omitempty,max=128"`                                      // 兼容字段，实际存储桶取自服务端会话
	ObjectKey     string `form:"object_key" json:"object_key" binding:"omitempty,max=512"`                              // 兼容字段，实际对象键取自服务端会话
	ETag          string `form:"etag" json:"etag" binding:"omitempty,max=128"`                                          // 存储服务返回的对象实体标签
	UploadScene   string `form:"upload_scene" json:"upload_scene" binding:"omitempty,max=60"`                           // 兼容字段，实际保存的是申请凭证时写入会话的场景
}

// NewFileUploadCompleteForm 创建用完成令牌确认一次直传的表单。
func NewFileUploadCompleteForm() *FileUploadComplete {
	return &FileUploadComplete{IsPublic: 0}
}

// FileUploadCompleteBatch 批量确认直传会话的请求。
type FileUploadCompleteBatch struct {
	IsPublic    uint8                         `form:"is_public" json:"is_public" binding:"omitempty,oneof=0 1"`              // 文件可见性，0=私有，1=公开
	UploadScene string                        `form:"upload_scene" json:"upload_scene" binding:"omitempty,max=60"`           // 兼容客户端的批次场景，完成上传以各文件的服务端会话为准
	Driver      string                        `form:"driver" json:"driver" binding:"omitempty,max=20,storage_direct_driver"` // 需选支持直传的注册驱动，内置 aliyun_oss=阿里云 OSS
	Items       []FileUploadCompleteBatchItem `form:"items" json:"items" binding:"required,min=1,dive"`                      // 每个待确认文件的完成凭证与元数据
}

// FileUploadCompleteBatchItem 通过客户端标识和完成令牌关联单项上传结果。
type FileUploadCompleteBatchItem struct {
	ClientID      string `form:"client_id" json:"client_id" binding:"required,max=100"`                                 // 调用方提供的条目标识，批量处理结果会回传
	CompleteToken string `form:"complete_token" json:"complete_token" binding:"required,max=128"`                       // 服务端签发的上传会话凭证，用于核对会话和文件元数据
	FolderID      uint   `form:"folder_id" json:"folder_id" binding:"omitempty"`                                        // 兼容客户端的目录字段，完成上传时采用服务端会话指定的目录
	Reuse         bool   `form:"reuse" json:"reuse" binding:"omitempty"`                                                // 兼容字段，是否复用物理对象由服务端会话决定
	FileObjectID  uint   `form:"file_object_id" json:"file_object_id" binding:"omitempty,gt=0"`                         // 兼容字段，复用的物理对象 ID 取自服务端会话
	OriginName    string `form:"origin_name" json:"origin_name" binding:"omitempty,max=255"`                            // 兼容字段，原始名称以直传会话记录为准
	DisplayName   string `form:"display_name" json:"display_name" binding:"omitempty,max=255"`                          // 可选展示名称，省略时使用处理重名后的原始名称
	Name          string `form:"name" json:"name" binding:"omitempty,max=255"`                                          // 可选文件记录名，省略时取对象键的末段
	Size          uint   `form:"size" json:"size" binding:"omitempty"`                                                  // 兼容字段，实际字节数按服务端会话和存储对象核验
	Ext           string `form:"ext" json:"ext" binding:"omitempty,max=20"`                                             // 可选展示扩展名，省略时从文件名或对象键推断
	Hash          string `form:"hash" json:"hash" binding:"omitempty,len=64"`                                           // 兼容字段，完成上传采用服务端会话记录的文件哈希
	UUID          string `form:"uuid" json:"uuid" binding:"omitempty,len=32"`                                           // 可选的 32 字符文件标识，省略时由服务端生成
	MimeType      string `form:"mime_type" json:"mime_type" binding:"omitempty,max=100"`                                // 兼容字段，服务端使用会话记录并校验文件内容类型
	FileType      uint8  `form:"file_type" json:"file_type" binding:"omitempty,oneof=1 2 3 4 5 6 7 8 9 10"`             // 1=图片，2=PDF 文档，3=文字文档，4=电子表格，5=演示文稿，6=压缩包，7=文本，8=音频，9=视频，10=其他
	IsPublic      *uint8 `form:"is_public" json:"is_public" binding:"omitempty,oneof=0 1"`                              // 兼容字段，0=私有，1=公开；完成上传时以服务端会话为准
	StorageDriver string `form:"storage_driver" json:"storage_driver" binding:"omitempty,max=20,storage_direct_driver"` // 兼容字段，实际驱动取自服务端会话
	Driver        string `form:"driver" json:"driver" binding:"omitempty,max=20,storage_direct_driver"`                 // 需选支持直传的注册驱动，内置 aliyun_oss=阿里云 OSS
	Bucket        string `form:"bucket" json:"bucket" binding:"omitempty,max=128"`                                      // 兼容字段，实际存储桶取自服务端会话
	ObjectKey     string `form:"object_key" json:"object_key" binding:"omitempty,max=512"`                              // 兼容字段，实际对象键取自服务端会话
	ETag          string `form:"etag" json:"etag" binding:"omitempty,max=128"`                                          // 存储服务返回的对象实体标签
	UploadScene   string `form:"upload_scene" json:"upload_scene" binding:"omitempty,max=60"`                           // 兼容字段，实际保存的是申请凭证时写入会话的场景
}

// NewFileUploadCompleteBatchForm 创建批量提交直传完成令牌的表单。
func NewFileUploadCompleteBatchForm() *FileUploadCompleteBatch {
	return &FileUploadCompleteBatch{IsPublic: 0}
}

// FileReferenceList 按文件或引用方的类型、ID 和字段筛选文件引用。
type FileReferenceList struct {
	Paginate          // 查询页码和每页条数
	ID         uint   `form:"id" json:"id" binding:"omitempty,gt=0"`                     // 按逻辑文件 ID 筛选的兼容参数，优先使用 FileID
	FileID     uint   `form:"file_id" json:"file_id" binding:"omitempty,gt=0"`           // 逻辑文件记录 ID
	UUID       string `form:"uuid" json:"uuid" binding:"omitempty"`                      // 逻辑文件的访问标识
	OwnerType  string `form:"owner_type" json:"owner_type" binding:"omitempty,max=60"`   // 引用该文件的业务对象类型
	OwnerID    uint   `form:"owner_id" json:"owner_id" binding:"omitempty,gt=0"`         // 引用该文件的业务记录 ID
	OwnerField string `form:"owner_field" json:"owner_field" binding:"omitempty,max=60"` // 业务记录中引用该文件的字段名
}

// NewFileReferenceListQuery 创建按文件及业务引用方筛选引用记录的参数。
func NewFileReferenceListQuery() *FileReferenceList {
	return &FileReferenceList{}
}

// FileMultipartInit 分片上传初始化参数。
type FileMultipartInit struct {
	Hash       string `form:"hash" json:"hash" binding:"required,len=64"`                               // 客户端声明的文件 SHA-256 摘要，用于服务端核验文件内容
	OriginName string `form:"origin_name" json:"origin_name" binding:"required,max=255"`                // 上传文件的原始名称
	Size       int64  `form:"size" json:"size" binding:"required,gt=0"`                                 // 文件大小，单位为字节
	MimeType   string `form:"mime_type" json:"mime_type" binding:"omitempty,max=100"`                   // 申请上传时声明的 MIME 类型
	FolderID   uint   `form:"folder_id" json:"folder_id" binding:"omitempty"`                           // 所属目录 ID，0=根目录
	IsPublic   uint8  `form:"is_public" json:"is_public" binding:"omitempty,oneof=0 1"`                 // 文件可见性，0=私有，1=公开
	Driver     string `form:"driver" json:"driver" binding:"omitempty,max=20,storage_multipart_driver"` // 需选支持分片上传的注册驱动，内置 aliyun_oss=阿里云 OSS
	ChunkSize  int    `form:"chunk_size" json:"chunk_size" binding:"omitempty,gt=0"`                    // 分片大小（字节），与 part_count 同传时按驱动约束校验
	PartCount  int    `form:"part_count" json:"part_count" binding:"omitempty,gt=0"`                    // 待签发上传地址的分片数，省略时为 1
}

// NewFileMultipartInitForm 创建初始化分片上传的表单，文件可见性默认为私有。
func NewFileMultipartInitForm() *FileMultipartInit {
	return &FileMultipartInit{IsPublic: 0}
}

// FileMultipartComplete 分片上传完成参数。
type FileMultipartComplete struct {
	CompleteToken string                  `form:"complete_token" json:"complete_token" binding:"required,max=128"`           // 服务端签发的上传会话凭证，用于核对会话和文件元数据
	UploadID      string                  `form:"upload_id" json:"upload_id" binding:"omitempty"`                            // 存储服务为本次分片上传签发的标识
	Reuse         bool                    `form:"reuse" json:"reuse" binding:"omitempty"`                                    // 兼容字段，是否复用物理对象由服务端会话决定
	FileObjectID  uint                    `form:"file_object_id" json:"file_object_id" binding:"omitempty,gt=0"`             // 兼容字段，复用的物理对象 ID 取自服务端会话
	Bucket        string                  `form:"bucket" json:"bucket" binding:"omitempty"`                                  // 兼容字段，实际存储桶取自服务端会话
	ObjectKey     string                  `form:"object_key" json:"object_key" binding:"omitempty"`                          // 兼容字段，实际对象键取自服务端会话
	OriginName    string                  `form:"origin_name" json:"origin_name" binding:"omitempty,max=255"`                // 上传文件的原始名称
	Size          uint                    `form:"size" json:"size" binding:"omitempty"`                                      // 兼容字段，实际字节数按服务端会话和存储对象核验
	Hash          string                  `form:"hash" json:"hash" binding:"omitempty,len=64"`                               // 兼容字段，完成上传采用服务端会话记录的文件哈希
	MimeType      string                  `form:"mime_type" json:"mime_type" binding:"omitempty,max=100"`                    // 兼容字段，服务端使用会话记录并校验文件内容类型
	FileType      uint8                   `form:"file_type" json:"file_type" binding:"omitempty,oneof=1 2 3 4 5 6 7 8 9 10"` // 1=图片，2=PDF 文档，3=文字文档，4=电子表格，5=演示文稿，6=压缩包，7=文本，8=音频，9=视频，10=其他
	FolderID      uint                    `form:"folder_id" json:"folder_id" binding:"omitempty"`                            // 兼容客户端的目录字段，完成上传时采用服务端会话指定的目录
	IsPublic      uint8                   `form:"is_public" json:"is_public" binding:"omitempty,oneof=0 1"`                  // 兼容字段，0=私有，1=公开；完成上传时以服务端会话为准
	Driver        string                  `form:"driver" json:"driver" binding:"omitempty,max=20,storage_multipart_driver"`  // 需选支持分片上传的注册驱动，内置 aliyun_oss=阿里云 OSS
	Parts         []MultipartCompletePart `form:"parts" json:"parts" binding:"omitempty,dive"`                               // 需要合并的分片编号及各自的 ETag
}

// MultipartCompletePart 分片完成信息。
type MultipartCompletePart struct {
	PartNumber int32  `json:"part_number" binding:"required,gt=0"` // 分片序号，从 1 开始。完成上传时分片须连续
	ETag       string `json:"etag" binding:"required"`             // 对象存储返回的该分片 ETag
}

// NewFileMultipartCompleteForm 创建提交已上传分片清单和完成令牌的表单。
func NewFileMultipartCompleteForm() *FileMultipartComplete {
	return &FileMultipartComplete{IsPublic: 0}
}

// FileMultipartAbort 分片上传中止参数。
type FileMultipartAbort struct {
	CompleteToken string `form:"complete_token" json:"complete_token" binding:"required,max=128"` // 服务端签发的上传会话凭证，用于核对会话和文件元数据
}

// NewFileMultipartAbortForm 创建中止分片上传的请求表单。
func NewFileMultipartAbortForm() *FileMultipartAbort {
	return &FileMultipartAbort{}
}

// FileBatchRestore 批量恢复回收站中的文件资源。
type FileBatchRestore struct {
	IDs []uint `form:"ids" json:"ids" binding:"required,min=1,dive,gt=0"` // 操作涉及的记录 ID 列表
}

// NewFileBatchRestoreForm 创建批量恢复回收站文件的请求表单。
func NewFileBatchRestoreForm() *FileBatchRestore {
	return &FileBatchRestore{}
}

// FileBatchDestroy 永久清理回收站内指定文件资源的请求。
type FileBatchDestroy struct {
	IDs []uint `form:"ids" json:"ids" binding:"required,min=1,dive,gt=0"` // 操作涉及的记录 ID 列表
}

// NewFileBatchDestroyForm 创建批量永久删除回收站文件的请求表单。
func NewFileBatchDestroyForm() *FileBatchDestroy {
	return &FileBatchDestroy{}
}
