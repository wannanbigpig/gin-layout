package resources

import (
	"strconv"
	"strings"

	c "github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// FileResourceResources 文件资源响应结构。
type FileResourceResources struct {
	ID                uint             `json:"id"`                   // 文件 ID
	FileObjectID      uint             `json:"file_object_id"`       // 底层存储对象 ID，同一物理对象可关联多条文件记录
	UID               uint             `json:"uid"`                  // 上传该逻辑文件的管理员 ID
	UploaderName      string           `json:"uploader_name"`        // 上传者昵称
	UploaderUsername  string           `json:"uploader_username"`    // 上传者登录账号
	FolderID          uint             `json:"folder_id"`            // 所属目录 ID，0=根目录
	LogicalPath       string           `json:"logical_path"`         // 文件管理器中展示的逻辑路径
	DisplayName       string           `json:"display_name"`         // 文件展示名，缺省时使用原始文件名
	OriginName        string           `json:"origin_name"`          // 上传文件的原始名称
	Name              string           `json:"name"`                 // 在存储中使用的文件名
	Path              string           `json:"path"`                 // 文件相对于存储基础目录的路径
	Size              uint             `json:"size"`                 // 文件大小，单位为字节
	Ext               string           `json:"ext"`                  // 文件扩展名
	Hash              string           `json:"hash"`                 // 文件内容的 SHA-256 摘要
	UUID              string           `json:"uuid"`                 // 逻辑文件的访问标识
	MimeType          string           `json:"mime_type"`            // 文件的 MIME 类型
	FileType          uint8            `json:"file_type"`            // 文件分类，0=未指定，1=图片，2=PDF 文档，3=文字文档，4=电子表格，5=演示文稿，6=压缩包，7=文本，8=音频，9=视频，10=其他
	IsPublic          uint8            `json:"is_public"`            // 文件可见性，0=私有，1=公开
	StorageDriver     string           `json:"storage_driver"`       // 存储驱动注册名，内置 local=本地存储，aliyun_oss=阿里云 OSS
	StorageBase       string           `json:"storage_base"`         // 文件存储的基础位置
	Bucket            string           `json:"bucket"`               // 对象所在的存储桶
	StoragePath       string           `json:"storage_path"`         // 文件在存储驱动中的实际路径
	ObjectKey         string           `json:"object_key"`           // 对象在存储桶内的键
	ETag              string           `json:"etag"`                 // 存储服务返回的对象实体标签
	StorageStatus     uint8            `json:"storage_status"`       // 物理存储状态，2=上传中，3=已存储，4=删除失败，11=对象缺失
	StorageStatusName string           `json:"storage_status_name"`  // 存储状态对应的中文名，0 返回空串，未知非零值转为十进制文本
	UploadSource      uint8            `json:"upload_source"`        // 文件来源，1=经后端上传，2=客户端直传，3=系统生成
	UploadSourceName  string           `json:"upload_source_name"`   // 来源文案，1=后端上传，2=前端直传，3=系统生成，0 返回空串，未知非零值转为十进制文本
	UploadScene       string           `json:"upload_scene"`         // 业务方指定的上传场景，如 export 表示导出文件
	UploadStatus      uint8            `json:"upload_status"`        // 上传状态，1=待上传，3=已上传，4=失败
	UploadStatusName  string           `json:"upload_status_name"`   // 上传状态文案，1=待完成，3=已上传，4=上传失败，0 返回空串，未知非零值转为十进制文本
	ReferenceCount    int64            `json:"reference_count"`      // 业务记录指向此文件的引用数
	ObjectReuseCount  int64            `json:"object_reuse_count"`   // 关联到同一物理对象的文件记录数，含回收站中的文件
	ObjectStatus      uint8            `json:"object_status"`        // 关联物理对象状态，0=未提供，2=上传中，3=已存储，4=删除失败，11=对象缺失
	ObjectStatusName  string           `json:"object_status_name"`   // 关联物理对象的状态文案，与 StorageStatusName 使用同一映射
	URL               string           `json:"url"`                  // 由文件 UUID 生成的服务访问地址，缺少 UUID 时为空
	ThumbnailURL      string           `json:"thumbnail_url"`        // 图片文件的缩略图访问地址，非图片或缺少 UUID 时为空
	CreatedAt         utils.FormatDate `json:"created_at"`           // 记录创建时间
	UpdatedAt         utils.FormatDate `json:"updated_at"`           // 记录最近更新时间
	LastAccessedAt    utils.FormatDate `json:"last_accessed_at"`     // 文件上次访问时间
	DeletedBy         uint             `json:"deleted_by"`           // 将文件移入回收站的管理员 ID
	DeletedReason     string           `json:"deleted_reason"`       // 移入回收站的原因
	DeletedAt         uint             `json:"deleted_at"`           // 软删除的 Unix 秒时间戳，0=未删除
	References        any              `json:"references,omitempty"` // 详情中附加的业务引用关系
}

// FileResourceTransformer 文件资源转换器。
type FileResourceTransformer struct {
	BaseResources[*model.UploadFiles, *FileResourceResources] // 提供单条记录转换和分页集合转换
}

// NewFileResourceTransformer 创建文件资源列表和详情的转换器。
func NewFileResourceTransformer() FileResourceTransformer {
	return FileResourceTransformer{
		BaseResources: BaseResources[*model.UploadFiles, *FileResourceResources]{
			NewResource: func() *FileResourceResources {
				return &FileResourceResources{}
			},
		},
	}
}

// SetCustomFields 补齐文件的访问地址、缩略图、展示名称和状态说明。
func (r *FileResourceResources) SetCustomFields(data *model.UploadFiles) {
	if data == nil {
		return
	}
	r.URL = buildFileResourceURL(data.UUID)
	r.ThumbnailURL = buildFileThumbnailURL(data)
	r.DeletedAt = uint(data.DeletedAt)
	if r.DisplayName == "" {
		r.DisplayName = data.OriginName
	}
	r.StorageStatusName = fileStorageStatusName(data.StorageStatus)
	if r.ObjectStatus == 0 {
		r.ObjectStatus = data.ObjectStatus
	}
	r.ObjectStatusName = fileStorageStatusName(r.ObjectStatus)
	r.UploadSourceName = fileUploadSourceName(data.UploadSource)
	r.UploadStatusName = fileUploadStatusName(data.UploadStatus)
}

// fileStorageStatusName 将存储对象状态转换为展示名称。
func fileStorageStatusName(status uint8) string {
	switch status {
	case model.StorageStatusStored:
		return "已存储"
	case model.StorageStatusDeleteFailed:
		return "删除失败"
	case model.StorageStatusUploading:
		return "上传中"
	case model.StorageStatusMissing:
		return "对象缺失"
	case 0:
		return ""
	default:
		return strconv.Itoa(int(status))
	}
}

// fileUploadSourceName 将文件上传来源转换为展示名称。
func fileUploadSourceName(source uint8) string {
	switch source {
	case model.UploadSourceBackend:
		return "后端上传"
	case model.UploadSourceDirect:
		return "前端直传"
	case model.UploadSourceSystem:
		return "系统生成"
	case 0:
		return ""
	default:
		return strconv.Itoa(int(source))
	}
}

// fileUploadStatusName 将文件上传状态转换为展示名称。
func fileUploadStatusName(status uint8) string {
	switch status {
	case model.UploadStatusPending:
		return "待完成"
	case model.UploadStatusUploaded:
		return "已上传"
	case model.UploadStatusFailed:
		return "上传失败"
	case 0:
		return ""
	default:
		return strconv.Itoa(int(status))
	}
}

// FileFolderResources 文件目录及其路径、统计和归属信息的响应。
type FileFolderResources struct {
	ID               uint                   `json:"id"`                 // 文件目录 ID
	ParentID         uint                   `json:"parent_id"`          // 上级目录 ID，0=根目录
	Name             string                 `json:"name"`               // 文件目录名称
	LogicalPath      string                 `json:"logical_path"`       // 文件管理器中展示的逻辑路径
	Sort             int                    `json:"sort"`               // 同级文件目录的展示顺序，数值越大越靠前，同值按 ID 升序
	FileCount        int64                  `json:"file_count"`         // 目录树中当前目录的直属文件数
	TotalSize        int64                  `json:"total_size"`         // 当前目录直属文件总大小，单位为字节
	CreatedBy        uint                   `json:"created_by"`         // 创建该记录的管理员 ID
	UpdatedBy        uint                   `json:"updated_by"`         // 最近更新记录的管理员 ID
	CreatorName      string                 `json:"creator_name"`       // 创建者昵称
	CreatorUsername  string                 `json:"creator_username"`   // 创建者登录账号
	UploaderName     string                 `json:"uploader_name"`      // 上传者昵称
	UploaderUsername string                 `json:"uploader_username"`  // 上传者登录账号
	CreatedAt        utils.FormatDate       `json:"created_at"`         // 记录创建时间
	UpdatedAt        utils.FormatDate       `json:"updated_at"`         // 记录最近更新时间
	Children         []*FileFolderResources `json:"children,omitempty"` // 当前目录的直属子目录，树形响应中逐级嵌套
}

// FileFolderTransformer 将文件目录记录转换为目录响应。
type FileFolderTransformer struct {
	BaseResources[*model.UploadFileFolder, *FileFolderResources] // 提供单条记录转换和分页集合转换
}

// NewFileFolderTransformer 创建文件目录资源的转换器。
func NewFileFolderTransformer() FileFolderTransformer {
	return FileFolderTransformer{
		BaseResources: BaseResources[*model.UploadFileFolder, *FileFolderResources]{
			NewResource: func() *FileFolderResources {
				return &FileFolderResources{}
			},
		},
	}
}

// FileMoveResult 汇总一次文件移动中的总数、已移动数和跳过数。
type FileMoveResult struct {
	Total   int64 `json:"total"`   // 记录总数
	Moved   int64 `json:"moved"`   // 成功移动的文件数
	Skipped int64 `json:"skipped"` // 选中文件总数减去实际移动数
}

// FileUploadCredentialResources 返回直传地址及签名参数，包含后续确认上传所需的完成令牌。
type FileUploadCredentialResources struct {
	StorageDriver   string            `json:"storage_driver"`      // 存储驱动注册名，内置 local=本地存储，aliyun_oss=阿里云 OSS
	Driver          string            `json:"driver"`              // 存储驱动注册名，内置 local=本地存储，aliyun_oss=阿里云 OSS
	Bucket          string            `json:"bucket"`              // 对象所在的存储桶
	ObjectKey       string            `json:"object_key"`          // 对象在存储桶内的键
	UploadURL       string            `json:"upload_url"`          // 客户端发送文件内容的预签名上传地址
	URL             string            `json:"url"`                 // 兼容字段，返回与 UploadURL 相同的预签名地址
	Method          string            `json:"method"`              // 预签名上传请求要求的 HTTP 方法，内置阿里云 OSS 使用 PUT
	Headers         map[string]string `json:"headers"`             // 驱动为本次签名返回的请求头，上传时按原值发送
	FormData        map[string]string `json:"form_data,omitempty"` // 驱动提供的表单直传字段，无此要求时省略
	ExpireAt        utils.FormatDate  `json:"expire_at"`           // 本次预签名上传地址的到期时间
	Reuse           bool              `json:"reuse"`               // true=复用已有物理对象，false=上传新对象
	FileObjectID    uint              `json:"file_object_id"`      // 底层存储对象 ID，同一物理对象可关联多条文件记录
	Size            uint              `json:"size"`                // 文件大小，单位为字节
	Hash            string            `json:"hash"`                // 文件内容的 SHA-256 摘要
	MimeType        string            `json:"mime_type"`           // 文件的 MIME 类型
	ETag            string            `json:"etag"`                // 存储服务返回的对象实体标签
	ObjectStatus    uint8             `json:"object_status"`       // 关联物理对象状态，0=未提供，2=上传中，3=已存储，4=删除失败，11=对象缺失
	CompleteToken   string            `json:"complete_token"`      // 服务端签发的上传会话凭证，用于核对会话和文件元数据
	CompletePayload map[string]any    `json:"complete_payload"`    // 用于确认完成上传的请求参数，携带服务端签发的完成令牌
}

// FileUploadOptionsResources 返回上传流程所需的最小公开配置。
type FileUploadOptionsResources struct {
	MaxUploadBodyMB         int64    `json:"max_upload_body_mb"`        // 服务端接受的单个上传请求体大小上限，单位 MB
	ActiveDriver            string   `json:"active_driver"`             // 当前选用的存储驱动，内置 local=本地存储，aliyun_oss=阿里云 OSS
	MaxFileSizeMB           int      `json:"max_file_size_mb"`          // 允许上传的单个文件大小上限，单位 MB
	AllowedExtensions       []string `json:"allowed_extensions"`        // 允许上传的扩展名
	AllowedMimeTypes        []string `json:"allowed_mime_types"`        // 允许上传的 MIME 类型
	SupportsDirectUpload    bool     `json:"supports_direct_upload"`    // 当前驱动支持客户端直传时为 true
	SupportsMultipartUpload bool     `json:"supports_multipart_upload"` // 当前驱动支持分片上传时为 true
}

// FileUploadBatchFailure 标明批量上传中失败的条目及业务错误。
type FileUploadBatchFailure struct {
	ClientID   string `json:"client_id,omitempty"`   // 调用方提供的条目标识，批量处理结果会回传
	OriginName string `json:"origin_name,omitempty"` // 上传文件的原始名称
	Index      int    `json:"index,omitempty"`       // 批量请求中从 0 开始的条目下标
	Code       int    `json:"code,omitempty"`        // 此项上传失败的业务错误码
	Message    string `json:"message,omitempty"`     // 此项上传失败的原因
}

// FileLocalUploadBatchResult 汇总本地批量上传成功的文件和失败原因。
type FileLocalUploadBatchResult struct {
	Total    int64                     `json:"total"`              // 记录总数
	Success  int64                     `json:"success"`            // 成功处理的记录数
	Failed   int64                     `json:"failed"`             // 处理失败的记录数
	Items    []*FileResourceResources  `json:"items"`              // 本地上传成功的文件资源
	Failures []*FileUploadBatchFailure `json:"failures,omitempty"` // 每个上传失败项的文件名及错误原因
}

// FileUploadCredentialBatchItemResult 将单项凭证申请的成功数据或错误关联到客户端条目。
type FileUploadCredentialBatchItemResult struct {
	ClientID string                         `json:"client_id,omitempty"` // 调用方提供的条目标识，批量处理结果会回传
	Success  bool                           `json:"success"`             // 此文件是否成功取得上传凭证
	Data     *FileUploadCredentialResources `json:"data,omitempty"`      // 成功时返回的上传凭证
	Error    *FileUploadBatchFailure        `json:"error,omitempty"`     // 此项失败时返回的业务错误详情
}

// FileUploadCredentialBatchResult 汇总整批直传凭证的申请结果。
type FileUploadCredentialBatchResult struct {
	Total   int64                                  `json:"total"`   // 记录总数
	Success int64                                  `json:"success"` // 成功处理的记录数
	Failed  int64                                  `json:"failed"`  // 处理失败的记录数
	Items   []*FileUploadCredentialBatchItemResult `json:"items"`   // 本次批量操作的逐项结果
}

// FileUploadCompleteBatchItemResult 将单项上传确认返回的文件或错误关联到客户端条目。
type FileUploadCompleteBatchItemResult struct {
	ClientID string                  `json:"client_id,omitempty"` // 调用方提供的条目标识，批量处理结果会回传
	Success  bool                    `json:"success"`             // 此文件是否成功完成上传确认
	Data     *FileResourceResources  `json:"data,omitempty"`      // 成功确认后创建的逻辑文件
	Error    *FileUploadBatchFailure `json:"error,omitempty"`     // 此项失败时返回的业务错误详情
}

// FileUploadCompleteBatchResult 汇总整批上传确认的成功、失败及明细。
type FileUploadCompleteBatchResult struct {
	Total   int64                                `json:"total"`   // 记录总数
	Success int64                                `json:"success"` // 成功处理的记录数
	Failed  int64                                `json:"failed"`  // 处理失败的记录数
	Items   []*FileUploadCompleteBatchItemResult `json:"items"`   // 本次批量操作的逐项结果
}

// FileReferenceResources 描述一个业务对象的哪个字段引用了指定文件。
type FileReferenceResources struct {
	ID         uint             `json:"id"`          // 文件引用 ID
	FileID     uint             `json:"file_id"`     // 逻辑文件记录 ID
	UUID       string           `json:"uuid"`        // 逻辑文件的访问标识
	OwnerType  string           `json:"owner_type"`  // 引用该文件的业务对象类型
	OwnerID    uint             `json:"owner_id"`    // 引用该文件的业务记录 ID
	OwnerField string           `json:"owner_field"` // 业务记录中引用该文件的字段名
	SourceName string           `json:"source_name"` // 业务对象的展示名，admin_user=管理员，其他类型显示原值
	FieldName  string           `json:"field_name"`  // 业务字段的展示名，avatar=头像，其他字段显示原值
	CreatedAt  utils.FormatDate `json:"created_at"`  // 记录创建时间
	UpdatedAt  utils.FormatDate `json:"updated_at"`  // 记录最近更新时间
}

// FileReferenceTransformer 将业务引用关系转换为文件引用响应。
type FileReferenceTransformer struct {
	BaseResources[*model.UploadFileReference, *FileReferenceResources] // 提供单条记录转换和分页集合转换
}

// NewFileReferenceTransformer 创建文件引用记录的转换器。
func NewFileReferenceTransformer() FileReferenceTransformer {
	return FileReferenceTransformer{
		BaseResources: BaseResources[*model.UploadFileReference, *FileReferenceResources]{
			NewResource: func() *FileReferenceResources {
				return &FileReferenceResources{}
			},
		},
	}
}

// SetCustomFields 为文件引用补充来源类型和引用字段的展示名称。
func (r *FileReferenceResources) SetCustomFields(data *model.UploadFileReference) {
	if data == nil {
		return
	}
	r.SourceName = fileReferenceSourceName(data.OwnerType)
	r.FieldName = fileReferenceFieldName(data.OwnerField)
}

// fileReferenceSourceName 将文件引用的业务类型转换为展示名称。
func fileReferenceSourceName(ownerType string) string {
	switch ownerType {
	case "admin_user":
		return "管理员"
	default:
		return ownerType
	}
}

// fileReferenceFieldName 将文件引用的业务字段转换为展示名称。
func fileReferenceFieldName(ownerField string) string {
	switch ownerField {
	case "avatar":
		return "头像"
	default:
		return ownerField
	}
}

// buildFileResourceURL 根据服务地址和文件 UUID 生成文件访问地址。
func buildFileResourceURL(uuid string) string {
	if uuid == "" {
		return ""
	}
	baseURL := strings.TrimSuffix(c.GetConfig().BaseURL, "/")
	if baseURL == "" {
		return "/admin/v1/file/" + uuid
	}
	return baseURL + "/admin/v1/file/" + uuid
}

// buildFileThumbnailURL 为图片文件生成缩略图地址，其他文件返回空串。
func buildFileThumbnailURL(data *model.UploadFiles) string {
	if data == nil || data.UUID == "" {
		return ""
	}
	if data.FileType != model.FileTypeImage && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(data.MimeType)), "image/") {
		return ""
	}
	return buildFileResourceURL(data.UUID) + "?variant=thumb"
}

