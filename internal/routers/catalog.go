package routers

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	"github.com/wannanbigpig/gin-layout/pkg/utils"
)

// AuthMode 是持久化到 api.is_auth 的兼容投影。
type AuthMode = global.ApiAuthMode

const (
	// AuthModeNone 0=不使用访问令牌鉴权，可另有刷新 Cookie 或 WebSocket 票据校验。
	AuthModeNone = global.ApiAuthModeNone
	// AuthModeLogin 1=验证访问令牌，无需额外 API 授权。
	AuthModeLogin = global.ApiAuthModeLogin
	// AuthModeAuth 2=验证访问令牌并校验 API 权限。
	AuthModeAuth = global.ApiAuthModeAuth
)

// SecurityPolicy 描述端点实际使用的认证凭证与 API 权限策略。
// Inherit 仅用于子组继承；可注册端点必须最终解析为其他策略。
type SecurityPolicy uint8

const (
	// SecurityInherit 0=继承父级路由组的安全策略。
	SecurityInherit SecurityPolicy = iota
	// SecurityPublic 1=公开端点。
	SecurityPublic
	// SecurityRefreshCookie 2=凭刷新 Cookie 办理续期。
	SecurityRefreshCookie
	// SecurityWebSocketTicket 3=使用一次性 WebSocket 票据建立连接。
	SecurityWebSocketTicket
	// SecurityAccessToken 4=仅验证访问令牌。
	SecurityAccessToken
	// SecurityAccessTokenPermission 5=验证访问令牌并检查 API 授权。
	SecurityAccessTokenPermission
)

// String 返回路由安全策略对应的标识字符串。
func (p SecurityPolicy) String() string {
	switch p {
	case SecurityPublic:
		return "public"
	case SecurityRefreshCookie:
		return "refresh_cookie"
	case SecurityWebSocketTicket:
		return "websocket_ticket"
	case SecurityAccessToken:
		return "access_token"
	case SecurityAccessTokenPermission:
		return "access_token_permission"
	default:
		return "inherit"
	}
}

// AuthMode 将访问令牌校验映射为 1、附加 API 授权映射为 2，其余策略映射为 0。
func (p SecurityPolicy) AuthMode() AuthMode {
	switch p {
	case SecurityAccessToken:
		return AuthModeLogin
	case SecurityAccessTokenPermission:
		return AuthModeAuth
	default:
		return AuthModeNone
	}
}

// RouteDef 声明路径、方法及处理器。认证策略由所属 RouteGroupDef 继承。
type RouteDef struct {
	Method          string             // 声明的 HTTP 方法，ANY 表示 Gin 原生 Any
	Path            string             // 相对于当前路由组的路径
	Title           string             // 路由的默认标题
	Desc            string             // 路由的默认说明
	TitleI18n       map[string]string  // 按语言标识提供的标题
	DescI18n        map[string]string  // 按语言标识提供的说明
	Handlers        []gin.HandlerFunc  // 按声明顺序执行的端点处理器
	bindings        middlewareBindings // 此路由追加的中间件和排除的继承名称
	uploadBodyLimit bool               // 使用本地 multipart 上传的请求体上限
}

// WithUploadBodyLimit 声明端点使用上传请求体上限，单文件大小由业务校验。
func (r RouteDef) WithUploadBodyLimit() RouteDef {
	r.uploadBodyLimit = true
	return r
}

// UseMiddleware 为单条路由按顺序追加中间件，返回更新后的声明。
func (r RouteDef) UseMiddleware(handlers ...gin.HandlerFunc) RouteDef {
	r.bindings = r.bindings.add("", handlers)
	return r
}

// UseNamedMiddleware 为单条路由追加具名中间件。
func (r RouteDef) UseNamedMiddleware(name string, handler gin.HandlerFunc) RouteDef {
	r.bindings = r.bindings.add(name, []gin.HandlerFunc{handler})
	return r
}

// WithoutMiddleware 排除此路由的同名全局中间件及此前继承或挂载的中间件，之后可重新挂载。
func (r RouteDef) WithoutMiddleware(names ...string) RouteDef {
	r.bindings = r.bindings.without(names)
	return r
}

