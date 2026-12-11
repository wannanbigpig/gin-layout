package service

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
)

// 异步聚合写 last_accessed_at，规避热点行频繁 UPDATE。
//
// 写入路径：把 (fileID, now) 写入一个固定 Redis ZSet，由后台 cron 周期 Flush。
// 选择 Redis ZSet 的原因：
//   - 单 key 即可承载所有待 flush 文件；
//   - ZADD GT 选项保证同一文件只保留“最新一次”访问时间，去抖到秒级粒度；
//   - 取数后按时间戳分组成少量 UPDATE，消除热点行高频写。
//
// 兜底：Redis 不可用 / ZADD 出错时退化为直接同步 UpdateById，确保不丢访问时间。
const (
	// fileAccessPendingKey 是暂存待写回文件访问时间的 Redis 键。
	fileAccessPendingKey = "file_resource:last_accessed_pending"
	// fileAccessFlushBatch 限定每批从缓存写回的文件访问记录数。
	fileAccessFlushBatch = 1000
	// fileAccessRedisTimeoutOp 限定一次文件访问聚合缓存操作的等待时长。
	fileAccessRedisTimeoutOp = 500 * time.Millisecond
	// fileAccessMaxFlushIterations 限制单次 Flush 的排空轮数，避免高访问量下 pending ZSet
	// 持续累积（每分钟仅排一批会丢不掉积压），同时给个上限防止单轮 cron 长时间占用。
	fileAccessMaxFlushIterations = 50
)

// fileAccessStore 抽象出 ZSet 操作，便于单测。
type fileAccessStore interface {
	// ZAddGT 记录文件的最新访问时间，已有记录只在时间更晚时更新。
	ZAddGT(ctx context.Context, key string, score float64, member string) error
	// ZPopMin 按访问时间从早到晚取出并移除一批待处理记录。
	ZPopMin(ctx context.Context, key string, count int64) ([]redis.Z, error)
	// ZAddBatch 按原 score 回写一批成员，用于 Flush 阶段 UPDATE 失败时无损回滚。
	// 实现需保证：若同名成员已被新一次访问以更新的 score 写入，则保留较大者（不覆盖更新的 score）。
	ZAddBatch(ctx context.Context, key string, members []redis.Z) error
}

// redisFileAccessStore 使用 Redis 存储尚待批量写回的文件访问时间。
type redisFileAccessStore struct {
	client redis.Cmdable // 保存文件最近访问时间的 Redis 客户端
}

// ZAddGT 将文件访问事件写入有序集合，仅用较新的时间更新已有成员。
func (s redisFileAccessStore) ZAddGT(ctx context.Context, key string, score float64, member string) error {
	if s.client == nil {
		return errors.New("redis client unavailable")
	}
	return s.client.ZAddArgs(ctx, key, redis.ZAddArgs{
		GT: true,
		Members: []redis.Z{
			{Score: score, Member: member},
		},
	}).Err()
}

// ZPopMin 从有序集合取出并移除一批时间最早的文件访问事件。
func (s redisFileAccessStore) ZPopMin(ctx context.Context, key string, count int64) ([]redis.Z, error) {
	if s.client == nil {
		return nil, errors.New("redis client unavailable")
	}
	return s.client.ZPopMin(ctx, key, count).Result()
}

// ZAddBatch 使用 pipeline 一次提交所有回写命令，并加 GT 选项避免覆盖新一轮访问写入。
func (s redisFileAccessStore) ZAddBatch(ctx context.Context, key string, members []redis.Z) error {
	if s.client == nil {
		return errors.New("redis client unavailable")
	}
	if len(members) == 0 {
		return nil
	}
	pipe := s.client.Pipeline()
	for _, m := range members {
		pipe.ZAddArgs(ctx, key, redis.ZAddArgs{
			GT:      true,
			Members: []redis.Z{m},
		})
	}
	_, err := pipe.Exec(ctx)
	return err
}

// FileAccessAggregator 负责把高频 last_accessed_at 写入合并到 Redis，再周期落库。
type FileAccessAggregator struct {
	store     fileAccessStore          // 按文件 ID 聚合最后访问时间的暂存区
	dbFn      func() (*gorm.DB, error) // 获取可写入文件访问时间的数据库连接
	tableName string                   // 写回最近访问时间的文件表名
	now       func() time.Time         // 提供文件访问时间
	batchSize int64                    // 每批出队并写回数据库的文件数
}

