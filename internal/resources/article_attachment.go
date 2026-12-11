package resources

// ArticleAttachment 标识某一修订的逻辑文件，读取地址由文章及其受众决定。
type ArticleAttachment struct {
	UUID       string `json:"uuid"`      // 逻辑文件的访问标识
	Name       string `json:"name"`      // 附件显示名称
	MimeType   string `json:"mime_type"` // 文件的 MIME 类型
	Size       uint   `json:"size"`      // 文件大小，单位为字节
	RevisionID uint   `json:"-"`         // 关联的修订 ID，供服务端组装附件，不随 JSON 输出
}