// WithDesc 返回附带说明及内置说明翻译的路由定义。
func (r RouteDef) WithDesc(desc string) RouteDef {
	r.Desc = desc
	r.DescI18n = builtInDescriptionI18n(desc)
	return r
}

// RouteGroupDef 定义共享前缀、认证策略、中间件和分组编码的路由组。
type RouteGroupDef struct {
	Prefix     string             // 拼接到父组路径之后的前缀
	GroupCode  string             // 接口所属分组编码，子组可继承或覆盖父组编码
	Security   SecurityPolicy     // 0=继承，1=公开，2=刷新 Cookie，3=WebSocket 票据，4=访问令牌，5=访问令牌及 API 授权
	Middleware []gin.HandlerFunc  // 此组及子路由共用的中间件
	Routes     []RouteDef         // 直接归属此组的端点
	Children   []RouteGroupDef    // 继承当前组路径和策略的子组
	bindings   middlewareBindings // 此组追加的中间件和排除的继承名称
}

// UseMiddleware 为该组及其子路由按顺序追加中间件，返回更新后的声明。
func (g RouteGroupDef) UseMiddleware(handlers ...gin.HandlerFunc) RouteGroupDef {
	g.bindings = g.bindings.add("", handlers)
	return g
}

// UseNamedMiddleware 为该组追加中间件，子组或路由可按名称排除它。
func (g RouteGroupDef) UseNamedMiddleware(name string, handler gin.HandlerFunc) RouteGroupDef {
	g.bindings = g.bindings.add(name, []gin.HandlerFunc{handler})
	return g
}

// WithoutMiddleware 为整组排除同名全局中间件及此前继承或挂载的中间件，之后可重新挂载。
func (g RouteGroupDef) WithoutMiddleware(names ...string) RouteGroupDef {
	g.bindings = g.bindings.without(names)
	return g
}

// RouteMeta 是写入 API 权限表所需的兼容元数据。
type RouteMeta struct {
	Method    string            // 接口声明的方法，ANY 表示多个请求方法共享同一接口
	Path      string            // 含各级前缀和路径参数的完整路由模板
	Title     string            // 同步到接口元数据的默认标题
	Desc      string            // 同步到接口元数据的默认说明
	TitleI18n map[string]string // 按语言标识提供的接口标题
	DescI18n  map[string]string // 按语言标识提供的接口说明
	Auth      AuthMode          // 兼容 api.is_auth，0=不使用访问令牌，1=仅验证访问令牌，2=额外验证 API 权限
	Security  SecurityPolicy    // 编译后的策略，1=公开，2=刷新 Cookie，3=WebSocket 票据，4=访问令牌，5=访问令牌及 API 授权
	GroupCode string            // 接口所属分组编码，子组可继承或覆盖父组编码
}

// RouteMetaMap 按声明方法和路径索引编译得到的路由元数据。
type RouteMetaMap map[string]*RouteMeta

// CompiledRoute 是 Catalog 中已解析完整路径、继承策略和处理器链的端点。
type CompiledRoute struct {
	RouteMeta                   // 已解析的路由路径、方法和安全策略。
	Handlers  []gin.HandlerFunc // 已合并安全策略、中间件和端点处理器的执行链
}

// endpointKey 以实际请求方法和 Gin 匹配的完整路径模板区分端点。
type endpointKey struct {
	method string // Gin 注册的 HTTP 方法
	path   string // Gin Context.FullPath 返回的路径模板
}

// Catalog 是路由声明树的唯一编译结果，供 Gin、API 同步、OpenAPI 和测试复用。
type Catalog struct {
	routes             []CompiledRoute          // 完成继承解析并可注册到 Gin 的端点
	meta               RouteMetaMap             // 按 MD5(声明方法 + "_" + 完整路由模板) 索引的元数据
	excludedMiddleware map[endpointKey][]string // 按端点索引显式排除的具名全局中间件，仅保存有排除声明的端点
	uploadBodyRoutes   map[endpointKey]struct{} // 使用本地 multipart 请求体上限的端点
}

