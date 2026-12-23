package resources

import (
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// WorkOrderOption 提供选择器所需的标识和名称。
type WorkOrderOption struct {
	ID            uint   `json:"id"`   // 业务主键
	Name          string `json:"name"` // 名称
	CanClaim      bool   `json:"-"`    // 审批候选人是否可在该部门自行认领，供办理路径核验
	HasDispatcher bool   `json:"-"`    // 该部门是否有同时具备部门队列查看和指派权限的账号，供办理路径核验
}

// WorkOrderTemplateOption 提供发布版本的申请表结构。
type WorkOrderTemplateOption struct {
	WorkOrderOption                          // 已启用的模板
	Definition      model.WorkflowDefinition `json:"definition" gorm:"serializer:json"` // 发布时的定义
}

// WorkOrderOptions 汇总发起时可选的部门和模板。
type WorkOrderOptions struct {
	Departments []WorkOrderOption         `json:"departments"` // 当前有资格发起的部门
	Templates   []WorkOrderTemplateOption `json:"templates"`   // 有可用部门的模板
}

// WorkOrderReadiness 展示当前申请人与模板、部门组合的办理资格预检结果。
type WorkOrderReadiness struct {
	Ready  bool   `json:"ready"`            // 当前组合能否通过申请资格和审批链检查
	Reason string `json:"reason,omitempty"` // 校验不通过时可直接展示的安全业务原因
}

// WorkOrderCandidates 展示当前节点可被指派的人员。
type WorkOrderCandidates struct {
	Users []WorkOrderOption `json:"users"` /* 当前合格候选 */
}

// WorkOrderMutation 返回操作后的并发版本。
type WorkOrderMutation struct {
	ID      uint `json:"id"`      // 工单 ID
	Version uint `json:"version"` // 更新后的版本
}

// WorkOrderItem 展示队列中一张单的当前处理信息。
type WorkOrderItem struct {
	ID               uint             `json:"id"`                       // 工单 ID
	TemplateID       uint             `json:"template_id"`              // 申请选用的模板
	TemplateName     string           `json:"template_name"`            // 提交时的模板名称
	DeptID           uint             `json:"dept_id"`                  // 申请部门 ID
	DeptName         string           `json:"dept_name"`                // 申请部门名称
	ApplicantID      uint             `json:"applicant_id"`             // 发起人 ID
	ApplicantName    string           `json:"applicant_name"`           // 原始申请人姓名
	ResponsibleID    uint             `json:"responsible_id"`           // 当前申请侧责任人 ID
	ResponsibleName  string           `json:"responsible_name"`         // 当前申请侧责任人姓名
	Title            string           `json:"title"`                    // 当前轮次标题
	Round            uint             `json:"round"`                    // 申请轮次
	StepNo           uint             `json:"step_no"`                  // 当前或最后办理的模板节点序号
	StepName         string           `json:"step_name"`                // 步骤名称
	HandlingDeptID   uint             `json:"handling_dept_id"`         // 办理部门 ID
	HandlingDeptName string           `json:"handling_dept_name"`       // 办理部门名称
	AssigneeID       uint             `json:"assignee_id"`              // 经办人 ID，0=待认领
	AssigneeName     string           `json:"assignee_name"`            // 经办人姓名
	Status           uint8            `json:"status"`                   // 1=流转中，2=退回补充，3=通过，4=驳回
	Version          uint             `json:"version"`                  // 当前版本
	UpdatedAt        utils.FormatDate `json:"updated_at"`               // 最后更新时间
	Blocked          bool             `json:"blocked"`                  // 当前节点无人符合条件
	CanView          bool             `json:"can_view"`                 // 是否仍可查看完整申请内容
	AllowedActions   []string         `json:"allowed_actions" gorm:"-"` // 当前可执行的流转动作
}

// WorkOrderHistory 以只读时间线展示决定和历史申请。
type WorkOrderHistory struct {
	StepNo           uint                `json:"step_no"`                          // 本轮办理实例序号，驳回重审时继续递增
	StepName         string              `json:"step_name"`                        // 该步的名称快照
	HandlingDeptID   uint                `json:"handling_dept_id"`                 // 该步的处理部门
	HandlingDeptName string              `json:"handling_dept_name"`               // 处理部门名称
	AssigneeName     string              `json:"assignee_name"`                    // 受指派人员的姓名
	ID               uint                `json:"id"`                               // 事件 ID
	Round            uint                `json:"round"`                            // 所属申请轮次
	Action           string              `json:"action"`                           // submit=提交，resubmit=重提，claim=认领，assign=指派，release=释放，approve=通过，reject=驳回，return=退回，transfer=移交申请责任
	ActorID          uint                `json:"actor_id"`                         // 历史操作者
	ActorName        string              `json:"actor_name"`                       // 操作时姓名
	AssigneeID       uint                `json:"assignee_id"`                      // 关联的经办人或接手申请责任的人
	Reason           string              `json:"reason"`                           // 处理意见
	Title            string              `json:"title"`                            // 提交时的申请标题
	FormData         map[string]any      `json:"form_data" gorm:"serializer:json"` // 本轮申请快照
	Attachments      []ArticleAttachment `json:"attachments" gorm:"-"`             // 当轮附件
	CreatedAt        utils.FormatDate    `json:"created_at"`                       // 操作时间
}

// WorkOrderDetail 提供已获准阅读的表单和完整时间线。
type WorkOrderDetail struct {
	WorkOrderItem                           // 工单摘要与操作
	RejectToApplicant bool                  `json:"reject_to_applicant,omitempty"` // 驳回后由申请侧责任人补充
	RejectToNode      string                `json:"reject_to_node,omitempty"`      // 驳回后重新审批的节点名称，未连接时省略
	Fields            []model.WorkflowField `json:"fields"`                        // 固定版本的表单字段
	FormData          map[string]any        `json:"form_data"`                     // 当前轮次填报内容
	Attachments       []ArticleAttachment   `json:"attachments"`                   // 当前轮次附件
	History           []WorkOrderHistory    `json:"history"`                       // 所有轮次事件
}
