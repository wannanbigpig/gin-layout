package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

const (
	// exportTaskCodeRequestLog 是请求日志导出在任务中心的任务编码。
	exportTaskCodeRequestLog = "export:request-log"
	// exportTaskCodeFileList 是文件列表导出在任务中心的任务编码。
	exportTaskCodeFileList = "export:file-list"

	// exportProgressPending 表示导出尚未处理任何进度，值为 0%。
	exportProgressPending uint8 = 0
	// exportProgressDone 表示导出已完成，值为 100%。
	exportProgressDone uint8 = 100

	// exportManualRetryLimit 限制同一导出任务链可手动重试的次数。
	exportManualRetryLimit = 3
	// exportFinishTimeout 是写入导出任务最终状态的独立超时。
	exportFinishTimeout = 3 * time.Second
)

var (
	// ErrExportRecordTableMissing 表示缺少导出记录表，调用方可据此识别未初始化的表结构。
	ErrExportRecordTableMissing = errors.New("sys_export_records table is missing")
	// ErrExportRecordFinalized 表示当前执行已无法更新导出记录，可能已进入终态或执行令牌已失效。
	ErrExportRecordFinalized = errors.New("export record is already finalized")
)

// ExportCenterService 统一导出中心服务。
type ExportCenterService struct {
	db *gorm.DB // 导出记录读写使用的数据库连接
}

// ExportCenterServiceDeps 指定导出中心读写导出记录时使用的数据库连接。
type ExportCenterServiceDeps struct {
	DB *gorm.DB // 注入的导出记录数据库连接
}

// ExportRecordCreateInput 指定导出场景、发起人和对应的任务执行记录。
type ExportRecordCreateInput struct {
	Scene         uint8  // 导出场景，1=请求日志，2=文件列表
	TaskRunID     uint   // 与导出记录关联的任务执行记录 ID
	TriggerUserID uint   // 发起本次执行的管理员 ID
	Queue         string // 接收本次导出任务的队列名称
	Format        uint8  // 导出文件格式，0=未指定，1=CSV
}

// ExportRecordSuccessInput 保存导出成功时需要关联的文件和展示文件名。
type ExportRecordSuccessInput struct {
	File           *model.UploadFiles // 本次成功生成的文件记录
	FileName       string             // 下载导出结果时的文件名
	ExecutionToken string             // 队列尝试的领取令牌，仅允许当前执行者提交生成的文件
}

// ExportTaskBootstrapInput 在任务首次建档时确定导出场景、队列及归属人。
type ExportTaskBootstrapInput struct {
	TaskCode      string // 标识导出场景的任务编码
	TaskRunID     uint   // 已登记的任务执行记录 ID，用于关联本轮导出
	TriggerUserID uint   // 发起本次执行的管理员 ID
	Queue         string // 接收本次导出任务的队列名称
}

// NewExportCenterService 使用默认数据库创建导出中心服务。
func NewExportCenterService() *ExportCenterService {
	return NewExportCenterServiceWithDeps(ExportCenterServiceDeps{})
}

// NewExportCenterServiceWithDeps 使用注入的数据库连接创建导出中心服务。
func NewExportCenterServiceWithDeps(deps ExportCenterServiceDeps) *ExportCenterService {
	return &ExportCenterService{db: deps.DB}
}

// CreateRecordForTask 为支持的导出任务创建记录，并报告该任务是否属于导出场景。
func (s *ExportCenterService) CreateRecordForTask(ctx context.Context, input ExportTaskBootstrapInput) (*model.SysExportRecord, bool, error) {
	scene, format, ok := resolveExportScene(strings.TrimSpace(input.TaskCode))
	if !ok {
		return nil, false, nil
	}
	record, err := s.CreateRecord(ctx, ExportRecordCreateInput{
		Scene:         scene,
		TaskRunID:     input.TaskRunID,
		TriggerUserID: input.TriggerUserID,
		Queue:         input.Queue,
		Format:        format,
	})
	if err != nil {
		return nil, true, err
	}
	return record, true, nil
}

