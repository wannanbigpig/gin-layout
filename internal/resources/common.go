package resources

// department 部门选择或关联展示所需的 ID、名称和父级标识。
type department struct {
	ID   uint   `json:"id"`   // 部门 ID
	Name string `json:"name"` // 部门名称
	Pid  uint   `json:"pid"`  // 上级部门 ID，0 表示顶级部门
}
