package admin_v1

import (
	"io"
	"mime"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/article"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// ArticleController 处理管理端稿件和文章中心的 HTTP 请求。
type ArticleController struct {
	controller.Api // 复用管理接口的响应和身份读取方法。
}

// NewArticleController 创建文章管理与阅读接口的控制器。
func NewArticleController() *ArticleController { return &ArticleController{} }

// requestScopeActor 从当前认证身份构造业务数据范围，身份缺失时返回零值。
func requestScopeActor(c *gin.Context) access.DataScopeInput {
	p := auth.GetAuthPrincipal(c)
	if p == nil {
		return access.DataScopeInput{}
	}
	return access.DataScopeInput{UID: p.UserID, IsSuperAdmin: p.UserID == global.SuperAdminId || p.IsSuperAdmin == global.Yes}
}

// respond 将文章服务的结果或错误写为统一响应。
func (api ArticleController) respond(c *gin.Context, result any, err error) {
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// List 按当前操作者的数据范围分页查询稿件。
func (api ArticleController) List(c *gin.Context) {
	var params form.ArticleList
	if validator.CheckQueryParams(c, &params) != nil {
		return
	}
	result, err := article.NewService().List(c.Request.Context(), requestScopeActor(c), &params)
	api.respond(c, result, err)
}

// Detail 查询当前操作者可管理的稿件及指定修订。
func (api ArticleController) Detail(c *gin.Context) {
	var params form.ArticleRevisionQuery
	if validator.CheckQueryParams(c, &params) != nil {
		return
	}
	result, err := article.NewService().Detail(c.Request.Context(), requestScopeActor(c), params.ID, params.RevisionID)
	api.respond(c, result, err)
}

// TaxonomyOptions 返回编辑稿件可选的类目和文章标签。
func (api ArticleController) TaxonomyOptions(c *gin.Context) {
	result, err := article.NewService().TaxonomyOptions(c.Request.Context())
	api.respond(c, result, err)
}

// DepartmentOptions 返回可选的读者部门及当前操作者有权创建稿件的归属部门。
func (api ArticleController) DepartmentOptions(c *gin.Context) {
	result, err := article.NewService().DepartmentOptions(c.Request.Context(), requestScopeActor(c))
	api.respond(c, result, err)
}

// Assist 仅为当前操作者可编辑的稿件生成建议，不保存作者输入或模型结果。
func (api ArticleController) Assist(c *gin.Context) {
	var params form.ArticleAssist
	if validator.CheckPostParams(c, &params) != nil {
		return
	}
	result, err := article.NewService().Assist(c.Request.Context(), requestScopeActor(c), &params)
	api.respond(c, result, err)
}

// Create 以当前操作者身份创建稿件。
func (api ArticleController) Create(c *gin.Context) {
	var params form.ArticleCreate
	if validator.CheckPostParams(c, &params) != nil {
		return
	}
	result, err := article.NewService().Create(c.Request.Context(), requestScopeActor(c), &params)
	api.respond(c, result, err)
}

// Update 保存当前操作者提交的稿件修改。
func (api ArticleController) Update(c *gin.Context) {
	var params form.ArticleUpdate
	if validator.CheckPostParams(c, &params) != nil {
		return
	}
	result, err := article.NewService().Update(c.Request.Context(), requestScopeActor(c), &params)
	api.respond(c, result, err)
}

// Transition 固定使用声明式路由传入的动作，客户端只能传递版本与审核意见。
func (api ArticleController) Transition(action model.ArticleAction) gin.HandlerFunc {
	return func(c *gin.Context) {
		var params form.ArticleAction
		if validator.CheckPostParams(c, &params) != nil {
			return
		}
		result, err := article.NewService().Transition(c.Request.Context(), requestScopeActor(c), action, &params)
		api.respond(c, result, err)
	}
}

// ReaderList 查询当前登录读者可见的已发布文章。
func (api ArticleController) ReaderList(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var params form.ArticleReadList
	if validator.CheckQueryParams(c, &params) != nil {
		return
	}
	rows, err := article.NewService().ReadList(c.Request.Context(), api.GetCurrentUserID(c), &params)
	api.respond(c, rows, err)
}

// ReaderDetail 返回当前登录读者可见的已发布修订。
func (api ArticleController) ReaderDetail(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var params form.ID
	if validator.CheckQueryParams(c, &params) != nil {
		return
	}
	result, err := article.NewService().ReadDetail(c.Request.Context(), api.GetCurrentUserID(c), params.ID)
	api.respond(c, result, err)
}

// Upload 把编辑者上传的单个文件保存为私有对象，读者按文章发布范围下载。
func (api ArticleController) Upload(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		validator.ResponseError(c, err)
		return
	}
	result, err := article.UploadAttachment(c.Request.Context(), api.GetCurrentUserID(c), file)
	api.respond(c, result, err)
}

// Attachment 下载当前操作者有权管理的稿件修订所引用的附件。
func (api ArticleController) Attachment(c *gin.Context) {
	var params form.ArticleAttachmentQuery
	if validator.CheckQueryParams(c, &params) != nil {
		return
	}
	detail, err := article.NewService().Detail(c.Request.Context(), requestScopeActor(c), params.ID, params.RevisionID)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.serveAttachment(c, detail.Attachments, params.UUID)
}

// ReaderAttachment 下载当前登录读者可见的已发布文章附件。
func (api ArticleController) ReaderAttachment(c *gin.Context) {
	var params form.ArticleAttachmentQuery
	if validator.CheckQueryParams(c, &params) != nil {
		return
	}
	detail, err := article.NewService().ReadDetail(c.Request.Context(), api.GetCurrentUserID(c), params.ID)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.serveAttachment(c, detail.Attachments, params.UUID)
}

// serveAttachment 从已授权的修订附件列表打开文件，按附件响应流式输出。
func (api ArticleController) serveAttachment(c *gin.Context, allowed []resources.ArticleAttachment, uuid string) {
	stream, file, err := article.OpenAttachment(c.Request.Context(), allowed, uuid)
	if err != nil {
		api.Err(c, err)
		return
	}
	writePrivateAttachment(c, stream, file)
}

// writePrivateAttachment 将经业务鉴权的私有文件写入响应。
func writePrivateAttachment(c *gin.Context, stream io.ReadCloser, file *resources.ArticleAttachment) {
	defer stream.Close()
	// 只允许列出的图片内联显示，其他附件统一下载，避免浏览器执行上传内容。
	disposition, contentType := "attachment", "application/octet-stream"
	switch file.MimeType {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/avif":
		disposition, contentType = "inline", file.MimeType
	}
	c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": file.Name}))
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.DataFromReader(http.StatusOK, int64(file.Size), contentType, stream, nil)
}
