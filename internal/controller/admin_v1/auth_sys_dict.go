package admin_v1

import (
	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	"github.com/wannanbigpig/gin-layout/internal/service/sys_dict"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// SysDictController 系统字典控制器。
type SysDictController struct {
	controller.Api // 复用管理接口的响应和身份读取方法。
}

// NewSysDictController 创建系统字典类型与字典项管理控制器。
func NewSysDictController() *SysDictController {
	return &SysDictController{}
}

// TypeList 分页查询字典类型。
func (api SysDictController) TypeList(c *gin.Context) {
	params := form.NewSysDictTypeListQuery()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	result, err := sys_dict.NewSysDictService().TypeList(params, middleware.LocaleFromContext(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// TypeDetail 返回指定字典类型的详情。
func (api SysDictController) TypeDetail(c *gin.Context) {
	params := form.NewIdForm()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	detail, err := sys_dict.NewSysDictService().TypeDetail(params.ID, middleware.LocaleFromContext(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, detail)
}

// TypeCreate 新建字典类型。
func (api SysDictController) TypeCreate(c *gin.Context) {
	handleAuditWrite(api.Api, c, form.NewCreateSysDictTypeForm, func(p *form.CreateSysDictType) (string, error) {
		return sys_dict.NewSysDictService().CreateTypeWithAuditDiff(p)
	})
}

// TypeUpdate 更新字典类型的属性。
func (api SysDictController) TypeUpdate(c *gin.Context) {
	handleAuditWrite(api.Api, c, form.NewUpdateSysDictTypeForm, func(p *form.UpdateSysDictType) (string, error) {
		return sys_dict.NewSysDictService().UpdateTypeWithAuditDiff(p)
	})
}

// TypeDelete 删除指定字典类型。
func (api SysDictController) TypeDelete(c *gin.Context) {
	handleAuditWrite(api.Api, c, form.NewIdForm, func(p *form.ID) (string, error) {
		return sys_dict.NewSysDictService().DeleteTypeWithAuditDiff(p.ID)
	})
}

// ItemList 分页查询字典项。
func (api SysDictController) ItemList(c *gin.Context) {
	params := form.NewSysDictItemListQuery()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	result, err := sys_dict.NewSysDictService().ItemList(params, middleware.LocaleFromContext(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// ItemCreate 向字典类型添加字典项。
func (api SysDictController) ItemCreate(c *gin.Context) {
	handleAuditWrite(api.Api, c, form.NewCreateSysDictItemForm, func(p *form.CreateSysDictItem) (string, error) {
		return sys_dict.NewSysDictService().CreateItemWithAuditDiff(p)
	})
}

// ItemUpdate 更新指定字典项。
func (api SysDictController) ItemUpdate(c *gin.Context) {
	handleAuditWrite(api.Api, c, form.NewUpdateSysDictItemForm, func(p *form.UpdateSysDictItem) (string, error) {
		return sys_dict.NewSysDictService().UpdateItemWithAuditDiff(p)
	})
}

// ItemDelete 删除指定字典项。
func (api SysDictController) ItemDelete(c *gin.Context) {
	handleAuditWrite(api.Api, c, form.NewIdForm, func(p *form.ID) (string, error) {
		return sys_dict.NewSysDictService().DeleteItemWithAuditDiff(p.ID)
	})
}

// Options 按字典类型返回供选择器使用的字典选项。
func (api SysDictController) Options(c *gin.Context) {
	params := form.NewSysDictOptionsQuery()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	options, err := sys_dict.NewSysDictService().Options(params.TypeCode, middleware.LocaleFromContext(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, options)
}
