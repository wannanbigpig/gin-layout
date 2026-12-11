package routers

import "github.com/wannanbigpig/gin-layout/internal/middleware"

// adminPublicRoutes 声明公开文件路由，调试模式下同时提供示例接口。
func adminPublicRoutes(deps *ControllerDeps, options BuildOptions) []RouteDef {
	routes := []RouteDef{
		GET("file/:uuid", "获取文件", middleware.DatabaseReadyGuard(), deps.Common.GetFile),
	}
	if options.Debug {
		routes = append([]RouteDef{
			GET("demo", "Demo 示例", deps.Demo.HelloWorld).WithDesc("Demo 示例备注").UseMiddleware(),
		}, routes...)
	}
	return routes
}

// publicLoginGroup 声明公开的登录方式、验证码和登录接口。
func publicLoginGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		GroupCode: "login",
		Routes: []RouteDef{
			POST("login", "登录", middleware.DatabaseReadyGuard(), deps.Login.Login).WithDesc("用户登录接口"),
			GET("login-captcha", "验证码", deps.Login.LoginCaptcha).WithDesc("获取登录验证码"),
			GET("login/options", "登录方式", deps.Login.LoginOptions).WithDesc("获取当前启用的登录方式"),
			POST("login/sms/send-code", "发送短信登录验证码", middleware.DatabaseReadyGuard(), deps.Login.SendSMSCode),
			POST("login/sms", "短信验证码登录", middleware.DatabaseReadyGuard(), deps.Login.SMSLogin),
		},
	}
}
