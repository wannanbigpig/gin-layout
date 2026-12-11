package model

// TagBusinessTypeArticle 标识可用于文章修订的标签业务。
const TagBusinessTypeArticle = "article"

// Tag 可按业务类型独立维护。同一名称可用于不同业务。
type Tag struct {
	ContainsDeleteBaseModel        // 记录主键、时间戳和软删除标记
	BusinessType            string // 标签所属的业务标识，例如 article 表示文章
	Name                    string // 标签名称
	Status                  uint8  // 启用状态，0=停用，1=启用
	Sort                    uint   // 同类目录项的展示顺序，数值越大越靠前
}

// NewTag 创建并绑定业务标签模型。
func NewTag() *Tag { return BindModel(&Tag{}) }

// TableName 返回业务标签的数据库表名。
func (*Tag) TableName() string { return "tag" }

// ArticleCategory 是文章专用的一级类目。
type ArticleCategory struct {
	ContainsDeleteBaseModel        // 记录主键、时间戳和软删除标记
	Name                    string // 文章类目名称
	Status                  uint8  // 启用状态，0=停用，1=启用
	Sort                    uint   // 同类目录项的展示顺序，数值越大越靠前
}

// NewArticleCategory 创建并绑定文章类目模型。
func NewArticleCategory() *ArticleCategory { return BindModel(&ArticleCategory{}) }

// TableName 返回文章类目的数据库表名。
func (*ArticleCategory) TableName() string { return "article_category" }
