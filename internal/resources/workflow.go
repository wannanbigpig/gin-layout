package resources

import (
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// Workflow 返回管理端编辑稿及发布信息。
type Workflow struct {
	ID                 uint                     `json:"id"`                   // 模板 ID
	Code               string                   `json:"code"`                 // 稳定流程编码
	IsPreset           bool                     `json:"is_preset"`            // 系统预置模板不可删除
	Name               string                   `json:"name"`                 // 编辑稿名称
	Enabled            bool                     `json:"enabled"`              // 是否允许新申请
	Version            uint                     `json:"version"`              // 下一次编辑或发布需携带的乐观锁版本
	PublishedVersionID uint                     `json:"published_version_id"` // 最近已发布版本 ID，0=未发布
	Draft              model.WorkflowDefinition `json:"draft"`                // 当前编辑稿的表单和配置
}

// WorkflowVersion 展示一个历史版本的不可变内容。
type WorkflowVersion struct {
	ID         uint                     `json:"id"`         // 版本 ID
	Number     uint                     `json:"number"`     // 模板内版本序号
	Name       string                   `json:"name"`       // 发布时名称
	Definition model.WorkflowDefinition `json:"definition"` // 发布快照
	CreatedAt  utils.FormatDate         `json:"created_at"` // 发布时刻
}

// WorkflowVersions 按新到旧提供模板的版本历史。
type WorkflowVersions struct {
	Versions []WorkflowVersion `json:"versions"` // 首次发布前为空数组
}

// WorkflowUserOption 展示配置指定审批人时的一条部门成员关系。
type WorkflowUserOption struct {
	ID     uint   `json:"id"`      // 管理员 ID
	Name   string `json:"name"`    // 姓名
	DeptID uint   `json:"dept_id"` // 该账号所属部门
}

// WorkflowOptions 仅提供流程编辑所需的组织标识及名称。
type WorkflowOptions struct {
	Departments []WorkOrderOption    `json:"departments"` // 当前部门
	Positions   []WorkOrderOption    `json:"positions"`   // 启用的岗位
	Users       []WorkflowUserOption `json:"users"`       // 启用的部门成员
}

// WorkflowPreviewNode 为给定申请部门解析一条节点规则。
type WorkflowPreviewNode struct {
	Name             string            `json:"name"`                        // 节点名称
	DeptID           uint              `json:"dept_id"`                     // 实际受理部门 ID，未配置时为 0
	DepartmentName   string            `json:"department_name"`             // 受理部门名称
	Candidates       []WorkOrderOption `json:"candidates"`                  // 当前实际候选，具体提交时另排除申请人
	BackupCandidates []WorkOrderOption `json:"backup_candidates,omitempty"` // 预设备用岗位的有效人员，不含主审批人，仅在主审失去资格时可接手
}

// WorkflowPreview 说明草稿在模拟部门内是否可执行及缺失项。
type WorkflowPreview struct {
	Nodes  []WorkflowPreviewNode `json:"nodes"`  // 按办理顺序排列
	Ready  bool                  `json:"ready"`  // 所有节点均可自动指派、认领或由主管指派，配置的备用岗位也可接手
	Issues []string              `json:"issues"` // 缺失的组织配置、办理资格或认领与指派权限
}
