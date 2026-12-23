package routers

// commonGroup 通用接口组
func commonGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "common",
		GroupCode: "common",
		Routes: []RouteDef{
			POST("upload", "上传文件", deps.Common.Upload).WithUploadBodyLimit(),
			POST("ws-ticket", "生成 WebSocket 临时票据", deps.Message.GetWsTicket),
		},
	}
}

// authLoginGroup 只要求登录的认证状态接口组。
func authLoginGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "auth",
		GroupCode: "auth",
		Routes: []RouteDef{
			POST("activity", "上报用户操作", deps.Login.Activity).WithDesc("仅人工操作时更新当前会话闲置期限，返回服务端时间和截止时间（Unix 秒）"),
			GET("check-token", "检查 Token", deps.Login.CheckToken).WithDesc("验证 Token 有效性"),
		},
	}
}

// adminProfileGroup 只要求登录的个人资料接口组。
func adminProfileGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "admin-user",
		GroupCode: "adminUser",
		Routes: []RouteDef{
			GET("get", "获取当前用户信息", deps.AdminUser.GetUserInfo),
			GET("user-menu-info", "获取用户权限信息", deps.AdminUser.GetUserMenuInfo),
			POST("update-profile", "更新个人资料", deps.AdminUser.UpdateProfile),
			GET("profile-security/options", "个人资料安全选项", deps.AdminUser.ProfileSecurityOptions),
			POST("profile-security/send-code", "发送个人资料验证码", deps.AdminUser.SendProfileCode),
			POST("change-phone", "换绑手机号", deps.AdminUser.ChangePhone),
			POST("avatar/upload", "上传头像", deps.AdminUser.UploadAvatar),
		},
	}
}

// notificationLoginGroup 只要求登录的个人消息接口组。
func notificationLoginGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "system",
		GroupCode: "system",
		Children: []RouteGroupDef{
			{
				Prefix:    "notification",
				GroupCode: "notification",
				Routes: []RouteDef{
					GET("list", "系统消息列表", deps.Message.List),
					GET("unread-count", "系统消息未读数", deps.Message.UnreadCount),
					POST("read", "标记消息已读", deps.Message.Read),
					POST("delete", "删除个人消息", deps.Message.Delete),
					POST("read-all", "全部标记已读", deps.Message.ReadAll),
				},
			},
		},
	}
}

// personalTodoGroup 只允许登录用户管理分配给自己的待办。
func personalTodoGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "todo",
		GroupCode: "todo_personal",
		Routes: []RouteDef{
			GET("list", "我的待办列表", deps.Todo.List),
			GET("summary", "我的待办摘要", deps.Todo.Summary),
			GET("groups", "我的待办分组", deps.Todo.Groups),
			GET("reminder-preference", "待办提醒偏好", deps.Todo.ReminderPreference),
			POST("create", "创建个人待办", deps.Todo.Create),
			POST("update", "更新个人待办", deps.Todo.Update),
			POST("status", "更新待办状态", deps.Todo.Status),
			POST("delete", "删除个人待办", deps.Todo.Delete),
			POST("group/create", "创建待办分组", deps.Todo.CreateGroup),
			POST("group/rename", "重命名待办分组", deps.Todo.RenameGroup),
			POST("group/delete", "删除待办分组", deps.Todo.DeleteGroup),
			POST("group/move", "调整待办分组", deps.Todo.MoveGroup),
			POST("reminder-preference", "更新待办提醒偏好", deps.Todo.UpdateReminderPreference),
		},
	}
}

// articleCenterGroup 声明登录读者访问文章列表、详情和附件的路由。
func articleCenterGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "article-center",
		GroupCode: "article_center",
		Routes: []RouteDef{
			GET("list", "文章中心列表", deps.Article.ReaderList),
			GET("detail", "文章中心详情", deps.Article.ReaderDetail),
			GET("attachment", "已发布文章附件", deps.Article.ReaderAttachment),
		},
	}
}

// personalDashboardGroup 只返回当前登录用户自己的工作台数据。
func personalDashboardGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "dashboard",
		GroupCode: "dashboard_personal",
		Routes: []RouteDef{
			GET("personal", "个人工作台", deps.Dashboard.Personal),
		},
	}
}

// personalRequestLogGroup 只允许当前登录用户查询自己的请求日志。
func personalRequestLogGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "log",
		GroupCode: "request_log_self",
		Children: []RouteGroupDef{
			{
				Prefix: "request",
				Routes: []RouteDef{
					GET("self-list", "个人请求日志列表", deps.RequestLog.SelfList),
					GET("self-detail", "个人请求日志详情", deps.RequestLog.SelfDetail),
				},
			},
		},
	}
}

// personalExportGroup 声明当前用户的导出列表、摘要和详情路由。
func personalExportGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "system/export",
		GroupCode: "export_personal",
		Routes: []RouteDef{
			GET("list", "我的导出列表", deps.Export.List),
			GET("summary", "我的导出摘要", deps.Export.Summary),
			GET("detail", "我的导出详情", deps.Export.Detail),
		},
	}
}
