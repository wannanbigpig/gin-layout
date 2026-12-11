package errors

// init 注册文章业务错误码对应的英语提示文案。
func init() {
	mergeEnUSText(map[int]string{ArticleVersionConflict: "The article has changed. Refresh and try again."})
}
