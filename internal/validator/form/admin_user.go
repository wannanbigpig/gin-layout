package form

// adminUserEditableFields 管理员账号可编辑的登录名、昵称和密码。
type adminUserEditableFields struct {
	Username                *string `form:"username" json:"username" label:"用户名" binding:"omitempty,min=3,max=20,regexp=^[a-zA-Z0-9_]+$"` // 管理员登录账号
	Nickname                *string `form:"nickname" json:"nickname" label:"昵称" binding:"omitempty"`                                      // 管理员昵称
	Password                *string `form:"password" json:"password" label:"密码" binding:"omitempty,min=6,max=32"`                         // 管理员登录密码
	adminUserOptionalFields         // 可选的联系方式、部门及身份设置
}

// adminUserOptionalFields 管理员写入时的可选属性，指针字段用来区分省略和显式清空或关闭。
type adminUserOptionalFields struct {
	PhoneNumber  *string `form:"phone_number" json:"phone_number" label:"手机号" binding:"omitempty,phone_number"`      // 手机号，不含国家区号
	CountryCode  *string `form:"country_code" json:"country_code" label:"国家代码" binding:"omitempty,oneof=86 +86"`     // 中国大陆手机区号，接受 86 或 +86
	Email        *string `form:"email" json:"email" label:"邮箱" binding:"omitempty,email"`                            // 管理员联系邮箱
	Status       *uint8  `form:"status" json:"status" label:"状态" binding:"omitempty,oneof=0 1"`                      // 状态，0=禁用，1=启用
	IsSuperAdmin *uint8  `form:"is_super_admin" json:"is_super_admin" label:"是否超级管理员" binding:"omitempty,oneof=0 1"` // 管理员身份，0=普通管理员，1=超级管理员
	Avatar       *string `form:"avatar" json:"avatar" label:"头像" binding:"omitempty"`                                // 管理员头像地址
	DeptIds      *[]uint `form:"dept_ids" json:"dept_ids" label:"部门ID" binding:"omitempty,dive,gt=0"`                // 管理员所属部门 ID 列表
}

// CreateAdminUser 新建管理员时提交的账号资料和初始凭据。
type CreateAdminUser struct {
	Username                *string `form:"username" json:"username" label:"用户名" binding:"required,min=3,max=20,regexp=^[a-zA-Z0-9_]+$"` // 管理员登录账号
	Nickname                *string `form:"nickname" json:"nickname" label:"昵称" binding:"required"`                                      // 管理员昵称
	Password                *string `form:"password" json:"password" label:"密码" binding:"required,min=6,max=32"`                         // 管理员登录密码
	adminUserOptionalFields         // 可选的联系方式、部门及身份设置
}

// NewCreateAdminUser 创建管理员新增表单。
func NewCreateAdminUser() *CreateAdminUser {
	return &CreateAdminUser{}
}

// UpdateAdminUser 按管理员 ID 更新账号资料及可选属性的请求。
type UpdateAdminUser struct {
	Id                      uint `form:"id" json:"id" label:"用户ID" binding:"required"` // 管理员 ID
	adminUserEditableFields      // 允许更新的管理员账号和资料
}

// NewUpdateAdminUser 创建管理员资料更新表单。
func NewUpdateAdminUser() *UpdateAdminUser {
	return &UpdateAdminUser{}
}

// AdminUserList 按账号、状态或部门等条件分页筛选管理员。
type AdminUserList struct {
	Paginate           // 查询页码和每页条数
	ListSort           // 列表排序字段与方向
	Email       string `form:"email" json:"email" binding:"omitempty,email"`                      // 管理员联系邮箱
	UserName    string `form:"username" json:"username" binding:"omitempty"`                      // 管理员登录账号
	Status      *uint8 `form:"status" json:"status"  binding:"omitempty,oneof=0 1"`               // 状态，0=禁用，1=启用
	PhoneNumber string `form:"phone_number" json:"phone_number" binding:"omitempty,phone_number"` // 按包含区号的完整手机号模糊查询
	NickName    string `form:"nickname" json:"nickname" binding:"omitempty"`                      // 管理员昵称
	ID          uint   `form:"id" json:"id" binding:"omitempty"`                                  // 按管理员 ID 筛选
	DeptId      uint   `form:"dept_id" json:"dept_id" binding:"omitempty"`                        // 所属部门 ID
}

// NewAdminUserListQuery 创建管理员列表的筛选参数。
func NewAdminUserListQuery() *AdminUserList {
	return &AdminUserList{}
}

// AdminUserOptions 管理员选择器查询：按账号/昵称模糊搜索，供下拉远程搜索使用。
type AdminUserOptions struct {
	Keyword string `form:"keyword" json:"keyword" binding:"omitempty,max=64"` // 搜索管理员候选项的关键词
}

