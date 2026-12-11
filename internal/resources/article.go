package resources

import (
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// ArticleMutation 返回文章 ID、下次写入应提交的版本号和工作稿的编辑器类型。
type ArticleMutation struct {
	ID         uint  `json:"id"`          // 文章 ID
	Version    uint  `json:"version"`     // 文章并发控制版本号，写操作成功后递增
	EditorType uint8 `json:"editor_type"` // 文章编辑器类型，1=Markdown，2=富文本
}

// ArticleListItem 展示后台工作版本、发布版本及操作者当前可执行的动作。
type ArticleListItem struct {
	ArticleMutation                           // 文章 ID、并发版本号及编辑器类型
	DeptID              uint                  `json:"dept_id"`                     // 所属部门 ID
	DeptName            string                `json:"dept_name"`                   // 部门名称
	CreatedBy           uint                  `json:"created_by"`                  // 创建该记录的管理员 ID
	Title               string                `json:"title"`                       // 文章标题
	Summary             string                `json:"summary"`                     // 工作版本的文章摘要
	CategoryID          uint                  `json:"category_id"`                 // 关联的文章类目 ID，0=未关联类目，仍可能保有旧版类目名称
	Tags                []model.ArticleTaxon  `json:"tags" gorm:"serializer:json"` // 随修订保存的标签 ID 和名称快照
	Category            string                `json:"category"`                    // 修订保存时的类目名称
	Status              uint8                 `json:"status"`                      // 修订状态，1=草稿，2=待审核，3=已通过，4=已发布，5=已退回，6=已下架
	Visibility          uint8                 `json:"visibility"`                  // 阅读范围，1=公开，2=归属部门，3=指定部门
	CurrentRevisionID   uint                  `json:"current_revision_id"`         // 当前工作版本 ID，0=尚未写入首份修订
	PublishedRevisionID uint                  `json:"published_revision_id"`       // 对读者生效的修订 ID，0=尚未发布或已下架
	UpdatedAt           utils.FormatDate      `json:"updated_at"`                  // 记录最近更新时间
	AllowedActions      []model.ArticleAction `json:"allowed_actions" gorm:"-"`    // 当前操作者可对该文章执行的动作，2=编辑，3=提交，4=通过，5=退回，6=部门发布，7=公开发布，8=下架，9=立即发布
}

// ArticleHistory 展示针对某一修订的流转记录。
type ArticleHistory struct {
	ID         uint                `json:"id"`          // 本次流转事件的 ID
	RevisionID uint                `json:"revision_id"` // 关联的文章修订 ID
	Action     model.ArticleAction `json:"action"`      // 流转动作，1=创建，2=编辑，3=提交，4=通过，5=退回，6=部门发布，7=公开发布，8=下架，9=立即发布
	ActorID    uint                `json:"actor_id"`    // 执行动作的管理员 ID
	ActorName  string              `json:"actor_name"`  // 执行动作的管理员名称
	Reason     string              `json:"reason"`      // 操作说明。退回审核时必须填写原因
	CreatedAt  utils.FormatDate    `json:"created_at"`  // 记录创建时间
}

// ArticleDetail 在后台文章摘要上补充指定修订的正文、附件和操作记录。
type ArticleDetail struct {
	ArticleListItem                     // 归属部门、工作版本摘要及可执行操作
	RevisionID      uint                `json:"revision_id"`              // 本次详情实际展示的修订 ID
	Content         string              `json:"content"`                  // 正文内容
	ReaderDeptIDs   []uint              `json:"reader_dept_ids" gorm:"-"` // 指定部门可见时允许阅读该修订的部门 ID
	Attachments     []ArticleAttachment `json:"attachments" gorm:"-"`     // 该修订关联的逻辑文件
	History         []ArticleHistory    `json:"history" gorm:"-"`         // 文章流转的操作记录
}

// ArticlePublishedItem 展示读者可见的已发布修订摘要。
type ArticlePublishedItem struct {
	ID          uint                 `json:"id"`                          // 已发布文章 ID
	Title       string               `json:"title"`                       // 文章标题
	Summary     string               `json:"summary"`                     // 已发布修订的摘要
	CategoryID  uint                 `json:"category_id"`                 // 关联的文章类目 ID，0=未关联类目，仍可能保有旧版类目名称
	Tags        []model.ArticleTaxon `json:"tags" gorm:"serializer:json"` // 随修订保存的标签 ID 和名称快照
	Category    string               `json:"category"`                    // 修订保存时的类目名称
	PublishedAt utils.FormatDate     `json:"published_at"`                // 该修订的发布时间
}

// ArticlePublishedDetail 在已发布修订的摘要上附带正文和附件。
type ArticlePublishedDetail struct {
	ArticlePublishedItem                     // 已发布版本的标题、类目和发布时间
	Content              string              `json:"content"`              // 正文内容
	Attachments          []ArticleAttachment `json:"attachments" gorm:"-"` // 该修订关联的逻辑文件
}

// ArticleDepartmentOption 提供文章部门选择器需要的 ID 和名称。
type ArticleDepartmentOption struct {
	ID   uint   `json:"id"`   // 可选部门 ID
	Name string `json:"name"` // 可选部门的名称
}

// ArticleTaxonomyOptions 给编辑器返回可选的启用类目与文章标签。
type ArticleTaxonomyOptions struct {
	Categories []model.ArticleTaxon `json:"categories"` // 可供选择的启用文章类目
	Tags       []model.ArticleTaxon `json:"tags"`       // 可供选择的启用文章标签
}

// ArticleDepartments 分别提供可选的文章归属部门和阅读部门。
type ArticleDepartments struct {
	OwnerDepartments  []ArticleDepartmentOption `json:"owner_departments"`  // 操作者可选的文章归属部门
	ReaderDepartments []ArticleDepartmentOption `json:"reader_departments"` // 设置指定部门可见时可选的阅读部门
}
