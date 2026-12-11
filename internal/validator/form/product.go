package form

// ProductList 按产品名称和启用状态分页查询产品。
type ProductList struct {
	Paginate        // 查询页码和每页条数
	ListSort        // 列表排序字段与方向
	Status   *int8  `form:"status" json:"status" binding:"omitempty,oneof=0 1"` // 状态，0=禁用，1=启用
	Name     string `form:"name" json:"name" binding:"omitempty,max=200"`       // 产品名称
}

// NewProductListQuery 创建产品列表的筛选参数。
func NewProductListQuery() *ProductList {
	return &ProductList{}
}

// productMutablePayload 创建和编辑产品时共用的资料、价格、状态及归属部门。
type productMutablePayload struct {
	Name        string `form:"name" json:"name" binding:"required,max=200"`        // 产品名称
	Description string `form:"description" json:"description" binding:"omitempty"` // 产品描述
	Price       int64  `form:"price" json:"price" binding:"omitempty,gte=0"`       // 商品价格，单位为分
	Status      uint8  `form:"status" json:"status" binding:"omitempty,oneof=0 1"` // 状态，0=禁用，1=启用
	DeptId      uint   `form:"dept_id" json:"dept_id" binding:"omitempty"`         // 部门ID，可选，不传则使用用户默认部门
}

// CreateProduct 新建产品的请求。
type CreateProduct struct {
	productMutablePayload // 要保存的产品名称、描述及启停状态
}

// NewCreateProductForm 创建新增产品的请求表单。
func NewCreateProductForm() *CreateProduct {
	return &CreateProduct{}
}

// UpdateProduct 按 ID 更新产品资料的请求。
type UpdateProduct struct {
	Id                    uint `form:"id" json:"id" binding:"required"` // 产品 ID
	productMutablePayload      // 要保存的产品名称、描述及启停状态
}

// NewUpdateProductForm 创建更新产品的请求表单。
func NewUpdateProductForm() *UpdateProduct {
	return &UpdateProduct{}
}

// GetIDPointer 返回更新表单中产品 ID 的地址。
func (f *UpdateProduct) GetIDPointer() *uint {
	return &f.Id
}