// CreateRecord 为指定任务执行创建导出记录，保存场景、发起人和输出格式。
func (s *ExportCenterService) CreateRecord(ctx context.Context, input ExportRecordCreateInput) (*model.SysExportRecord, error) {
	if input.Scene == 0 {
		return nil, fmt.Errorf("export scene is required")
	}
	if input.TaskRunID == 0 {
		return nil, fmt.Errorf("task run id is required")
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}

	record := model.NewSysExportRecord()
	record.PublicID = uuid.NewString()
	record.Scene = input.Scene
	record.TaskRunID = input.TaskRunID
	record.TriggerUserID = input.TriggerUserID
	record.Status = model.TaskRunStatusPending
	record.Queue = strings.TrimSpace(input.Queue)
	record.Progress = exportProgressPending
	record.Format = input.Format

	if err := db.Create(record).Error; err != nil {
		return nil, err
	}
	return record, nil
}

// ClaimExecution 原子占有一次导出执行。正常并发只能有一个 pending 记录进入 running；
// 后续重试使用新 token，携带旧尝试 token 接管自身遗留的 running 状态。
func (s *ExportCenterService) ClaimExecution(ctx context.Context, taskRunID uint, executionToken string, previousTokens ...string) (*model.SysExportRecord, bool, error) {
	if taskRunID == 0 {
		return nil, false, nil
	}
	executionToken = strings.TrimSpace(executionToken)
	if executionToken == "" {
		return nil, false, fmt.Errorf("export execution token is required")
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, false, err
	}

	now := utils.FormatDate{Time: time.Now()}
	claimTokens := append([]string{executionToken}, previousTokens...)
	query := db.Model(&model.SysExportRecord{}).
		Where("task_run_id = ?", taskRunID).
		Where("status = ? OR (status = ? AND execution_token IN ?) OR (status = ? AND execution_token IN ?)",
			model.TaskRunStatusPending,
			model.TaskRunStatusRetrying, append([]string{""}, previousTokens...),
			model.TaskRunStatusRunning, claimTokens)
	result := query.Updates(map[string]any{
		"status":          model.TaskRunStatusRunning,
		"execution_token": executionToken,
		"progress":        exportProgressPending,
		"processed_count": uint64(0),
		"started_at":      &now,
		"finished_at":     nil,
		"error_message":   "",
	})
	if result.Error != nil {
		return nil, false, result.Error
	}
	record := model.NewSysExportRecord()
	if err := db.Where("task_run_id = ?", taskRunID).First(record).Error; err != nil {
		return nil, false, err
	}
	claimed := result.RowsAffected > 0
	// 同一执行者的幂等领取可能未改变字段；后续重试使用不同 token，不依赖时间精度判定。
	if !claimed && record.Status == model.TaskRunStatusRunning && record.ExecutionToken == executionToken {
		claimed = true
	}
	return record, claimed, nil
}

// MarkRetrying 释放本次执行占有，让 Asynq 的下一次自动重试重新领取。
func (s *ExportCenterService) MarkRetrying(ctx context.Context, taskRunID uint, taskErr error, executionTokens ...string) error {
	if taskRunID == 0 {
		return nil
	}
	finishCtx, cancel := exportFinishContext(ctx)
	defer cancel()
	db, err := s.dbOrDefault(finishCtx)
	if err != nil {
		return err
	}
	updates := map[string]any{
		"status":          model.TaskRunStatusRetrying,
		"execution_token": "",
		"finished_at":     nil,
	}
	if taskErr != nil {
		updates["error_message"] = strings.TrimSpace(taskErr.Error())
	}
	query := db.Model(&model.SysExportRecord{}).
		Where("task_run_id = ? AND status IN ?", taskRunID, []any{model.TaskRunStatusPending, model.TaskRunStatusRunning, model.TaskRunStatusRetrying})
	if len(executionTokens) > 0 {
		// 保留已关闭的尝试令牌，只允许显式携带旧令牌的后续投递接管重试状态。
		updates["execution_token"] = executionTokens[0]
		query = query.Where("execution_token IN ?", executionTokens)
	}
	result := query.Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return nil
	}
	var record model.SysExportRecord
	if err := db.Select("status").Where("task_run_id = ?", taskRunID).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("export record for task run %d not found", taskRunID)
		}
		return err
	}
	if record.Status != model.TaskRunStatusSuccess && record.Status != model.TaskRunStatusCanceled {
		return nil
	}
	return fmt.Errorf("%w: task run %d", ErrExportRecordFinalized, taskRunID)
}

