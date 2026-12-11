package form

// ArticleReadList 按关键词、类目和标签筛选文章。
type ArticleReadList struct {
	Paginate          // 查询页码和每页条数
	Keyword    string `form:"keyword" json:"keyword" binding:"omitempty,max=200"`   // 文章标题或摘要的搜索词
	CategoryID uint   `form:"category_id" json:"category_id"`                       // 按修订关联的类目 ID 筛选，0 表示不限制
	TagID      uint   `form:"tag_id" json:"tag_id"`                                 // 按修订关联的标签 ID 筛选
	Category   string `form:"category" json:"category" binding:"omitempty,max=100"` // 按修订保存的类目名称筛选
}

// ArticleList 在后台文章查询中追加归属部门和工作版本状态筛选。
type ArticleList struct {
	ArticleReadList        // 文章列表的分页与内容筛选条件
	DeptID          uint   `form:"dept_id" json:"dept_id"`                                     // 按文章归属部门 ID 筛选，0 表示不限
	Status          *uint8 `form:"status" json:"status" binding:"omitempty,oneof=1 2 3 4 5 6"` // 修订状态，1=草稿，2=待审核，3=已通过，4=已发布，5=已退回，6=已下架，留空则不限
}

// ArticleFields 以完整快照保存。部门范围和附件都属于这个版本。
type ArticleFields struct {
	Title           string   `json:"title" binding:"required,max=200"`                          // 文章标题
	Summary         string   `json:"summary" binding:"max=1000"`                                // 修订的文章摘要
	Category        *string  `json:"category" binding:"omitempty,max=100"`                      // 兼容按名称提交的类目，未指定类目 ID 时使用
	CategoryID      *uint    `json:"category_id"`                                               // 选择的类目 ID，显式传 0 清除关联
	TagIDs          []uint   `json:"tag_ids" binding:"max=100,unique,dive,gt=0"`                // 已选标签 ID，省略沿用上一版；空列表移除旧选择，再追加手填标签
	TagNames        []string `json:"tag_names" binding:"max=100,dive,required,max=100"`         // 手填文章标签名称，保存时创建或复用，合并去重后每篇最多 100 个
	Content         string   `json:"content" binding:"required,max=100000"`                     // 正文内容
	Visibility      *uint8   `json:"visibility" binding:"omitempty,oneof=1 2 3"`                // 阅读范围，1=公开，2=归属部门，3=指定部门。省略时首稿默认公开，后续沿用上一版
	ReaderDeptIDs   []uint   `json:"reader_dept_ids" binding:"max=500,dive,gt=0"`               // 指定阅读部门的 ID，沿用指定部门范围且省略时保留上一版名单
	AttachmentUUIDs []string `json:"attachment_uuids" binding:"max=50,dive,len=32,hexadecimal"` // 关联的逻辑文件 UUID，省略沿用上一版，空列表移除附件
}

// ArticleCreate 指定归属部门，提交文章的首个草稿。
type ArticleCreate struct {
	ArticleFields        // 随此次保存写入修订的正文、受众及附件
	DeptID        uint   `json:"dept_id" binding:"required,gt=0"`           // 所属部门 ID
	EditorType    *uint8 `json:"editor_type" binding:"omitempty,oneof=1 2"` // 编辑器类型，1=Markdown，2=富文本，省略时默认 1
}

// ArticleUpdate 携带并发版本号提交新的文章草稿。
type ArticleUpdate struct {
	ArticleFields        // 随此次保存写入修订的正文、受众及附件
	ID            uint   `json:"id" binding:"required,gt=0"`                // 文章 ID
	Version       uint   `json:"version" binding:"required,gt=0"`           // 文章并发控制版本号，写操作成功后递增
	DeptID        uint   `json:"dept_id"`                                   // 可省略，传入时必须与文章原归属部门一致
	EditorType    *uint8 `json:"editor_type" binding:"omitempty,oneof=1 2"` // 编辑器类型，1=Markdown，2=富文本，省略时沿用当前类型
}

// ArticleAction 携带并发版本号提交审核、发布或下架操作。
type ArticleAction struct {
	ID      uint   `json:"id" binding:"required,gt=0"`      // 文章 ID
	Version uint   `json:"version" binding:"required,gt=0"` // 文章并发控制版本号，写操作成功后递增
	Reason  string `json:"reason" binding:"max=1000"`       // 操作说明。退回审核时必须填写原因
}