// NewAdminUserOptionsQuery 创建管理员选择器的查询参数。
func NewAdminUserOptionsQuery() *AdminUserOptions {
	return &AdminUserOptions{}
}

// UpdateProfile 当前登录管理员修改个人资料或密码的请求。
type UpdateProfile struct {
	Nickname        *string `form:"nickname" json:"nickname" label:"昵称" binding:"omitempty"`                                                       // 管理员昵称
	CurrentPassword *string `form:"current_password" json:"current_password" label:"当前密码" binding:"required_with=Password,omitempty,min=6,max=32"` // 校验当前身份使用的现有登录密码
	Password        *string `form:"password" json:"password" label:"密码" binding:"omitempty,min=6,max=32"`                                          // 要设置的新登录密码
	PhoneNumber     *string `form:"phone_number" json:"phone_number" label:"手机号" binding:"omitempty,phone_number"`                                 // 个人资料表单中的手机号，实际换绑通过独立接口完成
	CountryCode     *string `form:"country_code" json:"country_code" label:"国家代码" binding:"omitempty,oneof=86 +86"`                                // 中国大陆手机区号，接受 86 或 +86
	Email           *string `form:"email" json:"email" label:"邮箱" binding:"omitempty,email|len=0"`                                                 // 管理员联系邮箱
	Avatar          *string `form:"avatar" json:"avatar" label:"头像" binding:"omitempty"`                                                           // 管理员头像地址
	SMSChallengeID  string  `form:"sms_challenge_id" json:"sms_challenge_id" label:"短信验证标识" binding:"omitempty,uuid"`                              // 短信挑战标识，用于关联申请与验证
	SMSCode         string  `form:"sms_code" json:"sms_code" label:"短信验证码" binding:"omitempty,len=6,numeric"`                                      // 验证本次账号安全操作的短信验证码
}

// NewUpdateProfile 创建当前管理员的个人资料更新表单。
func NewUpdateProfile() *UpdateProfile {
	return &UpdateProfile{}
}

// ProfileCodeRequest 只用于需要短信验证的密码修改或独立手机号换绑。
type ProfileCodeRequest struct {
	Purpose         uint8  `form:"purpose" json:"purpose" binding:"required,oneof=1 2"`                       // 验证用途，1=换绑登录手机，2=修改密码
	CountryCode     string `form:"country_code" json:"country_code" binding:"omitempty,oneof=86 +86"`         // 中国大陆手机区号，接受 86 或 +86
	PhoneNumber     string `form:"phone_number" json:"phone_number" binding:"omitempty,phone_number"`         // 手机号，不含国家区号
	CurrentPassword string `form:"current_password" json:"current_password" binding:"omitempty,min=6,max=32"` // 校验当前身份使用的现有登录密码
}

// NewProfileCodeRequest 创建个人账号安全操作的短信验证码申请表单。
func NewProfileCodeRequest() *ProfileCodeRequest { return &ProfileCodeRequest{} }

// ChangeProfilePhone 是独立的当前用户手机号换绑请求。
type ChangeProfilePhone struct {
	CountryCode     string `form:"country_code" json:"country_code" binding:"required,oneof=86 +86"`         // 中国大陆手机区号，接受 86 或 +86
	PhoneNumber     string `form:"phone_number" json:"phone_number" binding:"required,phone_number"`         // 要绑定的新手机号
	CurrentPassword string `form:"current_password" json:"current_password" binding:"required,min=6,max=32"` // 校验当前身份使用的现有登录密码
	SMSChallengeID  string `form:"sms_challenge_id" json:"sms_challenge_id" binding:"omitempty,uuid"`        // 短信挑战标识，用于关联申请与验证
	SMSCode         string `form:"sms_code" json:"sms_code" binding:"omitempty,len=6,numeric"`               // 短信下发的六位验证码
}

// NewChangeProfilePhone 创建校验当前密码并更换登录手机号的表单。
func NewChangeProfilePhone() *ChangeProfilePhone { return &ChangeProfilePhone{} }

// BindRole 用目标角色 ID 列表替换管理员的直接角色绑定。
type BindRole struct {
	UserId  uint   `form:"user_id" json:"user_id" label:"用户ID" binding:"required"`             // 调整直接角色绑定的目标管理员 ID
	RoleIds []uint `form:"role_ids" json:"role_ids" label:"角色ID" binding:"required,dive,gt=0"` // 必须提供直接绑定的角色 ID 列表。普通管理员可传 [] 清空，根管理员的角色受保护
}

// NewBindRole 绑定角色
func NewBindRole() *BindRole {
	return &BindRole{}
}
