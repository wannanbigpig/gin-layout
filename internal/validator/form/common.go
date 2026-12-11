package form

// Paginate 列表分页参数，包含当前页码和每页条数。
type Paginate struct {
	Page    int `form:"page" json:"page" binding:"omitempty,gt=0"`                 // 页码，>=1
	PerPage int `form:"per_page" json:"per_page" binding:"omitempty,gt=0,max=200"` // 每页条数，1~200
}

// ListSort 为支持表头排序的分页接口提供统一参数；各 service 仍须独立限制字段白名单。
type ListSort struct {
	SortBy    string `form:"sort_by" json:"sort_by" binding:"omitempty,max=40"`          // 排序字段，允许的字段由各列表接口定义
	SortOrder uint8  `form:"sort_order" json:"sort_order" binding:"omitempty,oneof=1 2"` // 排序方向，1=升序，2=降序
}

// NewPaginate 创建一个新的分页查询
func NewPaginate() *Paginate {
	return &Paginate{}
}

// ID 按主键操作单条记录时共用的请求参数。
type ID struct {
	ID uint `form:"id" json:"id" binding:"required"` // 记录 ID
}

// NewIdForm ID表单
func NewIdForm() *ID {
	return &ID{}
}
