package filestorage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/sensitive"
)

// MaskPlaceholder 是存储凭据回显使用的掩码。
const MaskPlaceholder = "******"

// Config 汇总文件存储驱动配置和上传、下载、导出使用的限制。
type Config struct {
	// 本地驱动的路径配置。
	Local LocalConfig `json:"local"`
	// OSS 驱动的端点与凭据配置。
	AliyunOSS AliyunOSSConfig `json:"aliyun_oss"`
	// 对象签名链接的有效期，单位为秒。
	SignedURLTTLSeconds int `json:"signed_url_ttl_seconds"`
	// 单个上传文件的体积上限，单位为 MB。
	MaxFileSizeMB int `json:"max_file_size_mb"`
	// 允许上传的 MIME 类型集合。
	AllowedMimeTypes []string `json:"allowed_mime_types"`
	// 允许上传的文件扩展名集合。
	AllowedExtensions []string `json:"allowed_extensions"`
	// 临时导出文件的保留天数。
	ExportTempFileTTL int `json:"export_temp_file_ttl_days"`
	// Extra 原位保留未内置到当前版本的供应商配置。序列化时这些键仍位于
	// config 顶层，因此 local / aliyun_oss 的既有 API 契约不变。
	Extra map[string]json.RawMessage `json:"-"`
}

// builtinConfigKeys 列出存储配置的保留键，防止扩展驱动占用内置字段名。
var builtinConfigKeys = map[string]struct{}{
	"local": {}, "aliyun_oss": {}, "signed_url_ttl_seconds": {}, "max_file_size_mb": {},
	"allowed_mime_types": {}, "allowed_extensions": {}, "export_temp_file_ttl_days": {},
}

// UnmarshalJSON 从 JSON 读取内置存储配置，并保留额外提供方的原始配置。
func (c *Config) UnmarshalJSON(data []byte) error {
	type configAlias Config
	var known configAlias
	if err := json.Unmarshal(data, &known); err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for key := range builtinConfigKeys {
		delete(raw, key)
	}
	*c = Config(known)
	if len(raw) > 0 {
		c.Extra = cloneRawConfig(raw)
	}
	return nil
}

