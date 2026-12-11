package errors

// init 注册文章业务错误码对应的简体中文提示文案。
func init() {
	mergeZhCNText(map[int]string{ArticleVersionConflict: "文章已更新，请刷新后重试"})
}
