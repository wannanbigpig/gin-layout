package form

import "github.com/wannanbigpig/gin-layout/internal/model"

// WorkflowList 按名称或编码分页检索流程草稿。
type WorkflowList struct {
	Paginate        // 页码与每页条数
	Keyword  string `form:"keyword" binding:"omitempty,max=100"` // 匹配名称或编码
}

// WorkflowSave 新建或替换一个模板的编辑稿。
type WorkflowSave struct {
	ID      uint                     `json:"id"`                              // 0=新建
	Version uint                     `json:"version"`                         // 已有记录须提交最新版本
	Code    string                   `json:"code" binding:"required,max=60"`  // 唯一且创建后不可更改
	Name    string                   `json:"name" binding:"required,max=100"` // 编辑稿名称
	Draft   model.WorkflowDefinition `json:"draft" binding:"required"`        // 适用部门、表单及顺序节点
}

// WorkflowAction 用乐观版本启用、停用或删除流程。
type WorkflowAction struct {
	ID      uint `json:"id" binding:"required,gt=0"`      // 模板 ID
	Version uint `json:"version" binding:"required,gt=0"` // 当前乐观锁版本
}

// WorkflowOptionsQuery 可按部门缩小组织选择器中的人员列表。
type WorkflowOptionsQuery struct {
	DeptID uint `form:"dept_id"` // 0=所有启用人员的部门成员关系
}

// WorkflowPreviewQuery 根据申请部门展开已保存的草稿节点。
type WorkflowPreviewQuery struct {
	ID     uint `form:"id" binding:"required,gt=0"`      // 模板 ID
	DeptID uint `form:"dept_id" binding:"required,gt=0"` // 模拟申请部门
}