// UsesUploadBodyLimit 返回匹配端点是否使用本地 multipart 请求体上限。
func (c *Catalog) UsesUploadBodyLimit(method, fullPath string) bool {
	_, ok := c.uploadBodyRoutes[endpointKey{method, fullPath}]
	return ok
}

// ExcludesMiddleware 判断匹配的端点是否显式排除指定的全局中间件，未匹配路由时返回 false。
func (c *Catalog) ExcludesMiddleware(method, fullPath, name string) bool {
	return c != nil && name != "" && slices.Contains(c.excludedMiddleware[endpointKey{method, fullPath}], name)
}

// Routes 返回已编译路由的副本。
func (c *Catalog) Routes() []CompiledRoute {
	if c == nil {
		return nil
	}
	routes := make([]CompiledRoute, len(c.routes))
	for i, route := range c.routes {
		routes[i] = route
		routes[i].TitleI18n = cloneLocalizedText(route.TitleI18n)
		routes[i].DescI18n = cloneLocalizedText(route.DescI18n)
		routes[i].Handlers = append([]gin.HandlerFunc(nil), route.Handlers...)
	}
	return routes
}

// MetaMap 返回按路由索引的元数据副本。
func (c *Catalog) MetaMap() RouteMetaMap {
	if c == nil {
		return nil
	}
	meta := make(RouteMetaMap, len(c.meta))
	for key, route := range c.meta {
		routeCopy := *route
		routeCopy.TitleI18n = cloneLocalizedText(route.TitleI18n)
		routeCopy.DescI18n = cloneLocalizedText(route.DescI18n)
		meta[key] = &routeCopy
	}
	return meta
}

// RouteTreeError 路由树编译错误。
type RouteTreeError struct {
	Path    string // 产生编译错误的路由路径或路由组
	Message string // 路由声明中违反约束的具体原因
}

// Error 将路由树校验失败的位置和原因格式化为错误信息。
func (e *RouteTreeError) Error() string {
	return fmt.Sprintf("route tree error at %s: %s", e.Path, e.Message)
}

// CompileRouteTree 一次性完成路径、分组、安全策略和处理器链解析。
func CompileRouteTree(root RouteGroupDef) (*Catalog, error) {
	catalog := &Catalog{
		meta: make(RouteMetaMap), excludedMiddleware: make(map[endpointKey][]string),
		uploadBodyRoutes: make(map[endpointKey]struct{}),
	}
	methodsByPath := make(map[string][]string)
	if err := compileRouteGroup(catalog, root, "", "", SecurityInherit, middlewareBindings{}, "root:"+root.Prefix, methodsByPath); err != nil {
		return nil, err
	}
	if err := catalog.indexMiddlewareExclusions(); err != nil {
		return nil, err
	}
	return catalog, nil
}

// indexMiddlewareExclusions 将声明转换为 Gin 请求可查询的索引，拒绝无法区分的排除规则。
func (c *Catalog) indexMiddlewareExclusions() error {
	declared := c.excludedMiddleware
	if len(declared) == 0 {
		return nil
	}
	c.excludedMiddleware = make(map[endpointKey][]string)
	seen := make(map[endpointKey][]string)
	for _, route := range c.routes {
		excluded := declared[endpointKey{route.Method, route.Path}]
		// Gin 注册时清理路径，开始匹配前将模板中的转义冒号还原。
		matchedPath := strings.ReplaceAll(path.Clean(route.Path), `\:`, ":")
		for _, method := range route.HTTPMethods() {
			key := endpointKey{method, matchedPath}
			if previous, exists := seen[key]; exists && !slices.Equal(previous, excluded) {
				return &RouteTreeError{Path: method + ":" + matchedPath, Message: "Gin route template has conflicting middleware exclusions"}
			}
			seen[key] = excluded
			if len(excluded) > 0 {
				c.excludedMiddleware[key] = excluded
			}
		}
	}
	return nil
}

