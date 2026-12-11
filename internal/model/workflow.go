package model

// WorkflowField 定义一个版本固定的申请表单字段。
type WorkflowField struct {
	Key      string   `json:"key"`               // 提交数据的稳定键
	Label    string   `json:"label"`             // 表单标签
	Type     string   `json:"type"`              // text=短文本，textarea=长文本，number=数字，money=金额，date=日期，datetime=日期时间，select=单选
	Required bool     `json:"required"`          // 是否必填
	Options  []string `json:"options,omitempty"` // 单选字段备选值
}

// WorkflowNode 定义一次串行审批的目标组织与经办人规则。
type WorkflowNode struct {
	Name             string `json:"name"`                         // 节点展示名称
	DeptMode         string `json:"dept_mode"`                    // applicant=发起部门，fixed=固定部门
	DeptID           uint   `json:"dept_id"`                      // 固定部门 ID，跟随申请部门时为 0
	AssigneeMode     string `json:"assignee_mode"`                // person=指定人员，position=部门岗位，department=部门队列
	UserID           uint   `json:"user_id"`                      // 指定人员 ID，其他模式为 0
	PositionID       uint   `json:"position_id"`                  // 指定岗位 ID，其他模式为 0
	BackupPositionID uint   `json:"backup_position_id,omitempty"` // 指定人员失去资格时可接手的同部门岗位 ID，0=不设替补
}

// WorkflowDefinition 固定已发布版本的适用部门、申请表单和节点顺序。
type WorkflowDefinition struct {
	DepartmentIDs []uint          `json:"department_ids"` // 可发起的部门 ID，空表示所有部门
	Fields        []WorkflowField `json:"fields"`         // 按展示顺序保存的表单字段
	Nodes         []WorkflowNode  `json:"nodes"`          // 按办理顺序保存的审批节点
}

// Workflow 是可配置流程的草稿及现行发布版本指针。
type Workflow struct {
	BaseModel                             // 主键与时间
	Code               string             // 稳定流程编码
	Name               string             // 草稿名称
	Enabled            bool               // false=待配置或已停用，true=允许新申请
	Version            uint               // 乐观锁版本，每次修改递增
	PublishedVersionID uint               // 最近发布版本，0=从未发布
	Draft              WorkflowDefinition `gorm:"type:json;serializer:json"` // 单独保存，编辑不影响已启用版本
}

// NewWorkflow 创建绑定数据访问能力的流程模板。
func NewWorkflow() *Workflow { return BindModel(&Workflow{}) }

// TableName 返回流程模板表名。
func (*Workflow) TableName() string { return "workflow" }

// WorkflowVersion 保存不可变的已发布流程，供在途工单按原有节点办理。
type WorkflowVersion struct {
	BaseModel                     // 主键与时间
	WorkflowID uint               // 所属模板 ID
	Number     uint               // 该模板的发布序号，从 1 开始
	Name       string             // 发布时的显示名称
	Definition WorkflowDefinition `gorm:"type:json;serializer:json"` // 发布时的配置快照
}

// NewWorkflowVersion 创建绑定数据访问能力的流程版本。
func NewWorkflowVersion() *WorkflowVersion { return BindModel(&WorkflowVersion{}) }

// TableName 返回流程版本表名。
func (*WorkflowVersion) TableName() string { return "workflow_version" }
