package filestorage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LocalDriver 依据资源的公开性在本机公开目录或私有目录读写对象。
type LocalDriver struct {
	// 公开对象的本机存储根目录。
	publicBasePath string
	// 私有对象的本机存储根目录。
	privateBasePath string
}

// NewLocalDriver 分别解析公开与私有目录配置，构建本地文件驱动。
func NewLocalDriver(config LocalConfig, fallbackPublicPath, fallbackPrivatePath string) *LocalDriver {
	publicPath := firstNonEmpty(config.PublicBasePath, config.BasePath, fallbackPublicPath)
	privatePath := firstNonEmpty(config.PrivateBasePath, config.BasePath, fallbackPrivatePath)
	return &LocalDriver{publicBasePath: publicPath, privateBasePath: privatePath}
}

// Name 返回本地文件驱动的注册名称。
func (d *LocalDriver) Name() string { return "local" }

// Put 创建目标目录并将输入流写入本地对象文件。
func (d *LocalDriver) Put(_ context.Context, input PutInput) (PutResult, error) {
	target, err := d.resolve(input.Bucket, input.ObjectKey)
	if err != nil {
		return PutResult{}, err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return PutResult{}, err
	}
	file, err := os.Create(target)
	if err != nil {
		return PutResult{}, err
	}
	defer file.Close()
	if _, err := io.Copy(file, input.Reader); err != nil {
		return PutResult{}, err
	}
	if err := file.Sync(); err != nil {
		return PutResult{}, err
	}
	return PutResult{Bucket: input.Bucket, ObjectKey: input.ObjectKey}, nil
}

// Open 打开对象对应的本地文件供调用方读取并关闭。
func (d *LocalDriver) Open(_ context.Context, bucket, objectKey string) (io.ReadCloser, error) {
	path, err := d.resolve(bucket, objectKey)
	if err != nil {
		return nil, err
	}
	return os.Open(path)
}

// Exists 检查对象对应的本地文件是否存在，保留路径或文件系统错误。
func (d *LocalDriver) Exists(_ context.Context, bucket, objectKey string) (bool, error) {
	path, err := d.resolve(bucket, objectKey)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

// Stat 获取本地对象的文件大小。
func (d *LocalDriver) Stat(_ context.Context, bucket, objectKey string) (ObjectStat, error) {
	target, err := d.resolve(bucket, objectKey)
	if err != nil {
		return ObjectStat{}, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return ObjectStat{}, err
	}
	return ObjectStat{Size: info.Size()}, nil
}

// Delete 删除本地对象，文件已不存在时也视为成功。
func (d *LocalDriver) Delete(_ context.Context, bucket, objectKey string) error {
	path, err := d.resolve(bucket, objectKey)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// URL 将对象键转义为以斜杠开头的访问路径。
func (d *LocalDriver) URL(bucket, objectKey string, _ bool) string {
	if objectKey == "" {
		return ""
	}
	return "/" + strings.TrimLeft(url.PathEscape(objectKey), "/")
}

// SignedURL 返回本地对象的相对访问路径，本地驱动不会生成限时签名。
func (d *LocalDriver) SignedURL(_ context.Context, bucket, objectKey string, _ time.Duration) (string, error) {
	return d.URL(bucket, objectKey, false), nil
}

// PresignPutObject 返回本地驱动不支持预签名 PUT 上传的错误。
func (d *LocalDriver) PresignPutObject(_ context.Context, _, _ string, _ string, _ time.Duration) (string, error) {
	return "", errors.New("local driver does not support presigned PUT upload")
}

// BasePath 返回指定桶实际使用的本地根目录，供后续读写和保存对象位置时使用。
func (d *LocalDriver) BasePath(bucket string) string {
	if bucket == "public" {
		return d.publicBasePath
	}
	return d.privateBasePath
}

// resolve 按桶选择本地根目录，规范化对象键，并拒绝路径文本解析后越出该目录的目标。
func (d *LocalDriver) resolve(bucket, objectKey string) (string, error) {
	if objectKey == "" {
		return "", fmt.Errorf("object_key is required")
	}
	absBase, err := filepath.Abs(d.BasePath(bucket))
	if err != nil {
		return "", err
	}
	target := filepath.Join(absBase, filepath.Clean(strings.ReplaceAll(objectKey, "\\", "/")))
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	if absTarget != absBase && !strings.HasPrefix(absTarget, absBase+string(filepath.Separator)) {
		return "", fmt.Errorf("object_key escapes storage root")
	}
	return absTarget, nil
}

// firstNonEmpty 返回第一个去除首尾空白后仍有内容的原始值。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
