package taskcenter

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/config"
	taskcron "github.com/wannanbigpig/gin-layout/internal/cron"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
	"github.com/wannanbigpig/gin-layout/internal/taskoutbox"
)

// DispatchStats 随父任务的结束事件保存，本轮扫描结束不代表子任务已完成。
type DispatchStats struct {
	Scanned    int `json:"scanned"`    // 提交次数，含重复项
	Registered int `json:"registered"` // 本次新登记数
	Reused     int `json:"reused"`     // 已登记的同一代业务数
	Sent       int `json:"sent"`       // 新登记且已确认入队数
	Pending    int `json:"pending"`    // 新登记待补投数
	Failed     int `json:"failed"`     // 登记失败或停止投递数
}

// scanSubmitter 将扫描运行与其登记的子任务关联。
type scanSubmitter struct {
	service *TaskCenterService // 共享业务提交入口
	parent  uint               // 当前扫描的运行 ID
	mu      sync.Mutex         // 保护本轮并发提交的计数
	stats   DispatchStats      // 本次扫描的登记结果
}

// Submit 逐项提交，重复扫描不重复绑定业务。
func (s *scanSubmitter) Submit(ctx context.Context, req taskkit.SubmitRequest) (taskkit.Receipt, error) {
	receipt, err := s.service.submit(ctx, req, s.parent)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats.Scanned++
	if err != nil {
		s.stats.Failed++
	} else if receipt.Reused {
		s.stats.Reused++
	} else {
		s.stats.Registered++
		switch receipt.DispatchStatus {
		case taskoutbox.Sent:
			s.stats.Sent++
		case taskoutbox.Pending:
			s.stats.Pending++
		default:
			s.stats.Failed++
		}
	}
	return receipt, err
}

// RunCron 统一为调度、手动触发和人工重试提供提交器，直接执行的任务无需产生投递统计。
func (s *TaskCenterService) RunCron(ctx context.Context, run *model.TaskRun, fn func(context.Context) error) (*DispatchStats, error) {
	if run == nil || !taskkit.IsDispatchCron(run.TaskCode) {
		return nil, fn(ctx)
	}
	scan := &scanSubmitter{service: s, parent: run.ID}
	err := fn(taskcron.WithSubmitter(ctx, scan))
	scan.mu.Lock()
	defer scan.mu.Unlock()
	stats := scan.stats
	if stats.Scanned == 0 {
		return nil, err
	}
	if stats.Failed > 0 && err == nil {
		err = errors.New("部分子任务登记失败")
	}
	return &stats, err
}

// publishRef 仅保存投递身份，业务参数从 task_runs 读取。
type publishRef struct {
	TaskID      string // 重发沿用的消息 ID
	BusinessKey string // 含数据范围的业务键
	Generation  string // 本次预约版本
	Namespace   string // 防止配置切换后向其他命名空间投递
}

// deliveryKey 通过带边界的字段序列区分业务版本、重试序号及订阅者。
func deliveryKey(parts ...string) string {
	raw, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// errReused 用于回滚冲突提交产生的临时运行及事件，返回已登记的凭据。
var errReused = errors.New("task generation already registered")

// Submit 通过非事务连接提交业务任务，持久登记成功后即使队列暂时不可用也返回可查询的凭据。
func (s *TaskCenterService) Submit(ctx context.Context, req taskkit.SubmitRequest) (taskkit.Receipt, error) {
	return s.submit(ctx, req, 0)
}

// submit 将业务关联、运行、事件和去重凭据原子提交。
func (s *TaskCenterService) submit(ctx context.Context, req taskkit.SubmitRequest, parent uint) (taskkit.Receipt, error) {
	var receipt taskkit.Receipt
	spec, ok := taskkit.Async(req.TaskCode)
	if !ok || strings.TrimSpace(req.BusinessKey) == "" || strings.TrimSpace(req.Generation) == "" {
		return receipt, e.NewBusinessError(e.InvalidParameter, "任务未注册或缺少业务标识和版本")
	}
	q := spec.Definition.Queue
	if err := checkDispatchQueue(q); err != nil {
		return receipt, err
	}
	raw, err := json.Marshal(req.Payload)
	if err != nil || len(raw) == 0 || raw[0] != '{' {
		return receipt, e.NewBusinessError(e.InvalidParameter, "任务参数必须为 JSON 对象")
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return receipt, err
	}
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested {
		return receipt, errors.New("task submission requires a non-transactional connection")
	}
	key := deliveryKey("submit", req.TaskCode, req.BusinessKey, req.Generation)
	var item model.TaskOutbox
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var d model.TaskDefinition
		err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("status", "kind", "queue").Where("code = ? AND deleted_at = 0", req.TaskCode).Take(&d).Error
		if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (d.Status != model.TaskStatusEnabled || d.Kind != model.TaskKindAsync || d.Queue != q) {
			return e.NewBusinessError(e.InvalidParameter, "任务未启用或定义未同步")
		}
		if err != nil {
			return err
		}
		run, err := NewRecorderWithDB(tx).Enqueue(ctx, RunStart{TaskCode: req.TaskCode, SourceID: taskkit.NewTaskID(), Queue: q, ParentRunID: parent, Payload: raw})
		if err != nil {
			return err
		}
		item, err = putPublish(tx, run, key, req)
		if err != nil {
			return err
		}
		if spec.BindTx != nil {
			// 首次绑定和人工重试使用同一种载荷表示，避免重试时类型变化。
			req.Payload = json.RawMessage(raw)
			return spec.BindTx(ctx, tx, taskkit.Binding{RunID: run.ID, SubmitRequest: req})
		}
		return nil
	})
	if err != nil && !errors.Is(err, errReused) {
		return receipt, err
	}
	var ref publishRef
	if decodeErr := json.Unmarshal([]byte(item.Payload), &ref); decodeErr != nil {
		return receipt, decodeErr
	}
	receipt = taskkit.Receipt{RunID: item.RunID, TaskID: ref.TaskID, DispatchStatus: item.Status, Reused: errors.Is(err, errReused)}
	if !receipt.Reused {
		receipt.DispatchStatus = dispatchNow(ctx, db, item)
	}
	return receipt, nil
}

