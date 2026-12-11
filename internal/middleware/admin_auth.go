package middleware

import (
	"fmt"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/global"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/response"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
)

// permissionDeps 提供当前权限中间件使用的 Casbin 执行器。
type permissionDeps struct {
	// loadEnforcer 加载 Casbin enforcer。
	loadEnforcer func() (*casbinx.CasbinEnforcer, error)
}

// AdminLoginHandler 校验管理员登录态，依赖 ParseTokenHandler 预先写入用户上下文。
func AdminLoginHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		if requireAdminLogin(c) == nil {
			return
		}
		c.Next()
	}
}

// AdminPermissionHandler 校验管理员接口权限，应挂载在 AdminLoginHandler 之后。
func AdminPermissionHandler() gin.HandlerFunc {
	return AdminPermissionHandlerWithDeps(permissionDeps{loadEnforcer: casbinx.GetEnforcer})
}

// AdminPermissionHandlerWithDeps 支持注入依赖，便于测试隔离。
func AdminPermissionHandlerWithDeps(deps permissionDeps) gin.HandlerFunc {
	if deps.loadEnforcer == nil {
		deps.loadEnforcer = casbinx.GetEnforcer
	}
	return func(c *gin.Context) {
		principal := requireAdminLogin(c)
		if principal == nil {
			return
		}

		// 已登录的根管理员和超级管理员直接放行，普通管理员必须匹配路由和方法的 Casbin 策略。
		if principal.IsSuperAdmin != global.Yes && principal.UserID != global.SuperAdminId {
			enforcer, err := deps.loadEnforcer()
			if err != nil {
				log.Logger.Error("权限验证初始化失败", zap.Error(err))
				err = e.NewBusinessErrorWithKey(e.ServerErr, e.MsgKeyAuthPermissionInitFailed)
			} else {
				userKey := fmt.Sprintf("%s%s%d", global.CasbinAdminUserPrefix, global.CasbinSeparator, principal.UserID)
				// 权限策略保存 Gin 路由模板，带参数的请求优先用模板匹配。
				reqPath := c.FullPath()
				if reqPath == "" {
					reqPath = c.Request.URL.Path
				}
				// 权限判定与后续行级检查共用声明方法，Any 路由的岗位授权按 ANY 保存。
				method := c.GetString(global.ContextKeyAPIMethod)
				if method == "" {
					method = c.Request.Method
				}
				allowed, version, enforceErr := enforcer.EnforceContextVersion(c.Request.Context(), userKey, reqPath, method)
				switch {
				case enforceErr != nil:
					log.Logger.Error("权限验证失败", zap.Error(enforceErr))
					err = e.NewBusinessErrorWithKey(e.ServerErr, e.MsgKeyAuthPermissionCheckFailed)
				case !allowed:
					err = e.NewBusinessErrorWithKey(e.AuthorizationErr, e.MsgKeyAuthAPIOperationDenied)
				default:
					c.Request = c.Request.WithContext(access.WithVerifiedPermission(c.Request.Context(), method, reqPath, version))
				}
			}
			if err != nil {
				if businessErr, ok := err.(*e.BusinessError); ok {
					if businessErr.HasMessageKey() {
						response.FailCodeByKey(c, businessErr.GetCode(), businessErr.GetMessageKey(), businessErr.GetMessageArgs()...)
					} else {
						response.FailCode(c, businessErr.GetCode())
					}
				} else {
					response.FailCode(c, e.ServerErr)
				}
				c.Abort()
				return
			}
		}

		c.Next()
	}
}

// requireAdminLogin 取得已认证的管理员身份，登录无效时写入错误响应并中止请求。
func requireAdminLogin(c *gin.Context) *auth.AuthPrincipal {
	if c.GetUint(global.ContextKeyUID) == 0 {
		response.FailCode(c, e.NotLogin)
		c.Abort()
		return nil
	}

	principal := auth.GetAuthPrincipal(c)
	if principal == nil {
		response.FailCodeByKey(c, e.NotLogin, e.MsgKeyAuthSessionExpired)
		c.Abort()
		return nil
	}
	return principal
}
