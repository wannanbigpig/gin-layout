package form

const (
	// ArticleAssistPolish 润色当前 Markdown 正文。
	ArticleAssistPolish uint8 = 1
	// ArticleAssistSummary 生成摘要。
	ArticleAssistSummary uint8 = 2
	// ArticleAssistTags 建议标签名称。
	ArticleAssistTags uint8 = 3
)

// ArticleAssist 请求针对当前写作页的标题、正文生成建议；不会写入文章。
type ArticleAssist struct {
	ID      uint   `json:"id"`                                    // 已保存稿件的 ID，0 表示尚未保存的新稿
	DeptID  uint   `json:"dept_id" binding:"required_without=ID"` // 新稿必填；已有稿件填写有效归属，0=未绑定
	Action  uint8  `json:"action" binding:"required,oneof=1 2 3"` // 1=润色正文，2=生成摘要，3=建议标签
	Title   string `json:"title" binding:"max=200"`               // 当前输入的标题，允许尚未填写
	Content string `json:"content" binding:"required,max=100000"` // 作者此次主动提交的 Markdown 正文
}