var (
	// defaultFileAccessAggregator 是进程共用的文件访问时间聚合器，将频繁的访问写入合并后批量落库。
	defaultFileAccessAggregator *FileAccessAggregator
	// defaultFileAccessAggregatorOnce 保证首次获取默认聚合器时只初始化一次。
	defaultFileAccessAggregatorOnce sync.Once
)

// DefaultFileAccessAggregator 返回全局聚合器，使用项目默认的 Redis / DB。
func DefaultFileAccessAggregator() *FileAccessAggregator {
	defaultFileAccessAggregatorOnce.Do(func() {
		defaultFileAccessAggregator = &FileAccessAggregator{
			store:     redisFileAccessStore{client: nil}, // 延迟取，避免初始化期 Redis 未就绪
			dbFn:      func() (*gorm.DB, error) { return model.GetDB() },
			tableName: model.NewUploadFiles().TableName(),
			now:       time.Now,
			batchSize: fileAccessFlushBatch,
		}
	})
	return defaultFileAccessAggregator
}

// SetFileAccessAggregatorForTesting 仅供测试使用：替换默认聚合器并返回还原函数。
func SetFileAccessAggregatorForTesting(agg *FileAccessAggregator) func() {
	defaultFileAccessAggregatorOnce.Do(func() {})
	previous := defaultFileAccessAggregator
	defaultFileAccessAggregator = agg
	return func() {
		defaultFileAccessAggregator = previous
	}
}

// Mark 记录一次文件访问。Redis 不可用时退化为同步 UpdateById（best-effort，错误吞掉）。
//
// 注意：写入路径必须不阻塞且不返回错误，保留调用方 `_ = ...` 的忽略错误语义。
func (a *FileAccessAggregator) Mark(uploadFile *model.UploadFiles) {
	if a == nil || uploadFile == nil || uploadFile.ID == 0 {
		return
	}
	now := a.now()

	store := a.resolveStore()
	if store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), fileAccessRedisTimeoutOp)
		defer cancel()
		if err := store.ZAddGT(ctx, fileAccessPendingKey, float64(now.Unix()), strconv.FormatUint(uint64(uploadFile.ID), 10)); err == nil {
			return
		} else {
			// Redis 异常仅记录 debug 级别，避免高频访问下日志风暴。
			if log.Logger != nil {
				log.Logger.Debug("file access aggregator zadd failed, fallback to sync update",
					zap.Uint("file_id", uploadFile.ID),
					zap.Error(err),
				)
			}
		}
	}

	// 同步与延迟刷写使用相同的单调更新条件。
	db, err := a.dbFn()
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), fileAccessRedisTimeoutOp)
		defer cancel()
		err = a.advanceAccessTime(db.WithContext(ctx), []uint64{uint64(uploadFile.ID)}, now).Error
	}
	if err != nil && log.Logger != nil {
		log.Logger.Warn("file access fallback update failed", zap.Uint("file_id", uploadFile.ID), zap.Error(err))
	}
}

// Flush 从 Redis 取出待写入项并按时间戳分组批量 UPDATE。返回实际写入条数与可能的错误。
//
// 设计要点：
//   - 使用 ZPOPMIN 消费式取出：成功取出即从 ZSet 移除，避免重复刷写；
//   - UPDATE 失败时按原 score 回写到 ZSet，同时返回写库或回写错误；
//   - 任一分组失败后返回错误，结束本轮，避免反复弹出同一批故障记录。
func (a *FileAccessAggregator) Flush(ctx context.Context) (int, error) {
	if a == nil {
		return 0, nil
	}
	store := a.resolveStore()
	if store == nil {
		return 0, nil
	}

	batchSize := a.batchSize
	if batchSize <= 0 {
		batchSize = fileAccessFlushBatch
	}

	// 循环排空 pending ZSet：单批取满说明可能还有积压，继续取下一批；
	// 取不满或取空即结束，并以 fileAccessMaxFlushIterations 兜底避免单轮 cron 占用过久。
	total := 0
	for iter := 0; iter < fileAccessMaxFlushIterations; iter++ {
		written, popped, err := a.flushBatch(ctx, store, batchSize)
		total += written
		if err != nil {
			return total, err
		}
		if popped < int(batchSize) {
			break
		}
	}
	return total, nil
}

