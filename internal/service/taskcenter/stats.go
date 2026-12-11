package taskcenter

import (
	"hash/fnv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/jobs"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// taskRunStatsWindow 是任务统计按小时聚合时使用的窗口时长。
const taskRunStatsWindow = time.Hour

// detailDecision 指明本次任务执行是否保留明细及采用的记录模式。
type detailDecision struct {
	Keep bool  // 是否为本次任务运行保留可查询的执行明细
	Mode uint8 // 明细记录方式，1=全量，2=抽样命中，3=强制保留，4=不保留
}

// resolveDetailDecision 结合任务状态和成功记录策略决定是否保留本次执行明细。
func resolveDetailDecision(tx *gorm.DB, run *model.TaskRun, status uint8) detailDecision {
	if run == nil {
		return detailDecision{Keep: true, Mode: model.TaskDetailRecordAll}
	}
	if status != model.TaskRunStatusSuccess {
		return detailDecision{Keep: true, Mode: model.TaskDetailRecordForced}
	}

	definition := loadTaskDefinitionForStats(tx, run.TaskCode)
	if shouldForceSuccessDetail(run, definition) {
		return detailDecision{Keep: true, Mode: model.TaskDetailRecordForced}
	}
	if definition == nil {
		return detailDecision{Keep: true, Mode: model.TaskDetailRecordAll}
	}

	switch normalizeRecordSuccessMode(definition.RecordSuccessMode) {
	case model.TaskRecordSuccessNone:
		return detailDecision{Keep: false, Mode: model.TaskDetailRecordNone}
	case model.TaskRecordSuccessSample:
		if shouldSampleSuccess(run, definition.RecordSuccessRate) {
			return detailDecision{Keep: true, Mode: model.TaskDetailRecordSampled}
		}
		return detailDecision{Keep: false, Mode: model.TaskDetailRecordNone}
	case model.TaskRecordSuccessInterval:
		if shouldRecordByInterval(tx, run, definition.RecordSuccessIntervalSeconds) {
			return detailDecision{Keep: true, Mode: model.TaskDetailRecordSampled}
		}
		return detailDecision{Keep: false, Mode: model.TaskDetailRecordNone}
	default:
		return detailDecision{Keep: true, Mode: model.TaskDetailRecordAll}
	}
}

// normalizeRecordSuccessMode 校准成功记录策略值，未识别的值采用默认模式。
func normalizeRecordSuccessMode(mode uint8) uint8 {
	switch mode {
	case model.TaskRecordSuccessSample, model.TaskRecordSuccessInterval, model.TaskRecordSuccessNone:
		return mode
	default:
		return model.TaskRecordSuccessAll
	}
}

// loadTaskDefinitionForStats 读取用于任务统计与明细保留判断的有效任务定义。
func loadTaskDefinitionForStats(tx *gorm.DB, taskCode string) *model.TaskDefinition {
	taskCode = strings.TrimSpace(taskCode)
	if tx == nil || taskCode == "" {
		return nil
	}
	var definition model.TaskDefinition
	if err := tx.Where("code = ? AND deleted_at = 0", taskCode).First(&definition).Error; err != nil {
		return nil
	}
	return &definition
}

// shouldForceSuccessDetail 判断取消请求、重试或人工触发等运行是否应强制保留成功明细。
func shouldForceSuccessDetail(run *model.TaskRun, definition *model.TaskDefinition) bool {
	if run == nil {
		return false
	}
	if run.CancelRequestedAt != nil || run.RetryOfRunID > 0 || run.RetryRootRunID > 0 {
		return true
	}
	if run.Source == model.TaskSourceManual || run.TriggerUserID > 0 {
		if definition == nil || definition.RecordDetailOnManual != 0 {
			return true
		}
	}
	if definition != nil && definition.IsHighRisk == model.TaskHighRisk {
		return true
	}
	return IsExportTaskCode(run.TaskCode)
}

// IsExportTaskCode 判断任务编码是否为受导出专用策略约束的内置导出任务。
func IsExportTaskCode(taskCode string) bool {
	switch strings.TrimSpace(taskCode) {
	case jobs.TypeExportRequestLog, jobs.TypeExportFileList:
		return true
	default:
		return false
	}
}

// shouldSampleSuccess 基于任务运行标识进行稳定采样，决定是否保留此次成功明细。
func shouldSampleSuccess(run *model.TaskRun, rate uint8) bool {
	if rate >= 100 {
		return true
	}
	if rate == 0 || run == nil {
		return false
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(run.TaskCode))
	_, _ = h.Write([]byte(":"))
	_, _ = h.Write([]byte(run.SourceID))
	_, _ = h.Write([]byte(":"))
	_, _ = h.Write([]byte(time.Now().Format("200601021504")))
	return h.Sum32()%100 < uint32(rate)
}

// shouldRecordByInterval 根据最近保留记录的时间判断是否达到下一次记录间隔。
func shouldRecordByInterval(tx *gorm.DB, run *model.TaskRun, seconds int) bool {
	if tx == nil || run == nil {
		return true
	}
	if seconds <= 0 {
		return true
	}
	cutoff := time.Now().Add(-time.Duration(seconds) * time.Second)
	var count int64
	err := tx.Model(&model.TaskRun{}).
		Where("id <> ? AND task_code = ? AND status = ? AND detail_record_mode IN ? AND finished_at >= ?",
			run.ID,
			run.TaskCode,
			model.TaskRunStatusSuccess,
			[]any{model.TaskDetailRecordAll, model.TaskDetailRecordSampled, model.TaskDetailRecordForced},
			cutoff).
		Count(&count).Error
	return err != nil || count == 0
}

// recordTaskRunStat 将本次任务运行汇入相应统计窗口，并返回窗口开始时间。
func recordTaskRunStat(tx *gorm.DB, run *model.TaskRun, sampledSuccess bool) (time.Time, error) {
	if tx == nil || run == nil || strings.TrimSpace(run.TaskCode) == "" {
		return time.Time{}, nil
	}

	finishedAt := time.Now()
	if run.FinishedAt != nil && !run.FinishedAt.IsZero() {
		finishedAt = run.FinishedAt.Time
	}
	windowStart := finishedAt.Truncate(taskRunStatsWindow)
	now := utils.FormatDate{Time: time.Now()}

	stat := model.NewTaskRunStat()
	stat.TaskCode = run.TaskCode
	stat.Kind = run.Kind
	stat.Source = run.Source
	stat.WindowStart = utils.FormatDate{Time: windowStart}
	stat.WindowSize = model.TaskRunStatsWindowHour
	stat.TotalCount = 1
	stat.DurationTotalMS = run.DurationMS
	stat.DurationMaxMS = run.DurationMS
	stat.CreatedAt = now
	stat.UpdatedAt = now

	updates := map[string]any{
		"total_count":       gorm.Expr("total_count + 1"),
		"duration_total_ms": gorm.Expr("duration_total_ms + ?", run.DurationMS),
		"duration_max_ms":   gorm.Expr("CASE WHEN duration_max_ms > ? THEN duration_max_ms ELSE ? END", run.DurationMS, run.DurationMS),
		"updated_at":        now,
	}

	switch run.Status {
	case model.TaskRunStatusSuccess:
		stat.SuccessCount = 1
		updates["success_count"] = gorm.Expr("success_count + 1")
		if sampledSuccess {
			stat.SampledSuccessCount = 1
			updates["sampled_success_count"] = gorm.Expr("sampled_success_count + 1")
		}
	case model.TaskRunStatusCanceled:
		stat.CanceledCount = 1
		updates["canceled_count"] = gorm.Expr("canceled_count + 1")
	case model.TaskRunStatusTimeout:
		stat.TimeoutCount = 1
		updates["timeout_count"] = gorm.Expr("timeout_count + 1")
	case model.TaskRunStatusInterrupted:
		stat.InterruptedCount = 1
		updates["interrupted_count"] = gorm.Expr("interrupted_count + 1")
	case model.TaskRunStatusFailed:
		fallthrough
	default:
		stat.FailedCount = 1
		updates["failed_count"] = gorm.Expr("failed_count + 1")
	}

	return windowStart, tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "task_code"},
			{Name: "kind"},
			{Name: "source"},
			{Name: "window_start"},
			{Name: "window_size"},
		},
		DoUpdates: clause.Assignments(updates),
	}).Create(stat).Error
}

// deleteRunDetail 删除运行明细及其关联的任务事件。
func deleteRunDetail(tx *gorm.DB, runID uint) error {
	if tx == nil || runID == 0 {
		return nil
	}
	if err := tx.Where("run_id = ?", runID).Delete(&model.TaskRunEvent{}).Error; err != nil {
		return err
	}
	return tx.Delete(&model.TaskRun{}, runID).Error
}
