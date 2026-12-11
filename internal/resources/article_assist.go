package resources

// ArticleAssist 返回供作者预览和应用的写作建议。
type ArticleAssist struct {
	Text string   `json:"text"` // 润色后的 Markdown 或摘要，标签操作时为空
	Tags []string `json:"tags"` // 建议的文章标签名称，文本操作时为空数组
}
