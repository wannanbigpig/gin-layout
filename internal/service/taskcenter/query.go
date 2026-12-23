package taskcenter

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
	"github.com/wannanbigpig/gin-layout/internal/taskoutbox"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
	"go.uber.org/zap"
)

// TaskCenterService 任务中心查询服务。
type TaskCenterService struct {
	service.Base          // 当前请求上下文及操作管理员身份
	db           *gorm.DB // 任务中心查询使用的数据库连接
}

const (
	// taskRunStatsDefaultWindowDays 是任务运行统计的默认查询天数。
	taskRunStatsDefaultWindowDays = 7
	// taskRunStatsMaxWindowDays 是任务运行统计允许的最大查询天数。
	taskRunStatsMaxWindowDays = 31
	// taskRunStatsDefaultWindow 是未提供起止时间时采用的任务统计时长。
	taskRunStatsDefaultWindow = time.Duration(taskRunStatsDefaultWindowDays) * 24 * time.Hour
	// taskRunStatsMaxWindow 是任务统计时间范围可覆盖的最长时段。
	taskRunStatsMaxWindow = time.Duration(taskRunStatsMaxWindowDays) * 24 * time.Hour
)

// TaskCenterServiceDeps 描述 TaskCenterService 可注入依赖。
type TaskCenterServiceDeps struct {
	DB *gorm.DB // 注入的任务中心数据库连接
}

// NewTaskCenterService 创建使用默认数据库的任务中心服务。
func NewTaskCenterService() *TaskCenterService {
	return NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{})
}

// NewTaskCenterServiceWithDeps 使用传入的数据库依赖创建任务中心服务。
func NewTaskCenterServiceWithDeps(deps TaskCenterServiceDeps) *TaskCenterService {
	return &TaskCenterService{db: deps.DB}
}

// ListTaskDefinitions 分页查询任务定义列表。
func (s *TaskCenterService) ListTaskDefinitions(params *form.TaskDefinitionList) (*resources.Collection, error) {
	query := newListQuery().
		addLike("code", params.Code).
		addLike("name", params.Name).
		addEq("kind", params.Kind).
		addEq("status", params.Status).
		addEq("allow_manual", params.AllowManual).
		addEq("allow_retry", params.AllowRetry).
		addEq("is_high_risk", params.IsHighRisk)
	condition, args := query.Build()

	definitionModel := model.NewTaskDefinition()
	listOptionalParams := model.ListOptionalParams{
		SelectFields: []string{
			"id",
			"code",
			"name",
			"kind",
			"queue",
			"cron_spec",
			"handler",
			"status",
			"allow_manual",
			"allow_retry",
			"is_high_risk",
			"record_success_mode",
			"record_success_rate",
			"record_success_interval_seconds",
			"record_detail_on_manual",
			"record_detail_on_failure",
			"remark",
			"created_at",
			"updated_at",
		},
		OrderBy: query_builder.ResolveListOrder(params.SortBy, params.SortOrder, "id DESC", "id", "code", "name", "updated_at"),
	}

	transformer := resources.NewTaskDefinitionTransformer()
	total, collection, err := model.ListPageE(definitionModel, params.Page, params.PerPage, condition, args, listOptionalParams)
	if err != nil {
		log.Logger.Error("查询任务定义列表失败", zap.Error(err))
		return nil, err
	}
	return transformer.ToCollection(params.Page, params.PerPage, total, collection), nil
}

