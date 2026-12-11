package data

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wannanbigpig/gin-layout/config/autoload"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

// mongoLifecycleTimeout 限制探测主节点和关闭客户端时各自的等待时间。
const mongoLifecycleTimeout = 5 * time.Second

// mongoDatabase 保存已对外发布的数据库句柄，启用前或关闭后为 nil。
var mongoDatabase atomic.Pointer[mongo.Database]

// MongoDB 返回 InitData 建立的共享数据库句柄。未启用、初始化失败或关闭后返回 nil。
func MongoDB() *mongo.Database {
	return mongoDatabase.Load()
}

// openMongoDB 校验连接串并探测主节点，成功后才返回指定数据库的句柄。
func openMongoDB(cfg autoload.MongoDBConfig) (*mongo.Database, error) {
	if strings.TrimSpace(cfg.URI) == "" || strings.TrimSpace(cfg.Database) == "" {
		return nil, errors.New("mongodb.uri and mongodb.database are required when MongoDB is enabled")
	}
	opts := options.Client().ApplyURI(cfg.URI)
	if err := opts.Validate(); err != nil {
		// 驱动的解析错误可能包含 URI 中的凭据或选项值。
		return nil, errors.New("invalid mongodb.uri: check the connection string and its options")
	}
	client, err := mongo.Connect(opts)
	if err != nil {
		return nil, fmt.Errorf("create MongoDB client: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), mongoLifecycleTimeout)
	defer cancel()
	if err := client.Ping(ctx, readpref.Primary()); err != nil {
		_ = disconnectMongoDB(client)
		return nil, fmt.Errorf("ping MongoDB primary: %w", err)
	}
	return client.Database(cfg.Database), nil
}

// disconnectMongoDB 在限定时间内释放 MongoDB 客户端及其连接池。
func disconnectMongoDB(client *mongo.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), mongoLifecycleTimeout)
	defer cancel()
	return client.Disconnect(ctx)
}
