package api_permission

import (
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
	"go.uber.org/zap"
)

// ApiService 处理 API 权限的维护与查询。
type ApiService struct {
	service.Base // 当前请求上下文及操作管理员身份
}

// NewApiService 创建 API 服务实例。
func NewApiService() *ApiService {
	return &ApiService{}
}

// Options 接口权限选择器：按名称/路由模糊搜索，供菜单编辑时下拉选择器使用。
func (s *ApiService) Options(params *form.PermissionOptions, locale ...string) ([]resources.ApiOptionResources, error) {
	qb := query_builder.New()
	if keyword := params.Keyword; keyword != "" {
		qb.AddCondition("(name like ? OR name_i18n like ? OR route like ? OR code = ?)", "%"+keyword+"%", "%"+keyword+"%", "%"+keyword+"%", keyword)
	}
	qb.AddEq("is_auth", params.IsAuth)
	conditionStr, args := qb.Build()

	_, collection, err := model.ListPageE(model.NewApi(), params.Page, global.MaxPerPage, conditionStr, args, model.ListOptionalParams{
		SelectFields: []string{"id", "name", "name_i18n", "code", "method", "route"},
		OrderBy:      "sort desc, id desc",
	})
	if err != nil {
		return nil, err
	}
	return resources.ToApiOptions(collection, locale...), nil
}

// Update 更新 API 权限。
func (s *ApiService) Update(params *form.UpdatePermission) error {
	if params == nil || params.Sort == nil || *params.Sort < 0 {
		return e.NewBusinessError(e.InvalidParameter)
	}
	apiModel := model.NewApi()
	if err := apiModel.GetById(params.Id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return e.NewBusinessError(e.NotFound)
		}
		return err
	}
	if err := validateAuthModeUpdate(apiModel.IsAuth, params.IsAuth); err != nil {
		return err
	}
	data := map[string]any{
		"name":        params.Name,
		"description": params.Description,
		"sort":        int32(*params.Sort),
	}
	db, err := apiModel.GetDB()
	if err != nil {
		return err
	}
	if err := access.RunInTransaction(db, func(tx *gorm.DB) error {
		apiModel.SetDB(tx)
		return apiModel.UpdateById(params.Id, data)
	}); err != nil {
		return err
	}
	if err := access.NewApiRouteCacheService().RefreshCache(); err != nil {
		log.Logger.Warn("API权限更新已提交，路由缓存刷新失败", zap.Error(err), zap.Uint("api_id", params.Id))
	}
	return nil
}

// validateAuthModeUpdate 校验编辑请求中的认证模式与路由声明一致，拒绝手动改写。
func validateAuthModeUpdate(current uint8, requested *int8) error {
	if requested == nil || uint8(*requested) == current {
		return nil
	}
	return e.NewBusinessError(e.InvalidParameter, fmt.Sprintf("is_auth 由路由声明生成，当前值为 %d，不允许通过更新接口修改", current))
}

// ListPage 分页查询 API 权限列表。
func (s *ApiService) ListPage(params *form.ListPermission, locale ...string) (*resources.Collection, error) {
	condition, args := s.buildListCondition(params)

	apiModel := model.NewApi()
	total, collection, err := model.ListPageE(
		apiModel,
		params.Page,
		params.PerPage,
		condition,
		args,
		model.ListOptionalParams{
			OrderBy: query_builder.ResolveListOrder(params.SortBy, params.SortOrder, "sort desc, id desc", "code", "route", "method", "sort"),
		},
	)
	if err != nil {
		return nil, err
	}

	requestLocale := ""
	if len(locale) > 0 {
		requestLocale = locale[0]
	}
	return resources.NewApiTransformer().ToLocalizedCollection(params.Page, params.PerPage, total, collection, requestLocale), nil
}

// buildListCondition 构建 API 权限列表查询条件。
func (s *ApiService) buildListCondition(params *form.ListPermission) (string, []any) {
	qb := query_builder.New()
	if params.Keyword != "" {
		qb.AddCondition("(name like ? OR name_i18n like ? OR route like ? OR code = ?)", "%"+params.Keyword+"%", "%"+params.Keyword+"%", "%"+params.Keyword+"%", params.Keyword)
	}

	if params.Name != "" {
		qb.AddCondition("(name like ? OR name_i18n like ?)", "%"+params.Name+"%", "%"+params.Name+"%")
	}
	qb.AddEq("method", params.Method).
		AddLike("route", params.Route).
		AddEq("is_auth", params.IsAuth).
		AddEq("is_effective", params.IsEffective)

	return qb.Build()
}