// MarkRunning 将活跃的导出标记为运行中并记录开始时间。
func (s *ExportCenterService) MarkRunning(ctx context.Context, taskRunID uint) error {
	if taskRunID == 0 {
		return nil
	}
	now := utils.FormatDate{Time: time.Now()}
	return s.updateActiveByTaskRunID(ctx, taskRunID, "", map[string]any{
		"status":          model.TaskRunStatusRunning,
		"progress":        exportProgressPending,
		"processed_count": uint64(0),
		"started_at":      &now,
		"error_message":   "",
	})
}

// MarkRunningWithTotal 启动导出时写入总行数，并初始化已处理行数与进度。
func (s *ExportCenterService) MarkRunningWithTotal(ctx context.Context, taskRunID uint, totalCount uint64, executionToken string) error {
	if taskRunID == 0 {
		return nil
	}
	now := utils.FormatDate{Time: time.Now()}
	_, normalizedTotal, progress := NormalizeExportProgressCounts(0, totalCount)
	return s.updateActiveByTaskRunID(ctx, taskRunID, executionToken, map[string]any{
		"status":          model.TaskRunStatusRunning,
		"progress":        progress,
		"total_count":     normalizedTotal,
		"processed_count": uint64(0),
		"started_at":      &now,
		"error_message":   "",
	})
}

// UpdateProgress 更新进行中导出的处理行数、总数和进度。
func (s *ExportCenterService) UpdateProgress(ctx context.Context, taskRunID uint, processedCount, totalCount uint64, executionToken string) error {
	if taskRunID == 0 {
		return nil
	}
	normalizedProcessed, normalizedTotal, progress := NormalizeExportProgressCounts(processedCount, totalCount)
	return s.updateActiveByTaskRunID(ctx, taskRunID, executionToken, map[string]any{
		"progress":        progress,
		"total_count":     normalizedTotal,
		"processed_count": normalizedProcessed,
	})
}

// MarkSuccess 提交导出成功结果并返回提交过程中发生的错误。
func (s *ExportCenterService) MarkSuccess(ctx context.Context, taskRunID uint, input ExportRecordSuccessInput) error {
	_, _, err := s.CommitSuccess(ctx, taskRunID, input)
	return err
}

// CommitSuccess 以条件更新提交导出结果。并发 worker 只有第一个提交者获胜，
// 后续提交复用已完成记录，调用方可据此清理自己生成但未被采用的文件。
func (s *ExportCenterService) CommitSuccess(ctx context.Context, taskRunID uint, input ExportRecordSuccessInput) (*model.SysExportRecord, bool, error) {
	if taskRunID == 0 {
		return nil, false, nil
	}
	if input.File == nil || input.File.ID == 0 {
		return nil, false, fmt.Errorf("export file is required")
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, false, err
	}

	now := utils.FormatDate{Time: time.Now()}
	fileName := strings.TrimSpace(input.FileName)
	if fileName == "" {
		fileName = resolveExportFileName(input.File)
	}

	updates := map[string]any{
		"status":          model.TaskRunStatusSuccess,
		"execution_token": "",
		"progress":        exportProgressDone,
		"file_id":         input.File.ID,
		"file_uuid":       input.File.UUID,
		"file_name":       fileName,
		"file_size":       uint64(input.File.Size),
		"error_message":   "",
		"finished_at":     &now,
		"processed_count": gorm.Expr("CASE WHEN total_count > 0 THEN total_count ELSE processed_count END"),
	}
	updates["file_expires_at"] = input.File.ExpiresAt
	// 只有首次写入成功结果的执行者可认领文件；重复回调复用已有结果，已取消的记录保持终态。
	result := activeExportAttempt(db, taskRunID, input.ExecutionToken).Updates(updates)
	if result.Error != nil {
		return nil, false, result.Error
	}
	record := model.NewSysExportRecord()
	if err := db.Where("task_run_id = ?", taskRunID).First(record).Error; err != nil {
		return nil, false, err
	}
	if result.RowsAffected > 0 {
		return record, true, nil
	}
	if record.Status == model.TaskRunStatusSuccess {
		return record, false, nil
	}
	return record, false, fmt.Errorf("%w: task run %d status is %d", ErrExportRecordFinalized, taskRunID, record.Status)
}