// ListTaskRuns 分页查询任务执行记录列表。
func (s *TaskCenterService) ListTaskRuns(params *form.TaskRunList) (*resources.Collection, error) {
	query := newListQuery().
		addLike("task_code", params.TaskCode).
		addEq("kind", params.Kind).
		addEq("source", params.Source).
		addLike("source_id", params.SourceID).
		addEq("status", params.Status).
		addEq("detail_record_mode", params.DetailRecordMode).
		addTimeRange(params.TimeBasis, params.StartTime, params.EndTime)
	condition, args := query.Build()

	runModel := model.NewTaskRun()
	runModel.SetDB(s.db)
	listOptionalParams := model.ListOptionalParams{
		SelectFields: []string{
			"id",
			"task_code",
			"kind",
			"source",
			"source_id",
			"queue",
			"status",
			"attempt",
			"max_retry",
			"retry_of_run_id",
			"retry_root_run_id",
			"retry_seq",
			"error_message",
			"duration_ms",
			"started_at",
			"finished_at",
			"cancel_requested_at",
			"created_at",
			"trigger_user_id",
			"trigger_account",
			"detail_record_mode",
		},
		OrderBy: query_builder.ResolveListOrder(params.SortBy, params.SortOrder, "created_at DESC, id DESC", "id", "task_code", "duration_ms", "started_at", "finished_at"),
	}

	transformer := resources.NewTaskRunTransformer()
	total, collection, err := model.ListPageE(runModel, params.Page, params.PerPage, condition, args, listOptionalParams)
	if err != nil {
		log.Logger.Error("查询任务执行记录列表失败", zap.Error(err))
		return nil, err
	}
	if err := s.decorateTaskRuns(collection); err != nil {
		return nil, err
	}
	return transformer.ToCollection(params.Page, params.PerPage, total, collection), nil
}

// TaskRunDetail 获取任务执行记录详情。
func (s *TaskCenterService) TaskRunDetail(id uint) (any, error) {
	taskRun := model.NewTaskRun()
	taskRun.SetDB(s.db)
	if err := taskRun.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	if err := s.decorateTaskRuns([]*model.TaskRun{taskRun}); err != nil {
		return nil, err
	}
	detail := resources.NewTaskRunTransformer().ToStruct(taskRun)
	if taskRun.Source == model.TaskSourceCron && taskRun.Status == model.TaskRunStatusRunning && taskRun.StartedAt != nil {
		detail.RecordIncident = findCronFinishIncident(context.Background(), taskRun.ID, taskRun.StartedAt.Time)
	}
	return detail, nil
}

