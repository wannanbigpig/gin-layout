package admin_v1

import (
	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/service/taxonomy"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TaxonomyController 的目录类型由路由固定，客户端不能切换受管资源。
type TaxonomyController struct {
	controller.Api                  // 复用管理接口的响应和身份读取方法。
	catalog        taxonomy.Catalog // 路由固定的目录和业务范围
}

// NewTagController 创建管理公共业务标签的控制器。
func NewTagController() *TaxonomyController { return &TaxonomyController{catalog: taxonomy.Tags} }

// NewBusinessTagController 创建专属标签控制器，所有操作使用路由指定的业务类型。
func NewBusinessTagController(businessType string) *TaxonomyController {
	return &TaxonomyController{catalog: taxonomy.BusinessTags(businessType)}
}

// NewArticleCategoryController 创建管理文章类目的控制器。
func NewArticleCategoryController() *TaxonomyController {
	return &TaxonomyController{catalog: taxonomy.ArticleCategories}
}

// List 分页返回当前目录下符合条件的条目。
func (api TaxonomyController) List(c *gin.Context) {
	var p form.TaxonomyList
	if validator.CheckQueryParams(c, &p) != nil {
		return
	}
	result, err := api.catalog.List(c.Request.Context(), &p)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// BusinessTypes 返回公共标签维护页可筛选的业务类型。
func (api TaxonomyController) BusinessTypes(c *gin.Context) {
	result, err := taxonomy.TagBusinessTypes(c.Request.Context())
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// Create 在当前目录创建条目并记录审计差异。
func (api TaxonomyController) Create(c *gin.Context) {
	handleAuditWrite(api.Api, c, func() *form.TaxonomyFields { return &form.TaxonomyFields{} }, func(p *form.TaxonomyFields) (string, error) {
		return api.catalog.Create(c.Request.Context(), p)
	})
}

// Update 更新当前目录的指定条目并记录变更字段。
func (api TaxonomyController) Update(c *gin.Context) {
	handleAuditWrite(api.Api, c, func() *form.TaxonomyUpdate { return &form.TaxonomyUpdate{} }, func(p *form.TaxonomyUpdate) (string, error) {
		return api.catalog.Update(c.Request.Context(), p.ID, &p.TaxonomyFields)
	})
}

// Delete 删除当前目录的指定条目并记录审计差异。
func (api TaxonomyController) Delete(c *gin.Context) {
	handleAuditWrite(api.Api, c, form.NewIdForm, func(p *form.ID) (string, error) {
		return api.catalog.Delete(c.Request.Context(), p.ID)
	})
}

// DeleteBusinessTag 删除当前业务范围内的标签并记录变更。
func (api TaxonomyController) DeleteBusinessTag(c *gin.Context) {
	handleAuditWrite(api.Api, c, func() *form.BusinessTagDelete { return &form.BusinessTagDelete{} }, func(p *form.BusinessTagDelete) (string, error) {
		return api.catalog.DeleteBusinessTag(c.Request.Context(), p)
	})
}
