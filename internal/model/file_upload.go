package model

import "github.com/wannanbigpig/gin-layout/internal/pkg/utils"

const (
	FileTypeImage   uint8 = 1  // 图片
	FileTypePDF     uint8 = 2  // PDF 文档
	FileTypeWord    uint8 = 3  // 文字文档
	FileTypeExcel   uint8 = 4  // 电子表格
	FileTypePPT     uint8 = 5  // 演示文稿
	FileTypeArchive uint8 = 6  // 压缩包
	FileTypeText    uint8 = 7  // 文本
	FileTypeAudio   uint8 = 8  // 音频
	FileTypeVideo   uint8 = 9  // 视频
	FileTypeOther   uint8 = 10 // 其他

	StorageDriverLocal     = "local"      // 本地文件系统
	StorageDriverAliyunOSS = "aliyun_oss" // 阿里云对象存储

	StorageStatusUploading    uint8 = 2  // 上传中
	StorageStatusStored       uint8 = 3  // 已存储
	StorageStatusDeleteFailed uint8 = 4  // 物理删除失败
	StorageStatusMissing      uint8 = 11 // 对象缺失
)

// UploadFiles 保存逻辑文件的展示信息、归属及物理对象引用。
type UploadFiles struct {
	ContainsDeleteBaseModel                  // 记录主键、时间戳和软删除标记
	FileObjectID            uint             `json:"file_object_id"`                                   // 物理对象ID
	UID                     uint             `json:"uid"`                                              // 用户ID
	FolderID                uint             `json:"folder_id"`                                        // 所属逻辑目录 ID，0=根目录
	LogicalPath             string           `json:"logical_path"`                                     // 逻辑路径快照
	DisplayName             string           `json:"display_name"`                                     // 展示名称
	OriginName              string           `json:"origin_name"`                                      // 原始文件名
	Name                    string           `json:"name"`                                             // 存储的文件名（UUID+扩展名）
	Path                    string           `json:"path"`                                             // 文件相对路径（相对于storage/public或storage/private）
	Size                    uint             `json:"size"`                                             // 文件大小（字节）
	Ext                     string           `json:"ext"`                                              // 文件扩展名
	Hash                    string           `json:"hash"`                                             // 文件SHA256哈希值（用于去重）
	UUID                    string           `json:"uuid"`                                             // 文件UUID（用于URL访问，32位十六进制字符串，不带连字符）
	MimeType                string           `json:"mime_type"`                                        // MIME类型（如：image/jpeg, application/pdf）
	FileType                uint8            `json:"file_type"`                                        // 文件分类，0=未指定，1=图片，2=PDF，3=文档，4=电子表格，5=演示文稿，6=压缩包，7=文本，8=音频，9=视频，10=其他
	IsPublic                uint8            `json:"is_public"`                                        // 访问级别，0=私有，1=公开
	StorageDriver           string           `json:"storage_driver"`                                   // 存储驱动，local=本地文件系统，aliyun_oss=阿里云对象存储
	StorageBase             string           `json:"storage_base"`                                     // 存储基础位置
	Bucket                  string           `json:"bucket"`                                           // 存储桶
	StoragePath             string           `json:"storage_path"`                                     // 实际存储路径
	ObjectKey               string           `json:"object_key"`                                       // 对象 key
	ETag                    string           `json:"etag" gorm:"column:etag"`                          // 对象 ETag
	StorageStatus           uint8            `json:"storage_status"`                                   // 物理存储状态，2=上传中，3=已存储，4=删除失败，11=对象缺失
	UploadSource            uint8            `json:"upload_source"`                                    // 文件来源，1=经后端上传，2=客户端直传，3=系统生成
	UploadScene             string           `json:"upload_scene"`                                     // 调用方提供的业务场景，例如 export 表示导出文件
	UploadStatus            uint8            `json:"upload_status"`                                    // 上传状态，1=待上传，3=已上传，4=失败
	ExpiresAt               utils.FormatDate `json:"expires_at" gorm:"column:expires_at;default:null"` // 过期删除时间
	LastAccessedAt          utils.FormatDate `json:"last_accessed_at"`                                 // 最后访问时间
	DeletedBy               uint             `json:"deleted_by"`                                       // 删除人
	DeletedReason           string           `json:"deleted_reason"`                                   // 删除原因
	ReferenceCount          int64            `json:"reference_count" gorm:"-:all"`                     // 当前逻辑文件被业务字段引用的次数
	ObjectReuseCount        int64            `json:"object_reuse_count" gorm:"-:all"`                  // 引用同一物理对象的逻辑文件数
	ObjectStatus            uint8            `json:"object_status" gorm:"-:all"`                       // 查询补充的物理对象状态，0=未提供，2=上传中，3=已存储，4=删除失败，11=对象缺失
}

