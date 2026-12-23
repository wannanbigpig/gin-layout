package model

// WorkOrder 保存当前一轮申请和所用流程版本的指针。
type WorkOrder struct {
	BaseModel                        // 主键与时间
	TemplateID        uint           // 流程模板
	TemplateVersionID uint           // 提交时固定的流程版本
	ApplicantID       uint           // 原始申请人，移交不修改
	ResponsibleID     uint           // 当前申请侧责任人，0=沿用原申请人
	DeptID            uint           // 发起部门
	Title             string         // 当前标题
	FormData          map[string]any `gorm:"type:json;serializer:json"` // 当前轮次表单
	Round             uint           // 提交轮次，从 1 开始
	StepNo            uint           // 当前或最后办理的模板节点序号，从 1 开始
	CurrentStepID     uint           // 当前或最后一个实例节点
	Status            uint8          // 1=流转中，2=退回补充，3=通过，4=驳回
	Version           uint           // 并发控制版本
}

// ApplicantResponsibility 返回当前负责申请和补充的人，兼容尚未回填的工单。
func (o WorkOrder) ApplicantResponsibility() uint {
	if o.ResponsibleID != 0 {
		return o.ResponsibleID
	}
	return o.ApplicantID
}

// NewWorkOrder 创建工单模型。
func NewWorkOrder() *WorkOrder { return BindModel(&WorkOrder{}) }

// TableName 返回工单表名。
func (*WorkOrder) TableName() string { return "work_order" }

// WorkOrderStep 固定某轮某步的目标部门和候选规则。
type WorkOrderStep struct {
	BaseModel               // 主键与时间
	OrderID          uint   // 所属工单
	Round            uint   // 申请轮次
	StepNo           uint   // 本轮办理实例序号，从 1 开始，驳回重审时继续递增
	Name             string // 节点名称
	DeptID           uint   // 处理部门
	TargetType       uint8  // 1=部门队列，2=岗位，3=指定人员
	TargetID         uint   // 岗位或人员 ID，部门队列为 0
	BackupPositionID uint   // 指定人员不可办理时，同一处理部门的替补岗位。0=无替补
	AssigneeID       uint   // 认领或指派的经办人，0=待认领
	Status           uint8  // 1=办理中，2=通过，3=驳回，4=退回
}

// NewWorkOrderStep 创建节点实例模型。
func NewWorkOrderStep() *WorkOrderStep { return BindModel(&WorkOrderStep{}) }

// TableName 返回节点实例表名。
func (*WorkOrderStep) TableName() string { return "work_order_step" }

// WorkOrderEvent 记录工单流转事实；提交与重提保留申请快照。
type WorkOrderEvent struct {
	BaseModel                 // 主键与时间
	OrderID    uint           // 所属工单
	StepID     uint           // 相关节点实例
	Round      uint           // 申请轮次
	Action     string         // submit=提交，resubmit=重提，claim=认领，assign=指派，release=释放，approve=通过，reject=驳回，return=退回，transfer=移交申请责任
	ActorID    uint           // 操作者 ID，系统释放为 0
	ActorName  string         // 操作时姓名
	AssigneeID uint           // 本次动作涉及的经办人或接手申请责任的人
	Reason     string         // 操作意见
	Title      string         // 提交时的标题
	FormData   map[string]any `gorm:"type:json;serializer:json"` // 提交时的表单
}

// NewWorkOrderEvent 创建流转事件模型。
func NewWorkOrderEvent() *WorkOrderEvent { return BindModel(&WorkOrderEvent{}) }

// TableName 返回流转事件表名。
func (*WorkOrderEvent) TableName() string { return "work_order_event" }
