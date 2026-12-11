package model

import "github.com/wannanbigpig/gin-layout/internal/pkg/utils"

const (
	ArticleStatusDraft     uint8 = 1 // 草稿，尚未提交审核
	ArticleStatusPending   uint8 = 2 // 待审核
	ArticleStatusApproved  uint8 = 3 // 历史修订审核已通过，等待手动发布
	ArticleStatusPublished uint8 = 4 // 已发布，阅读入口由文章的发布指针确定
	ArticleStatusRejected  uint8 = 5 // 已退回，可编辑并重新提交
	ArticleStatusOffline   uint8 = 6 // 已下架
)

const (
	ArticleVisibilityPublic     uint8 = 1 // 全部登录读者可阅读
	ArticleVisibilityDepartment uint8 = 2 // 仅文章归属部门的成员可阅读
	ArticleVisibilitySelected   uint8 = 3 // 仅修订指定部门的成员可阅读
)

const (
	ArticleEditorMarkdown uint8 = 1 // Markdown 编辑器，历史文章沿用此类型
	ArticleEditorRichText uint8 = 2 // 富文本编辑器
)

// ArticleAction 标识文章流转操作。动作列表以 JSON 数字数组返回。
type ArticleAction uint

const (
	ArticleActionCreate             ArticleAction = 1 // 创建文章及首个草稿
	ArticleActionUpdate             ArticleAction = 2 // 保存编辑后的新修订
	ArticleActionSubmit             ArticleAction = 3 // 提交审核
	ArticleActionApprove            ArticleAction = 4 // 审核通过
	ArticleActionReject             ArticleAction = 5 // 退回修订
	ArticleActionPublish            ArticleAction = 6 // 向归属或指定部门发布
	ArticleActionPublishPublic      ArticleAction = 7 // 向公众发布
	ArticleActionUnpublish          ArticleAction = 8 // 下架当前已发布版本
	ArticleActionPublishImmediately ArticleAction = 9 // 按已保存的阅读范围立即发布当前草稿或待审核修订
)

// Article 保存文章的归属部门、工作稿编辑器类型和修订指针。
type Article struct {
	BaseModel                 // 记录主键、创建及更新时间
	DeptID              uint  // 所属部门 ID
	CreatedBy           uint  // 创建该记录的管理员 ID
	EditorType          uint8 `gorm:"default:1"` // 编辑器类型，1=Markdown，2=富文本
	CurrentRevisionID   uint  // 当前工作版本 ID，0=尚未写入首份修订
	PublishedRevisionID uint  // 对读者生效的修订 ID，0=尚未发布或已下架
	Version             uint  // 文章并发控制版本号，写操作成功后递增
}

// NewArticle 创建并绑定文章模型。
func NewArticle() *Article { return BindModel(&Article{}) }

// TableName 返回文章的数据库表名。
func (*Article) TableName() string { return "article" }

// ArticleTaxon 是目录选项，以及修订中冻结的标签标识和名称。
type ArticleTaxon struct {
	ID   uint   `json:"id"`   // 类目或标签的目录项 ID
	Name string `json:"name"` // 类目或标签的名称
}

// ArticleRevision 每次保存生成一个新正文快照，审核流转只更新该版本的状态。
type ArticleRevision struct {
	BaseModel                     // 记录主键、创建及更新时间
	ArticleID   uint              // 该版本或事件所属的文章 ID
	Title       string            // 文章标题
	Summary     string            // 保存草稿时的文章摘要
	CategoryID  uint              // 关联的文章类目 ID，0=未关联类目，仍可能保有旧版类目名称
	Category    string            // 修订保存时的类目名称
	Tags        []ArticleTaxon    `gorm:"type:json;serializer:json"` // 随修订保存的标签 ID 和名称快照
	Content     string            // 正文内容
	Visibility  uint8             // 阅读范围，1=公开，2=归属部门，3=指定部门
	Status      uint8             // 修订状态，1=草稿，2=待审核，3=已通过，4=已发布，5=已退回，6=已下架
	EditedBy    uint              // 保存该修订的管理员 ID
	SubmittedBy uint              // 提交该修订审核的管理员 ID，0=尚未提交
	PublishedAt *utils.FormatDate // 此修订发布的时间，尚未发布时为空
}

// NewArticleRevision 创建并绑定文章修订模型。
func NewArticleRevision() *ArticleRevision { return BindModel(&ArticleRevision{}) }

// TableName 返回文章修订的数据库表名。
func (*ArticleRevision) TableName() string { return "article_revision" }

// ArticleRevisionDepartment 记录一个修订允许阅读的指定部门。
type ArticleRevisionDepartment struct {
	BaseModel       // 记录主键、创建及更新时间
	RevisionID uint // 允许指定部门阅读的文章修订 ID
	DeptID     uint // 对该修订有阅读权限的部门 ID
}

// NewArticleRevisionDepartment 创建并绑定文章修订阅读部门关系模型。
func NewArticleRevisionDepartment() *ArticleRevisionDepartment {
	return BindModel(&ArticleRevisionDepartment{})
}

// TableName 返回文章修订阅读部门关系的数据库表名。
func (*ArticleRevisionDepartment) TableName() string { return "article_revision_department" }

// ArticleEvent 记录一次文章流转动作、受影响的修订及操作者。
type ArticleEvent struct {
	BaseModel                // 记录主键、创建及更新时间
	ArticleID  uint          // 该版本或事件所属的文章 ID
	RevisionID uint          // 关联的文章修订 ID
	Action     ArticleAction `gorm:"type:tinyint unsigned"` // 流转动作，1=创建，2=编辑，3=提交，4=通过，5=退回，6=部门发布，7=公开发布，8=下架，9=立即发布
	ActorID    uint          // 执行动作的管理员 ID
	Reason     string        // 操作说明。退回审核时必须填写原因
}

// NewArticleEvent 创建并绑定文章流转事件模型。
func NewArticleEvent() *ArticleEvent { return BindModel(&ArticleEvent{}) }

// TableName 返回文章流转事件的数据库表名。
func (*ArticleEvent) TableName() string { return "article_event" }