// MarshalJSON 将内置字段和扩展提供方配置合并为存储配置 JSON。
func (c Config) MarshalJSON() ([]byte, error) {
	type configAlias Config
	known, err := json.Marshal(configAlias(c))
	if err != nil {
		return nil, err
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(known, &object); err != nil {
		return nil, err
	}
	for key, value := range c.Extra {
		if _, reserved := builtinConfigKeys[key]; reserved {
			continue
		}
		if !json.Valid(value) {
			return nil, fmt.Errorf("invalid storage provider config %q", key)
		}
		object[key] = append(json.RawMessage(nil), value...)
	}
	return json.Marshal(object)
}

// DecodeProviderConfig 将未内置供应商的原始配置解码到供应商自己的强类型结构。
func (c Config) DecodeProviderConfig(name string, target any) error {
	raw, ok := c.Extra[strings.TrimSpace(name)]
	if !ok || len(raw) == 0 {
		return errors.New("storage provider config not found: " + strings.TrimSpace(name))
	}
	if target == nil {
		return errors.New("storage provider config target is nil")
	}
	return json.Unmarshal(raw, target)
}

// SetProviderConfig 写入未内置供应商配置，不要求修改 Config 的字段定义。
func (c *Config) SetProviderConfig(name string, value any) error {
	if c == nil {
		return errors.New("storage config is nil")
	}
	name = strings.TrimSpace(name)
	if !validDriverName(name) {
		return errors.New("invalid storage provider name: " + name)
	}
	if _, reserved := builtinConfigKeys[name]; reserved {
		return errors.New("built-in storage provider must use its typed config: " + name)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	extra := cloneRawConfig(c.Extra)
	if extra == nil {
		extra = make(map[string]json.RawMessage)
	}
	extra[name] = raw
	c.Extra = extra
	return nil
}

// ProviderString / SetProviderString 供 SensitiveField 回调安全读写自定义供应商的字符串凭据。
func (c Config) ProviderString(provider, field string) string {
	var object map[string]json.RawMessage
	if err := c.DecodeProviderConfig(provider, &object); err != nil {
		return ""
	}
	var value string
	if err := json.Unmarshal(object[strings.TrimSpace(field)], &value); err != nil {
		return ""
	}
	return value
}

// SetProviderString 更新指定存储提供方的一个字符串配置项，保留同级的其他字段。
func (c *Config) SetProviderString(provider, field, value string) {
	if c == nil {
		return
	}
	provider = strings.TrimSpace(provider)
	field = strings.TrimSpace(field)
	var object map[string]json.RawMessage
	if err := c.DecodeProviderConfig(provider, &object); err != nil || object == nil {
		object = make(map[string]json.RawMessage)
	}
	encoded, _ := json.Marshal(value)
	object[field] = encoded
	_ = c.SetProviderConfig(provider, object)
}

// cloneRawConfig 复制扩展配置及其 JSON 字节，防止修改副本影响原配置。
func cloneRawConfig(source map[string]json.RawMessage) map[string]json.RawMessage {
	cloned := make(map[string]json.RawMessage, len(source))
	for key, value := range source {
		cloned[key] = append(json.RawMessage(nil), value...)
	}
	return cloned
}

// LocalConfig 指定本地文件存储的基础目录及公开、私有对象目录。
type LocalConfig struct {
	// 未单独设置公开目录或私有目录时，对应的文件使用此目录。
	BasePath string `json:"base_path"`
	// 对外公开访问的文件目录。
	PublicBasePath string `json:"public_base_path"`
	// 由应用鉴权后访问的文件目录。
	PrivateBasePath string `json:"private_base_path"`
}

// AliyunOSSConfig 包含 OSS 访问端点、签名凭据及对外访问设置。
type AliyunOSSConfig struct {
	// 客户端访问或获取签名时使用的 OSS 端点。
	Endpoint string `json:"endpoint"`
	// OSS 存储区所在的地域。
	Region string `json:"region"`
	// 该驱动存放对象的物理桶名。
	Bucket string `json:"bucket"`
	// 用于签名请求的访问凭据标识。
	AccessKeyID string `json:"access_key_id"`
	// 与 AccessKeyID 配对的签名密钥。
	AccessKeySecret string `json:"access_key_secret"`
	// 为公开对象生成访问地址时使用的域名。
	PublicDomain string `json:"public_domain"`
	// 服务端读写对象优先使用的端点，未配置时使用 Endpoint。
	InternalEndpoint string `json:"internal_endpoint"`
	// 是否使用将桶名放入路径的寻址方式。
	ForcePathStyle bool `json:"force_path_style"`
}

// PutInput 描述要写入的文件流、目标存储位置和内容元数据。
type PutInput struct {
	// 本次写入的目标桶。
	Bucket string
	// 桶内的目标对象键。
	ObjectKey string
	// 供驱动消费的文件数据流。
	Reader io.Reader
	// 文件内容的字节数。
	Size int64
	// 文件内容的 MIME 类型。
	ContentType string
}

// PutResult 返回写入后的存储位置及驱动提供的对象标识。
type PutResult struct {
	// 实际写入的存储桶。
	Bucket string
	// 实际写入的对象键。
	ObjectKey string
	// 存储驱动返回的对象实体标识。
	ETag string
}

// MultipartUploadInput 分片上传初始化参数。
type MultipartUploadInput struct {
	// 发起分片上传的目标桶。
	Bucket string
	// 完成合并后对象在桶内的键。
	ObjectKey string
	// 最终对象的 MIME 类型。
	ContentType string
	// 计划上传的分片数量。
	PartCount int
}

// MultipartUploadResult 分片上传初始化结果。
type MultipartUploadResult struct {
	// 后续签名、完成或中止操作所需的上传会话标识。
	UploadID string
	// 本次分片上传所属的桶。
	Bucket string
	// 本次分片上传绑定的对象键。
	ObjectKey string
}

// MultipartPartInput 分片签名参数。
type MultipartPartInput struct {
	// 分片上传会话所在的桶。
	Bucket string
	// 分片上传会话对应的对象键。
	ObjectKey string
	// 存储驱动签发的分片上传会话标识。
	UploadID string
	// 分片编号，从 1 开始。
	PartNumber int32
	// 供按分片内容类型签名的驱动读取。内置 OSS 驱动在初始化上传时设置对象的 MIME 类型。
	ContentType string
	// 分片签名的最长有效期，供只支持相对有效期的驱动使用。
	TTL time.Duration
	// 所有分片与业务会话共用的截止时间，为零时按 TTL 签名。
	ExpiresAt time.Time
}

// MultipartPartResult 分片签名结果。
type MultipartPartResult struct {
	// 此签名对应的分片编号，从 1 开始。
	PartNumber int32
	// 客户端可直接上传该分片的预签名地址。
	UploadURL string
	// 上传该分片时需随请求发送的头字段。
	Headers map[string]string
}

// CompletePartInfo 完成分片信息。
type CompletePartInfo struct {
	// 需要合并的分片编号，从 1 开始。
	PartNumber int32
	// 存储端写入该分片时返回的实体标识。
	ETag string
}

// Driver 描述所有存储驱动必须实现的基础能力。
type Driver interface {
	// Name 返回用于查找和选择存储驱动的名称。
	Name() string
	// Put 将输入流写入指定对象，并返回写入结果。
	Put(ctx context.Context, input PutInput) (PutResult, error)
	// Open 打开对象的读取流，调用方使用后负责关闭。
	Open(ctx context.Context, bucket, objectKey string) (io.ReadCloser, error)
	// Exists 查询指定桶中是否存在该对象。
	Exists(ctx context.Context, bucket, objectKey string) (bool, error)
	// Delete 删除指定桶中对象键的当前内容，历史版本按存储桶策略保留。
	Delete(ctx context.Context, bucket, objectKey string) error
	// URL 返回驱动可直接提供的对象访问地址，无法生成时返回空串。
	URL(bucket, objectKey string, isPublic bool) string
	// SignedURL 获取对象的访问地址；支持签名的驱动按给定有效期签发链接。
	SignedURL(ctx context.Context, bucket, objectKey string, ttl time.Duration) (string, error)
}

// PresignedUpload 描述浏览器直传所需的完整请求。不同供应商可以使用不同的
// HTTP 方法、签名请求头或表单字段，业务层不应拼接供应商专属参数。
type PresignedUpload struct {
	// 客户端上传目标对象的签名地址。
	URL string
	// 签名要求客户端使用的 HTTP 方法。
	Method string
	// 上传请求必须携带的头字段。
	Headers map[string]string
	// 表单直传需要随文件一同提交的字段。
	FormData map[string]string
}

// DirectUploadCapable 描述支持浏览器直传的可选驱动能力。
type DirectUploadCapable interface {
	// PresignUpload 为客户端直传生成完整请求信息，包括地址、方法及所需的签名头或表单字段。
	PresignUpload(ctx context.Context, bucket, objectKey string, contentType string, ttl time.Duration) (PresignedUpload, error)
}

// ObjectStat 对象元数据。
type ObjectStat struct {
	// 驱动实际查询到的对象字节数。
	Size int64
	// 驱动能提供时返回的对象 MIME 类型。
	ContentType string
}

// StatCapable 支持查询对象元数据的驱动。
// 调用方通过类型断言判断驱动是否支持，否则视为不支持。
type StatCapable interface {
	// Stat 读取对象大小等元数据，无需下载对象内容。
	Stat(ctx context.Context, bucket, objectKey string) (ObjectStat, error)
}

// BucketVersioningReader 支持在显式连通性测试中查询存储桶的版本控制状态。
type BucketVersioningReader interface {
	// BucketVersioningStatus 返回 Disabled、Enabled 或 Suspended。
	BucketVersioningStatus(ctx context.Context, bucket string) (string, error)
}

// MultipartCapable 描述支持分片上传的可选驱动能力。
// 调用方通过类型断言判断驱动是否支持，否则视为不支持。
type MultipartCapable interface {
	// InitMultipartUpload 创建分片上传会话，并返回标识此次上传的凭据。
	InitMultipartUpload(ctx context.Context, input MultipartUploadInput) (MultipartUploadResult, error)
	// PresignMultipartPart 为指定上传会话的一个分片签发上传请求。
	PresignMultipartPart(ctx context.Context, input MultipartPartInput) (MultipartPartResult, error)
	// CompleteMultipartUpload 根据分片编号和 ETag 将已上传分片合成为目标对象。
	CompleteMultipartUpload(ctx context.Context, bucket, objectKey, uploadID string, parts []CompletePartInfo) error
	// AbortMultipartUpload 终止指定对象的分片上传会话。
	AbortMultipartUpload(ctx context.Context, bucket, objectKey, uploadID string) error
}

// MultipartLayoutValidator 描述驱动在创建分片会话前检查文件大小和分片布局的可选能力。
type MultipartLayoutValidator interface {
	// ValidateMultipartLayout 检查指定数量的分片能否容纳文件；chunkSize 为零时由客户端选择有效的分片大小。
	ValidateMultipartLayout(fileSize, chunkSize int64, partCount int) error
}

// ImageThumbnailCapable 描述支持由对象存储生成图片缩略图链接的可选能力。
type ImageThumbnailCapable interface {
	// SignedImageThumbnailURL 为指定图片的缩略图生成限时访问地址。
	SignedImageThumbnailURL(ctx context.Context, bucket, objectKey string, ttl time.Duration) (string, error)
}

// SensitiveField 描述供应商配置中的敏感字段。Get/Set 只操作 Config 的副本，
// 配置服务据此统一完成保留占位符、清空、加密、掩码、查看和审计脱敏。
type SensitiveField struct {
	// 配置中的凭据字段名，供脱敏及秘密合并时定位。
	Name string
	// 向管理端展示的凭据名称。
	Label string
	// 读取对应供应商配置中的凭据值。
	Get func(Config) string
	// 将凭据值写回对应的供应商配置。
	Set func(*Config, string)
}

// DriverDefinition 声明驱动的构造与校验方式、支持的操作及需要保护的凭据字段。
type DriverDefinition struct {
	// 写入配置和文件记录的驱动标识。
	Name string
	// 根据存储配置创建驱动实例。
	Build func(context.Context, Config) (Driver, error)
	// 检查该驱动依赖的配置是否有效。
	Validate func(Config) error
	// 根据配置及对象公开性选择实际存储桶。
	ResolveBucket func(Config, bool) string
	// 该驱动支持的直传、分片等能力。
	Capabilities DriverCapabilities
	// 该驱动需要脱敏和保护的凭据描述。
	SensitiveFields []SensitiveField
}

// DriverCapabilities 是无需实例化驱动即可查询的能力声明，用于请求参数校验和
// 管理端展示。运行时仍以 DirectUploadCapable、MultipartCapable 等接口为准。
type DriverCapabilities struct {
	// 是否支持由客户端直传到存储端。
	DirectUpload bool
	// 是否支持分片上传。
	MultipartUpload bool
	// 是否支持生成图片缩略图地址。
	ImageThumbnail bool
}

// Registry 按驱动名管理存储驱动定义，供配置校验和运行时创建实例。
type Registry struct {
	// 保护存储驱动注册表的并发访问。
	mu sync.RWMutex
	// 按驱动名索引已注册的实现及其能力声明。
	definitions map[string]DriverDefinition
}

// NewRegistry 创建可供注册存储驱动的空注册表。
func NewRegistry() *Registry {
	return &Registry{definitions: make(map[string]DriverDefinition)}
}

// Register 校验并注册存储驱动，将其声明的敏感字段加入请求日志脱敏名单。
func (r *Registry) Register(definition DriverDefinition) error {
	if r == nil {
		return errors.New("storage driver registry is nil")
	}
	name := strings.TrimSpace(definition.Name)
	if !validDriverName(name) || definition.Build == nil || definition.Validate == nil || definition.ResolveBucket == nil {
		return errors.New("storage driver definition is incomplete")
	}
	sensitiveNames := make(map[string]struct{}, len(definition.SensitiveFields))
	for index := range definition.SensitiveFields {
		field := &definition.SensitiveFields[index]
		field.Name = strings.TrimSpace(field.Name)
		field.Label = strings.TrimSpace(field.Label)
		if field.Name == "" || field.Get == nil || field.Set == nil {
			return errors.New("storage driver sensitive field definition is incomplete: " + name)
		}
		if _, exists := sensitiveNames[field.Name]; exists {
			return errors.New("storage driver sensitive field already registered: " + name + "." + field.Name)
		}
		sensitiveNames[field.Name] = struct{}{}
		if field.Label == "" {
			field.Label = field.Name
		}
	}
	definition.Name = name
	definition.SensitiveFields = append([]SensitiveField(nil), definition.SensitiveFields...)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.definitions[name]; exists {
		return errors.New("storage driver already registered: " + name)
	}
	r.definitions[name] = definition
	for _, field := range definition.SensitiveFields {
		sensitive.RegisterImmutableRequestBodyFields(field.Name)
	}
	return nil
}

// Definition 按名称查找驱动定义并复制敏感字段列表，避免调用方修改注册表。
func (r *Registry) Definition(name string) (DriverDefinition, bool) {
	if r == nil {
		return DriverDefinition{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	definition, ok := r.definitions[strings.TrimSpace(name)]
	definition.SensitiveFields = append([]SensitiveField(nil), definition.SensitiveFields...)
	return definition, ok
}

// validDriverName 检查驱动名是否由不超过二十个小写字母、数字或下划线组成。
func validDriverName(name string) bool {
	if len(name) == 0 || len(name) > 20 {
		return false
	}
	for _, char := range name {
		if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '_' {
			return false
		}
	}
	return true
}

// Names 按名称排序列出已注册的存储驱动。
func (r *Registry) Names() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	names := make([]string, 0, len(r.definitions))
	for name := range r.definitions {
		names = append(names, name)
	}
	r.mu.RUnlock()
	sort.Strings(names)
	return names
}

// Build 查找并校验驱动配置后，构建可执行存储操作的驱动实例。
func (r *Registry) Build(ctx context.Context, name string, config Config) (Driver, error) {
	definition, ok := r.Definition(name)
	if !ok {
		return nil, errors.New("unsupported storage driver: " + strings.TrimSpace(name))
	}
	if err := definition.Validate(config); err != nil {
		return nil, err
	}
	return definition.Build(ctx, config)
}

// Validate 使用注册时提供的校验器检查指定驱动的配置。
func (r *Registry) Validate(name string, config Config) error {
	definition, ok := r.Definition(name)
	if !ok {
		return errors.New("unsupported storage driver: " + strings.TrimSpace(name))
	}
	return definition.Validate(config)
}

// ResolveBucket 按驱动规则为指定可见性选择存储桶。
func (r *Registry) ResolveBucket(name string, config Config, isPublic bool) (string, error) {
	definition, ok := r.Definition(name)
	if !ok {
		return "", errors.New("unsupported storage driver: " + strings.TrimSpace(name))
	}
	return definition.ResolveBucket(config, isPublic), nil
}

// SensitiveFields 返回该驱动声明的敏感配置字段副本。
func (r *Registry) SensitiveFields(name string) ([]SensitiveField, error) {
	definition, ok := r.Definition(name)
	if !ok {
		return nil, errors.New("unsupported storage driver: " + strings.TrimSpace(name))
	}
	return append([]SensitiveField(nil), definition.SensitiveFields...), nil
}

// DefaultConfig 返回默认的文件大小、类型、签名有效期等存储设置。
func DefaultConfig() Config {
	return Config{
		SignedURLTTLSeconds: 300,
		MaxFileSizeMB:       10,
		AllowedExtensions: []string{
			".jpg", ".jpeg", ".png", ".gif", ".webp",
			".pdf", ".txt", ".csv", ".xlsx", ".docx",
		},
		AllowedMimeTypes: []string{
			"image/jpeg", "image/png", "image/gif", "image/webp",
			"application/pdf", "text/plain", "text/csv",
			"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		},
		ExportTempFileTTL: 7,
	}
}
