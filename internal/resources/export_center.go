package resources

import (
	"strings"
	"time"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// ExportRecordBaseResources 导出记录公共字段。
type ExportRecordBaseResources struct {
	ID               uint              `json:"id"`                 // 导出记录 ID
	ExportName       string            `json:"export_name"`        // 按导出场景生成的展示名称
	Scene            uint8             `json:"scene"`              // 导出场景，0=未指定，1=请求日志，2=文件列表
	SceneName        string            `json:"scene_name"`         // 场景 1 显示为“请求日志”，场景 2 显示为“文件资源”，未知场景为空
	TaskCode         string            `json:"task_code"`          // 场景对应的队列任务类型，1 对应 export:request-log，2 对应 export:file-list
	TaskRunID        uint              `json:"task_run_id"`        // 关联的任务执行记录 ID
	TriggerUserID    uint              `json:"trigger_user_id"`    // 触发任务的管理员 ID
	Status           uint8             `json:"status"`             // 执行状态，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断
	StatusName       string            `json:"status_name"`        // 执行状态的中文名称，未知状态为空
	Stage            uint8             `json:"stage"`              // 展示阶段，1=排队，2=生成文件，3=已完成，4=失败，5=已取消，6=重新排队，7=超时，8=中断，9=已过期，10=可下载
	StageName        string            `json:"stage_name"`         // 当前阶段的中文说明，首次排队与自动重试分别展示
	Queue            string            `json:"queue"`              // 消费该任务的队列名称
	Progress         uint8             `json:"progress"`           // 完成百分比，执行中最高为 99，成功时为 100
	TotalCount       uint64            `json:"total_count"`        // 本次导出需要处理的记录数
	ProcessedCount   uint64            `json:"processed_count"`    // 本次导出已处理的记录数
	FileID           uint              `json:"file_id"`            // 逻辑文件记录 ID
	FileUUID         string            `json:"file_uuid"`          // 用于访问导出文件的 UUID
	FileName         string            `json:"file_name"`          // 文件名称
	FileSize         uint64            `json:"file_size"`          // 导出文件的大小，单位为字节
	FileExpiresAt    *utils.FormatDate `json:"file_expires_at"`    // 导出文件的到期时间，没有设置到期时间时为 null
	FileExpired      bool              `json:"file_expired"`       // 已关联文件并到达文件到期时间时为 true
	FileURL          string            `json:"file_url"`           // 与 DownloadURL 相同的导出文件访问地址
	DownloadURL      string            `json:"download_url"`       // 文件可下载且有 UUID 时生成的地址，其他情况为空
	HasFile          bool              `json:"has_file"`           // 已记录 file_id 或 file_uuid 时为 true
	DownloadReady    bool              `json:"download_ready"`     // 任务成功、已关联文件并且文件未过期时为 true
	Format           uint8             `json:"format"`             // 导出文件格式，0=未指定，1=CSV
	ErrorMessage     string            `json:"error_message"`      // 导出记录保存的原始错误信息
	FailReason       string            `json:"fail_reason"`        // 去除首尾空白后的错误信息，供管理端展示
	CanRetry         bool              `json:"can_retry"`          // 失败导出关联了可手动重试的执行记录时为 true，由任务定义及重试链共同决定
	RetryBlockReason string            `json:"retry_block_reason"` // 当前不能手动重试的原因，允许重试时为空
	StartedAt        *utils.FormatDate `json:"started_at"`         // 开始执行的时间
	FinishedAt       *utils.FormatDate `json:"finished_at"`        // 执行结束时间
	CreatedAt        utils.FormatDate  `json:"created_at"`         // 记录创建时间
}

// ExportRecordListResources 导出记录列表响应。
type ExportRecordListResources struct {
	ExportRecordBaseResources // 导出任务、执行阶段及结果文件信息
}

// ExportRecordResources 导出记录详情响应。
type ExportRecordResources struct {
	ExportRecordBaseResources                  // 导出任务、执行阶段及结果文件信息
	UpdatedAt                 utils.FormatDate `json:"updated_at"` // 记录最近更新时间
}

// MyExportRecordResources 仅包含用户查找、识别及下载自己的导出所需的字段。
// 任务执行 ID、队列与原始异常属于运维诊断数据，不进入个人接口。
type MyExportRecordResources struct {
	DispatchStatus string            `json:"dispatch_status,omitempty"` // 仅在排队时提示投递异常，failed=自动投递耗尽未确认，不代表导出执行失败
	PublicID       string            `json:"public_id"`                 // 对外使用的导出记录 UUID
	ExportName     string            `json:"export_name"`               // 按导出场景生成的展示名称
	Scene          uint8             `json:"scene"`                     // 导出场景，0=未指定，1=请求日志，2=文件列表
	Status         uint8             `json:"status"`                    // 执行状态，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断
	Stage          uint8             `json:"stage"`                     // 展示阶段，1=排队，2=生成文件，3=已完成，4=失败，5=已取消，6=重新排队，7=超时，8=中断，9=已过期，10=可下载
	Progress       uint8             `json:"progress"`                  // 完成百分比，执行中最高为 99，成功时为 100
	TotalCount     uint64            `json:"total_count"`               // 本次导出需要处理的记录数
	ProcessedCount uint64            `json:"processed_count"`           // 本次导出已处理的记录数
	FileUUID       string            `json:"file_uuid"`                 // 用于访问导出文件的 UUID
	FileName       string            `json:"file_name"`                 // 文件名称
	FileSize       uint64            `json:"file_size"`                 // 导出文件的大小，单位为字节
	FileExpiresAt  *utils.FormatDate `json:"file_expires_at"`           // 导出文件的到期时间，没有设置到期时间时为 null
	FileExpired    bool              `json:"file_expired"`              // 已关联文件并到达文件到期时间时为 true
	DownloadReady  bool              `json:"download_ready"`            // 任务成功、已关联文件并且文件未过期时为 true
	Format         uint8             `json:"format"`                    // 导出文件格式，0=未指定，1=CSV
	CreatedAt      utils.FormatDate  `json:"created_at"`                // 记录创建时间
	FinishedAt     *utils.FormatDate `json:"finished_at"`               // 执行结束时间
}

// MyExportSummaryResources 仅统计当前用户的导出记录状态。
type MyExportSummaryResources struct {
	Total       int64 `json:"total"`       // 当前用户的导出记录总数
	Pending     int64 `json:"pending"`     // 排队等待执行的导出数
	Running     int64 `json:"running"`     // 正在执行的记录数
	Retrying    int64 `json:"retrying"`    // 等待重试的记录数
	Success     int64 `json:"success"`     // 成功处理的记录数
	Failed      int64 `json:"failed"`      // 处理失败的记录数
	Canceled    int64 `json:"canceled"`    // 已取消的记录数
	Timeout     int64 `json:"timeout"`     // 最终因执行超时结束的导出数
	Interrupted int64 `json:"interrupted"` // 最终因执行中断结束的导出数
}

// MyExportRecordListResources 在分页数据中附带当前用户的全量状态统计。
type MyExportRecordListResources struct {
	*Collection                           // 当前页的记录及分页信息
	Summary     *MyExportSummaryResources `json:"summary"` // 当前用户所有导出记录按状态统计的数量
}

// NewMyExportRecordResource 将导出记录转换为个人导出详情，按文件可用状态填充下载信息。
func NewMyExportRecordResource(data *model.SysExportRecord) *MyExportRecordResources {
	base := buildExportRecordBaseResources(data)
	fileUUID := ""
	if base.DownloadReady {
		fileUUID = data.FileUUID
	}
	return &MyExportRecordResources{
		PublicID:       data.PublicID,
		DispatchStatus: data.DispatchStatus,
		ExportName:     base.ExportName,
		Scene:          data.Scene,
		Status:         data.Status,
		Stage:          base.Stage,
		Progress:       data.Progress,
		TotalCount:     data.TotalCount,
		ProcessedCount: data.ProcessedCount,
		FileUUID:       fileUUID,
		FileName:       data.FileName,
		FileSize:       data.FileSize,
		FileExpiresAt:  base.FileExpiresAt,
		FileExpired:    base.FileExpired,
		DownloadReady:  base.DownloadReady,
		Format:         data.Format,
		CreatedAt:      data.CreatedAt,
		FinishedAt:     data.FinishedAt,
	}
}

// NewMyExportRecordCollection 将当前用户的导出记录转换为分页响应。
func NewMyExportRecordCollection(page, perPage int, total int64, data []*model.SysExportRecord) *Collection {
	response := make([]any, 0, len(data))
	for _, item := range data {
		response = append(response, NewMyExportRecordResource(item))
	}
	return NewCollection().SetPaginate(page, perPage, total).ToCollection(response)
}

// ExportRecordTransformer 导出记录响应转换器。
type ExportRecordTransformer struct {
	BaseResources[*model.SysExportRecord, *ExportRecordResources] // 提供单条记录转换和分页集合转换
}

// NewExportRecordTransformer 创建管理端导出记录的资源转换器。
func NewExportRecordTransformer() ExportRecordTransformer {
	return ExportRecordTransformer{
		BaseResources: BaseResources[*model.SysExportRecord, *ExportRecordResources]{
			NewResource: func() *ExportRecordResources {
				return &ExportRecordResources{}
			},
		},
	}
}

// buildExportRecordBaseResources 整理导出列表与详情共用的状态、文件和进度信息。
func buildExportRecordBaseResources(data *model.SysExportRecord) ExportRecordBaseResources {
	sceneName := exportSceneDisplayName(data.Scene)
	taskCode := exportSceneTaskCode(data.Scene)
	statusName := exportStatusDisplayName(data.Status)
	hasFile := data.FileID > 0 || strings.TrimSpace(data.FileUUID) != ""
	fileExpired := hasFile && !data.FileExpiresAt.IsZero() && !data.FileExpiresAt.Time.After(time.Now())
	// 成功记录可能尚无文件或已过期，下载入口和展示阶段共享同一可用性判断。
	downloadReady := data.Status == model.TaskRunStatusSuccess && hasFile && !fileExpired
	stage, stageName := exportRecordStage(data.Status, downloadReady, fileExpired)
	downloadURL := ""
	if downloadReady {
		downloadURL = exportRecordDownloadURL(data)
	}
	var fileExpiresAt *utils.FormatDate
	if !data.FileExpiresAt.IsZero() {
		value := data.FileExpiresAt
		fileExpiresAt = &value
	}
	return ExportRecordBaseResources{
		ID:               data.ID,
		ExportName:       sceneName,
		Scene:            data.Scene,
		SceneName:        sceneName,
		TaskCode:         taskCode,
		TaskRunID:        data.TaskRunID,
		TriggerUserID:    data.TriggerUserID,
		Status:           data.Status,
		StatusName:       statusName,
		Stage:            stage,
		StageName:        stageName,
		Queue:            data.Queue,
		Progress:         data.Progress,
		TotalCount:       data.TotalCount,
		ProcessedCount:   data.ProcessedCount,
		FileID:           data.FileID,
		FileUUID:         data.FileUUID,
		FileName:         data.FileName,
		FileSize:         data.FileSize,
		FileExpiresAt:    fileExpiresAt,
		FileExpired:      fileExpired,
		FileURL:          downloadURL,
		DownloadURL:      downloadURL,
		HasFile:          hasFile,
		DownloadReady:    downloadReady,
		Format:           data.Format,
		ErrorMessage:     data.ErrorMessage,
		FailReason:       strings.TrimSpace(data.ErrorMessage),
		CanRetry:         data.CanRetry,
		RetryBlockReason: data.RetryBlockReason,
		StartedAt:        data.StartedAt,
		FinishedAt:       data.FinishedAt,
		CreatedAt:        data.CreatedAt,
	}
}

// exportSceneDisplayName 将场景代码映射为中文显示名称，便于前端直接渲染。
func exportSceneDisplayName(scene uint8) string {
	switch scene {
	case model.ExportSceneRequestLog:
		return "请求日志"
	case model.ExportSceneFileList:
		return "文件资源"
	default:
		return ""
	}
}

// exportSceneTaskCode 将导出场景映射为对应的队列任务编码。
func exportSceneTaskCode(scene uint8) string {
	switch scene {
	case model.ExportSceneRequestLog:
		return "export:request-log"
	case model.ExportSceneFileList:
		return "export:file-list"
	default:
		return ""
	}
}

// exportStatusDisplayName 将导出执行状态转换为展示名称。
func exportStatusDisplayName(status uint8) string {
	switch status {
	case model.TaskRunStatusPending:
		return "等待执行"
	case model.TaskRunStatusRunning:
		return "执行中"
	case model.TaskRunStatusSuccess:
		return "导出成功"
	case model.TaskRunStatusFailed:
		return "导出失败"
	case model.TaskRunStatusCanceled:
		return "已取消"
	case model.TaskRunStatusRetrying:
		return "重试中"
	case model.TaskRunStatusTimeout:
		return "导出超时"
	case model.TaskRunStatusInterrupted:
		return "导出中断"
	default:
		return ""
	}
}

// exportRecordStage 根据执行状态和文件可下载性计算导出阶段及其名称。
func exportRecordStage(status uint8, downloadReady, fileExpired bool) (uint8, string) {
	switch status {
	case model.TaskRunStatusPending:
		return model.ExportStageQueued, "排队中"
	case model.TaskRunStatusRetrying:
		return model.ExportStageRetrying, "重新排队中"
	case model.TaskRunStatusTimeout:
		return model.ExportStageTimeout, "超时"
	case model.TaskRunStatusInterrupted:
		return model.ExportStageInterrupted, "中断"
	case model.TaskRunStatusRunning:
		return model.ExportStageProcessing, "生成文件中"
	case model.TaskRunStatusSuccess:
		if fileExpired {
			return model.ExportStageExpired, "已过期"
		}
		if downloadReady {
			return model.ExportStageDownloadReady, "可下载"
		}
		return model.ExportStageCompleted, "已完成"
	case model.TaskRunStatusFailed:
		return model.ExportStageFailed, "失败"
	case model.TaskRunStatusCanceled:
		return model.ExportStageCanceled, "已取消"
	default:
		return 0, ""
	}
}

// exportRecordDownloadURL 用导出文件的 UUID 生成下载地址。
func exportRecordDownloadURL(data *model.SysExportRecord) string {
	if data == nil {
		return ""
	}
	fileUUID := strings.TrimSpace(data.FileUUID)
	if fileUUID == "" {
		return ""
	}
	return buildFileResourceURL(fileUUID)
}

// ToStruct 将管理端导出记录转换为详情响应。
func (r ExportRecordTransformer) ToStruct(data *model.SysExportRecord) *ExportRecordResources {
	base := buildExportRecordBaseResources(data)
	return &ExportRecordResources{
		ExportRecordBaseResources: base,
		UpdatedAt:                 data.UpdatedAt,
	}
}

// ToCollection 将管理端导出记录转换为分页列表。
func (r ExportRecordTransformer) ToCollection(page, perPage int, total int64, data []*model.SysExportRecord) *Collection {
	response := make([]any, 0, len(data))
	for _, item := range data {
		response = append(response, &ExportRecordListResources{
			ExportRecordBaseResources: buildExportRecordBaseResources(item),
		})
	}
	return NewCollection().SetPaginate(page, perPage, total).ToCollection(response)
}