// checkDispatchQueue 在登记前确认目标队列有对应消费者配置。
func checkDispatchQueue(name string) error {
	cfg := config.GetConfig().Queue
	if !cfg.Enable || cfg.Queues[name] <= 0 {
		return e.NewBusinessError(e.ServiceDependencyNotReady, "队列未启用或目标队列未配置")
	}
	return nil
}

// putPublish 将本次运行的唯一投递凭据写入调用方事务。
func putPublish(tx *gorm.DB, run *model.TaskRun, key string, req taskkit.SubmitRequest) (model.TaskOutbox, error) {
	raw, _ := json.Marshal(publishRef{TaskID: run.SourceID, BusinessKey: req.BusinessKey, Generation: req.Generation, Namespace: config.GetConfig().Queue.Namespace})
	item := model.TaskOutbox{Kind: taskoutbox.Publish, RunID: run.ID, DedupeKey: key, Payload: string(raw)}
	created, err := taskoutbox.Put(tx, &item)
	if err == nil && !created {
		return item, errReused
	}
	return item, err
}

// dispatchNow 在提交后尝试一次投递，未确认时保留待投递状态供调度器恢复。
func dispatchNow(ctx context.Context, db *gorm.DB, item model.TaskOutbox) string {
	if err := taskoutbox.Dispatch(ctx, db, item.ID, deliverySender(db)); err != nil {
		log.Warn("任务待补投", zap.Uint("run_id", item.RunID), zap.Error(err))
	}
	var status string
	if err := db.WithContext(ctx).Model(&model.TaskOutbox{}).Select("status").Where("id = ?", item.ID).Take(&status).Error; err != nil {
		return taskoutbox.Pending
	}
	return status
}

// RecoverDeliveries 在调度进程直接补投已到期的消息和结果通知。
func (s *TaskCenterService) RecoverDeliveries(ctx context.Context) error {
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	return taskoutbox.Drain(ctx, db, deliverySender(db))
}

// deliverySender 仅在认领提交后执行外部操作。
func deliverySender(db *gorm.DB) func(context.Context, model.TaskOutbox) error {
	return func(ctx context.Context, item model.TaskOutbox) error {
		if item.Kind == taskoutbox.Resolved {
			return deliverCancelResult(ctx, item)
		}
		var ref publishRef
		if err := json.Unmarshal([]byte(item.Payload), &ref); err != nil {
			return err
		}
		db := db.WithContext(ctx)
		var run model.TaskRun
		err := db.First(&run, item.RunID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return taskoutbox.ErrStopped
		}
		if err != nil {
			return err
		}
		if run.SourceID != ref.TaskID || run.CancelRequestedAt != nil || run.Status == model.TaskRunStatusCanceled || run.Status == model.TaskRunStatusCanceling {
			return taskoutbox.ErrStopped
		}
		// 已被 Worker 领取意味着消息确实送达，即使发布端丢失了回执也不再重发。
		if run.Status != model.TaskRunStatusPending {
			return nil
		}
		if ref.Namespace != config.GetConfig().Queue.Namespace {
			return errors.New("queue namespace changed")
		}
		if err := checkDispatchQueue(run.Queue); err != nil {
			return err
		}
		if IsExportTaskCode(run.TaskCode) {
			return publishExport(ctx, db, &run)
		}
		spec, ok := taskkit.Async(run.TaskCode)
		if !ok || spec.Definition.Queue != run.Queue {
			return errors.New("async handler or queue missing")
		}
		if spec.CanPublish != nil {
			valid, err := spec.CanPublish(ctx, db, ref.binding(&run))
			if err != nil {
				return err
			}
			if !valid {
				return stopStaleDelivery(ctx, db, run.ID)
			}
		}
		options := []queue.JobOption{queue.WithTaskID(run.SourceID)}
		if run.MaxRetry > 0 {
			options = append(options, queue.WithMaxRetry(run.MaxRetry))
		}
		_, err = queue.PublishJSON(ctx, run.TaskCode, run.Queue, json.RawMessage(run.Payload), options...)
		return err
	}
}

