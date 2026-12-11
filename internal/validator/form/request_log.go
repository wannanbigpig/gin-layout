package form

// 个人操作日志的筛选范围。零值与常规视图均排除查看日志本身的请求。
const (
	SelfLogScopeRegular   uint8 = 1 // 常规操作
	SelfLogScopeAll       uint8 = 2 // 全部操作，包含查看日志
	SelfLogScopeImportant uint8 = 3 // 写操作、失败、高危或有数据变更
	SelfLogScopeChanges   uint8 = 4 // 具有审计差异的操作
	SelfLogScopeFailed    uint8 = 5 // 失败操作
	SelfLogScopeHighRisk  uint8 = 6 // 高危操作
	SelfLogScopeSelfReads uint8 = 7 // 查看本人日志的请求
)

// RequestLogList 请求日志列表查询表单
type RequestLogList struct {
	HasChangeDiff      uint8  `form:"has_change_diff" json:"has_change_diff" binding:"omitempty,oneof=0 1"` // 数据差异筛选，0=不限制，1=仅有差异的记录
	Paginate                  // 查询页码和每页条数
	Scope              uint8  `form:"scope" json:"scope" binding:"omitempty,oneof=1 2 3 4 5 6 7"`                                          // 个人日志范围，1=常规，2=全部，3=重要操作，4=有数据变更，5=失败，6=高危，7=本人查看日志
	RequestID          string `form:"request_id" json:"request_id" binding:"omitempty,max=64"`                                             // 请求ID（精确匹配）
	OperatorID         uint   `form:"operator_id" json:"operator_id" binding:"omitempty"`                                                  // 操作ID（用户ID）
	OperatorAccount    string `form:"operator_account" json:"operator_account" binding:"omitempty"`                                        // 操作账号
	OperationStatus    *int   `form:"operation_status" json:"operation_status" binding:"omitempty,oneof=0 1"`                              // 操作结果筛选，省略=不限，0=成功，1=所有非零操作结果（包括未包装的 HTTP 错误）
	IsHighRisk         *uint8 `form:"is_high_risk" json:"is_high_risk" binding:"omitempty,oneof=0 1"`                                      // 操作风险，0=普通，1=高危
	RequestKind        uint8  `form:"request_kind" json:"request_kind" binding:"omitempty,oneof=1 2"`                                      // 请求协议，1=HTTP 请求，2=WebSocket 连接
	ExecutionTimeScope uint8  `form:"execution_time_scope" json:"execution_time_scope" binding:"omitempty,oneof=1 2 3"`                    // 耗时口径，1=单次请求，2=连接存续时间，3=无适用耗时
	Method             string `form:"method" json:"method" binding:"omitempty,oneof=GET POST PUT DELETE OPTIONS HEAD PATCH TRACE CONNECT"` // 请求实际使用的 HTTP 方法，可选 GET、POST、PUT、DELETE、OPTIONS、HEAD、PATCH、TRACE、CONNECT。
	BaseURL            string `form:"base_url" json:"base_url" binding:"omitempty"`                                                        // 请求基础URL
	OperationName      string `form:"operation_name" json:"operation_name" binding:"omitempty"`                                            // 操作接口
	IP                 string `form:"ip" json:"ip" binding:"omitempty"`                                                                    // 操作IP
	StartTime          string `form:"start_time" json:"start_time" binding:"omitempty"`                                                    // 开始时间
	EndTime            string `form:"end_time" json:"end_time" binding:"omitempty"`                                                        // 结束时间
	OrderBy            string `form:"order_by" json:"order_by" binding:"omitempty,max=64"`                                                 // 排序字段，例如 execution_time_us desc
}

// NewRequestLogListQuery 创建请求日志列表查询表单
func NewRequestLogListQuery() *RequestLogList {
	return &RequestLogList{}
}

// RequestLogExport 请求日志导出查询参数。
type RequestLogExport struct {
	HasChangeDiff      uint8  `form:"has_change_diff" json:"has_change_diff" binding:"omitempty,oneof=0 1"`                                // 数据差异筛选，0=不限制，1=仅有差异的记录
	RequestID          string `form:"request_id" json:"request_id" binding:"omitempty,max=64"`                                             // 请求跟踪标识
	OperatorID         uint   `form:"operator_id" json:"operator_id" binding:"omitempty"`                                                  // 操作者的管理员 ID
	OperatorAccount    string `form:"operator_account" json:"operator_account" binding:"omitempty"`                                        // 操作账号
	OperationStatus    *int   `form:"operation_status" json:"operation_status" binding:"omitempty,oneof=0 1"`                              // 操作结果筛选，省略=不限，0=成功，1=所有非零操作结果（包括未包装的 HTTP 错误）
	IsHighRisk         *uint8 `form:"is_high_risk" json:"is_high_risk" binding:"omitempty,oneof=0 1"`                                      // 操作风险，0=普通，1=高危
	RequestKind        uint8  `form:"request_kind" json:"request_kind" binding:"omitempty,oneof=1 2"`                                      // 请求协议，1=HTTP 请求，2=WebSocket 连接
	ExecutionTimeScope uint8  `form:"execution_time_scope" json:"execution_time_scope" binding:"omitempty,oneof=1 2 3"`                    // 耗时口径，1=单次请求，2=连接存续时间，3=无适用耗时
	Method             string `form:"method" json:"method" binding:"omitempty,oneof=GET POST PUT DELETE OPTIONS HEAD PATCH TRACE CONNECT"` // 请求实际使用的 HTTP 方法，可选 GET、POST、PUT、DELETE、OPTIONS、HEAD、PATCH、TRACE、CONNECT。
	BaseURL            string `form:"base_url" json:"base_url" binding:"omitempty"`                                                        // 请求基础地址
	OperationName      string `form:"operation_name" json:"operation_name" binding:"omitempty"`                                            // 接口操作名称
	IP                 string `form:"ip" json:"ip" binding:"omitempty"`                                                                    // 客户端 IP 地址
	StartTime          string `form:"start_time" json:"start_time" binding:"omitempty"`                                                    // 筛选时间范围的起点
	EndTime            string `form:"end_time" json:"end_time" binding:"omitempty"`                                                        // 筛选时间范围的终点
	Limit              int    `form:"limit" json:"limit" binding:"omitempty,min=1,max=5000"`                                               // 本次导出的最大行数，省略时取 1000 条
}

// NewRequestLogExportQuery 创建请求日志导出参数，默认最多导出 1000 条。
func NewRequestLogExportQuery() *RequestLogExport {
	return &RequestLogExport{Limit: 1000}
}

// RequestLogMaskConfigForm 数据脱敏配置。
type RequestLogMaskConfigForm struct {
	Common         []string `form:"common" json:"common" binding:"omitempty,dive,max=64"`                   // 请求及响应共用的脱敏字段名
	RequestHeader  []string `form:"request_header" json:"request_header" binding:"omitempty,dive,max=64"`   // 请求头中需要脱敏的字段名
	RequestBody    []string `form:"request_body" json:"request_body" binding:"omitempty,dive,max=64"`       // 请求体中需要脱敏的字段名
	ResponseHeader []string `form:"response_header" json:"response_header" binding:"omitempty,dive,max=64"` // 响应头中需要脱敏的字段名
	ResponseBody   []string `form:"response_body" json:"response_body" binding:"omitempty,dive,max=64"`     // 响应体中需要脱敏的字段名
}

// NewRequestLogMaskConfigForm 创建更新请求日志脱敏字段的表单。
func NewRequestLogMaskConfigForm() *RequestLogMaskConfigForm {
	return &RequestLogMaskConfigForm{}
}
