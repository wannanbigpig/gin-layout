package filestorage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss"
	"github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss/credentials"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"go.uber.org/zap"
)

const (
	// 指定 OSS 缩略图的等比缩放方式和目标尺寸。
	aliyunOSSThumbnailProcess = "image/resize,m_lfit,w_320,h_320"
	// OSS 单次分片上传最多包含 10000 个分片。
	aliyunOSSMaxParts = 10_000
	// OSS 要求除末片外的各分片至少为 100 KiB。
	aliyunOSSMinPartSize int64 = 100 * 1024
	// OSS 每个分片至多为 5 GiB。
	aliyunOSSMaxPartSize int64 = 5 * 1024 * 1024 * 1024
)

// AliyunOSSDriver 使用阿里云 OSS SDK 读写对象，并为客户端生成签名地址。
type AliyunOSSDriver struct {
	// 供服务端读写对象的 OSS 客户端，优先使用内网端点。
	client *oss.Client
	// 使用外部端点生成客户端可访问的预签名 URL。
	signingClient *oss.Client
	// 该驱动默认使用的物理桶。
	bucket string
	// 公开对象使用的外部访问域名。
	publicDomain string
	// 记录已经报告过删除标记的桶，避免批量逻辑删除时反复告警。
	reportedDeleteMarkers sync.Map
}

// NewAliyunOSSDriver 创建 OSS 驱动，服务端操作优先走内网端点，客户端签名使用配置的外部端点。
func NewAliyunOSSDriver(config AliyunOSSConfig) *AliyunOSSDriver {
	endpoint := firstNonEmpty(config.InternalEndpoint, config.Endpoint)
	cfg := oss.LoadDefaultConfig().
		WithRegion(config.Region).
		WithEndpoint(endpoint).
		WithUsePathStyle(config.ForcePathStyle).
		WithCredentialsProvider(credentials.NewStaticCredentialsProvider(config.AccessKeyID, config.AccessKeySecret))
	signingCfg := oss.LoadDefaultConfig().
		WithRegion(config.Region).
		WithEndpoint(config.Endpoint).
		WithUsePathStyle(config.ForcePathStyle).
		WithAdditionalHeaders([]string{"x-oss-forbid-overwrite"}).
		WithCredentialsProvider(credentials.NewStaticCredentialsProvider(config.AccessKeyID, config.AccessKeySecret))
	return &AliyunOSSDriver{
		client:        oss.NewClient(cfg),
		signingClient: oss.NewClient(signingCfg),
		bucket:        config.Bucket,
		publicDomain:  strings.TrimRight(config.PublicDomain, "/"),
	}
}

// Name 返回阿里云 OSS 驱动的注册名称。
func (d *AliyunOSSDriver) Name() string { return "aliyun_oss" }

// Put 将输入流写入 OSS 并返回存储结果。
func (d *AliyunOSSDriver) Put(ctx context.Context, input PutInput) (PutResult, error) {
	bucket := firstNonEmpty(input.Bucket, d.bucket)
	out, err := d.client.PutObject(ctx, &oss.PutObjectRequest{
		Bucket:        oss.Ptr(bucket),
		Key:           oss.Ptr(input.ObjectKey),
		Body:          input.Reader,
		ContentLength: oss.Ptr(input.Size),
		ContentType:   oss.Ptr(input.ContentType),
	})
	if err != nil {
		return PutResult{}, err
	}
	return PutResult{Bucket: bucket, ObjectKey: input.ObjectKey, ETag: strings.Trim(oss.ToString(out.ETag), "\"")}, nil
}

// Open 打开 OSS 对象的响应流，由调用方负责关闭。
func (d *AliyunOSSDriver) Open(ctx context.Context, bucket, objectKey string) (io.ReadCloser, error) {
	out, err := d.client.GetObject(ctx, &oss.GetObjectRequest{Bucket: oss.Ptr(firstNonEmpty(bucket, d.bucket)), Key: oss.Ptr(objectKey)})
	if err != nil {
		return nil, err
	}
	return out.Body, nil
}

// Exists 查询指定存储桶中是否存在对应的 OSS 对象。
func (d *AliyunOSSDriver) Exists(ctx context.Context, bucket, objectKey string) (bool, error) {
	return d.client.IsObjectExist(ctx, firstNonEmpty(bucket, d.bucket), objectKey)
}

// Delete 按对象键删除当前 OSS 对象，版本化桶返回删除标记时记录历史版本保留提示。
func (d *AliyunOSSDriver) Delete(ctx context.Context, bucket, objectKey string) error {
	bucket = firstNonEmpty(bucket, d.bucket)
	result, err := d.client.DeleteObject(ctx, &oss.DeleteObjectRequest{Bucket: oss.Ptr(bucket), Key: oss.Ptr(objectKey)})
	if err != nil {
		return err
	}
	if result.DeleteMarker {
		if _, reported := d.reportedDeleteMarkers.LoadOrStore(bucket, struct{}{}); !reported {
			log.Warn("OSS 已标记删除当前对象，历史版本由存储桶保留策略处理", zap.String("bucket", bucket))
		}
	}
	return nil
}