// compileRouteGroup 递归编译路由组，将继承的路径、安全策略和处理器汇入路由目录。
func compileRouteGroup(catalog *Catalog, group RouteGroupDef, basePath, inheritedGroupCode string, inheritedSecurity SecurityPolicy, inherited middlewareBindings, groupScope string, methodsByPath map[string][]string) error {
	fullPrefix := joinFullPath(basePath, group.Prefix)
	groupCode := inheritedGroupCode
	if group.GroupCode != "" {
		groupCode = group.GroupCode
	}
	security := inheritedSecurity
	securityChanged := false
	if group.Security != SecurityInherit {
		if !isValidSecurityPolicy(group.Security) {
			return &RouteTreeError{Path: fullPrefix, Message: fmt.Sprintf("invalid security policy: %d", group.Security)}
		}
		securityChanged = group.Security != inheritedSecurity
		// 父组的鉴权中间件会传给子组，已受保护的子树不能切换为另一套凭证策略。
		if securityChanged && inheritedSecurity != SecurityInherit && inheritedSecurity != SecurityPublic {
			return &RouteTreeError{Path: fullPrefix, Message: fmt.Sprintf("nested security policy transition from %s to %s is not supported", inheritedSecurity, group.Security)}
		}
		security = group.Security
	}

	// 同名规则可在排除后重新挂载，继承时须单独保留对引擎原挂载的排除声明。
	groupMiddleware := middlewareBindings{
		mounts:   group.bindings.resolve(inherited.mounts, group.Middleware, groupScope),
		excluded: slices.Concat(inherited.excluded, group.bindings.excluded),
	}
	if securityChanged {
		for _, h := range securityMiddleware(group.Security) {
			groupMiddleware.mounts = append(groupMiddleware.mounts, mountedMiddleware{handler: h})
		}
	}

	for _, route := range group.Routes {
		if strings.TrimSpace(route.Path) == "" {
			return &RouteTreeError{Path: fullPrefix, Message: "route path is empty"}
		}
		fullPath := joinFullPath(fullPrefix, route.Path)
		meta := RouteMeta{
			Method: route.Method, Path: fullPath, Title: route.Title, Desc: route.Desc,
			TitleI18n: cloneLocalizedText(route.TitleI18n), DescI18n: cloneLocalizedText(route.DescI18n),
			Auth: security.AuthMode(), Security: security, GroupCode: groupCode,
		}
		if route.Method != global.APIMethodAny && !slices.Contains(explicitHTTPMethods[:], route.Method) {
			return &RouteTreeError{Path: fullPath, Message: fmt.Sprintf("invalid HTTP method: %s", route.Method)}
		}
		if len(route.Handlers) == 0 {
			return &RouteTreeError{Path: fullPath, Message: "no handlers registered"}
		}
		if security == SecurityInherit {
			return &RouteTreeError{Path: fullPath, Message: "security policy is not resolved"}
		}
		// 同一路径可以声明多个不同的显式方法，ANY 与该路径上的每条声明都冲突。
		for _, previous := range methodsByPath[fullPath] {
			if previous != route.Method && previous != global.APIMethodAny && route.Method != global.APIMethodAny {
				continue
			}
			method := route.Method
			if method == global.APIMethodAny {
				method = previous
			}
			return &RouteTreeError{Path: method + ":" + fullPath, Message: "duplicate route definition"}
		}
		methodsByPath[fullPath] = append(methodsByPath[fullPath], route.Method)
		// Any 的各 HTTP 方法共享同一次声明的挂载标识。
		routeScope := "route:" + route.Method + ":" + fullPath
		last := len(route.Handlers) - 1
		routeMounts := route.bindings.resolve(groupMiddleware.mounts, nil, routeScope)
		chain := make([]gin.HandlerFunc, 0, len(routeMounts)+len(route.Handlers))
		for _, mount := range routeMounts {
			chain = append(chain, mount.handler)
		}
		for i, h := range route.Handlers[:last] {
			chain = append(chain, middleware.AtMount(fmt.Sprintf("%s/inline/%d", routeScope, i), h))
		}
		chain = append(chain, route.Handlers[last])

		compiled := CompiledRoute{RouteMeta: meta, Handlers: chain}
		catalog.routes = append(catalog.routes, compiled)
		catalog.meta[utils.MD5(meta.Method+"_"+fullPath)] = &meta
		if route.uploadBodyLimit {
			matchedPath := strings.ReplaceAll(path.Clean(fullPath), `\:`, ":")
			for _, method := range compiled.HTTPMethods() {
				catalog.uploadBodyRoutes[endpointKey{method, matchedPath}] = struct{}{}
			}
		}
		excluded := slices.Concat(groupMiddleware.excluded, route.bindings.excluded)
		excluded = slices.DeleteFunc(excluded, func(name string) bool { return name == "" })
		if len(excluded) > 0 {
			slices.Sort(excluded)
			catalog.excludedMiddleware[endpointKey{route.Method, fullPath}] = slices.Compact(excluded)
		}
	}

	for i, child := range group.Children {
		childScope := fmt.Sprintf("%s/%d:%s", groupScope, i, child.Prefix)
		if err := compileRouteGroup(catalog, child, fullPrefix, groupCode, security, groupMiddleware, childScope, methodsByPath); err != nil {
			return err
		}
	}
	return nil
}