// flushBatch 取出并落库一批待写入项，返回实际写入条数、本批取出条数与可能的错误。
func (a *FileAccessAggregator) flushBatch(ctx context.Context, store fileAccessStore, batchSize int64) (int, int, error) {
	popCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	items, err := store.ZPopMin(popCtx, fileAccessPendingKey, batchSize)
	if err != nil && !errors.Is(err, redis.Nil) {
		return 0, 0, err
	}
	if len(items) == 0 {
		return 0, 0, nil
	}

	// 按时间戳分组（同一秒内的多个 ID 共用一条 UPDATE）。
	// 同时记录每个 (id -> score) 映射，便于失败后准确回写原始 score（避免向前/向后偏移）。
	groups := make(map[int64][]uint64, 4)
	idScore := make(map[uint64]float64, len(items))
	for _, item := range items {
		member, ok := item.Member.(string)
		if !ok || member == "" {
			continue
		}
		id, parseErr := strconv.ParseUint(member, 10, 64)
		if parseErr != nil || id == 0 {
			continue
		}
		ts := int64(item.Score)
		groups[ts] = append(groups[ts], id)
		// 同一 ID 在 ZPOPMIN 结果里不会出现多次（ZSet 同名成员只有一条记录），无需去重。
		idScore[id] = item.Score
	}
	if len(groups) == 0 {
		return 0, len(items), nil
	}

	db, err := a.dbFn()
	if err != nil {
		// DB 不可用：把本批 ID 整体按原 score 回写，避免数据丢失。
		return 0, len(items), errors.Join(err, requeueFileAccess(ctx, store, items))
	}

	written := 0
	var writeErr error
	var pending []redis.Z
	for ts, ids := range groups {
		result := a.advanceAccessTime(db.WithContext(ctx), ids, time.Unix(ts, 0))
		if result.Error != nil {
			writeErr = errors.Join(writeErr, result.Error)
			for _, id := range ids {
				pending = append(pending, redis.Z{Score: idScore[id], Member: strconv.FormatUint(id, 10)})
			}
			continue
		}
		written += int(result.RowsAffected)
	}
	if writeErr != nil {
		return written, len(items), errors.Join(writeErr, requeueFileAccess(ctx, store, pending))
	}
	return written, len(items), nil
}

// advanceAccessTime 批量写入较新的文件访问时间，避免迟到事件覆盖更新记录。
func (a *FileAccessAggregator) advanceAccessTime(db *gorm.DB, ids []uint64, at time.Time) *gorm.DB {
	tableName := a.tableName
	if tableName == "" {
		tableName = model.NewUploadFiles().TableName()
	}
	return db.Table(tableName).Where("id IN ? AND (last_accessed_at IS NULL OR last_accessed_at < ?)", ids, at).
		UpdateColumn("last_accessed_at", at)
}

// requeueFileAccess 将未成功处理的文件访问事件放回 Redis 待处理集合。
func requeueFileAccess(ctx context.Context, store fileAccessStore, items []redis.Z) error {
	requeueCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fileAccessRedisTimeoutOp)
	defer cancel()
	return store.ZAddBatch(requeueCtx, fileAccessPendingKey, items)
}

// resolveStore 获取文件访问聚合使用的存储，默认实现跟随当前 Redis 连接。
func (a *FileAccessAggregator) resolveStore() fileAccessStore {
	if a == nil {
		return nil
	}
	if a.store != nil {
		// 默认 redisFileAccessStore.client 为 nil 时，每次实时从 data.RedisClient() 取，保证 Redis 后期初始化也能拿到。
		if rs, ok := a.store.(redisFileAccessStore); ok && rs.client == nil {
			client := data.RedisClient()
			if client == nil {
				return nil
			}
			return redisFileAccessStore{client: client}
		}
		return a.store
	}
	client := data.RedisClient()
	if client == nil {
		return nil
	}
	return redisFileAccessStore{client: client}
}

// markFileAccessed 是 common.go 写入路径的入口，包装默认聚合器，保持调用点最小化。
func markFileAccessed(uploadFile *model.UploadFiles) {
	DefaultFileAccessAggregator().Mark(uploadFile)
}

// FlushFileAccessPending 是 cron handler 的入口。
func FlushFileAccessPending(ctx context.Context) error {
	written, err := DefaultFileAccessAggregator().Flush(ctx)
	if err != nil {
		if log.Logger != nil {
			log.Logger.Warn("flush file access pending failed", zap.Error(err))
		}
		return err
	}
	if written > 0 && log.Logger != nil {
		log.Logger.Debug("flush file access pending", zap.Int("written", written))
	}
	return nil
}
