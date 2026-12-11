package form

import "github.com/wannanbigpig/gin-layout/internal/filestorage"

// StorageConfigPayload 切换当前存储驱动及设置驱动参数的请求。
type StorageConfigPayload struct {
	ActiveDriver string             `form:"active_driver" json:"active_driver" label:"存储驱动" binding:"required,max=20,storage_driver"` // 当前选用的存储驱动，内置 local=本地存储，aliyun_oss=阿里云 OSS
	Config       filestorage.Config `form:"config" json:"config" label:"存储配置" binding:"required"`                                     // 各存储驱动的配置项
}

// NewStorageConfigPayload 创建文件存储配置表单。
func NewStorageConfigPayload() *StorageConfigPayload {
	return &StorageConfigPayload{}
}

// StorageSecretQuery 指定要查询的存储驱动和敏感配置字段。
type StorageSecretQuery struct {
	Driver string `form:"driver" json:"driver" label:"存储驱动" binding:"required,max=20,storage_driver"` // 存储驱动注册名，内置 local=本地存储，aliyun_oss=阿里云 OSS
	Field  string `form:"field" json:"field" label:"敏感字段" binding:"required,max=64"`                  // 要读取的驱动密钥字段名
}

// NewStorageSecretQuery 创建读取指定存储驱动密钥的查询参数。
func NewStorageSecretQuery() *StorageSecretQuery {
	return &StorageSecretQuery{}
}
