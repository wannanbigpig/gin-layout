package resources

import (
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// ProductResources 返回产品资料及其归属部门和显示状态。
type ProductResources struct {
	ID          uint             `json:"id"`          // 产品 ID
	Name        string           `json:"name"`        // 产品名称
	Description string           `json:"description"` // 产品描述
	Price       int64            `json:"price"`       // 商品价格，单位为分
	Status      uint8            `json:"status"`      // 状态，0=禁用，1=启用
	StatusName  string           `json:"status_name"` // 状态的显示名称
	DeptId      uint             `json:"dept_id"`     // 所属部门 ID
	DeptName    string           `json:"dept_name"`   // 部门名称
	CreatedBy   uint             `json:"created_by"`  // 创建该记录的管理员 ID
	CreatedAt   utils.FormatDate `json:"created_at"`  // 记录创建时间
	UpdatedAt   utils.FormatDate `json:"updated_at"`  // 记录最近更新时间
}

// SetCustomFields 为产品响应补充状态名称和已加载的部门名称。
func (r *ProductResources) SetCustomFields(data *model.Product) {
	if data == nil {
		return
	}
	r.StatusName = model.ProductStatusDict.Map(data.Status)
	if data.Department.ID > 0 {
		r.DeptName = data.Department.Name
	}
}

// ProductTransformer 将产品记录转换为产品响应。
type ProductTransformer struct {
	BaseResources[*model.Product, *ProductResources] // 提供单条记录转换和分页集合转换
}

// NewProductTransformer 创建产品详情及列表的资源转换器。
func NewProductTransformer() ProductTransformer {
	return ProductTransformer{
		BaseResources: BaseResources[*model.Product, *ProductResources]{
			NewResource: func() *ProductResources {
				return &ProductResources{}
			},
		},
	}
}
