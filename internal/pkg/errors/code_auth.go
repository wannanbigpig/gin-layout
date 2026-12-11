package errors

// 本组中英文响应文案分别在 zh-cn_auth.go 和 en-us_auth.go 中按常量名维护。

// 鉴权与登录相关错误码（20001-20011, 20031-20038, 20046-20054）。
const (
	UserPasswordWrong       = 20001 // 登录账号或密码未通过校验。
	UserExists              = 20002 // 登录用户名已被其他账号占用。
	PhoneNumberExists       = 20003 // 登录手机号已绑定到其他账号。
	EmailExists             = 20004 // 邮箱已被其他账号占用。
	UsernameRequired        = 20005 // 创建管理员账号时缺少登录用户名。
	NicknameRequired        = 20006 // 创建管理员账号时缺少昵称。
	PasswordProcessFailed   = 20007 // 生成待保存的密码哈希失败。
	SuperAdminCannotModify  = 20008 // 尝试通过管理接口修改默认超级管理员的密码或超级管理员身份。
	SuperAdminCannotDisable = 20009 // 尝试禁用默认超级管理员账号。
	SuperAdminCannotDelete  = 20010 // 尝试删除默认超级管理员账号。
	SamePassword            = 20011 // 提交的新密码与账号当前密码相同。

	CasbinInitFailed       = 20031 // Casbin 权限校验组件初始化失败。
	TokenGenerateFailed    = 20032 // 签发登录令牌失败。
	LoginFailed            = 20033 // 登录流程遇到服务端错误，无法建立会话。
	CreateUserFailed       = 20034 // 管理员账号创建操作失败。
	UpdateUserFailed       = 20035 // 管理员账号更新操作失败。
	DeleteUserFailed       = 20036 // 管理员账号删除或相关权限、会话清理失败。
	QueryUserDeptFailed    = 20037 // 读取管理员与部门的关联关系失败。
	SuperAdminMustKeepRole = 20038 // 修改直接绑定或删除角色会改变默认管理员的角色绑定。

	LoginAccountLocked      = 20046 // 登录失败次数达到限制，账号处于临时锁定期。
	PasswordRequired        = 20047 // 创建管理员账号时缺少密码。
	RefreshTokenInvalid     = 20048 // 刷新会话使用的令牌无效或已失效。
	CurrentPasswordRequired = 20049 // 修改个人密码时缺少当前密码。
	CurrentPasswordWrong    = 20050 // 个人安全操作中提交的当前密码校验失败。
	SMSCredentialInvalid    = 20051 // 短信登录时，手机号或验证码未通过校验。
	SMSLoginDisabled        = 20052 // 当前配置未启用短信验证码登录。
	SMSProviderFailed       = 20053 // 调用短信供应商发送短信失败。
	UserHasOpenWorkOrders   = 20054 // 账号仍负责未办结工单的申请或当前办理节点，删除前须移交或转派。
)

// 鉴权相关文案 key。
const (
	// MsgKeyAuthSessionExpired 解析“会话已失效”的多语言文案。
	MsgKeyAuthSessionExpired = "auth.session.expired"
	// MsgKeyAuthPermissionInitFailed 解析“权限组件初始化失败”的多语言文案。
	MsgKeyAuthPermissionInitFailed = "auth.permission.init_failed"
	// MsgKeyAuthPermissionCheckFailed 解析“权限检查出错”的多语言文案。
	MsgKeyAuthPermissionCheckFailed = "auth.permission.check_failed"
	// MsgKeyAuthAPIOperationDenied 解析“无权访问当前端点”的多语言文案。
	MsgKeyAuthAPIOperationDenied = "auth.api.operation_denied"
	// MsgKeyAuthAccountLocked 解析“账号被临时锁定”的多语言文案。
	MsgKeyAuthAccountLocked = "auth.account.locked"
	// MsgKeyAuthSuperAdminIdentityReadOnly 解析“默认管理员身份只读”的多语言文案。
	MsgKeyAuthSuperAdminIdentityReadOnly = "auth.super_admin.identity_read_only"
)
