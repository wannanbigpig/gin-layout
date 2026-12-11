package global

const (
	// SuperAdminId 系统保留的根管理员主键。
	SuperAdminId uint = 1
	// Issuer 管理端令牌的签发者标识。
	Issuer = "go-layout"
	// PcAdminSubject 管理端访问令牌的 subject。
	PcAdminSubject = "pc-admin-token"
	// PcAdminRefreshSubject 管理端刷新令牌的 subject。
	PcAdminRefreshSubject = "pc-admin-refresh-token"
	// CasbinAdminUserPrefix 构造 Casbin 管理员主体时使用的前缀。
	CasbinAdminUserPrefix = "adminUser"
	// CasbinRolePrefix 构造 Casbin 角色标识时使用的前缀。
	CasbinRolePrefix = "role"
	// CasbinMenuPrefix 构造 Casbin 菜单标识时使用的前缀。
	CasbinMenuPrefix = "menu"
	// CasbinDeptPrefix 构造 Casbin 部门标识时使用的前缀。
	CasbinDeptPrefix = "dept"
	// CasbinSeparator 连接权限主体前缀与标识值的分隔符。
	CasbinSeparator = ":"
	// FileShowHiddenPermission 用于授权文件资源管理中的隐藏目录查询和开关。
	FileShowHiddenPermission = "file:showHidden"
)
