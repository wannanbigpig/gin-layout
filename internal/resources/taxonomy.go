package resources

import "github.com/wannanbigpig/gin-layout/internal/pkg/utils"

// TagBusinessTypes 返回公共标签的内置及已使用业务类型。
type TagBusinessTypes struct {
	Types []string `json:"types"` // article 在首位，其余业务标识按升序排列，含仅有停用标签的类型
}

// TaxonomyItem 返回目录维护所需的字段；business_type 仅用于公共标签。
type TaxonomyItem struct {
	ID           uint             `json:"id"`                      // 目录项 ID
	Name         string           `json:"name"`                    // 目录项名称
	BusinessType string           `json:"business_type,omitempty"` // 标签所属的业务标识，文章类目无此字段值
	Status       uint8            `json:"status"`                  // 启用状态，0=停用，1=启用
	Sort         uint             `json:"sort"`                    // 同类目录项的展示顺序，数值越大越靠前
	CreatedAt    utils.FormatDate `json:"created_at"`              // 记录创建时间
	UpdatedAt    utils.FormatDate `json:"updated_at"`              // 记录最近更新时间
}