// MultipartPartResource 分片签名结果。
type MultipartPartResource struct {
	PartNumber int32             `json:"part_number"`       // 分片序号，从 1 开始。完成上传时分片须连续
	UploadURL  string            `json:"upload_url"`        // 此分片的预签名上传地址
	Headers    map[string]string `json:"headers,omitempty"` // 发送该分片时所需的签名请求头
}

// MultipartInitResource 分片上传初始化结果。
type MultipartInitResource struct {
	UploadID        string                   `json:"upload_id"`                  // 存储服务为本次分片上传签发的标识
	Bucket          string                   `json:"bucket"`                     // 对象所在的存储桶
	ObjectKey       string                   `json:"object_key"`                 // 对象在存储桶内的键
	Parts           []*MultipartPartResource `json:"parts"`                      // 按分片序号列出的上传地址和对应请求头
	Reuse           bool                     `json:"reuse"`                      // true=复用已有物理对象，false=上传新对象
	FileObjectID    uint                     `json:"file_object_id"`             // 底层存储对象 ID，同一物理对象可关联多条文件记录
	Size            uint                     `json:"size"`                       // 文件大小，单位为字节
	Hash            string                   `json:"hash"`                       // 文件内容的 SHA-256 摘要
	MimeType        string                   `json:"mime_type"`                  // 文件的 MIME 类型
	ETag            string                   `json:"etag"`                       // 存储服务返回的对象实体标签
	ObjectStatus    uint8                    `json:"object_status"`              // 关联物理对象状态，0=未提供，2=上传中，3=已存储，4=删除失败，11=对象缺失
	CompleteToken   string                   `json:"complete_token"`             // 服务端签发的上传会话凭证，用于核对会话和文件元数据
	CompletePayload map[string]any           `json:"complete_payload,omitempty"` // 用于确认完成上传的请求参数，携带服务端签发的完成令牌
}
