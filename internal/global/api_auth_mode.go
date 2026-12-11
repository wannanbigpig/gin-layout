package global

// APIMethodAny 表示由一个接口元数据和授权项覆盖多个 HTTP 方法的路由声明。
const APIMethodAny = "ANY"

// ApiAuthMode 表示 API 表中对路由安全策略的兼容投影。
type ApiAuthMode uint8

const (
	// ApiAuthModeNone 0=不使用访问令牌，刷新 Cookie 和 WebSocket 票据端点也使用此值。
	ApiAuthModeNone ApiAuthMode = iota
	// ApiAuthModeLogin 1=仅验证访问令牌。
	ApiAuthModeLogin
	// ApiAuthModeAuth 2=验证访问令牌并校验 API 权限。
	ApiAuthModeAuth
)

// RequiresLogin 判断此模式是否要求访问令牌。返回 false 时，路由仍可能要求刷新 Cookie 或 WebSocket 票据。
func (m ApiAuthMode) RequiresLogin() bool {
	return m != ApiAuthModeNone
}

// RequiresAPIPermission 返回该模式是否要求 API 权限校验。
func (m ApiAuthMode) RequiresAPIPermission() bool {
	return m == ApiAuthModeAuth
}

// Label 返回该模式的人类可读名称。
func (m ApiAuthMode) Label() string {
	switch m {
	case ApiAuthModeNone:
		return "不校验访问令牌"
	case ApiAuthModeLogin:
		return "仅校验访问令牌"
	case ApiAuthModeAuth:
		return "校验访问令牌及接口权限"
	default:
		return "-"
	}
}
