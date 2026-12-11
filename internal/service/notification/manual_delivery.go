package notification

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/redisutil"
)

const (
	// manualNotificationQueueSize 限制本实例待实时分发的手动通知批次数。
	manualNotificationQueueSize = 16
	// manualPublishBatchSize 限制一次 Redis pipeline 中的收件人数。
	manualPublishBatchSize = 200
	// manualNotificationTimeout 限制单批手动通知占用后台分发协程的时间。
	manualNotificationTimeout = 15 * time.Second
)

// manualNotificationBatch 保存一批已入库、等待实时分发的通知。
type manualNotificationBatch struct {
	service    *Service // 本次发送所用的通知服务
	db         *gorm.DB // 用于统计本批收件人未读消息的数据库会话
	messageIDs []uint   // 事务已提交的消息主键
	batchID    string   // 诊断实时分发延迟及丢失时使用的通知批次号
}

// manualNotificationDelivery 管理进程内手动通知分发队列和关闭顺序。
var manualNotificationDelivery struct {
	mu      sync.Mutex                   // 保护队列启停，防止停止与入队并发关闭通道
	stopped bool                         // 服务已进入停机流程，禁止后续入队
	pending chan manualNotificationBatch // 已入库且待处理的手动通知批次
	cancel  context.CancelFunc           // 停机排空超时时取消当前分发
	done    chan struct{}                // 分发退出信号
}

// queueManualNotification 为已提交的通知安排实时投递，队列满时记录批次以便诊断。
func queueManualNotification(batch manualNotificationBatch) {
	state := &manualNotificationDelivery
	state.mu.Lock()
	if !state.stopped {
		if state.pending == nil {
			state.pending = make(chan manualNotificationBatch, manualNotificationQueueSize)
			state.done = make(chan struct{})
			var ctx context.Context
			ctx, state.cancel = context.WithCancel(context.Background())
			go runManualNotificationDelivery(ctx, state.pending, state.done)
		}
		select {
		case state.pending <- batch:
			state.mu.Unlock()
			return
		default:
		}
	}
	state.mu.Unlock()
	if log.Logger != nil {
		log.Logger.Warn("手动通知已入库但未进入实时投递队列", zap.String("batch_id", batch.batchID), zap.Int("recipients", len(batch.messageIDs)))
	}
}

// runManualNotificationDelivery 按入队顺序投递通知批次，限制每批处理耗时。
func runManualNotificationDelivery(ctx context.Context, pending <-chan manualNotificationBatch, done chan<- struct{}) {
	defer close(done)
	for batch := range pending {
		if ctx.Err() != nil {
			return
		}
		batchCtx, cancel := context.WithTimeout(ctx, manualNotificationTimeout)
		batch.deliver(batchCtx)
		cancel()
	}
}

// deliver 分批读取仍存在的通知，向旧客户端尽量提供最新的状态快照。
func (batch manualNotificationBatch) deliver(ctx context.Context) {
	db := batch.db.WithContext(ctx)
	remote := make([]Event, 0, len(batch.messageIDs))
	for start := 0; start < len(batch.messageIDs) && ctx.Err() == nil; start += manualPublishBatchSize {
		ids := batch.messageIDs[start:min(start+manualPublishBatchSize, len(batch.messageIDs))]
		var messages []*model.SysMessage
		if err := db.Order("id").Find(&messages, ids).Error; err != nil {
			if log.Logger != nil {
				log.Logger.Warn("手动通知已入库但无法读取实时投递快照", zap.String("batch_id", batch.batchID), zap.Error(err))
			}
			return
		}
		userIDs := make([]uint, 0, len(messages))
		for _, msg := range messages {
			userIDs = append(userIDs, msg.UserID)
		}
		events := batch.service.manualNotificationEvents(db, messages, userIDs)
		for _, event := range events {
			batch.service.broadcastFn(event)
		}
		remote = append(remote, events...)
	}
	// 所有本机收件人先进入连接队列；Redis 慢响应或失败不会阻塞本机的后续分发。
	for start := 0; start < len(remote) && ctx.Err() == nil; start += manualPublishBatchSize {
		if err := publishManualNotifications(ctx, remote[start:min(start+manualPublishBatchSize, len(remote))]); err != nil {
			if log.Logger != nil {
				log.Logger.Warn("手动通知跨实例实时投递失败", zap.String("batch_id", batch.batchID), zap.Int("events_remaining", len(remote)-start), zap.Error(err))
			}
			return
		}
	}
}

// StopManualNotificationDelivery 停止接收批次并限时完成已排队的实时投递。
func StopManualNotificationDelivery(timeout time.Duration) bool {
	state := &manualNotificationDelivery
	state.mu.Lock()
	if !state.stopped {
		state.stopped = true
		if state.pending != nil {
			close(state.pending)
		}
	}
	cancel, done := state.cancel, state.done
	state.mu.Unlock()
	if done == nil {
		return true
	}
	defer cancel()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// publishManualNotifications 用 Redis pipeline 批量发布跨实例事件，保持原事件协议。
func publishManualNotifications(ctx context.Context, events []Event) error {
	if cfg := config.GetConfig(); cfg == nil || !cfg.Redis.Enable {
		return nil
	}
	client := data.RedisClient()
	if client == nil {
		return nil
	}
	publishCtx, cancel := context.WithTimeout(ctx, realtimePublishTTL)
	defer cancel()
	channel := redisutil.Channel(realtimeChannel)
	_, err := client.Pipelined(publishCtx, func(pipe redis.Pipeliner) error {
		for _, event := range events {
			payload, err := json.Marshal(redisEventPayload{Source: realtimeSourceID, Event: event})
			if err != nil {
				return err
			}
			pipe.Publish(publishCtx, channel, payload)
		}
		return nil
	})
	return err
}
