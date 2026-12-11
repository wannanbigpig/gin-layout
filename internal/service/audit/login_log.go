package audit

import (
	"errors"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
	"github.com/wannanbigpig/gin-layout/pkg/utils/crypto"
	"go.uber.org/zap"
)

// LoginLogService 登录日志服务
type AdminLoginLogService struct {
	service.Base // 当前请求上下文及操作管理员身份
	// configProvider 提供运行时配置读取入口。
	configProvider func() *config.Conf
}

// AdminLoginLogServiceDeps 描述 AdminLoginLogService 可注入依赖。
type AdminLoginLogServiceDeps struct {
	// ConfigProvider 自定义配置读取函数。
	ConfigProvider func() *config.Conf
}

// NewAdminLoginLogService 创建登录日志服务实例
func NewAdminLoginLogService() *AdminLoginLogService {
	return NewAdminLoginLogServiceWithDeps(AdminLoginLogServiceDeps{})
}

// NewAdminLoginLogServiceWithDeps 创建带依赖注入的登录日志服务实例。
func NewAdminLoginLogServiceWithDeps(deps AdminLoginLogServiceDeps) *AdminLoginLogService {
	s := &AdminLoginLogService{
		configProvider: deps.ConfigProvider,
	}
	s.ensureRuntimeDeps()
	return s
}

// ensureRuntimeDeps 为登录日志服务补齐配置读取依赖。
func (s *AdminLoginLogService) ensureRuntimeDeps() {
	if s.configProvider == nil {
		s.configProvider = config.GetConfig
	}
}

// currentConfig 读取登录日志服务当前生效的配置。
func (s *AdminLoginLogService) currentConfig() *config.Conf {
	s.ensureRuntimeDeps()
	return config.GetConfigFrom(s.configProvider)
}

// List 分页查询登录日志列表
func (s *AdminLoginLogService) List(params *form.AdminLoginLogList) (*resources.Collection, error) {
	query := newLogListQuery().
		addLike("username", params.Username).
		addEq("login_status", params.LoginStatus).
		addLike("ip", params.IP).
		addCreatedAtRange(params.StartTime, params.EndTime)
	conditionStr, args := query.Build()
	loginLogModel := model.NewAdminLoginLogs()

	// 构建查询参数，只查询列表需要的字段，排除大字段
	listOptionalParams := model.ListOptionalParams{
		SelectFields: []string{
			"id",
			"uid",
			"username",
			"ip",
			"os",
			"browser",
			"execution_time",
			"login_status",
			"login_fail_reason",
			"type",
			"is_revoked",
			"revoked_code",
			"revoked_reason",
			"revoked_at",
			"created_at",
		},
		OrderBy: query_builder.ResolveListOrder(params.SortBy, params.SortOrder, "created_at DESC, id DESC", "id", "username", "execution_time", "created_at"),
	}

	// 分页查询（只查询列表需要的字段）
	total, collection, err := model.ListPageE(loginLogModel, params.Page, params.PerPage, conditionStr, args, listOptionalParams)
	if err != nil {
		log.Logger.Error("查询登录日志列表失败", zap.Error(err))
		return nil, err
	}

	// 使用资源类转换，列表不包含大字段
	transformer := resources.NewAdminLoginLogTransformer()
	return transformer.ToCollection(params.Page, params.PerPage, total, collection), nil
}

// Detail 获取登录日志详情
func (s *AdminLoginLogService) Detail(id uint) (any, error) {
	loginLog := model.NewAdminLoginLogs()
	if err := loginLog.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	if loginLog.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	decryptKey := s.currentConfig().Jwt.SecretKey
	loginLog.AccessToken = decryptLoginTokenIfNeeded(loginLog.AccessToken, decryptKey)
	loginLog.RefreshToken = decryptLoginTokenIfNeeded(loginLog.RefreshToken, decryptKey)

	transformer := resources.NewAdminLoginLogTransformer()
	return transformer.ToStruct(loginLog), nil
}

// decryptLoginTokenIfNeeded 尝试用配置的密钥解密登录令牌，缺少密钥或解密失败时保留原值。
func decryptLoginTokenIfNeeded(token, decryptKey string) string {
	if token == "" || decryptKey == "" {
		return token
	}
	decrypted, err := crypto.Decrypt(decryptKey, token)
	if err != nil {
		return token
	}
	return decrypted
}