// BucketVersioningStatus 读取 OSS 桶版本状态，接口响应的空状态表示该桶从未开启版本控制。
func (d *AliyunOSSDriver) BucketVersioningStatus(ctx context.Context, bucket string) (string, error) {
	result, err := d.client.GetBucketVersioning(ctx, &oss.GetBucketVersioningRequest{Bucket: oss.Ptr(firstNonEmpty(bucket, d.bucket))})
	if err != nil {
		return "", err
	}
	return firstNonEmpty(oss.ToString(result.VersionStatus), "Disabled"), nil
}

// Stat 通过 OSS 对象元数据接口读取大小等信息，无需下载正文。
func (d *AliyunOSSDriver) Stat(ctx context.Context, bucket, objectKey string) (ObjectStat, error) {
	out, err := d.client.HeadObject(ctx, &oss.HeadObjectRequest{
		Bucket: oss.Ptr(firstNonEmpty(bucket, d.bucket)),
		Key:    oss.Ptr(objectKey),
	})
	if err != nil {
		return ObjectStat{}, err
	}
	stat := ObjectStat{Size: out.ContentLength}
	if out.ContentType != nil {
		stat.ContentType = *out.ContentType
	}
	return stat, nil
}

// URL 使用配置的公开域名生成对象地址，未公开或未配置域名时返回空串。
func (d *AliyunOSSDriver) URL(bucket, objectKey string, isPublic bool) string {
	if !isPublic || d.publicDomain == "" || objectKey == "" {
		return ""
	}
	return d.publicDomain + "/" + strings.TrimLeft(objectKey, "/")
}

// SignedURL 为读取指定 OSS 对象签发限时访问地址。
func (d *AliyunOSSDriver) SignedURL(ctx context.Context, bucket, objectKey string, ttl time.Duration) (string, error) {
	out, err := d.signingClient.Presign(ctx, &oss.GetObjectRequest{Bucket: oss.Ptr(firstNonEmpty(bucket, d.bucket)), Key: oss.Ptr(objectKey)}, func(options *oss.PresignOptions) {
		options.Expires = ttl
	})
	if err != nil {
		return "", err
	}
	return out.URL, nil
}

// SignedImageThumbnailURL 为 OSS 对象签发带图片缩略处理参数的限时访问地址。
func (d *AliyunOSSDriver) SignedImageThumbnailURL(ctx context.Context, bucket, objectKey string, ttl time.Duration) (string, error) {
	request := &oss.GetObjectRequest{
		Bucket:  oss.Ptr(firstNonEmpty(bucket, d.bucket)),
		Key:     oss.Ptr(objectKey),
		Process: oss.Ptr(aliyunOSSThumbnailProcess),
	}
	out, err := d.signingClient.Presign(ctx, request, func(options *oss.PresignOptions) {
		options.Expires = ttl
	})
	if err != nil {
		return "", err
	}
	return out.URL, nil
}

// PresignPutObject 为整个 OSS 对象签发 PUT 上传地址并返回 URL。
func (d *AliyunOSSDriver) PresignPutObject(ctx context.Context, bucket, objectKey string, contentType string, ttl time.Duration) (string, error) {
	result, err := d.PresignUpload(ctx, bucket, objectKey, contentType, ttl)
	return result.URL, err
}

// PresignUpload 为 OSS 直传签发禁止覆盖的 PUT 请求，返回 URL 和客户端需携带的请求头。
func (d *AliyunOSSDriver) PresignUpload(ctx context.Context, bucket, objectKey string, contentType string, ttl time.Duration) (PresignedUpload, error) {
	request := &oss.PutObjectRequest{
		Bucket:          oss.Ptr(firstNonEmpty(bucket, d.bucket)),
		Key:             oss.Ptr(objectKey),
		ForbidOverwrite: oss.Ptr("true"),
	}
	if contentType != "" {
		request.ContentType = oss.Ptr(contentType)
	}
	result, err := d.signingClient.Presign(ctx, request, func(opts *oss.PresignOptions) {
		opts.Expires = ttl
	})
	if err != nil {
		return PresignedUpload{}, err
	}
	headers := make(map[string]string, len(result.SignedHeaders)+1)
	for name, value := range result.SignedHeaders {
		headers[name] = value
	}
	if contentType != "" {
		headers["Content-Type"] = contentType
	}
	return PresignedUpload{URL: result.URL, Method: "PUT", Headers: headers}, nil
}