// isValidSecurityPolicy 判断安全策略是否在已声明的取值范围内。
func isValidSecurityPolicy(policy SecurityPolicy) bool {
	return policy >= SecurityPublic && policy <= SecurityAccessTokenPermission
}

// securityMiddleware 按路由安全策略组装相应的中间件链。
func securityMiddleware(policy SecurityPolicy) []gin.HandlerFunc {
	switch policy {
	case SecurityAccessToken:
		return []gin.HandlerFunc{middleware.OptionalDatabaseReadyGuard(), middleware.AdminLoginHandler()}
	case SecurityAccessTokenPermission:
		return []gin.HandlerFunc{middleware.OptionalDatabaseReadyGuard(), middleware.AdminLoginHandler(), middleware.AdminPermissionHandler()}
	default:
		return nil
	}
}

// RegisterCatalog 将端点及其已解析的中间件链注册到已有 Gin 引擎。
func RegisterCatalog(engine *gin.Engine, catalog *Catalog) {
	for _, route := range catalog.routes {
		handlers := make([]gin.HandlerFunc, 0, len(route.Handlers)+1)
		operationName, method := route.Title, route.Method
		handlers = append(handlers, func(c *gin.Context) {
			c.Set(global.ContextKeyOperationName, operationName)
			c.Set(global.ContextKeyAPIMethod, method)
		})
		handlers = append(handlers, route.Handlers...)
		if route.Method == global.APIMethodAny {
			engine.Any(route.Path, handlers...)
		} else {
			engine.Handle(route.Method, route.Path, handlers...)
		}
	}
}

// RegisterRoutes 保留旧调用入口，内部统一走 Catalog。
func RegisterRoutes(engine *gin.Engine, root RouteGroupDef) {
	catalog, err := CompileRouteTree(root)
	if err != nil {
		panic(err)
	}
	RegisterCatalog(engine, catalog)
}

// ValidateRouteTree 编译并校验路由树，返回发现的声明错误。
func ValidateRouteTree(root RouteGroupDef) error {
	_, err := CompileRouteTree(root)
	return err
}

// CollectRouteMeta 收集已编译路由的元数据，路由树无效时返回空映射。
func CollectRouteMeta(root RouteGroupDef) RouteMetaMap {
	catalog, err := CompileRouteTree(root)
	if err != nil {
		return RouteMetaMap{}
	}
	return catalog.MetaMap()
}

// joinFullPath 将路由组前缀和相对路径拼成完整请求路径。
func joinFullPath(parts ...string) string {
	segments := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.Trim(part, "/")
		if trimmed != "" {
			segments = append(segments, trimmed)
		}
	}
	if len(segments) == 0 {
		return "/"
	}
	return "/" + strings.Join(segments, "/")
}