// MarkFailed 按任务终态记录失败、超时或中断，并校验可选的执行令牌，保留已成功或已取消的状态。
func (s *ExportCenterService) MarkFailed(ctx context.Context, taskRunID uint, status uint8, taskErr error, executionTokens ...string) error {
	if taskRunID == 0 {
		return nil
	}
	now := utils.FormatDate{Time: time.Now()}
	updates := map[string]any{
		"status":          status,
		"execution_token": "",
		"finished_at":     &now,
	}
	if taskErr != nil {
		updates["error_message"] = strings.TrimSpace(taskErr.Error())
	}
	finishCtx, cancel := exportFinishContext(ctx)
	defer cancel()
	db, err := s.dbOrDefault(finishCtx)
	if err != nil {
		return err
	}
	active := []any{model.TaskRunStatusPending, model.TaskRunStatusRunning}
	if len(executionTokens) == 0 || slices.Contains(executionTokens, "") {
		// 允许匹配未领取记录的调用可以关闭等待重试；持有单次令牌的 worker 只能结束活跃执行。
		active = append(active, model.TaskRunStatusRetrying)
	}
	query := db.Model(&model.SysExportRecord{}).Where("task_run_id = ? AND status IN ?", taskRunID, active)
	if len(executionTokens) > 0 {
		query = query.Where("execution_token IN ?", executionTokens)
	}
	result := query.Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return nil
	}
	var count int64
	if err := db.Model(&model.SysExportRecord{}).Where("task_run_id = ?", taskRunID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("export record for task run %d not found", taskRunID)
	}
	return nil
}

