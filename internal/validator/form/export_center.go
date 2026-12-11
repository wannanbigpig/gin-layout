package form

const (
	ExportSortCreatedAt  uint8 = 1 // 导出记录创建时间
	ExportSortFinishedAt uint8 = 2 // 导出结束时间
	ExportSortFileSize   uint8 = 3 // 导出文件大小
)

// ExportRecordList 导出记录列表查询参数。
type ExportRecordList struct {
	Paginate             // 查询页码和每页条数
	Scene         uint8  `form:"scene" json:"scene" binding:"omitempty,oneof=1 2"`                // 导出场景，1=请求日志，2=文件列表
	Status        uint8  `form:"status" json:"status" binding:"omitempty,oneof=1 2 3 4 5 6 7 8"`  // 执行状态，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断
	PublicID      string `form:"public_id" json:"public_id" binding:"omitempty,uuid"`             // 对外使用的导出记录 UUID
	SortBy        uint8  `form:"sort_by" json:"sort_by" binding:"omitempty,oneof=1 2 3"`          // 排序依据，1=创建时间，2=结束时间，3=文件大小
	SortOrder     uint8  `form:"sort_order" json:"sort_order" binding:"omitempty,oneof=1 2"`      // 排序方向，1=升序，2=降序
	TaskRunID     *uint  `form:"task_run_id" json:"task_run_id" binding:"omitempty,gt=0"`         // 关联的任务执行记录 ID
	TriggerUserID *uint  `form:"trigger_user_id" json:"trigger_user_id" binding:"omitempty,gt=0"` // 触发任务的管理员 ID
}

// NewExportRecordListQuery 创建导出记录列表的筛选参数。
func NewExportRecordListQuery() *ExportRecordList {
	return &ExportRecordList{}
}

// MyExportRecordDetail 通过公开标识查询当前用户的一条导出记录。
type MyExportRecordDetail struct {
	PublicID string `form:"public_id" binding:"required,uuid"` // 对外使用的导出记录 UUID
}
