package autoload

// MongoDBConfig 配置可选的 MongoDB 数据库。连接池、认证和 TLS 选项通过 URI 指定。
type MongoDBConfig struct {
	Enable   bool   `mapstructure:"enable"`   // 是否在启动时建立 MongoDB 连接。
	URI      string `mapstructure:"uri"`      // 传给驱动的 MongoDB 连接串，可包含认证信息。
	Database string `mapstructure:"database"` // 共享句柄选用的数据库名，启用 MongoDB 时必填。
}