// decorateTaskRuns 为列表和详情统一补充操作人、重试和取消资格，以及受管任务的投递状态。
func (s *TaskCenterService) decorateTaskRuns(runs []*model.TaskRun) error {
	if len(runs) == 0 {
		return nil
	}
	ctx := context.Background()
	s.fillTaskRunTriggerAccounts(ctx, runs)
	s.decorateTaskRunRetryState(ctx, runs)

	var ids []uint
	managed := make(map[uint]*model.TaskRun)
	for _, run := range runs {
		run.CancelBlockReason = taskRunCancelBlockReason(run)
		run.CanCancel = run.CancelBlockReason == ""
		if run.Kind == model.TaskKindAsync && taskkit.Managed(run.SourceID) {
			ids = append(ids, run.ID)
			managed[run.ID] = run
		}
	}
	if len(ids) == 0 {
		return nil
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	if ok, err := taskoutbox.Available(db); err != nil || !ok {
		return err
	}
	// 每个订阅者独立投递。只读各类状态，不载入可能含业务数据的通知快照。
	var rows []model.TaskOutbox
	if err := db.Distinct("run_id", "kind", "status").Where("run_id IN ?", ids).Find(&rows).Error; err != nil {
		return err
	}
	priority := map[string]int{taskoutbox.Stopped: 1, taskoutbox.Sent: 2, taskoutbox.Pending: 3, taskoutbox.Failed: 4}
	for _, row := range rows {
		run := managed[row.RunID]
		switch row.Kind {
		case taskoutbox.Publish:
			if priority[row.Status] > priority[run.DispatchStatus] {
				run.DispatchStatus = row.Status
			}
		case taskoutbox.Resolved:
			if row.Status == taskoutbox.Stopped {
				row.Status = taskoutbox.Sent
			}
			if priority[row.Status] > priority[run.CancelSyncStatus] {
				run.CancelSyncStatus = row.Status
			}
		}
	}
	return nil
}

// taskRunCancelBlockReason 判断管理入口的取消限制，取消中的任务允许再次发送停止信号。
func taskRunCancelBlockReason(run *model.TaskRun) string {
	if run.Kind != model.TaskKindAsync {
		return "仅异步任务支持取消"
	}
	if strings.TrimSpace(run.SourceID) == "" {
		return "任务缺少 source_id，无法取消"
	}
	switch run.Status {
	case model.TaskRunStatusPending, model.TaskRunStatusRetrying, model.TaskRunStatusRunning, model.TaskRunStatusCanceling:
		return cancelRestriction(run, false)
	default:
		return "任务已完成或状态已变化，无法取消"
	}
}

// TaskRunEvents 查询任务执行事件列表。
func (s *TaskCenterService) TaskRunEvents(runID uint) ([]*resources.TaskRunEventResources, error) {
	eventModel := model.NewTaskRunEvent()
	eventModel.SetDB(s.db)
	listOptionalParams := model.ListOptionalParams{
		SelectFields: []string{"id", "run_id", "event_type", "message", "meta", "created_at"},
		OrderBy:      "created_at ASC, id ASC",
	}

	events, err := model.ListE(eventModel, "run_id = ?", []any{runID}, listOptionalParams)
	if err != nil {
		log.Logger.Error("查询任务执行事件失败", zap.Error(err), zap.Uint("run_id", runID))
		return nil, err
	}
	return buildTaskRunEventResources(events), nil
}

// buildTaskRunEventResources 将任务运行事件转换为接口返回的事件列表。
func buildTaskRunEventResources(events []*model.TaskRunEvent) []*resources.TaskRunEventResources {
	transformer := resources.NewTaskRunEventTransformer()
	response := make([]*resources.TaskRunEventResources, 0, len(events))
	for _, item := range events {
		response = append(response, transformer.ToStruct(item))
	}
	return response
}

// fillTaskRunTriggerAccounts 批量查询触发用户，为运行记录补齐操作账号。
func (s *TaskCenterService) fillTaskRunTriggerAccounts(ctx context.Context, runs []*model.TaskRun) {
	userIDs := make([]uint, 0, len(runs))
	seen := make(map[uint]struct{}, len(runs))
	for _, run := range runs {
		if run.TriggerUserID == 0 || strings.TrimSpace(run.TriggerAccount) != "" {
			continue
		}
		if _, ok := seen[run.TriggerUserID]; ok {
			continue
		}
		seen[run.TriggerUserID] = struct{}{}
		userIDs = append(userIDs, run.TriggerUserID)
	}
	if len(userIDs) == 0 {
		return
	}

	db, err := s.dbOrDefault()
	if err != nil {
		log.Logger.Warn("补全任务执行记录操作人账号失败", zap.Error(err))
		return
	}
	// 批量回填操作人账号只需管理员 ID 与用户名。
	type adminUserRow struct {
		ID       uint   // 触发或取消任务的管理员 ID
		Username string // 该管理员的登录账号
	}
	rows := make([]adminUserRow, 0, len(userIDs))
	if err := db.WithContext(ctx).
		Table(model.NewAdminUsers().TableName()).
		Select("id", "username").
		Where("id IN ? AND deleted_at = 0", userIDs).
		Scan(&rows).Error; err != nil {
		log.Logger.Warn("查询任务执行记录操作人账号失败", zap.Error(err))
		return
	}
	accountByID := make(map[uint]string, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.Username) == "" {
			continue
		}
		accountByID[row.ID] = row.Username
	}
	for _, run := range runs {
		if run.TriggerUserID == 0 || strings.TrimSpace(run.TriggerAccount) != "" {
			continue
		}
		if account, ok := accountByID[run.TriggerUserID]; ok {
			run.TriggerAccount = account
		}
	}
}

// TaskRunAuditSnapshot 查询任务执行记录的审计快照（用于构建 change_diff）。
func (s *TaskCenterService) TaskRunAuditSnapshot(id uint) (*TaskRunAuditSnapshot, error) {
	taskRun, err := loadTaskRunByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	if taskRun == nil || taskRun.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	return &TaskRunAuditSnapshot{
		RunID:     taskRun.ID,
		TaskCode:  taskRun.TaskCode,
		Status:    taskRun.Status,
		Queue:     taskRun.Queue,
		SourceID:  taskRun.SourceID,
		Kind:      taskRun.Kind,
		MaxRetry:  taskRun.MaxRetry,
		Attempt:   taskRun.Attempt,
		HasRecord: true,
	}, nil
}

