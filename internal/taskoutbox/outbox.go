// Package taskoutbox 管理任务提交和取消结果通知的持久化、认领与补投。
package taskoutbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

const (
	Publish  = "publish"  // 将已登记的任务送入队列。
	Resolved = "resolved" // 向一个订阅者通知取消申请的最终结果。

	Pending = "pending" // 等待投递、退避中或已被认领。
	Sent    = "sent"    // 发送方确认投递成功。
	Failed  = "failed"  // 已耗尽自动重试次数，等待人工核对。
	Stopped = "stopped" // 已取消或不再需要投递。

	maxAttempts = 5           // 首次投递与后续重试合计的上限。
	batchSize   = 50          // 一轮补投的最大记录数。
	lease       = time.Minute // 发送进程中断后允许重新认领的等待时间。
)

// ErrStopped 由发送回调返回，表示该次投递已失效，无需再重试。
var ErrStopped = errors.New("task outbox delivery stopped")

// Available 区分尚未迁移的旧库与元数据读取失败，只有前者可沿用旧投递路径。
func Available(db *gorm.DB) (bool, error) {
	query := "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ? AND table_type = 'BASE TABLE'"
	if db.Dialector.Name() == "sqlite" {
		query = "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?"
	}
	var count int
	err := db.Raw(query, model.NewTaskOutbox().TableName()).Scan(&count).Error
	return count > 0, err
}

// Put 在调用方事务中登记投递。重复提交返回 false，并用已登记的原始记录回填 item。
func Put(tx *gorm.DB, item *model.TaskOutbox) (bool, error) {
	if item.RunID == 0 || (item.Kind != Publish && item.Kind != Resolved) || item.DedupeKey == "" || len(item.DedupeKey) > 64 {
		return false, errors.New("invalid task outbox identity")
	}
	row := model.TaskOutbox{
		RunID: item.RunID, Kind: item.Kind, DedupeKey: item.DedupeKey, Payload: item.Payload,
		Status: Pending, NextAttemptAt: &utils.FormatDate{Time: tx.NowFunc().Truncate(time.Second)},
	}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		// 先由唯一键裁决，冲突后使用当前读取得并发事务刚提交的凭据。
		row = model.TaskOutbox{}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("kind = ? AND dedupe_key = ?", item.Kind, item.DedupeKey).Take(&row).Error; err != nil {
			return false, err
		}
	}
	*item = row
	return result.RowsAffected == 1, nil
}

// StopPublish 在取消事务中停止尚未确认的入队记录，保留已确认凭据和结果通知。
func StopPublish(tx *gorm.DB, runID uint) error {
	return tx.Model(&model.TaskOutbox{}).
		Where("run_id = ? AND kind = ? AND status IN ?", runID, Publish, []string{Pending, Failed}).
		Updates(map[string]any{"status": Stopped, "next_attempt_at": nil, "lease_until": nil}).Error
}

// due 筛选退避结束且没有有效认领的投递。
func due(db *gorm.DB) *gorm.DB {
	now := db.NowFunc()
	return db.Model(&model.TaskOutbox{}).Where("status = ?", Pending).
		Where("next_attempt_at IS NULL OR next_attempt_at <= ?", now).
		Where("lease_until IS NULL OR lease_until <= ?", now)
}

// Dispatch 在业务事务提交后尝试投递一条记录。db 必须是非事务连接，回调按幂等键处理重投。
func Dispatch(ctx context.Context, db *gorm.DB, id uint, send func(context.Context, model.TaskOutbox) error) error {
	var item model.TaskOutbox
	if err := db.WithContext(ctx).First(&item, id).Error; err != nil {
		return err
	}
	// 次数同时作为认领版本。条件更新提交后再调用外部服务，避免跨网络持锁。
	claim := due(db.WithContext(ctx)).Where("id = ? AND attempts = ?", id, item.Attempts)
	if item.Attempts >= maxAttempts {
		// 最后一次认领后进程中断，不能因为没有收到回执而无限重投。
		return claim.Updates(map[string]any{
			"status": Failed, "lease_until": nil, "next_attempt_at": nil, "last_error": "投递结果未确认，重试次数已耗尽",
		}).Error
	}
	item.Attempts++
	item.LeaseUntil = &utils.FormatDate{Time: db.NowFunc().Add(lease)}
	item.NextAttemptAt = nil
	result := claim.Updates(map[string]any{"attempts": item.Attempts, "lease_until": item.LeaseUntil, "next_attempt_at": nil})
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}

	sendErr := sendOnce(ctx, item, send)
	updates := map[string]any{"status": Sent, "lease_until": nil, "last_error": ""}
	var deliveryErr error
	switch {
	case errors.Is(sendErr, ErrStopped):
		updates["status"] = Stopped
	case sendErr != nil:
		failure := deliveryError{id: id, cause: sendErr}
		deliveryErr = failure
		updates["last_error"] = failure.Error()
		if item.Attempts >= maxAttempts {
			updates["status"] = Failed
		} else {
			updates["status"] = Pending
			updates["next_attempt_at"] = db.NowFunc().Add(time.Minute << (item.Attempts - 1))
		}
	}
	// 关停取消发送时仍尝试保存结果。已取消或被重新认领的记录不得被迟到的回执覆盖。
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	result = db.WithContext(finishCtx).Model(&model.TaskOutbox{}).
		Where("id = ? AND status = ? AND attempts = ?", id, Pending, item.Attempts).Updates(updates)
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}
	return deliveryErr
}

// sendOnce 限制单次发送时间，并隔离订阅者异常，避免影响同批其他投递。
func sendOnce(ctx context.Context, item model.TaskOutbox, send func(context.Context, model.TaskOutbox) error) (err error) {
	ctx, cancel := context.WithTimeout(ctx, lease/2)
	defer cancel()
	defer func() {
		if recover() != nil {
			err = errors.New("task outbox callback panicked")
		}
	}()
	return send(ctx, item)
}

// Drain 在调用方的非事务连接上补投一批到期记录，单条失败不阻断其他投递。
func Drain(ctx context.Context, db *gorm.DB, send func(context.Context, model.TaskOutbox) error) error {
	var ids []uint
	if err := due(db.WithContext(ctx)).Order("next_attempt_at, id").Limit(batchSize).Pluck("id", &ids).Error; err != nil {
		return err
	}
	var failures []error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			failures = append(failures, err)
			break
		}
		if err := Dispatch(ctx, db, id, send); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// deliveryError 避免把外部服务的响应正文或业务内容带入日志和数据库。
type deliveryError struct {
	id    uint  // 本次失败对应的投递记录。
	cause error // 供调用方判断错误类型的原始原因。
}

// Error 返回包含投递记录 ID 的脱敏错误分类。
func (e deliveryError) Error() string {
	reason := "投递失败"
	if errors.Is(e.cause, context.DeadlineExceeded) {
		reason = "投递超时"
	} else if errors.Is(e.cause, context.Canceled) {
		reason = "投递中断"
	}
	return fmt.Sprintf("task_outbox %d: %s", e.id, reason)
}

// Unwrap 允许调用方通过 errors.Is 判断具体的投递错误。
func (e deliveryError) Unwrap() error {
	return e.cause
}
