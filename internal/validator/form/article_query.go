package form

// ArticleRevisionQuery 指定稿件，可选查看该文章的历史版本。
type ArticleRevisionQuery struct {
	ID         uint `form:"id" binding:"required,gt=0"` // 文章 ID
	RevisionID uint `form:"revision_id"`                // 指定查看的历史修订 ID，0 表示当前工作版本
}

// ArticleAttachmentQuery 在本次有权读取的版本中定位一份逻辑文件。
type ArticleAttachmentQuery struct {
	ArticleRevisionQuery        // 附件所属文章及本次读取的修订
	UUID                 string `form:"uuid" binding:"required,len=32,hexadecimal"` // 逻辑文件的访问标识
}
