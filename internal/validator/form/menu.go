package form

// menuPayload 菜单、目录和按钮节点共用的显示、路由与授权配置。
type menuPayload struct {
	Icon            string            `form:"icon" json:"icon" label:"图标" binding:"omitempty,max=255"`                                        // 菜单图标标识
	TitleI18n       map[string]string `form:"title_i18n" json:"title_i18n" label:"多语言标题" binding:"required"`                                  // 按语言标签保存菜单标题，写入时用整组译文替换已有标题
	Code            string            `form:"code" json:"code" label:"前端按钮权限标识" binding:"required_if=Type 3,max=120"`                         // 前端按钮权限标识，按钮节点必填
	Path            string            `form:"path" json:"path" label:"路由地址" binding:"omitempty,max=255"`                                      // 菜单对应的前端路由路径
	Name            string            `form:"name" json:"name" label:"前端路由名称" binding:"required_if_exist=Type 2,max=255"`                     // 菜单对应的前端路由名称
	AnimateEnter    string            `form:"animate_enter" json:"animate_enter" label:"进入动画，动画类参考URL_ADDRESS" binding:"omitempty,max=60"`    // 路由进入动画名称
	AnimateLeave    string            `form:"animate_leave" json:"animate_leave" label:"离开动画，动画类参考URL_ADDRESS" binding:"omitempty,max=60"`    // 路由离开动画名称
	AnimateDuration float32           `form:"animate_duration" json:"animate_duration" label:"动画持续时间" binding:"omitempty,gte=0,lte=99999999"` // 路由切换动画时长
	IsShow          uint8             `form:"is_show" json:"is_show" label:"是否显示" binding:"omitempty,oneof=0 1"`                              // 菜单显示，0=隐藏，1=显示
	IsAuth          uint8             `form:"is_auth" json:"is_auth" label:"是否需要授权" binding:"omitempty,oneof=0 1"`                            // 菜单授权，0=登录可见，1=需角色授权
	IsNewWindow     uint8             `form:"is_new_window" json:"is_new_window" label:"新窗口打开" binding:"omitempty,oneof=0 1"`                 // 打开方式，0=当前窗口，1=新窗口
	Sort            uint              `form:"sort" json:"sort" label:"排序" binding:"omitempty,max=2147483647"`                                 // 同级菜单的展示顺序，数值越大越靠前
	Type            uint8             `form:"type" json:"type" label:"菜单类型" binding:"required,oneof=1 2 3"`                                   // 节点类型，1=目录，2=菜单，3=按钮
	Pid             uint              `form:"pid" json:"pid" label:"上级菜单" binding:"omitempty"`                                                // 上级菜单 ID，0 表示顶级菜单
	Description     string            `form:"description" json:"description" label:"描述" binding:"omitempty,max=255"`                          // 菜单描述
	ApiList         []uint            `form:"api_list" json:"api_list" label:"接口列表" binding:"omitempty,dive,gt=0"`                            // 按菜单节点绑定的接口 ID 列表
	ComponentKey    string            `form:"component_key" json:"component_key" label:"前端组件标识" binding:"omitempty,max=255"`                  // 前端视图组件标识
	Status          uint8             `form:"status" json:"status" label:"状态" binding:"omitempty,oneof=0 1"`                                  // 状态，0=禁用，1=启用
	Redirect        string            `form:"redirect" json:"redirect" label:"重定向地址" binding:"omitempty,max=255"`                             // 菜单路由的重定向目标
	IsExternalLinks uint8             `form:"is_external_links" json:"is_external_links" label:"是否外链" binding:"omitempty,oneof=0 1"`          // 链接类型，0=站内路由，1=外链
}

// CreateMenu 创建菜单树节点的请求。
type CreateMenu struct {
	menuPayload // 要保存的菜单路由、显示和授权属性
}

// NewCreateMenuForm 创建新增菜单的请求表单。
func NewCreateMenuForm() *CreateMenu {
	return &CreateMenu{}
}

// UpdateMenu 按 ID 更新菜单树节点的请求。
type UpdateMenu struct {
	Id          uint `form:"id" json:"id" binding:"required"` // 菜单 ID
	menuPayload      // 要保存的菜单路由、显示和授权属性
}

// NewUpdateMenuForm 创建更新菜单的请求表单。
func NewUpdateMenuForm() *UpdateMenu {
	return &UpdateMenu{}
}

// GetIDPointer 返回更新表单中菜单 ID 的地址。
func (f *UpdateMenu) GetIDPointer() *uint {
	return &f.Id
}

// ListMenu 按关键词、授权标记和启用状态筛选菜单节点。
type ListMenu struct {
	Paginate        // 查询页码和每页条数
	Keyword  string `form:"keyword" json:"keyword" binding:"omitempty"`           // 关键字
	IsAuth   *int8  `form:"is_auth" json:"is_auth" binding:"omitempty,oneof=0 1"` // 菜单授权，0=登录可见，1=需角色授权
	Status   *int8  `form:"status" json:"status" binding:"omitempty,oneof=0 1"`   // 状态，0=禁用，1=启用
}

// NewMenuListQuery 创建菜单列表查询表单。
func NewMenuListQuery() *ListMenu {
	return &ListMenu{}
}