// ValidateMultipartLayout 在 OSS 创建会话前检查分片编号范围及文件能否按请求布局上传。
func (d *AliyunOSSDriver) ValidateMultipartLayout(fileSize, chunkSize int64, partCount int) error {
	if partCount < 1 || partCount > aliyunOSSMaxParts {
		return fmt.Errorf("OSS 分片数量须在 1 至 %d 之间", aliyunOSSMaxParts)
	}
	count := int64(partCount)
	if fileSize < (count-1)*aliyunOSSMinPartSize+1 || fileSize > count*aliyunOSSMaxPartSize {
		return errors.New("文件大小与 OSS 分片数量不匹配")
	}
	if chunkSize != 0 && (chunkSize < 1 || chunkSize > aliyunOSSMaxPartSize ||
		(partCount > 1 && chunkSize < aliyunOSSMinPartSize) || 1+(fileSize-1)/chunkSize != count) {
		return errors.New("分片大小与 OSS 限制、文件大小或分片数量不匹配")
	}
	return nil
}

// InitMultipartUpload 在 OSS 发起分片上传，返回后续分片签名和合并所需的上传标识。
func (d *AliyunOSSDriver) InitMultipartUpload(ctx context.Context, input MultipartUploadInput) (MultipartUploadResult, error) {
	bucket := firstNonEmpty(input.Bucket, d.bucket)
	out, err := d.client.InitiateMultipartUpload(ctx, &oss.InitiateMultipartUploadRequest{
		Bucket:      oss.Ptr(bucket),
		Key:         oss.Ptr(input.ObjectKey),
		ContentType: oss.Ptr(input.ContentType),
	})
	if err != nil {
		return MultipartUploadResult{}, err
	}
	return MultipartUploadResult{
		UploadID:  oss.ToString(out.UploadId),
		Bucket:    bucket,
		ObjectKey: input.ObjectKey,
	}, nil
}

// PresignMultipartPart 为指定上传会话的单个分片签发限时上传地址。
func (d *AliyunOSSDriver) PresignMultipartPart(ctx context.Context, input MultipartPartInput) (MultipartPartResult, error) {
	bucket := firstNonEmpty(input.Bucket, d.bucket)
	ttl := input.TTL
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	result, err := d.signingClient.Presign(ctx, &oss.UploadPartRequest{
		Bucket:     oss.Ptr(bucket),
		Key:        oss.Ptr(input.ObjectKey),
		UploadId:   oss.Ptr(input.UploadID),
		PartNumber: input.PartNumber,
	}, func(opts *oss.PresignOptions) {
		opts.Expires = ttl
		opts.Expiration = input.ExpiresAt
	})
	if err != nil {
		return MultipartPartResult{}, err
	}
	return MultipartPartResult{
		PartNumber: input.PartNumber,
		UploadURL:  result.URL,
		Headers:    nil,
	}, nil
}

// CompleteMultipartUpload 按分片编号排序，将客户端确认的分片提交给 OSS 合成为对象。
func (d *AliyunOSSDriver) CompleteMultipartUpload(ctx context.Context, bucket, objectKey, uploadID string, parts []CompletePartInfo) error {
	if len(parts) == 0 {
		return fmt.Errorf("parts is required")
	}
	bucket = firstNonEmpty(bucket, d.bucket)
	sortedParts := make([]oss.UploadPart, len(parts))
	for i, p := range parts {
		sortedParts[i] = oss.UploadPart{
			PartNumber: p.PartNumber,
			ETag:       oss.Ptr(p.ETag),
		}
	}
	// 分片可以乱序上传，提交给 OSS 的合并清单按编号排列，保留每一片对应的 ETag。
	sort.Slice(sortedParts, func(i, j int) bool {
		return sortedParts[i].PartNumber < sortedParts[j].PartNumber
	})
	_, err := d.client.CompleteMultipartUpload(ctx, &oss.CompleteMultipartUploadRequest{
		Bucket:   oss.Ptr(bucket),
		Key:      oss.Ptr(objectKey),
		UploadId: oss.Ptr(uploadID),
		CompleteMultipartUpload: &oss.CompleteMultipartUpload{
			Parts: sortedParts,
		},
	})
	return err
}

// AbortMultipartUpload 终止 OSS 分片上传，服务端已找不到该上传会话时也视为成功。
func (d *AliyunOSSDriver) AbortMultipartUpload(ctx context.Context, bucket, objectKey, uploadID string) error {
	bucket = firstNonEmpty(bucket, d.bucket)
	_, err := d.client.AbortMultipartUpload(ctx, &oss.AbortMultipartUploadRequest{
		Bucket:   oss.Ptr(bucket),
		Key:      oss.Ptr(objectKey),
		UploadId: oss.Ptr(uploadID),
	})
	var serviceErr *oss.ServiceError
	if errors.As(err, &serviceErr) && serviceErr.Code == "NoSuchUpload" {
		return nil
	}
	return err
}
