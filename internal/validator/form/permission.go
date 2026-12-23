package form

import "strconv"

// PermissionSort 保留原接口的 int32 上限，最小值为数据库支持的 0。
type PermissionSort int32

// UnmarshalParam 拒绝空表单值，避免 Gin 将未填内容按显式 0 处理。
func (s *PermissionSort) UnmarshalParam(raw string) error {
	value, err := strconv.ParseInt(raw, 10, 32)
	if err != nil {
		return err
	}
	*s = PermissionSort(value)
	return nil
}

// apiBasePayload 接口权限记录的可编辑名称、说明和排序。
type apiBasePayload struct {
	Name        string          `form:"name" json:"name" binding:"required,max=60"`                 // 权限名称
	Description string          `form:"description" json:"description" binding:"omitempty,max=255"` // 描述
	Sort        *PermissionSort `form:"sort" json:"sort" binding:"required,gte=0"`                  // 必填，允许 0，权重越大越靠前
}

// CreatePermission 新建接口权限元数据时提交的路由信息。
type CreatePermission struct {
	apiBasePayload        // 接口权限名称、说明和展示顺序
	IsAuth         *int8  `form:"is_auth" json:"is_auth" binding:"required,api_auth_mode"`                                                  // 接口鉴权投影，0=无需访问令牌（端点仍可校验刷新 Cookie 或 WebSocket 票据），1=仅验证访问令牌，2=验证访问令牌和 API 权限
	Method         string `form:"method" json:"method" binding:"omitempty,oneof=GET POST PUT DELETE OPTIONS HEAD PATCH ANY" label:"接口请求方法"` // 接口声明的方法，可选 GET、POST、PUT、DELETE、OPTIONS、HEAD、PATCH 和 ANY。ANY 表示同一路径支持全部方法。
	Route          string `form:"route" json:"route" binding:"omitempty,max=160"`                                                           // 接口路由
	Func           string `form:"func" json:"func" binding:"omitempty,max=80"`                                                              // 接口方法
	FuncPath       string `form:"func_path" json:"func_path" binding:"omitempty,max=255"`                                                   // 接口方法
}

// NewCreateApiForm 创建新增 API 权限记录的请求表单。
func NewCreateApiForm() *CreatePermission {
	return &CreatePermission{}
}

// UpdatePermission 按 ID 更新接口展示元数据的请求。
type UpdatePermission struct {
	Id             uint  `form:"id" json:"id" binding:"required"`                          // 待更新的接口权限记录 ID
	IsAuth         *int8 `form:"is_auth" json:"is_auth" binding:"omitempty,api_auth_mode"` // 接口鉴权投影，0=无需访问令牌（端点仍可校验刷新 Cookie 或 WebSocket 票据），1=仅验证访问令牌，2=验证访问令牌和 API 权限。更新时仅兼容传入与路由声明一致的值
	apiBasePayload       // 接口权限名称、说明和展示顺序
}

// NewUpdateApiForm 创建更新 API 权限记录的请求表单。
func NewUpdateApiForm() *UpdatePermission {
	return &UpdatePermission{}
}

// GetIDPointer 返回更新表单中 API 权限记录 ID 的地址。
func (f *UpdatePermission) GetIDPointer() *uint {
	return &f.Id
}

// ListPermission 按路径、方法及鉴权状态等条件筛选接口权限记录。
type ListPermission struct {
	Paginate           // 查询页码和每页条数
	ListSort           // 列表排序字段与方向
	Name        string `form:"name" json:"name" binding:"omitempty,max=60"`                                                              // 权限名称
	Method      string `form:"method" json:"method" binding:"omitempty,oneof=GET POST PUT DELETE OPTIONS HEAD PATCH ANY" label:"接口请求方法"` // 接口声明的方法，可选 GET、POST、PUT、DELETE、OPTIONS、HEAD、PATCH 和 ANY。ANY 表示同一路径支持全部方法。
	Route       string `form:"route" json:"route" binding:"omitempty"`                                                                   // 接口路由
	Keyword     string `form:"keyword" json:"keyword" binding:"omitempty"`                                                               // 关键字
	IsAuth      *int8  `form:"is_auth" json:"is_auth" binding:"omitempty,api_auth_mode"`                                                 // 接口鉴权投影，0=无需访问令牌（端点仍可校验刷新 Cookie 或 WebSocket 票据），1=仅验证访问令牌，2=验证访问令牌和 API 权限
	IsEffective *int8  `form:"is_effective" json:"is_effective" binding:"omitempty,oneof=0 1"`                                           // 接口有效性，0=无效，1=有效
}

// NewListApiQuery 创建 API 列表查询表单。
func NewListApiQuery() *ListPermission {
	return &ListPermission{}
}

// PermissionOptions 接口权限选择器查询：按名称/路由模糊搜索，供菜单编辑时下拉选择器使用。
type PermissionOptions struct {
	Page    int    `form:"page" json:"page" binding:"omitempty,min=1"`               // 页码，从 1 开始，每页最多 200 条
	Keyword string `form:"keyword" json:"keyword" binding:"omitempty,max=64"`        // 搜索接口权限候选项的关键词
	IsAuth  *int8  `form:"is_auth" json:"is_auth" binding:"omitempty,api_auth_mode"` // 接口鉴权投影，0=无需访问令牌（端点仍可校验刷新 Cookie 或 WebSocket 票据），1=仅验证访问令牌，2=验证访问令牌和 API 权限
}

// NewPermissionOptionsQuery 创建 API 权限选择器的筛选参数。
func NewPermissionOptionsQuery() *PermissionOptions {
	return &PermissionOptions{}
}
