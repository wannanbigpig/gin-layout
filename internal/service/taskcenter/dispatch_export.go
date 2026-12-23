package taskcenter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"uuid"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
	"github.com/wannanbigpig/gin-layout/internal/taskoutbox"
)

// SubmitExport 在同一事务建立运行和导出记录。独立导出每次生成新身份，不按筛选内容去重。
func (s *TaskCenterService) SubmitExport(ctx context.Context, input RunStart) (*model.SysExportRecord, error) {
	if !IsExportTaskCode(input.TaskCode) {
		return nil, e.NewBusinessError(e.InvalidParameter)
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	managed, err := taskoutbox.Available(db.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	input.CheckExportStatus = true
	input.Source = model.TaskSourceManual
	if managed {
		input.SourceID = taskkit.NewTaskID()
	} else {
		input.SourceID = input.TaskCode + ":" + uuid.New().String()
	}
	var record *model.SysExportRecord
	var run *model.TaskRun
	var item model.TaskOutbox
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		run, err = NewRecorderWithDB(tx).Enqueue(ctx, input)
		if err != nil {
			return err
		}
		if err = checkDispatchQueue(run.Queue); err != nil {
			return err
		}
		exports := service.NewExportCenterServiceWithDeps(service.ExportCenterServiceDeps{DB: tx})
		record, _, err = exports.CreateRecordForTask(ctx, service.ExportTaskBootstrapInput{TaskCode: run.TaskCode, TaskRunID: run.ID, TriggerUserID: run.TriggerUserID, Queue: run.Queue})
		if err != nil {
			return err
		}
		if managed {
			item, err = putPublish(tx, run, deliveryKey("export", run.SourceID), taskkit.SubmitRequest{})
		}
		return err
	})
	if errors.Is(err, service.ErrExportRecordTableMissing) {
		return nil, e.NewBusinessError(e.ServiceDependencyNotReady)
	}
	if err != nil {
		return nil, err
	}
	if managed {
		dispatchNow(ctx, db, item)
	} else if err = publishExport(ctx, db.WithContext(ctx), run); err != nil {
		// 迁移前沿用同步报告发送失败的契约。
		_ = NewRecorderWithDB(db).Finish(ctx, run, RunFinish{Status: model.TaskRunStatusFailed, Error: err})
		_ = service.NewExportCenterServiceWithDeps(service.ExportCenterServiceDeps{DB: db}).MarkFailed(ctx, run.ID, model.TaskRunStatusFailed, err)
		if errors.Is(err, queue.ErrPublisherUnavailable) {
			return nil, e.NewBusinessError(e.ServiceDependencyNotReady)
		}
		return nil, err
	}
	return record, nil
}

// publishExport 用本次运行已绑定的记录构造消息，不能信任人工重试载荷中的旧 ID。
func publishExport(ctx context.Context, db *gorm.DB, run *model.TaskRun) error {
	var record model.SysExportRecord
	err := db.Select("public_id", "status").Where("task_run_id = ?", run.ID).Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && record.Status != model.TaskRunStatusPending {
		return taskoutbox.ErrStopped
	}
	if err != nil {
		return err
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(run.Payload), &payload); err != nil {
		return err
	}
	if payload == nil {
		return errors.New("invalid export payload")
	}
	payload["task_run_id"], _ = json.Marshal(run.ID)
	payload["public_id"], _ = json.Marshal(record.PublicID)
	_, err = queue.PublishJSON(ctx, run.TaskCode, run.Queue, payload, queue.ExportJobOptions(run.SourceID)...)
	return err
}

// bindRetry 在锁定重试链的同一事务切换业务归属和登记投递，不向旧运行回写新结果。
func bindRetry(ctx context.Context, tx *gorm.DB, run *model.TaskRun) (model.TaskOutbox, error) {
	var req taskkit.SubmitRequest
	if IsExportTaskCode(run.TaskCode) {
		exports := service.NewExportCenterServiceWithDeps(service.ExportCenterServiceDeps{DB: tx})
		ok, err := exports.ReassignTaskRun(ctx, run.RetryOfRunID, run.ID, run.Queue)
		if err != nil {
			return model.TaskOutbox{}, err
		}
		if !ok {
			return model.TaskOutbox{}, e.NewBusinessError(e.NotFound, "导出记录不存在，无法重试")
		}
	} else {
		spec, ok := taskkit.Async(run.TaskCode)
		if !ok || spec.Definition.Queue != run.Queue {
			return model.TaskOutbox{}, e.NewBusinessError(e.InvalidParameter, "任务未注册或队列已变更")
		}
		var old model.TaskOutbox
		if err := tx.Where("run_id = ? AND kind = ?", run.RetryOfRunID, taskoutbox.Publish).Take(&old).Error; err != nil {
			return model.TaskOutbox{}, err
		}
		var ref publishRef
		if err := json.Unmarshal([]byte(old.Payload), &ref); err != nil {
			return model.TaskOutbox{}, err
		}
		binding := ref.binding(run)
		req = binding.SubmitRequest
		if spec.BindTx != nil {
			if err := spec.BindTx(ctx, tx, binding); err != nil {
				return model.TaskOutbox{}, err
			}
		}
	}
	return putPublish(tx, run, deliveryKey("retry", fmt.Sprint(run.RetryRootRunID), fmt.Sprint(run.RetrySeq)), req)
}
