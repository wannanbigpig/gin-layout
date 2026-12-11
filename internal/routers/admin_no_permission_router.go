package routers

import "github.com/wannanbigpig/gin-layout/internal/middleware"

// authSessionCredentialGroup 使用 refresh cookie 完成认证或会话清理，不依赖有效 access token。
func authSessionCredentialGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "auth",
		GroupCode: "auth_public",
		Security:  SecurityRefreshCookie,
		Routes: []RouteDef{
			POST("refresh", "刷新 Token", middleware.DatabaseReadyGuard(), middleware.AuthCookieCSRFGuard(), deps.Login.Refresh).WithDesc("通过 HttpOnly refresh_token Cookie 刷新访问令牌"),
			POST("logout", "退出登录", middleware.DatabaseReadyGuard(), middleware.AuthCookieCSRFGuard(), deps.Login.Logout).WithDesc("撤销可用会话凭证并清除 HttpOnly refresh_token Cookie"),
		},
	}
}

// websocketTicketGroup 由 Handler 消费一次性 ticket 并反查登录会话。
func websocketTicketGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "common",
		GroupCode: "common_ws",
		Security:  SecurityWebSocketTicket,
		Routes: []RouteDef{
			GET("ws", "通用实时连接 WebSocket", deps.Message.WS).WithDesc("通过一次性 WebSocket ticket 建立认证连接"),
		},
	}
}