// ListCronTaskStates 分页查询定时任务最近状态列表。
func (s *TaskCenterService) ListCronTaskStates(params *form.CronTaskStateList) (*resources.Collection, error) {
	query := newListQuery().
		addLike("task_code", params.TaskCode).
		addEq("last_status", params.LastStatus)
	condition, args := query.Build()

	stateModel := model.NewCronTaskState()
	listOptionalParams := model.ListOptionalParams{
		SelectFields: []string{
			"id",
			"task_code",
			"cron_spec",
			"active_status",
			"active_cron_spec",
			"last_sync_at",
			"last_sync_status",
			"last_sync_error",
			"scheduler_instance",
			"last_run_id",
			"last_status",
			"last_started_at",
			"last_finished_at",
			"next_run_at",
			"last_success_at",
			"last_failed_at",
			"last_stats_window_start",
			"last_error",
			"updated_at",
		},
		OrderBy: query_builder.ResolveListOrder(params.SortBy, params.SortOrder, "updated_at DESC, id DESC", "id", "task_code", "next_run_at", "updated_at"),
	}

	transformer := resources.NewCronTaskStateTransformer()
	total, collection, err := model.ListPageE(stateModel, params.Page, params.PerPage, condition, args, listOptionalParams)
	if err != nil {
		log.Logger.Error("查询定时任务最近状态列表失败", zap.Error(err))
		return nil, err
	}
	return transformer.ToCollection(params.Page, params.PerPage, total, collection), nil
}

// TaskRunStats 查询任务执行全量统计汇总。
func (s *TaskCenterService) TaskRunStats(params *form.TaskRunStatsQuery) (*resources.TaskRunStatsResources, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	statsFilter, err := newStatsFilter(params, time.Now())
	if err != nil {
		return nil, err
	}
	query := statsFilter.Apply(db.Model(&model.TaskRunStat{}))
	// 各统计窗口在筛选范围内的总次数、各状态次数与执行时长。
	type row struct {
		TotalCount          uint64  // 统计窗口内的任务执行次数
		SuccessCount        uint64  // 成功结束的执行次数
		FailedCount         uint64  // 以失败结束的执行次数
		CanceledCount       uint64  // 被取消的执行次数
		TimeoutCount        uint64  // 以超时结束的执行次数
		InterruptedCount    uint64  // 被中断的执行次数
		SampledSuccessCount uint64  // 保留明细的成功执行次数，包括全量记录、采样命中和强制保留
		DurationTotalMS     float64 // 统计范围内的累计执行耗时，单位毫秒
		DurationMaxMS       float64 // 统计范围内最长一次执行的耗时，单位毫秒
	}
	var result row
	err = query.Select([]string{
		"COALESCE(SUM(total_count), 0) AS total_count",
		"COALESCE(SUM(success_count), 0) AS success_count",
		"COALESCE(SUM(failed_count), 0) AS failed_count",
		"COALESCE(SUM(canceled_count), 0) AS canceled_count",
		"COALESCE(SUM(timeout_count), 0) AS timeout_count",
		"COALESCE(SUM(interrupted_count), 0) AS interrupted_count",
		"COALESCE(SUM(sampled_success_count), 0) AS sampled_success_count",
		"COALESCE(SUM(duration_total_ms), 0) AS duration_total_ms",
		"COALESCE(MAX(duration_max_ms), 0) AS duration_max_ms",
	}).Scan(&result).Error
	if err != nil {
		return nil, err
	}
	var avg, successRate float64
	if result.TotalCount > 0 {
		avg = result.DurationTotalMS / float64(result.TotalCount)
		successRate = float64(result.SuccessCount) * 100 / float64(result.TotalCount)
	}
	summary := &resources.TaskRunStatsResources{
		TaskCode:            statsFilter.params.TaskCode,
		Kind:                statsFilter.params.Kind,
		Source:              statsFilter.params.Source,
		DetailTimeBasis:     form.TaskRunTimeBasisFinishedAt,
		TotalCount:          result.TotalCount,
		SuccessCount:        result.SuccessCount,
		FailedCount:         result.FailedCount,
		CanceledCount:       result.CanceledCount,
		TimeoutCount:        result.TimeoutCount,
		InterruptedCount:    result.InterruptedCount,
		SampledSuccessCount: result.SampledSuccessCount,
		DurationTotalMS:     result.DurationTotalMS,
		DurationMaxMS:       result.DurationMaxMS,
		DurationAvgMS:       avg,
		SuccessRate:         successRate,
	}
	summary.DetailStartAt, summary.DetailEndAt = statsFilter.DetailTimeRange()
	if summary.DetailStartAt != nil {
		summary.DetailStartTime = utils.FormatDate{Time: *summary.DetailStartAt}
		summary.DetailEndTime = utils.FormatDate{Time: *summary.DetailEndAt}
	}
	return summary, nil
}

