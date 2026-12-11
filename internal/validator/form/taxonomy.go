package form

// TaxonomyList 按名称和启停状态筛选类目或标签，标签可按业务区分。
type TaxonomyList struct {
	Paginate            // 查询页码和每页条数
	Keyword      string `form:"keyword" binding:"omitempty,max=100"`                               // 在类目或标签名称中搜索的关键词
	Status       *uint8 `form:"status" binding:"omitempty,oneof=0 1"`                              // 启停筛选，0=停用，1=启用，省略则不限
	BusinessType string `form:"business_type" binding:"omitempty,max=40,regexp=^[a-z][a-z0-9_]*$"` // 按标签业务标识精确筛选。文章类目不接受此条件
}

// TaxonomyFields 定义类目或标签的维护字段。
type TaxonomyFields struct {
	Name         string `json:"name" form:"name" binding:"required,max=100"`                                            // 目录项名称
	BusinessType string `json:"business_type" form:"business_type" binding:"omitempty,max=40,regexp=^[a-z][a-z0-9_]*$"` // 公共入口创建标签时必填，专属入口由路由固定。已创建的标签不可切换业务
	Status       *uint8 `json:"status" form:"status" binding:"omitempty,oneof=0 1"`                                     // 启停状态，0=停用，1=启用。创建时省略则启用，更新时省略则保留
	Sort         *uint  `json:"sort" form:"sort" binding:"omitempty,max=16777215"`                                      // 同类目录项的展示顺序，数值越大越靠前。更新时省略则保留
}

// TaxonomyUpdate 指定目录项 ID 并更新其属性。
type TaxonomyUpdate struct {
	ID             uint `json:"id" form:"id" binding:"required,gt=0"` // 目录项 ID
	TaxonomyFields      // 要保存的名称、启停状态及展示顺序
}

// BusinessTagDelete 指定待删除的业务标签，业务范围由路由固定。
type BusinessTagDelete struct {
	ID           uint   `json:"id" form:"id" binding:"required,gt=0"`                                                   // 标签 ID
	BusinessType string `json:"business_type" form:"business_type" binding:"omitempty,max=40,regexp=^[a-z][a-z0-9_]*$"` // 可省略；显式填写时必须与本业务一致
}
