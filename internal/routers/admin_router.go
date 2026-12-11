package routers

// AdminRouteTree 返回管理员后台路由声明树。
// deps: 控制器依赖容器，传入 nil 则使用默认实现
func AdminRouteTree(deps *ControllerDeps) RouteGroupDef {
	return AdminRouteTreeWithOptions(deps, currentBuildOptions())
}

// AdminRouteTreeWithOptions 使用显式构建参数返回管理员后台路由声明树。
func AdminRouteTreeWithOptions(deps *ControllerDeps, options BuildOptions) RouteGroupDef {
	deps = normalizeControllerDeps(deps)

	return RouteGroupDef{
		Prefix:   "admin/v1",
		Security: SecurityPublic,
		Children: []RouteGroupDef{
			adminPublicGroup(deps, options),
			adminAuthenticatedGroup(deps),
		},
	}
}

// adminPublicGroup 无需登录的公开路由组。
func adminPublicGroup(deps *ControllerDeps, options BuildOptions) RouteGroupDef {
	return RouteGroupDef{
		GroupCode: "other",
		Routes:    adminPublicRoutes(deps, options),
		Children: []RouteGroupDef{
			publicLoginGroup(deps),
		},
	}
}

// adminAuthenticatedGroup 需要认证的路由组，再按是否需要接口权限分组。
// 认证凭证可能是 access token、refresh cookie 或 WebSocket ticket，具体中间件下沉到子组。
func adminAuthenticatedGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Children: []RouteGroupDef{
			adminNoPermissionGroup(deps),
			adminPermissionGroup(deps),
		},
	}
}

// adminNoPermissionGroup 需要认证但不校验接口权限的路由组。
func adminNoPermissionGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Children: []RouteGroupDef{
			authSessionCredentialGroup(deps),
			websocketTicketGroup(deps),
			adminAccessTokenGroup(deps),
		},
	}
}

// adminAccessTokenGroup 使用统一 access-token 登录中间件，不校验接口权限。
func adminAccessTokenGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Security: SecurityAccessToken,
		Children: []RouteGroupDef{
			commonGroup(deps),
			authLoginGroup(deps),
			adminProfileGroup(deps),
			notificationLoginGroup(deps),
			personalTodoGroup(deps),
			articleCenterGroup(deps),
			personalDashboardGroup(deps),
			personalRequestLogGroup(deps),
			personalExportGroup(deps),
		},
	}
}

// adminPermissionGroup 需要登录且校验接口权限的路由组。
func adminPermissionGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Security: SecurityAccessTokenPermission,
		Children: []RouteGroupDef{
			dashboardGroup(deps),
			authSessionGroup(deps),
			adminUserGroup(deps),
			permissionGroup(deps),
			menuGroup(deps),
			roleGroup(deps),
			deptGroup(deps),
			positionGroup(deps),
			productGroup(deps),
			workOrderGroup(deps),
			workflowGroup(deps),
			articleGroup(deps),
			tagGroup(deps),
			businessTagGroup("article-tag", "article_tag", "文章标签", deps.ArticleTag),
			articleCategoryGroup(deps),
			systemGroup(deps),
			logGroup(deps),
			taskGroup(deps),
		},
	}
}
