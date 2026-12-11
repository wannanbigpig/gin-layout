package service

import (
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// fileVariantThumb 是缩略图在文件变体表中的标识。
	fileVariantThumb = "thumb"
	// thumbnailMaxDimension 限定缩略图最长边的像素数。
	thumbnailMaxDimension = 320
)

// normalizeFileVariant 将文件变体名去除首尾空白并统一为小写。
func normalizeFileVariant(variant string) string {
	return strings.ToLower(strings.TrimSpace(variant))
}

// isImageMimeType 判断 MIME 类型是否属于图片。
func isImageMimeType(mimeType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(mimeType)), "image/")
}

// ensureLocalImageThumbnail 复用仍有效的本地缩略图，或从原图生成并保存新缩略图。
func ensureLocalImageThumbnail(sourcePath string, mimeType string) (string, error) {
	sourcePath = strings.TrimSpace(sourcePath)
	if sourcePath == "" {
		return "", fmt.Errorf("source path is empty")
	}
	if !isImageMimeType(mimeType) {
		return sourcePath, nil
	}
	thumbnailPath := localThumbnailPath(sourcePath, mimeType)
	if currentThumbnailValid(sourcePath, thumbnailPath) {
		return thumbnailPath, nil
	}

	if err := os.MkdirAll(filepath.Dir(thumbnailPath), 0o755); err != nil {
		return "", fmt.Errorf("create thumbnail dir: %w", err)
	}

	sourceFile, err := os.Open(sourcePath)
	if err != nil {
		return "", fmt.Errorf("open source image: %w", err)
	}
	defer sourceFile.Close()

	imageData, _, err := image.Decode(sourceFile)
	if err != nil {
		return "", fmt.Errorf("decode source image: %w", err)
	}

	info, err := sourceFile.Stat()
	if err != nil {
		return "", err
	}
	targetImage := resizeImageIfNeeded(imageData)
	err = writeThumbnailAtomically(thumbnailPath, info.Mode().Perm()&0o666, func(output io.Writer) error {
		if targetImage == imageData {
			if _, err := sourceFile.Seek(0, io.SeekStart); err != nil {
				return err
			}
			_, err := io.Copy(output, sourceFile)
			return err
		}
		if strings.HasSuffix(thumbnailPath, ".png") {
			return png.Encode(output, targetImage)
		}
		return jpeg.Encode(output, targetImage, &jpeg.Options{Quality: 85})
	})
	if err != nil {
		return "", err
	}
	// 原图可能已在编码期间被永久删除；同时完成的清理与生成不能留下孤立缓存。
	if _, err := os.Stat(sourcePath); err != nil {
		if os.IsNotExist(err) {
			_ = os.Remove(thumbnailPath)
		}
		return "", err
	}
	return thumbnailPath, nil
}

// writeThumbnailAtomically 只在图片写入并关闭成功后发布缓存，失败时保留原缓存。
func writeThumbnailAtomically(path string, mode os.FileMode, encode func(io.Writer) error) error {
	output, err := os.CreateTemp(filepath.Dir(path), ".thumbnail-*")
	if err != nil {
		return err
	}
	defer os.Remove(output.Name())
	if err := encode(output); err != nil {
		_ = output.Close()
		return err
	}
	if err := output.Chmod(mode); err != nil {
		_ = output.Close()
		return err
	}
	if err := output.Close(); err != nil {
		return err
	}
	return os.Rename(output.Name(), path)
}

// localThumbnailPath 根据原文件路径和图片类型生成本地缩略图的文件名。
func localThumbnailPath(sourcePath string, mimeType string) string {
	ext := ".jpg"
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/png", "image/gif", "image/webp":
		ext = ".png"
	}
	// 旧版直接写最终路径，非空旧缓存也可能尚未编码完整。
	return sourcePath + ".thumb-v2" + ext
}

// currentThumbnailValid 比较源文件和缩略图的修改时间，判断现有缩略图能否复用。
func currentThumbnailValid(sourcePath string, thumbnailPath string) bool {
	sourceInfo, err := os.Stat(sourcePath)
	if err != nil {
		return false
	}
	thumbnailInfo, err := os.Stat(thumbnailPath)
	if err != nil {
		return false
	}
	return !thumbnailInfo.ModTime().Before(sourceInfo.ModTime())
}

// resizeImageIfNeeded 在图片超出缩略图边长限制时按原始比例缩小。
func resizeImageIfNeeded(src image.Image) image.Image {
	bounds := src.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()
	if width <= thumbnailMaxDimension && height <= thumbnailMaxDimension {
		return src
	}

	targetWidth := width
	targetHeight := height
	if width >= height {
		targetWidth = thumbnailMaxDimension
		targetHeight = maxInt(1, height*thumbnailMaxDimension/width)
	} else {
		targetHeight = thumbnailMaxDimension
		targetWidth = maxInt(1, width*thumbnailMaxDimension/height)
	}

	dst := image.NewRGBA(image.Rect(0, 0, targetWidth, targetHeight))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)
	return dst
}

// maxInt 取两个整数中的较大值，用于约束缩略图尺寸。
func maxInt(a int, b int) int {
	if a > b {
		return a
	}
	return b
}
