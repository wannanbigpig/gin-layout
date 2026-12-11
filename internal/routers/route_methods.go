package routers

import (
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/global"
)

// explicitHTTPMethods 列出项目允许单独声明的 HTTP 方法。
var explicitHTTPMethods = [...]string{
	http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
	http.MethodHead, http.MethodOptions, http.MethodDelete,
}

// newRouteDef 组装路由声明，补全内置标题翻译并保留处理器顺序。
func newRouteDef(method, path, title string, handlers []gin.HandlerFunc) RouteDef {
	return RouteDef{
		Method:    method,
		Path:      path,
		Title:     title,
		TitleI18n: builtInTitleI18n(title),
		Handlers:  handlers,
	}
}

// GET 声明 GET 路由。
func GET(path, title string, handlers ...gin.HandlerFunc) RouteDef {
	return newRouteDef(http.MethodGet, path, title, handlers)
}

// POST 声明 POST 路由。
func POST(path, title string, handlers ...gin.HandlerFunc) RouteDef {
	return newRouteDef(http.MethodPost, path, title, handlers)
}

// PUT 声明 PUT 路由。
func PUT(path, title string, handlers ...gin.HandlerFunc) RouteDef {
	return newRouteDef(http.MethodPut, path, title, handlers)
}

// PATCH 声明 PATCH 路由。
func PATCH(path, title string, handlers ...gin.HandlerFunc) RouteDef {
	return newRouteDef(http.MethodPatch, path, title, handlers)
}

// DELETE 声明 DELETE 路由。
func DELETE(path, title string, handlers ...gin.HandlerFunc) RouteDef {
	return newRouteDef(http.MethodDelete, path, title, handlers)
}

// HEAD 声明 HEAD 路由。
func HEAD(path, title string, handlers ...gin.HandlerFunc) RouteDef {
	return newRouteDef(http.MethodHead, path, title, handlers)
}

// OPTIONS 声明 OPTIONS 路由。
func OPTIONS(path, title string, handlers ...gin.HandlerFunc) RouteDef {
	return newRouteDef(http.MethodOptions, path, title, handlers)
}

// Any 通过 Gin 的 Any 注册路由，所有匹配方法共用一条接口元数据和权限记录。
func Any(path, title string, handlers ...gin.HandlerFunc) RouteDef {
	return newRouteDef(global.APIMethodAny, path, title, handlers)
}

// HTTPMethods 供接口同步与文档导出读取已编译路由的方法。Any 的方法取自 Gin 对该声明的实际注册结果。
func (r CompiledRoute) HTTPMethods() []string {
	if r.Method == global.APIMethodAny {
		// 使用独立引擎取得 Gin 的完整方法集，供同步时发现应用引擎漏注册的方法。
		engine := gin.New()
		engine.Any(r.Path, r.Handlers...)
		registered := engine.Routes()
		methods := make([]string, 0, len(registered))
		for _, route := range registered {
			methods = append(methods, route.Method)
		}
		return methods
	}
	if slices.Contains(explicitHTTPMethods[:], r.Method) {
		return []string{r.Method}
	}
	return nil
}
