package resources

import (
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// AdminLoginLogBaseResources 表示登录日志的公共响应字段。
type AdminLoginLogBaseResources struct {
	ID              uint              `json:"id"`                // 登录日志 ID
	UID             uint              `json:"uid"`               // 用户 ID（登录失败时为 0）
	Username        string            `json:"username"`          // 登录账号
	IP              string            `json:"ip"`                // 登录 IP(支持 IPv6)
	OS              string            `json:"os"`                // 操作系统
	Browser         string            `json:"browser"`           // 浏览器
	ExecutionTime   int               `json:"execution_time"`    // 登录耗时（毫秒）
	LoginStatus     uint8             `json:"login_status"`      // 登录结果，0=失败，1=成功
	LoginStatusName string            `json:"login_status_name"` // 登录状态名称
	LoginFailReason string            `json:"login_fail_reason"` // 登录失败原因
	Type            uint8             `json:"type"`              // 日志类型，1=账号登录，2=刷新令牌，3=短信验证码登录
	TypeName        string            `json:"type_name"`         // 操作类型名称
	IsRevoked       uint8             `json:"is_revoked"`        // 会话撤销标记，0=未撤销，1=已撤销
	IsRevokedName   string            `json:"is_revoked_name"`   // 是否被撤销名称
	RevokedCode     uint8             `json:"revoked_code"`      // 会话撤销原因，0=未记录，1=主动退出，2=系统强制下线，3=令牌刷新，4=禁用用户或设备，5=其他，6=本人变更登录凭据，7=管理员修改密码
	RevokedCodeName string            `json:"revoked_code_name"` // 撤销原因码名称
	RevokedReason   string            `json:"revoked_reason"`    // 撤销原因
	RevokedAt       *utils.FormatDate `json:"revoked_at"`        // 撤销时间
	CreatedAt       utils.FormatDate  `json:"created_at"`        // 创建时间
}

// AdminLoginLogListResources 表示登录日志列表项。
type AdminLoginLogListResources struct {
	AdminLoginLogBaseResources // 登录账号、认证结果和请求来源
}

// AdminLoginLogResources 表示登录日志详情响应。
type AdminLoginLogResources struct {
	AdminLoginLogBaseResources                   // 登录账号、认证结果和请求来源
	JwtID                      string            `json:"jwt_id"`             // JWT 唯一标识 (jti claim)
	UserAgent                  string            `json:"user_agent"`         // 用户代理（浏览器/设备信息）
	TokenHash                  string            `json:"token_hash"`         // Token 的 SHA256 哈希值
	RefreshTokenHash           string            `json:"refresh_token_hash"` // Refresh Token 的哈希值
	TokenExpires               *utils.FormatDate `json:"token_expires"`      // Token 过期时间
	RefreshExpires             *utils.FormatDate `json:"refresh_expires"`    // Refresh Token 过期时间
	UpdatedAt                  utils.FormatDate  `json:"updated_at"`         // 更新时间
}

// AdminLoginLogTransformer 负责登录日志资源转换。
type AdminLoginLogTransformer struct {
	BaseResources[*model.AdminLoginLogs, *AdminLoginLogResources] // 提供单条记录转换和分页集合转换
}

// NewAdminLoginLogTransformer 创建登录日志资源转换器。
func NewAdminLoginLogTransformer() AdminLoginLogTransformer {
	return AdminLoginLogTransformer{
		BaseResources: BaseResources[*model.AdminLoginLogs, *AdminLoginLogResources]{
			NewResource: func() *AdminLoginLogResources {
				return &AdminLoginLogResources{}
			},
		},
	}
}

// buildAdminLoginLogBaseResources 提取登录日志公共字段。
func buildAdminLoginLogBaseResources(data *model.AdminLoginLogs) AdminLoginLogBaseResources {
	return AdminLoginLogBaseResources{
		ID:              data.ID,
		UID:             data.UID,
		Username:        data.Username,
		IP:              data.IP,
		OS:              data.OS,
		Browser:         data.Browser,
		ExecutionTime:   data.ExecutionTime,
		LoginStatus:     data.LoginStatus,
		LoginStatusName: data.LoginStatusMap(),
		LoginFailReason: data.LoginFailReason,
		Type:            data.Type,
		TypeName:        data.TypeMap(),
		IsRevoked:       data.IsRevoked,
		IsRevokedName:   data.IsRevokedMap(),
		RevokedCode:     data.RevokedCode,
		RevokedCodeName: data.RevokedCodeMap(),
		RevokedReason:   data.RevokedReason,
		RevokedAt:       data.RevokedAt,
		CreatedAt:       data.CreatedAt,
	}
}

// ToStruct 将登录日志模型转换为详情响应。
func (r AdminLoginLogTransformer) ToStruct(data *model.AdminLoginLogs) *AdminLoginLogResources {
	base := buildAdminLoginLogBaseResources(data)
	return &AdminLoginLogResources{
		AdminLoginLogBaseResources: base,
		JwtID:                      data.JwtID,
		UserAgent:                  data.UserAgent,
		TokenHash:                  data.TokenHash,
		RefreshTokenHash:           data.RefreshTokenHash,
		TokenExpires:               data.TokenExpires,
		RefreshExpires:             data.RefreshExpires,
		UpdatedAt:                  data.UpdatedAt,
	}
}

// ToCollection 将登录日志模型集合转换为分页响应。
func (r AdminLoginLogTransformer) ToCollection(page, perPage int, total int64, data []*model.AdminLoginLogs) *Collection {
	response := make([]any, 0, len(data))
	for _, v := range data {
		base := buildAdminLoginLogBaseResources(v)
		response = append(response, &AdminLoginLogListResources{
			AdminLoginLogBaseResources: base,
		})
	}
	return NewCollection().SetPaginate(page, perPage, total).ToCollection(response)
}