// TaskRunStatsTrend 查询任务执行统计趋势。
func (s *TaskCenterService) TaskRunStatsTrend(params *form.TaskRunStatsQuery) ([]*resources.TaskRunTrendPointResources, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	statsFilter, err := newStatsFilter(params, time.Now())
	if err != nil {
		return nil, err
	}
	windowSize := model.TaskRunStatsWindowHour
	if statsFilter.end.Sub(statsFilter.start) > 24*time.Hour {
		windowSize = model.TaskRunStatsWindowDay
	}
	var rows []taskRunTrendRow
	err = statsFilter.Apply(db.Model(&model.TaskRunStat{})).
		Select([]string{
			"window_start",
			"window_size",
			"COALESCE(SUM(total_count), 0) AS total_count",
			"COALESCE(SUM(success_count), 0) AS success_count",
			"COALESCE(SUM(failed_count), 0) AS failed_count",
			"COALESCE(SUM(canceled_count), 0) AS canceled_count",
			"COALESCE(SUM(timeout_count), 0) AS timeout_count",
			"COALESCE(SUM(interrupted_count), 0) AS interrupted_count",
			"COALESCE(SUM(sampled_success_count), 0) AS sampled_success_count",
			"COALESCE(SUM(duration_total_ms), 0) AS duration_total_ms",
			"COALESCE(MAX(duration_max_ms), 0) AS duration_max_ms",
		}).
		Group("window_start, window_size").
		Order("window_start ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if windowSize == model.TaskRunStatsWindowDay {
		rows = aggregateTaskRunTrendRowsByDay(rows)
	}
	result := make([]*resources.TaskRunTrendPointResources, 0, len(rows))
	for _, item := range rows {
		result = append(result, &resources.TaskRunTrendPointResources{
			WindowStart:         item.WindowStart,
			WindowSize:          windowSize,
			TotalCount:          item.TotalCount,
			SuccessCount:        item.SuccessCount,
			FailedCount:         item.FailedCount,
			CanceledCount:       item.CanceledCount,
			TimeoutCount:        item.TimeoutCount,
			InterruptedCount:    item.InterruptedCount,
			SampledSuccessCount: item.SampledSuccessCount,
			DurationTotalMS:     item.DurationTotalMS,
			DurationMaxMS:       item.DurationMaxMS,
		})
	}
	return result, nil
}

// taskRunTrendRow 承接任务执行聚合窗口的计数和耗时，供趋势统计使用。
type taskRunTrendRow struct {
	WindowStart         utils.FormatDate // 该统计分组的窗口起点
	WindowSize          uint8            // 统计粒度，1=按小时，2=按天
	TotalCount          uint64           // 该窗口的执行总数
	SuccessCount        uint64           // 该窗口成功结束的执行次数
	FailedCount         uint64           // 该窗口以失败结束的执行次数
	CanceledCount       uint64           // 该窗口被取消的执行次数
	TimeoutCount        uint64           // 该窗口以超时结束的执行次数
	InterruptedCount    uint64           // 该窗口被中断的执行次数
	SampledSuccessCount uint64           // 本窗口写入了执行明细的成功运行数
	DurationTotalMS     float64          // 窗口内任务执行的累计毫秒数
	DurationMaxMS       float64          // 窗口内任务单次执行的最大毫秒数
}