// MarkCanceledIfExists 取消关联的活跃导出；文件或其他终态已提交时通知调用方撤销本次取消。
func (s *ExportCenterService) MarkCanceledIfExists(ctx context.Context, taskRunID uint, cancelReason string) error {
	if taskRunID == 0 {
		return nil
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return err
	}
	now := utils.FormatDate{Time: time.Now()}
	updates := map[string]any{
		"status":          model.TaskRunStatusCanceled,
		"execution_token": "",
		"finished_at":     &now,
	}
	if strings.TrimSpace(cancelReason) != "" {
		updates["error_message"] = strings.TrimSpace(cancelReason)
	}
	result := db.Model(&model.SysExportRecord{}).
		Where("task_run_id = ? AND status IN ?", taskRunID, []any{model.TaskRunStatusPending, model.TaskRunStatusRunning, model.TaskRunStatusRetrying}).
		Updates(updates)
	if result.Error != nil || result.RowsAffected > 0 {
		return result.Error
	}
	// 另一执行者先提交的终态决定取消结果。重复取消和没有关联导出的任务不需要再次写入。
	var record model.SysExportRecord
	err = db.Select("status").Where("task_run_id = ?", taskRunID).First(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if record.Status != model.TaskRunStatusCanceled {
		return ErrExportRecordFinalized
	}
	return nil
}

// HasRecordForTaskRun 判断指定 task_run_id 是否仍关联导出记录。
func (s *ExportCenterService) HasRecordForTaskRun(ctx context.Context, taskRunID uint) (bool, error) {
	if taskRunID == 0 {
		return false, nil
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return false, err
	}
	var count int64
	if err := db.Model(&model.SysExportRecord{}).Where("task_run_id = ?", taskRunID).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// CompletedRecordForTaskRun 返回已完成的导出记录，用于 worker 至少一次重投时复用结果。
func (s *ExportCenterService) CompletedRecordForTaskRun(ctx context.Context, taskRunID uint) (*model.SysExportRecord, error) {
	if taskRunID == 0 {
		return nil, nil
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	record := model.NewSysExportRecord()
	err = db.Where("task_run_id = ? AND status = ?", taskRunID, model.TaskRunStatusSuccess).First(record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return record, nil
}

// ReassignTaskRun 将已有导出记录改绑到新的 retry run，并重置为待执行状态。
func (s *ExportCenterService) ReassignTaskRun(ctx context.Context, oldTaskRunID, newTaskRunID uint, queueName string) (bool, error) {
	if oldTaskRunID == 0 || newTaskRunID == 0 {
		return false, nil
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return false, err
	}

	updates := map[string]any{
		"task_run_id":     newTaskRunID,
		"status":          model.TaskRunStatusPending,
		"execution_token": "",
		"queue":           strings.TrimSpace(queueName),
		"progress":        exportProgressPending,
		"total_count":     uint64(0),
		"processed_count": uint64(0),
		"file_id":         uint(0),
		"file_uuid":       "",
		"file_name":       "",
		"file_size":       uint64(0),
		"error_message":   "",
		"started_at":      nil,
		"finished_at":     nil,
	}
	updates["file_expires_at"] = nil
	result := db.Model(&model.SysExportRecord{}).Where("task_run_id = ?", oldTaskRunID).Updates(updates)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// listInternal 内部底层全量查询，对外统一使用强制属主限定的 MyList。
func (s *ExportCenterService) listInternal(params *form.ExportRecordList) (*resources.Collection, error) {
	if params == nil || params.TriggerUserID == nil || *params.TriggerUserID == 0 {
		return nil, e.NewBusinessError(e.InvalidParameter)
	}
	query := query_builder.New().
		AddEq("task_run_id", params.TaskRunID).
		AddEq("trigger_user_id", *params.TriggerUserID)
	if params.Scene != 0 {
		query.AddEq("scene", params.Scene)
	}
	if params.Status != 0 {
		query.AddEq("status", params.Status)
	}
	condition, args := query.Build()

	recordModel := model.NewSysExportRecord()
	listOptionalParams := model.ListOptionalParams{
		SelectFields: []string{
			"id",
			"scene",
			"task_run_id",
			"trigger_user_id",
			"status",
			"queue",
			"progress",
			"total_count",
			"processed_count",
			"file_id",
			"file_uuid",
			"file_name",
			"file_size",
			"file_expires_at",
			"format",
			"error_message",
			"started_at",
			"finished_at",
			"created_at",
		},
		OrderBy: "created_at DESC, id DESC",
	}

	transformer := resources.NewExportRecordTransformer()
	if s.db != nil {
		var total int64
		db := s.db.Model(&model.SysExportRecord{})
		if condition != "" {
			db = db.Where(condition, args...)
		}
		if err := db.Count(&total).Error; err != nil {
			return nil, err
		}
		if total == 0 {
			return transformer.ToCollection(params.Page, params.PerPage, total, nil), nil
		}

		rows := make([]*model.SysExportRecord, 0, params.PerPage)
		queryDB := s.db.Model(&model.SysExportRecord{}).Select(listOptionalParams.SelectFields).Order(listOptionalParams.OrderBy)
		if condition != "" {
			queryDB = queryDB.Where(condition, args...)
		}
		if err := queryDB.Scopes(recordModel.Paginate(params.Page, params.PerPage)).Find(&rows).Error; err != nil {
			return nil, err
		}
		s.decorateExportRetryState(context.Background(), s.db, rows)
		return transformer.ToCollection(params.Page, params.PerPage, total, rows), nil
	}

	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}

	recordModel.SetDB(db)
	total, collection, err := model.ListPageE(recordModel, params.Page, params.PerPage, condition, args, listOptionalParams)
	if err != nil {
		return nil, err
	}
	s.decorateExportRetryState(context.Background(), db, collection)
	return transformer.ToCollection(params.Page, params.PerPage, total, collection), nil
}

// MySummary 在数据库中汇总当前用户的全部导出记录，不受列表分页影响。
func (s *ExportCenterService) MySummary(ctx context.Context, userID uint) (*resources.MyExportSummaryResources, error) {
	if userID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	var summary resources.MyExportSummaryResources
	err = db.Model(&model.SysExportRecord{}).
		Select(`COUNT(*) AS total,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS pending,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS running,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS retrying,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS success,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS failed,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS canceled,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS timeout,
			COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS interrupted`,
			model.TaskRunStatusPending, model.TaskRunStatusRunning, model.TaskRunStatusRetrying,
			model.TaskRunStatusSuccess, model.TaskRunStatusFailed, model.TaskRunStatusCanceled, model.TaskRunStatusTimeout, model.TaskRunStatusInterrupted).
		Where("trigger_user_id = ?", userID).Scan(&summary).Error
	if err != nil {
		return nil, err
	}
	return &summary, nil
}

// MyList 在查询层强制限定当前用户，避免调用方通过请求参数覆盖数据范围。
func (s *ExportCenterService) MyList(ctx context.Context, userID uint, params *form.ExportRecordList) (*resources.Collection, error) {
	if userID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	query := db.Model(&model.SysExportRecord{}).Where("trigger_user_id = ?", userID)
	if scene := params.Scene; scene != 0 {
		query = query.Where("scene = ?", scene)
	}
	if status := params.Status; status != 0 {
		query = query.Where("status = ?", status)
	}
	if publicID := strings.TrimSpace(params.PublicID); publicID != "" {
		query = query.Where("public_id = ?", publicID)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, err
	}
	if total == 0 {
		return resources.NewMyExportRecordCollection(params.Page, params.PerPage, 0, nil), nil
	}
	fields := []string{"public_id", "scene", "status", "progress", "total_count", "processed_count", "file_uuid", "file_name", "file_size", "file_expires_at", "format", "created_at", "finished_at"}
	rows := make([]*model.SysExportRecord, 0, params.PerPage)
	if err := query.Select(fields).Order(myExportRecordOrder(params.SortBy, params.SortOrder)).Scopes(model.NewSysExportRecord().Paginate(params.Page, params.PerPage)).Find(&rows).Error; err != nil {
		return nil, err
	}
	return resources.NewMyExportRecordCollection(params.Page, params.PerPage, total, rows), nil
}

// myExportRecordOrder 将允许的排序字段与方向转换为个人导出列表的排序条件。
func myExportRecordOrder(sortBy, sortOrder uint8) string {
	direction := query_builder.SortDirection(sortOrder)
	if direction == "" {
		direction = "DESC"
	}
	switch sortBy {
	case form.ExportSortFinishedAt:
		return "finished_at IS NULL ASC, finished_at " + direction + ", id DESC"
	case form.ExportSortFileSize:
		return "CASE WHEN file_name IS NULL OR file_name = '' THEN 1 ELSE 0 END ASC, file_size " + direction + ", id DESC"
	default:
		return "created_at " + direction + ", id DESC"
	}
}

// MyDetail 按公开标识查询指定用户自己的导出记录。
func (s *ExportCenterService) MyDetail(ctx context.Context, userID uint, publicID string) (*resources.MyExportRecordResources, error) {
	if userID == 0 || strings.TrimSpace(publicID) == "" {
		return nil, e.NewBusinessError(e.NotFound)
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	var record model.SysExportRecord
	if err := db.Where("public_id = ? AND trigger_user_id = ?", strings.TrimSpace(publicID), userID).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	return resources.NewMyExportRecordResource(&record), nil
}

// Detail 按内部 ID 查询导出详情，并补充当前重试状态。
func (s *ExportCenterService) Detail(id uint) (any, error) {
	record := model.NewSysExportRecord()
	var db *gorm.DB
	if s.db != nil {
		db = s.db
		record.SetDB(s.db)
	} else {
		var err error
		db, err = model.GetDB()
		if err != nil {
			return nil, err
		}
	}
	if err := record.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	if record.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	s.decorateExportRetryState(context.Background(), db, []*model.SysExportRecord{record})
	return resources.NewExportRecordTransformer().ToStruct(record), nil
}

// decorateExportRetryState 结合执行记录、任务定义和重试链为导出记录填充重试资格与原因。
func (s *ExportCenterService) decorateExportRetryState(ctx context.Context, db *gorm.DB, records []*model.SysExportRecord) {
	if len(records) == 0 || db == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	taskRunIDs := make([]uint, 0, len(records))
	taskRunSeen := make(map[uint]struct{}, len(records))
	for _, record := range records {
		if record == nil {
			continue
		}
		record.CanRetry = false
		if record.TaskRunID == 0 {
			record.RetryBlockReason = "导出记录未关联执行记录"
			continue
		}
		if !model.IsFailedTaskStatus(record.Status) {
			record.RetryBlockReason = "仅失败、超时或中断的导出任务允许重试"
			continue
		}
		if _, ok := taskRunSeen[record.TaskRunID]; ok {
			continue
		}
		taskRunSeen[record.TaskRunID] = struct{}{}
		taskRunIDs = append(taskRunIDs, record.TaskRunID)
	}
	if len(taskRunIDs) == 0 {
		return
	}

	var runs []*model.TaskRun
	if err := db.WithContext(ctx).
		Select("id", "task_code", "status", "max_retry", "retry_root_run_id").
		Where("id IN ?", taskRunIDs).
		Find(&runs).Error; err != nil {
		for _, record := range records {
			if record != nil && model.IsFailedTaskStatus(record.Status) {
				record.RetryBlockReason = "读取执行记录失败"
			}
		}
		return
	}
	runMap := make(map[uint]*model.TaskRun, len(runs))
	taskCodes := make([]string, 0, len(runs))
	taskCodeSeen := make(map[string]struct{}, len(runs))
	rootIDs := make([]uint, 0, len(runs))
	rootSeen := make(map[uint]struct{}, len(runs))
	for _, run := range runs {
		if run == nil {
			continue
		}
		runMap[run.ID] = run
		if strings.TrimSpace(run.TaskCode) != "" {
			if _, ok := taskCodeSeen[run.TaskCode]; !ok {
				taskCodeSeen[run.TaskCode] = struct{}{}
				taskCodes = append(taskCodes, run.TaskCode)
			}
		}
		rootID := run.RetryRootRunID
		if rootID == 0 {
			rootID = run.ID
		}
		if _, ok := rootSeen[rootID]; !ok {
			rootSeen[rootID] = struct{}{}
			rootIDs = append(rootIDs, rootID)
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
	summaries := make(map[uint]exportRetryChainSummary, len(rootIDs))
	if len(rootIDs) > 0 {
		// 每条导出重试链的最大序号、成功次数和仍在处理的运行数。
		type row struct {
			RetryRootRunID uint  // 人工重试链最初的运行 ID
			MaxSeq         int   // 此重试链的最大人工重试序号
			SuccessCount   int64 // 链内已经成功的执行次数
			ActiveCount    int64 // 链内仍待执行、执行中或等待重试的运行数
		}
		rows := make([]row, 0, len(rootIDs))
		if err := db.WithContext(ctx).
			Model(&model.TaskRun{}).
			Select(
				`retry_root_run_id,
				COALESCE(MAX(retry_seq), 0) AS max_seq,
				COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS success_count,
				COALESCE(SUM(CASE WHEN status IN (?, ?, ?) THEN 1 ELSE 0 END), 0) AS active_count`,
				model.TaskRunStatusSuccess,
				model.TaskRunStatusPending,
				model.TaskRunStatusRunning,
				model.TaskRunStatusRetrying,
			).
			Where("retry_root_run_id IN ?", rootIDs).
			Group("retry_root_run_id").
			Scan(&rows).Error; err == nil {
			for _, item := range rows {
				summaries[item.RetryRootRunID] = exportRetryChainSummary{
					MaxSeq:       item.MaxSeq,
					SuccessCount: item.SuccessCount,
					ActiveCount:  item.ActiveCount,
				}
			}
		}
	}

	for _, record := range records {
		if record == nil || !model.IsFailedTaskStatus(record.Status) || record.TaskRunID == 0 {
			continue
		}
		run := runMap[record.TaskRunID]
		if run == nil {
			record.RetryBlockReason = "执行记录不存在"
			continue
		}
		rootID := run.RetryRootRunID
		if rootID == 0 {
			rootID = run.ID
		}
		canRetry, reason := evaluateExportRetryState(run, definitions[run.TaskCode], summaries[rootID])
		record.CanRetry = canRetry
		record.RetryBlockReason = reason
	}
}

// exportRetryChainSummary 汇总同一导出重试链的最大序号、成功数和仍活跃的执行数。
type exportRetryChainSummary struct {
	MaxSeq       int   // 该链已分配的最大人工重试序号
	SuccessCount int64 // 链中已成功的运行数，有成功记录时不再发起人工重试
	ActiveCount  int64 // 链中处于 pending、running 或 retrying 的运行数
}

// evaluateExportRetryState 判断任务执行是否允许重试，并返回阻止重试的原因。
func evaluateExportRetryState(run *model.TaskRun, definition *model.TaskDefinition, summary exportRetryChainSummary) (bool, string) {
	if run == nil || run.ID == 0 {
		return false, "执行记录不存在"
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
	if summary.ActiveCount > 0 {
		return false, "该任务已有重试记录正在执行或排队"
	}
	if summary.SuccessCount > 0 {
		return false, "该任务重试链路已成功，不允许继续重试"
	}
	if summary.MaxSeq >= exportManualRetryLimit {
		return false, fmt.Sprintf("已达到最大手动重试次数 %d", exportManualRetryLimit)
	}
	return true, ""
}

// activeExportAttempt 按当前领取令牌限制 worker 写入，自动重试释放令牌后旧执行者即失去写权限。
func activeExportAttempt(db *gorm.DB, taskRunID uint, executionToken string) *gorm.DB {
	query := db.Model(&model.SysExportRecord{}).Where("task_run_id = ?", taskRunID)
	if executionToken != "" {
		return query.Where("status = ? AND execution_token = ?", model.TaskRunStatusRunning, executionToken)
	}
	return query.Where("status NOT IN ?", []any{model.TaskRunStatusSuccess, model.TaskRunStatusCanceled})
}

// updateActiveByTaskRunID 按任务执行 ID 写入导出进度或状态，保护已成功或已取消的记录。
func (s *ExportCenterService) updateActiveByTaskRunID(ctx context.Context, taskRunID uint, executionToken string, updates map[string]any) error {
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return err
	}
	result := activeExportAttempt(db, taskRunID, executionToken).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return nil
	}
	var record model.SysExportRecord
	if err := db.Select("status", "execution_token").Where("task_run_id = ?", taskRunID).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("export record for task run %d not found", taskRunID)
		}
		return err
	}
	if executionToken != "" && (record.Status != model.TaskRunStatusRunning || record.ExecutionToken != executionToken) {
		return fmt.Errorf("%w: task run %d", ErrExportRecordFinalized, taskRunID)
	}
	if record.Status != model.TaskRunStatusSuccess && record.Status != model.TaskRunStatusCanceled {
		return nil
	}
	return fmt.Errorf("%w: task run %d", ErrExportRecordFinalized, taskRunID)
}

// NormalizeExportProgressCounts 保留 100% 给已提交的导出结果。
func NormalizeExportProgressCounts(processedCount, totalCount uint64) (uint64, uint64, uint8) {
	if totalCount == 0 {
		return 0, 0, exportProgressPending
	}
	if processedCount > totalCount {
		processedCount = totalCount
	}
	progress := uint8((processedCount * 100) / totalCount)
	if processedCount == totalCount && progress >= exportProgressDone {
		progress = exportProgressDone - 1
	}
	return processedCount, totalCount, progress
}

// resolveExportScene 将已支持的导出任务编码映射到业务场景和文件格式。
func resolveExportScene(taskCode string) (scene, format uint8, ok bool) {
	switch taskCode {
	case exportTaskCodeRequestLog:
		return model.ExportSceneRequestLog, model.ExportFormatCSV, true
	case exportTaskCodeFileList:
		return model.ExportSceneFileList, model.ExportFormatCSV, true
	default:
		return 0, 0, false
	}
}

// resolveExportSceneName 返回导出场景的中文名称，便于前端直接展示。
func resolveExportSceneName(scene uint8) string {
	switch scene {
	case model.ExportSceneRequestLog:
		return "请求日志"
	case model.ExportSceneFileList:
		return "文件资源"
	default:
		return ""
	}
}

// exportFinishContext 为导出收尾创建限时上下文，使其可以在原请求取消后继续。
func exportFinishContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(ctx), exportFinishTimeout)
}

// dbOrDefault 获取导出服务绑定或默认的数据库连接，并附上调用上下文。
func (s *ExportCenterService) dbOrDefault(ctx context.Context) (*gorm.DB, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.db != nil {
		return s.db.WithContext(ctx), nil
	}
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	return db.WithContext(ctx), nil
}

// resolveExportFileName 从导出文件的可用名称字段中选择展示文件名。
func resolveExportFileName(file *model.UploadFiles) string {
	if file == nil {
		return ""
	}
	for _, candidate := range []string{file.DisplayName, file.OriginName, file.Name} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
