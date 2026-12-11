package form

// WorkOrderOptionsQuery 可按模板和申请部门预检新工单的办理链。
type WorkOrderOptionsQuery struct {
	TemplateID uint `form:"template_id" json:"template_id" binding:"required_with=DeptID"` // 模板 ID，与申请部门同时传入，0=仅加载选项
	DeptID     uint `form:"dept_id" json:"dept_id" binding:"required_with=TemplateID"`     // 申请部门 ID，与模板同时传入，0=仅加载选项
}

// WorkOrderList 筛选当前身份可见的工单。
type WorkOrderList struct {
	Paginate        // 页码和每页数量
	Scope    string `form:"scope" binding:"omitempty,oneof=mine pending handled"` // mine=本人申请，pending=待我处理，handled=本人已处理
	Keyword  string `form:"keyword" binding:"max=200"`                            // 标题关键词
	Status   uint8  `form:"status" binding:"omitempty,oneof=1 2 3 4"`             // 1=流转中，2=退回补充，3=通过，4=驳回
}

// WorkOrderFields 定义每次提交保存的完整表单。
type WorkOrderFields struct {
	Title           string         `json:"title" binding:"required,max=200"`                                 // 申请标题
	FormData        map[string]any `json:"form_data"`                                                        // 按模板字段键提交
	AttachmentUUIDs []string       `json:"attachment_uuids" binding:"max=50,unique,dive,len=32,hexadecimal"` // 本轮附件 UUID
}

// WorkOrderSubmit 新建并启动工单。
type WorkOrderSubmit struct {
	WorkOrderFields      // 表单快照
	TemplateID      uint `json:"template_id" binding:"required,gt=0"` // 流程模板
	DeptID          uint `json:"dept_id" binding:"required,gt=0"`     // 申请人所属部门
}

// WorkOrderResubmit 在原有流程版本中重新申请。
type WorkOrderResubmit struct {
	WorkOrderFields      // 修订后的完整表单
	ID              uint `json:"id" binding:"required,gt=0"`      // 原工单
	Version         uint `json:"version" binding:"required,gt=0"` // 已读取的版本
}

// WorkOrderAction 提交对当前节点的操作。
type WorkOrderAction struct {
	ID         uint   `json:"id" binding:"required,gt=0"`      // 目标工单
	Version    uint   `json:"version" binding:"required,gt=0"` // 已读取的版本
	Reason     string `json:"reason" binding:"max=1000"`       // 指派、驳回和退回时必填
	AssigneeID uint   `json:"assignee_id"`                     // 指派目标人员
}

// WorkOrderTransfer 将未办结工单的申请责任移交给同部门合格成员。
type WorkOrderTransfer struct {
	ID            uint   `json:"id" binding:"required,gt=0"`             // 工单 ID
	Version       uint   `json:"version" binding:"required,gt=0"`        // 本次读取的工单版本
	ResponsibleID uint   `json:"responsible_id" binding:"required,gt=0"` // 接手申请责任的人
	Reason        string `json:"reason" binding:"required,max=1000"`     // 移交原因
}

// WorkOrderAttachmentQuery 申请打开与工单提交历史关联的文件。
type WorkOrderAttachmentQuery struct {
	ID   uint   `form:"id" binding:"required,gt=0"`                 // 工单 ID
	UUID string `form:"uuid" binding:"required,len=32,hexadecimal"` // 文件 UUID
}