// aggregateTaskRunTrendRowsByDay 将同一自然日的任务趋势行合并为一条统计记录。
func aggregateTaskRunTrendRowsByDay(rows []taskRunTrendRow) []taskRunTrendRow {
	if len(rows) == 0 {
		return rows
	}
	result := make([]taskRunTrendRow, 0, len(rows))
	indexByDay := make(map[string]int, len(rows))
	for _, row := range rows {
		item := row
		start := item.WindowStart.Time
		dayStart := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
		item.WindowStart = utils.FormatDate{Time: dayStart}
		item.WindowSize = model.TaskRunStatsWindowDay
		dayKey := dayStart.Format("2006-01-02")
		if index, ok := indexByDay[dayKey]; ok {
			result[index].TotalCount += item.TotalCount
			result[index].SuccessCount += item.SuccessCount
			result[index].FailedCount += item.FailedCount
			result[index].CanceledCount += item.CanceledCount
			result[index].TimeoutCount += item.TimeoutCount
			result[index].InterruptedCount += item.InterruptedCount
			result[index].SampledSuccessCount += item.SampledSuccessCount
			result[index].DurationTotalMS += item.DurationTotalMS
			if item.DurationMaxMS > result[index].DurationMaxMS {
				result[index].DurationMaxMS = item.DurationMaxMS
			}
			continue
		}
		indexByDay[dayKey] = len(result)
		result = append(result, item)
	}
	return result
}

// dbOrDefault 获取任务中心查询使用的数据库，优先使用注入的连接。
func (s *TaskCenterService) dbOrDefault() (*gorm.DB, error) {
	if s.db != nil {
		return s.db, nil
	}
	return model.GetDB()
}

// decorateTaskRunRetryState 为执行记录填入当前是否可重试及不可重试的原因。
func (s *TaskCenterService) decorateTaskRunRetryState(ctx context.Context, runs []*model.TaskRun) {
	db, err := s.dbOrDefault()
	if err != nil {
		for _, run := range runs {
			run.CanRetry = false
			run.RetryBlockReason = "读取数据库连接失败"
		}
		return
	}

	taskCodes := make([]string, 0, len(runs))
	taskCodeSeen := make(map[string]struct{}, len(runs))
	rootIDs := make([]uint, 0, len(runs))
	rootSeen := make(map[uint]struct{}, len(runs))
	for _, run := range runs {
		if run.TaskCode != "" {
			if _, ok := taskCodeSeen[run.TaskCode]; !ok {
				taskCodeSeen[run.TaskCode] = struct{}{}
				taskCodes = append(taskCodes, run.TaskCode)
			}
		}
		rootID := retryRootRunID(run)
		if rootID > 0 {
			if _, ok := rootSeen[rootID]; !ok {
				rootSeen[rootID] = struct{}{}
				rootIDs = append(rootIDs, rootID)
			}
		}
	}

	definitions := make(map[string]*model.TaskDefinition, len(taskCodes))
	if len(taskCodes) > 0 {
		var rows []*model.TaskDefinition
		if err := db.WithContext(ctx).Where("code IN ? AND deleted_at = 0", taskCodes).Find(&rows).Error; err == nil {
			for _, item := range rows {
				definitions[item.Code] = item
			}
		}
	}
	summaries, err := loadTaskRetryChainSummaries(ctx, db, rootIDs)
	if err != nil {
		log.Logger.Warn("批量读取任务重试链路失败", zap.Error(err))
		for _, run := range runs {
			run.CanRetry = false
			run.RetryBlockReason = "读取重试链路失败"
		}
		return
	}

	var exportIDs []uint
	exports := make(map[uint]*model.TaskRun)
	for _, run := range runs {
		rootID := retryRootRunID(run)
		summary := summaries[rootID]
		run.RetryCount = summary.MaxSeq
		run.LatestRetryRunID = summary.LatestRetryRunID
		run.LatestRetryStatus = summary.LatestRetryStatus
		run.CanRetry, run.RetryBlockReason = evaluateTaskRunRetryState(run, definitions[run.TaskCode], summary)
		if run.CanRetry && IsExportTaskCode(run.TaskCode) {
			exportIDs = append(exportIDs, run.ID)
			exports[run.ID] = run
		}
	}
	if len(exportIDs) == 0 {
		return
	}
	// 旧流程在创建重试后才改绑，不能仅凭重试序号推断哪条运行仍持有导出记录。
	var linked []uint
	reason := "当前运行未关联导出记录，无法重试"
	if err := db.WithContext(ctx).Model(&model.SysExportRecord{}).Where("task_run_id IN ?", exportIDs).Pluck("task_run_id", &linked).Error; err != nil {
		log.Logger.Warn("批量读取导出记录失败", zap.Error(err))
		reason = "读取导出记录失败"
	} else {
		for _, id := range linked {
			delete(exports, id)
		}
	}
	for _, run := range exports {
		run.CanRetry = false
		run.RetryBlockReason = reason
	}
}

