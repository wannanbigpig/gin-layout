package form

// LoginAuth 使用账号、密码及图形验证码登录的请求。
type LoginAuth struct {
	UserName  string `form:"username" json:"username" label:"用户名" binding:"required,min=3,max=20"` //  验证规则：必填，最小长度为3
	PassWord  string `form:"password" json:"password" label:"密码" binding:"required,min=6,max=32"`  //  验证规则：必填，最小长度为6
	Captcha   string `form:"captcha" json:"captcha" label:"验证码" binding:"required"`                // 图形验证码的输入内容
	CaptchaID string `form:"captcha_id" json:"captcha_id" binding:"required"`                      // 图形验证码标识
}

// NewLoginForm 创建登录表单。
func NewLoginForm() *LoginAuth {
	return &LoginAuth{}
}
