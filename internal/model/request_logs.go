package model

const (
	RequestKindHTTP      uint8 = 1 // HTTP 请求
	RequestKindWebSocket uint8 = 2 // WebSocket 连接

	ExecutionTimeScopeRequest    uint8 = 1 // 请求处理
	ExecutionTimeScopeConnection uint8 = 2 // 连接存续
	ExecutionTimeScopeNone       uint8 = 3 // 不统计
)

// RequestLogs 请求日志表
type RequestLogs struct {
	BaseModel                 // 记录主键、创建及更新时间
	RequestID          string `json:"request_id"`           // 请求唯一标识
	JwtID              string `json:"jwt_id"`               // 请求授权的jwtId
	OperatorID         uint   `json:"operator_id"`          // 操作ID（用户ID）
	IP                 string `json:"ip"`                   // 客户端IP地址
	UserAgent          string `json:"user_agent"`           // 用户代理（浏览器/设备信息）
	OS                 string `json:"os"`                   // 操作系统
	Browser            string `json:"browser"`              // 浏览器
	RequestKind        uint8  `json:"request_kind"`         // 请求类型，1=HTTP 请求，2=WebSocket 连接
	Method             string `json:"method"`               // HTTP请求方法（GET/POST等）
	BaseURL            string `json:"base_url"`             // 请求基础URL
	OperationName      string `json:"operation_name"`       // 操作名称
	OperationStatus    int    `json:"operation_status"`     // 操作结果码，0=成功，非零为业务错误码或未包装响应的 HTTP 错误状态码
	IsHighRisk         uint8  `json:"is_high_risk"`         // 高风险操作标志，0=否，1=是
	OperatorAccount    string `json:"operator_account"`     // 操作账号
	OperatorName       string `json:"operator_name"`        // 操作人员
	RequestHeaders     string `json:"request_headers"`      // 请求头（JSON格式）
	RequestQuery       string `json:"request_query"`        // 请求参数
	RequestBody        string `json:"request_body"`         // 请求体
	ChangeDiff         string `json:"change_diff"`          // 关键变更前后差异（JSON）
	ResponseStatus     int    `json:"response_status"`      // 响应状态码
	ResponseBody       string `json:"response_body"`        // 响应体
	ResponseHeader     string `json:"response_header"`      // 响应头
	ExecutionTimeUs    int64  `json:"execution_time_us"`    // 执行时间（微秒，统一单位）
	ExecutionTimeScope uint8  `json:"execution_time_scope"` // 耗时口径，1=请求处理，2=连接存续，3=无有效计时
}

// NewRequestLogs 创建接口请求日志模型，并将通用模型方法绑定到该实例。
func NewRequestLogs() *RequestLogs {
	return BindModel(&RequestLogs{})
}

// TableName 获取表名
func (m *RequestLogs) TableName() string {
	return "request_logs"
}

// Create 创建单条请求日志记录。
func (m *RequestLogs) Create() error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Create(m).Error
}
