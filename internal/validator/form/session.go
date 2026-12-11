package form

// SessionList 在线会话列表查询参数。
type SessionList struct {
	Paginate         // 查询页码和每页条数
	ListSort         // 列表排序字段与方向
	UID       uint   `form:"uid" json:"uid" binding:"omitempty,gt=0"`                    // 管理员 ID
	Username  string `form:"username" json:"username" binding:"omitempty"`               // 管理员登录账号
	IP        string `form:"ip" json:"ip" binding:"omitempty"`                           // 客户端 IP 地址
	IsRevoked *uint8 `form:"is_revoked" json:"is_revoked" binding:"omitempty,oneof=0 1"` // 会话撤销标记，0=未撤销，1=已撤销
	StartTime string `form:"start_time" json:"start_time" binding:"omitempty"`           // 筛选时间范围的起点
	EndTime   string `form:"end_time" json:"end_time" binding:"omitempty"`               // 筛选时间范围的终点
}

// NewSessionListQuery 创建在线会话列表的筛选参数。
func NewSessionListQuery() *SessionList {
	return &SessionList{}
}

// SessionRevoke 撤销在线会话参数。
type SessionRevoke struct {
	ID     uint   `form:"id" json:"id" binding:"required,gt=0"`             // 待撤销会话 ID
	Reason string `form:"reason" json:"reason" binding:"omitempty,max=255"` // 此次撤销登录会话的原因
}

// NewSessionRevokeForm 创建撤销指定登录会话的表单。
func NewSessionRevokeForm() *SessionRevoke {
	return &SessionRevoke{}
}