// NewUploadFiles 创建上传文件模型，并将通用模型方法绑定到该实例。
func NewUploadFiles() *UploadFiles {
	return BindModel(&UploadFiles{})
}

// TableName 获取表名
func (m *UploadFiles) TableName() string {
	return "upload_files"
}

// Create 创建单条文件记录。
func (m *UploadFiles) Create() error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Create(m).Error
}

const (
	UploadSourceBackend uint8 = 1 // 经后端上传
	UploadSourceDirect  uint8 = 2 // 客户端直传
	UploadSourceSystem  uint8 = 3 // 系统生成

	UploadStatusPending  uint8 = 1 // 待上传
	UploadStatusUploaded uint8 = 3 // 已上传
	UploadStatusFailed   uint8 = 4 // 失败
)

// UploadFileObject 保存已落盘的物理对象，供多个逻辑文件复用。
type UploadFileObject struct {
	BaseModel            // 记录主键、创建及更新时间
	StorageDriver string `json:"storage_driver"`          // 存储驱动，local=本地文件系统，aliyun_oss=阿里云对象存储
	StorageBase   string `json:"storage_base"`            // 存储基础位置
	Bucket        string `json:"bucket"`                  // 存储桶
	StoragePath   string `json:"storage_path"`            // 实际存储路径
	ObjectKey     string `json:"object_key"`              // 对象key
	OwnerUID      uint   `json:"owner_uid"`               // 私有对象所属用户ID，公开对象为0
	IsPublic      uint8  `json:"is_public"`               // 访问级别，0=私有，1=公开
	Size          uint   `json:"size"`                    // 文件大小（字节）
	Hash          string `json:"hash"`                    // 文件SHA256哈希值
	MimeType      string `json:"mime_type"`               // MIME类型
	ETag          string `json:"etag" gorm:"column:etag"` // 对象ETag
	Status        uint8  `json:"status"`                  // 物理存储状态，2=上传中，3=已存储，4=删除失败，11=对象缺失
}

// NewUploadFileObject 创建物理文件对象模型，并将通用模型方法绑定到该实例。
func NewUploadFileObject() *UploadFileObject {
	return BindModel(&UploadFileObject{})
}

// TableName 指定物理文件对象对应的数据库表名。
func (m *UploadFileObject) TableName() string {
	return "upload_file_objects"
}

// FileObjectDeletion 保存已提交的物理删除请求，存储驱动删除成功后移除。
type FileObjectDeletion struct {
	BaseModel                      // 记录主键、创建及更新时间
	StorageDriver string           // 存储驱动，local=本地文件系统，aliyun_oss=阿里云对象存储
	StorageBase   string           // 定位删除目标的存储基础路径
	Bucket        string           // 待清理对象所在的存储桶
	ObjectKey     string           // 待删除对象在存储驱动中的键
	NotBefore     utils.FormatDate // 最早允许清理的时间，零值对应 NULL，可立即清理
}

// NewFileObjectDeletion 创建待清理的存储对象模型，并将通用模型方法绑定到该实例。
func NewFileObjectDeletion() *FileObjectDeletion { return BindModel(&FileObjectDeletion{}) }

// TableName 指定待清理的存储对象对应的数据库表名。
func (*FileObjectDeletion) TableName() string { return "file_object_deletions" }

const (
	UploadSessionTypeDirect    uint8 = 2 // 普通直传
	UploadSessionTypeMultipart uint8 = 3 // 分片上传
	UploadSessionTypeReuse     uint8 = 4 // 已定义的复用类型。当前在普通直传或分片会话完成时复用对象，不单独建立此类会话

	UploadSessionStatusPending    uint8 = 1 // 待完成
	UploadSessionStatusCompleting uint8 = 2 // 正在完成
	UploadSessionStatusCompleted  uint8 = 3 // 已完成
	UploadSessionStatusExpired    uint8 = 9 // 已失效
)