// binding 使用已登记的版本和当前运行构建补投或人工重试参数。
func (ref publishRef) binding(run *model.TaskRun) taskkit.Binding {
	return taskkit.Binding{
		RunID: run.ID, RetryOfRunID: run.RetryOfRunID,
		SubmitRequest: taskkit.SubmitRequest{
			TaskCode: run.TaskCode, BusinessKey: ref.BusinessKey, Generation: ref.Generation, Payload: json.RawMessage(run.Payload),
		},
	}
}

// cancelNotice 保存一个订阅者对应的完整终态，成功明细采样后仍可发送。
type cancelNotice struct {
	Name   string               // 稳定订阅名
	Result taskkit.CancelResult // 与终态事件同时保存的结果
}

// enqueueCancelResult 与终态记账共用事务，按事件和订阅名独立去重。
func enqueueCancelResult(tx *gorm.DB, result taskkit.CancelResult) error {
	names := result.SubscriberNames
	result.SubscriberNames = nil
	for _, name := range names {
		payload, err := json.Marshal(cancelNotice{Name: name, Result: result})
		if err != nil {
			return err
		}
		_, err = taskoutbox.Put(tx, &model.TaskOutbox{Kind: taskoutbox.Resolved, RunID: result.RunID, DedupeKey: deliveryKey(fmt.Sprint(result.EventID), name), Payload: string(payload)})
		if err != nil {
			return err
		}
	}
	return nil
}

// deliverCancelResult 只向受理时登记的订阅者投递，移除处理器时保留可恢复错误。
func deliverCancelResult(ctx context.Context, item model.TaskOutbox) error {
	var notice cancelNotice
	if err := json.Unmarshal([]byte(item.Payload), &notice); err != nil {
		return err
	}
	policy := cancelPolicy(notice.Result.TaskCode)
	fn := policy.Subscribers[notice.Name]
	if notice.Name == "default" {
		fn = policy.OnResolved
	}
	if fn == nil {
		return errors.New("cancel result subscriber missing")
	}
	return fn(ctx, notice.Result)
}

// CheckExecution 在 Worker 认领后重新核对可变业务资格，避免队列等待期间已失效的预约进入处理器。
func (s *TaskCenterService) CheckExecution(ctx context.Context, run *model.TaskRun) error {
	spec, ok := taskkit.Async(run.TaskCode)
	if !ok || spec.CanPublish == nil {
		return nil
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	db = db.WithContext(ctx)
	var item model.TaskOutbox
	if err := db.Select("payload").Where("run_id = ? AND kind = ?", run.ID, taskoutbox.Publish).Take(&item).Error; err != nil {
		return err
	}
	var ref publishRef
	if err := json.Unmarshal([]byte(item.Payload), &ref); err != nil {
		return err
	}
	valid, err := spec.CanPublish(ctx, db, ref.binding(run))
	if err != nil {
		return err
	}
	if !valid {
		return queue.SkipRetry(errors.New("业务版本已失效，停止执行"))
	}
	return nil
}

// stopStaleDelivery 只关闭仍处于排队状态的失效预约，不覆盖已领取的投递或并发取消。
func stopStaleDelivery(ctx context.Context, db *gorm.DB, runID uint) error {
	err := db.Transaction(func(tx *gorm.DB) error {
		var run model.TaskRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&run, runID).Error; err != nil {
			return err
		}
		if run.Status != model.TaskRunStatusPending {
			return nil
		}
		return NewRecorderWithDB(tx).Finish(ctx, &run, RunFinish{Status: model.TaskRunStatusFailed, Error: errors.New("业务版本已失效，停止投递")})
	})
	if err != nil {
		return err
	}
	return taskoutbox.ErrStopped
}
