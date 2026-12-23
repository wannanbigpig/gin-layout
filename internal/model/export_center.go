package model

import "github.com/wannanbigpig/gin-layout/internal/pkg/utils"

const (
	ExportFormatCSV uint8 = 1 // CSV 文件

	ExportStageQueued              = TaskRunStatusPending     // 初次排队
	ExportStageProcessing          = TaskRunStatusRunning     // 生成文件中
	ExportStageCompleted           = TaskRunStatusSuccess     // 已完成
	ExportStageFailed              = TaskRunStatusFailed      // 生成失败
	ExportStageCanceled            = TaskRunStatusCanceled    // 已取消
	ExportStageRetrying            = TaskRunStatusRetrying    // 等待重试
	ExportStageTimeout             = TaskRunStatusTimeout     // 执行超时
	ExportStageInterrupted         = TaskRunStatusInterrupted // 执行中断
	ExportStageExpired       uint8 = 9                        // 文件已过期
	ExportStageDownloadReady uint8 = 10                       // 文件可下载

	ExportSceneRequestLog uint8 = 1 // 请求日志
	ExportSceneFileList   uint8 = 2 // 文件列表
)

// SysExportRecord 统一导出记录。
type SysExportRecord struct {
	BaseModel                          // 记录主键、创建及更新时间
	PublicID         string            `json:"public_id"`                                                  // 面向用户的随机导出编号
	Scene            uint8             `json:"scene"`                                                      // 导出场景，0=未指定，1=请求日志，2=文件列表
	TaskRunID        uint              `json:"task_run_id"`                                                // 任务执行记录ID
	TriggerUserID    uint              `json:"trigger_user_id"`                                            // 触发人ID
	Status           uint8             `json:"status"`                                                     // 导出状态，1=待执行，2=生成中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断
	Queue            string            `json:"queue"`                                                      // 队列名称
	ExecutionToken   string            `json:"-"`                                                          // 执行尝试令牌；等待重试时保留已关闭的令牌，防止迟到领取
	Progress         uint8             `json:"progress"`                                                   // 完成百分比 0～100，执行中最高 99，成功为 100
	TotalCount       uint64            `json:"total_count"`                                                // 本次导出总记录数
	ProcessedCount   uint64            `json:"processed_count"`                                            // 本次导出已处理记录数
	FileID           uint              `json:"file_id"`                                                    // 导出文件ID
	FileUUID         string            `json:"file_uuid"`                                                  // 导出文件UUID
	FileName         string            `json:"file_name"`                                                  // 导出文件名
	FileSize         uint64            `json:"file_size"`                                                  // 导出文件大小
	FileExpiresAt    utils.FormatDate  `json:"file_expires_at" gorm:"column:file_expires_at;default:null"` // 导出文件过期时间快照
	Format           uint8             `json:"format"`                                                     // 导出文件格式，0=未指定，1=CSV
	ErrorMessage     string            `json:"error_message"`                                              // 错误信息
	StartedAt        *utils.FormatDate `json:"started_at"`                                                 // 开始时间
	FinishedAt       *utils.FormatDate `json:"finished_at"`                                                // 结束时间
	DispatchStatus   string            `gorm:"-" json:"-"`                                                 // 仅供个人导出列表和详情展示，failed=排队时投递耗尽未确认，其他情况为空
	CanRetry         bool              `gorm:"-" json:"can_retry"`                                         // 当前导出记录是否允许人工重试
	RetryBlockReason string            `gorm:"-" json:"retry_block_reason"`                                // 阻止本次导出重试的原因
}

// NewSysExportRecord 创建导出记录模型，并将通用模型方法绑定到该实例。
func NewSysExportRecord() *SysExportRecord {
	return BindModel(&SysExportRecord{})
}

// TableName 指定导出记录对应的数据库表名。
func (m *SysExportRecord) TableName() string {
	return "sys_export_records"
}
