package autoload

const (
	// CacheDriverMemory 选择进程内缓存，各实例分别保存数据。
	CacheDriverMemory = "memory"
	// CacheDriverRedis 选择 Redis 缓存，实例共享同一份数据。
	CacheDriverRedis = "redis"
)

// CacheConfig 选择业务缓存的存储，Redis 连接取自 redis.*。
type CacheConfig struct {
	Driver string `mapstructure:"driver"` // 缓存驱动，memory=进程内存，redis=共享 Redis。
}

// Cache 提供业务缓存的默认配置，使用进程内存。
var Cache = CacheConfig{Driver: CacheDriverMemory}