// statsFilter 保存统计请求及已解析的起止时间。
type statsFilter struct {
	params *form.TaskRunStatsQuery // 生成趋势查询条件的请求参数
	start  time.Time               // 趋势统计区间起点
	end    time.Time               // 趋势统计区间终点
}

// newStatsFilter 将任务统计请求整理为可复用的筛选条件。
func newStatsFilter(params *form.TaskRunStatsQuery, now time.Time) (*statsFilter, error) {
	if params == nil {
		params = form.NewTaskRunStatsQuery()
	}
	start, end, err := normalizeTaskRunStatsRange(params, now)
	if err != nil {
		return nil, err
	}
	return &statsFilter{params: params, start: start, end: end}, nil
}

// Apply 将任务统计的筛选条件应用到指定数据库查询。
func (f *statsFilter) Apply(db *gorm.DB) *gorm.DB {
	query := newListQuery().
		addLike("task_code", f.params.TaskCode).
		addEq("kind", f.params.Kind).
		addEq("source", f.params.Source)
	query.QueryBuilder.AddCondition("window_start >= ?", f.start)
	query.QueryBuilder.AddCondition("window_start <= ?", f.end)
	condition, args := query.Build()
	return db.Where(condition, args...)
}

// DetailTimeRange 返回与当前统计窗口完全对应的执行完成时间范围。
// 统计表以整点为窗口起点，范围内没有整点时两个边界均为 nil。
func (f *statsFilter) DetailTimeRange() (*time.Time, *time.Time) {
	start := f.start.Truncate(taskRunStatsWindow)
	if f.start.After(start) {
		start = start.Add(taskRunStatsWindow)
	}
	if start.After(f.end) {
		return nil, nil
	}
	end := f.end.Truncate(taskRunStatsWindow).Add(taskRunStatsWindow - time.Second)
	return &start, &end
}

// normalizeTaskRunStatsRange 校验并补全任务运行统计的起止时间范围。
func normalizeTaskRunStatsRange(params *form.TaskRunStatsQuery, now time.Time) (time.Time, time.Time, error) {
	if now.IsZero() {
		now = time.Now()
	}

	start, hasStart, err := parseOptionalStatsTime(params.StartTime, "开始时间")
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	end, hasEnd, err := parseOptionalStatsTime(params.EndTime, "结束时间")
	if err != nil {
		return time.Time{}, time.Time{}, err
	}

	switch {
	case !hasStart && !hasEnd:
		end = now
		start = end.Add(-taskRunStatsDefaultWindow)
	case hasStart && !hasEnd:
		end = now
	case !hasStart && hasEnd:
		start = end.Add(-taskRunStatsDefaultWindow)
	}

	if end.Before(start) {
		return time.Time{}, time.Time{}, e.NewBusinessError(e.InvalidParameter, "任务统计结束时间不能早于开始时间")
	}
	if end.Sub(start) > taskRunStatsMaxWindow {
		return time.Time{}, time.Time{}, e.NewBusinessError(e.InvalidParameter, "任务统计时间范围不能超过31天")
	}
	return start, end, nil
}

// parseOptionalStatsTime 解析可选的统计时间边界，区分未填写和格式错误。
func parseOptionalStatsTime(value string, label string) (time.Time, bool, error) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, false, nil
	}
	parsed, ok := utils.ParseTimeBoundary(value)
	if !ok {
		return time.Time{}, false, e.NewBusinessError(e.InvalidParameter, "任务统计"+label+"格式不正确")
	}
	return parsed, true, nil
}
