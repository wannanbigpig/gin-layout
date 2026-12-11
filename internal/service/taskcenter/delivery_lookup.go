package taskcenter

import (
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

// DeliveryRunLookup 查找当前投递最近一条满足业务条件的运行记录。
// 零值沿用调用方事务内原有的锁定读。
type DeliveryRunLookup struct {
	byPrimaryKey bool   // 是否已在独立事务中确认来源索引中的记录
	ids          []uint // 写入事务开始时可见的同一任务和来源的主键，按主键倒序
}

// WithQueueRunTransaction 在写入事务前等同一来源的未提交记录，主键查找与业务写入共用事务。
func WithQueueRunTransaction(db *gorm.DB, taskCode, sourceID string, write func(*gorm.DB, DeliveryRunLookup) error) error {
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested || sourceID == "" || db.Dialector.Name() != "mysql" {
		return WithRunLookupTransaction(db, func(tx *gorm.DB) error {
			return write(tx, DeliveryRunLookup{})
		})
	}

	if err := WithRunLookupTransaction(db, func(tx *gorm.DB) error {
		// 覆盖索引只取来源索引锁。先释放这些锁，再等主键，明细删除就不会反向等待来源索引。
		var count int64
		return tx.Raw("SELECT COUNT(*) FROM task_runs FORCE INDEX (tr_source_id) WHERE source_id = ? FOR SHARE", sourceID).
			Scan(&count).Error
	}); err != nil {
		return err
	}
	return WithRunLookupTransaction(db, func(tx *gorm.DB) error {
		lookup := DeliveryRunLookup{byPrimaryKey: true}
		// 重新取可见主键，包含两阶段之间提交的记录。状态、队列和尝试次数在主键加锁时复核。
		if err := tx.Model(&model.TaskRun{}).Where("task_code = ? AND source_id = ?", taskCode, sourceID).
			Order("id DESC").Pluck("id", &lookup.ids).Error; err != nil {
			return err
		}
		return write(tx, lookup)
	})
}

// Find 锁定按主键倒序找到的首条匹配记录，调用方传入原有的筛选条件。
func (lookup DeliveryRunLookup) Find(query *gorm.DB, run *model.TaskRun) error {
	query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	if !lookup.byPrimaryKey {
		return query.Order("id DESC").First(run).Error
	}
	query = query.Table("`task_runs` FORCE INDEX (`PRIMARY`)").Session(&gorm.Session{})
	for _, id := range lookup.ids {
		err := query.Where("id = ?", id).Take(run).Error
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
	}
	return gorm.ErrRecordNotFound
}