// UploadSession 保存上传凭证对应的目标、有效期和完成状态。
type UploadSession struct {
	BaseModel                          // 记录主键、创建及更新时间
	CompleteTokenHash string           `json:"complete_token_hash"`                                  // 完成令牌SHA256哈希
	UploadType        uint8            `json:"upload_type"`                                          // 会话类型，0=未指定，2=普通直传，3=分片上传，4=复用。当前初始化仅写入 2 或 3，完成时复用对象也沿用原会话
	Status            uint8            `json:"status"`                                               // 会话状态，1=待完成，2=正在完成，3=已完成，9=已失效
	StorageDriver     string           `json:"storage_driver"`                                       // 存储驱动，local=本地文件系统，aliyun_oss=阿里云对象存储
	StorageBase       string           `json:"storage_base"`                                         // 存储基础位置
	Bucket            string           `json:"bucket"`                                               // 存储桶
	StoragePath       string           `json:"storage_path"`                                         // 实际存储路径
	ObjectKey         string           `json:"object_key"`                                           // 对象key
	UploadID          string           `json:"upload_id"`                                            // 分片上传ID
	FileObjectID      uint             `json:"file_object_id"`                                       // 复用的物理对象ID
	FileID            uint             `json:"file_id"`                                              // 关联的逻辑文件 ID，对应 upload_files.id
	OwnerUID          uint             `json:"owner_uid"`                                            // 发起用户ID
	FolderID          uint             `json:"folder_id"`                                            // 目标目录 ID，0=根目录
	OriginName        string           `json:"origin_name"`                                          // 原始文件名
	Size              uint             `json:"size"`                                                 // 文件大小（字节）
	Hash              string           `json:"hash"`                                                 // 文件SHA256哈希值
	MimeType          string           `json:"mime_type"`                                            // MIME类型
	ETag              string           `json:"etag" gorm:"column:etag"`                              // 对象ETag
	IsPublic          uint8            `json:"is_public"`                                            // 访问级别，0=私有，1=公开
	UploadScene       string           `json:"upload_scene"`                                         // 调用方提供的业务场景，例如 export 表示导出文件
	ExpiresAt         utils.FormatDate `json:"expires_at" gorm:"column:expires_at;default:null"`     // 令牌过期时间
	CompletedAt       utils.FormatDate `json:"completed_at" gorm:"column:completed_at;default:null"` // 完成时间
}

// NewUploadSession 创建上传会话模型，并将通用模型方法绑定到该实例。
func NewUploadSession() *UploadSession {
	return BindModel(&UploadSession{})
}

// TableName 指定上传会话对应的数据库表名。
func (m *UploadSession) TableName() string {
	return "upload_sessions"
}

// UploadFileFolder 保存用户可见的逻辑目录层级和排序。
type UploadFileFolder struct {
	ContainsDeleteBaseModel        // 记录主键、时间戳和软删除标记
	ParentID                uint   `json:"parent_id"`    // 上级目录 ID，0=根目录下的一级目录
	Name                    string `json:"name"`         // 目录名称
	LogicalPath             string `json:"logical_path"` // 逻辑路径
	Sort                    int    `json:"sort"`         // 同级文件目录的展示顺序，数值越大越靠前，同值按 ID 升序
	IsHidden                uint8  `json:"is_hidden"`    // 目录可见性，0=显示，1=隐藏
	CreatedBy               uint   `json:"created_by"`   // 创建人
	UpdatedBy               uint   `json:"updated_by"`   // 更新人
}

// NewUploadFileFolder 创建文件目录模型，并将通用模型方法绑定到该实例。
func NewUploadFileFolder() *UploadFileFolder {
	return BindModel(&UploadFileFolder{})
}

// TableName 指定文件目录对应的数据库表名。
func (m *UploadFileFolder) TableName() string {
	return "upload_file_folders"
}

// UploadFileReference 记录哪个业务对象的哪个字段正在引用逻辑文件。
type UploadFileReference struct {
	BaseModel         // 记录主键、创建及更新时间
	FileID     uint   `json:"file_id"`     // 关联的逻辑文件 ID，对应 upload_files.id
	UUID       string `json:"uuid"`        // 文件UUID
	OwnerType  string `json:"owner_type"`  // 持有引用的业务实体类型，例如 admin_user 表示管理员
	OwnerID    uint   `json:"owner_id"`    // 引用对象ID
	OwnerField string `json:"owner_field"` // 业务实体引用文件的字段名，例如 avatar 表示管理员头像
}

// NewUploadFileReference 创建业务文件引用模型，并将通用模型方法绑定到该实例。
func NewUploadFileReference() *UploadFileReference {
	return BindModel(&UploadFileReference{})
}

// TableName 指定业务文件引用对应的数据库表名。
func (m *UploadFileReference) TableName() string {
	return "upload_file_references"
}
