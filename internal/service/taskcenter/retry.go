package taskcenter

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

// retryChainSummary 汇总任务重试链上的执行状态和最近一次重试信息。
type retryChainSummary struct {
	MaxSeq            int   // 该链已分配的最大人工重试序号
	SuccessCount      int64 // 链中已成功的运行数，有成功记录时不再发起人工重试
	ActiveCount       int64 // 链中待执行、执行中、重试中或取消中的运行数
	LatestRetryRunID  uint  // 最近一次人工重试对应的运行 ID
	LatestRetryStatus uint8 // 最近人工重试状态，0=无记录，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断，9=取消中
}

// loadTaskRetryChainSummary 按根运行 ID 汇总重试链状态，供人工重试资格判断使用。
var loadTaskRetryChainSummary = loadTaskRetryChainSummaryFromDB

// exportManualRetryLimit 限制同一导出任务链可手动重试的次数。
const exportManualRetryLimit = 3

// manualRetryLimit 确定手动重试次数上限，导出任务采用专门的上限。
func manualRetryLimit(run *model.TaskRun) int {
	if run != nil && IsExportTaskCode(run.TaskCode) {
		return exportManualRetryLimit
	}
	if run != nil && run.MaxRetry > 0 {
		return run.MaxRetry
	}
	return 1
}

// retryRootRunID 获取重试链的根运行 ID，首次运行以自身为根。
func retryRootRunID(run *model.TaskRun) uint {
	if run == nil {
		return 0
	}
	if run.RetryRootRunID > 0 {
		return run.RetryRootRunID
	}
	return run.ID
}

// evaluateTaskRunRetryState 综合运行状态、任务策略和整条重试链判断能否重试并给出原因。
func evaluateTaskRunRetryState(run *model.TaskRun, definition *model.TaskDefinition, summary retryChainSummary) (bool, string) {
	if run == nil || run.ID == 0 {
		return false, "执行记录不存在"
	}
	if run.Status == model.TaskRunStatusCanceling {
		return false, "任务正在取消，请等待处理器退出"
	}
	if !model.IsFailedTaskStatus(run.Status) {
		return false, "仅失败、超时或中断任务允许重试"
	}
	if definition == nil {
		return false, "任务定义不存在"
	}
	if definition.Status != model.TaskStatusEnabled {
		return false, "任务已停用，无法重试"
	}
	if definition.AllowRetry != model.TaskRetryAllowed {
		return false, "任务不允许重试"
	}
	if definition.Kind == model.TaskKindCron {
		if definition.IsHighRisk == model.TaskHighRisk {
			return false, "高危定时任务请使用手动触发并确认"
		}
		if strings.TrimSpace(definition.Handler) == "" {
			return false, "cron 任务处理器未配置"
		}
	}
	if summary.ActiveCount > 0 {
		return false, "该任务已有重试记录正在执行或排队"
	}
	if summary.SuccessCount > 0 {
		return false, "该任务重试链路已成功，不允许继续重试"
	}
	limit := manualRetryLimit(run)
	if summary.MaxSeq >= limit {
		return false, fmt.Sprintf("已达到最大手动重试次数 %d", limit)
	}
	return true, ""
}

// loadTaskRetryChainSummaryFromDB 从数据库汇总指定重试链的执行情况。
func loadTaskRetryChainSummaryFromDB(ctx context.Context, db *gorm.DB, rootRunID uint) (retryChainSummary, error) {
	if rootRunID == 0 {
		return retryChainSummary{}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if db == nil {
		var err error
		db, err = model.GetDB()
		if err != nil {
			return retryChainSummary{}, err
		}
	}

	var summary retryChainSummary
	err := db.WithContext(ctx).
		Model(&model.TaskRun{}).
		Select(
			`COALESCE(MAX(retry_seq), 0) AS max_seq,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS success_count,
			COALESCE(SUM(CASE WHEN status IN (?, ?, ?, ?) THEN 1 ELSE 0 END), 0) AS active_count`,
			model.TaskRunStatusSuccess,
			model.TaskRunStatusPending,
			model.TaskRunStatusRunning,
			model.TaskRunStatusRetrying,
			model.TaskRunStatusCanceling,
		).
		Where("retry_root_run_id = ?", rootRunID).
		Scan(&summary).Error
	return summary, err
}

// loadTaskRetryChainSummaries 批量查询多个根运行的重试情况，并按根运行 ID 分组。
func loadTaskRetryChainSummaries(ctx context.Context, db *gorm.DB, rootRunIDs []uint) (map[uint]retryChainSummary, error) {
	result := make(map[uint]retryChainSummary, len(rootRunIDs))
	if len(rootRunIDs) == 0 {
		return result, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if db == nil {
		var err error
		db, err = model.GetDB()
		if err != nil {
			return result, err
		}
	}

	// 按人工重试链汇总最大序号、活动运行数和最近运行。
	type row struct {
		RetryRootRunID    uint  // 人工重试链最初的运行 ID
		MaxSeq            int   // 该链的最大人工重试序号
		SuccessCount      int64 // 该链中已经成功的运行数
		ActiveCount       int64 // 该链中待执行、执行中、重试中或取消中的运行数
		LatestRetryRunID  uint  // 最近一次人工重试的运行 ID
		LatestRetryStatus uint8 // 最近重试状态，0=无记录，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断，9=取消中
	}
	rows := make([]row, 0, len(rootRunIDs))
	err := db.WithContext(ctx).
		Model(&model.TaskRun{}).
		Select(
			`retry_root_run_id,
			COALESCE(MAX(retry_seq), 0) AS max_seq,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS success_count,
			COALESCE(SUM(CASE WHEN status IN (?, ?, ?, ?) THEN 1 ELSE 0 END), 0) AS active_count`,
			model.TaskRunStatusSuccess,
			model.TaskRunStatusPending,
			model.TaskRunStatusRunning,
			model.TaskRunStatusRetrying,
			model.TaskRunStatusCanceling,
		).
		Where("retry_root_run_id IN ?", rootRunIDs).
		Group("retry_root_run_id").
		Scan(&rows).Error
	if err != nil {
		return result, err
	}
	// 一次查询取各链路最大序号对应的最后一行，避免每条链路单独回源。
	maxSequences := db.Model(&model.TaskRun{}).
		Select("retry_root_run_id, MAX(retry_seq) AS max_seq").
		Where("retry_root_run_id IN ?", rootRunIDs).Group("retry_root_run_id")
	var latestRuns []model.TaskRun
	err = db.WithContext(ctx).Model(&model.TaskRun{}).
		Select("task_runs.id, task_runs.retry_root_run_id, task_runs.status").
		Joins("JOIN (?) AS retry_max ON retry_max.retry_root_run_id = task_runs.retry_root_run_id AND retry_max.max_seq = task_runs.retry_seq", maxSequences).
		Where("task_runs.retry_seq > 0").Order("task_runs.id DESC").Find(&latestRuns).Error
	if err != nil {
		return result, err
	}
	latestByRoot := make(map[uint]model.TaskRun, len(latestRuns))
	for _, latest := range latestRuns {
		if _, exists := latestByRoot[latest.RetryRootRunID]; !exists {
			latestByRoot[latest.RetryRootRunID] = latest
		}
	}
	for _, item := range rows {
		latest := latestByRoot[item.RetryRootRunID]
		result[item.RetryRootRunID] = retryChainSummary{
			MaxSeq:            item.MaxSeq,
			SuccessCount:      item.SuccessCount,
			ActiveCount:       item.ActiveCount,
			LatestRetryRunID:  latest.ID,
			LatestRetryStatus: latest.Status,
		}
	}
	return result, nil
}
