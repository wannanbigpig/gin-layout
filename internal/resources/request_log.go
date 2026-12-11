package resources

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/i18n"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// RequestLogBaseResources 表示请求日志的公共响应字段。
type RequestLogBaseResources struct {
	ID                  uint             `json:"id"`                    // 请求日志 ID
	RequestID           string           `json:"request_id"`            // 请求唯一标识
	OperatorID          uint             `json:"operator_id"`           // 操作ID（用户ID）
	IP                  string           `json:"ip"`                    // 客户端IP地址
	RequestKind         uint8            `json:"request_kind"`          // 请求协议，1=HTTP 请求，2=WebSocket 连接
	Method              string           `json:"method"`                // HTTP请求方法（GET/POST等）
	BaseURL             string           `json:"base_url"`              // 请求基础URL
	OperationName       string           `json:"operation_name"`        // 操作名称
	OperationStatus     int              `json:"operation_status"`      // 操作结果，0=成功，非零=业务错误码或未包装响应的 HTTP 错误状态码
	OperationStatusName string           `json:"operation_status_name"` // 操作状态名称
	IsHighRisk          uint8            `json:"is_high_risk"`          // 操作风险，0=普通，1=高危
	OperatorAccount     string           `json:"operator_account"`      // 操作账号
	OperatorName        string           `json:"operator_name"`         // 操作人员
	ResponseStatus      int              `json:"response_status"`       // 响应状态码
	ExecutionTimeUs     int64            `json:"execution_time_us"`     // 执行时间（微秒，统一单位）
	ExecutionTimeScope  uint8            `json:"execution_time_scope"`  // 耗时口径，1=单次请求，2=连接存续时间，3=无适用耗时
	CreatedAt           utils.FormatDate `json:"created_at"`            // 创建时间
}

// RequestLogListResources 表示请求日志列表项。
type RequestLogListResources struct {
	RequestLogBaseResources // 请求标识、执行结果及耗时等公共审计信息
}

// RequestLogSelfListResources 表示个人日志列表项；只追加安全摘要，不暴露原始差异。
type RequestLogSelfListResources struct {
	RequestLogBaseResources                                       // 请求标识、执行结果及耗时等公共审计信息
	OS                      string                                `json:"os"`                       // 客户端操作系统
	Browser                 string                                `json:"browser"`                  // 客户端浏览器
	ChangeSummary           *RequestLogSelfChangeSummaryResources `json:"change_summary,omitempty"` // 按个人日志展示规则筛选的变更摘要，缺省时省略
}

// RequestLogSelfChangeItemResources 表示可安全展示给当前用户的单项变更。
// 不返回内部字段名和原始值，避免管理员审计结构外泄。
type RequestLogSelfChangeItemResources struct {
	Label      string `json:"label"`                 // 面向操作者展示的字段名称
	ChangeType uint8  `json:"change_type"`           // 摘要类型，1=新增，2=修改，3=移除，4=仅提示变更，5=操作结果
	BeforeText string `json:"before_text,omitempty"` // 变更前可向本人展示的文本，隐藏或缺失时省略
	AfterText  string `json:"after_text,omitempty"`  // 变更后可向本人展示的文本，隐藏或缺失时省略
}

// RequestLogSelfChangeSummaryResources 表示个人详情中的安全变更摘要。
type RequestLogSelfChangeSummaryResources struct {
	HasChanges   bool                                `json:"has_changes"`   // 审计记录含变更时为 true，即使全部明细都被省略
	Items        []RequestLogSelfChangeItemResources `json:"items"`         // 经过字段规则筛选后可向当前用户展示的变更
	OmittedCount int                                 `json:"omitted_count"` // 无法安全展示或超出展示数量上限的变更条数
}

// RequestLogSelfDetailResources 表示当前用户查看本人请求日志时可见的详情字段。
// 审计原文只对拥有全局请求日志权限的管理员开放。
type RequestLogSelfDetailResources struct {
	RequestLogBaseResources                                       // 请求标识、执行结果及耗时等公共审计信息
	UserAgent               string                                `json:"user_agent"`     // 用户代理（浏览器/设备信息）
	OS                      string                                `json:"os"`             // 操作系统
	Browser                 string                                `json:"browser"`        // 浏览器
	ChangeSummary           *RequestLogSelfChangeSummaryResources `json:"change_summary"` // 安全裁剪后的自然语言展示数据
}

// RequestLogResources 表示请求日志详情响应。
type RequestLogResources struct {
	RequestLogBaseResources                  // 请求标识、执行结果及耗时等公共审计信息
	JwtID                   string           `json:"jwt_id"`          // 请求授权的jwtId
	UserAgent               string           `json:"user_agent"`      // 用户代理（浏览器/设备信息）
	OS                      string           `json:"os"`              // 操作系统
	Browser                 string           `json:"browser"`         // 浏览器
	RequestHeaders          string           `json:"request_headers"` // 请求头（JSON格式）
	RequestQuery            string           `json:"request_query"`   // 请求参数
	RequestBody             string           `json:"request_body"`    // 请求体
	ChangeDiff              string           `json:"change_diff"`     // 关键变更前后差异（JSON）
	ResponseBody            string           `json:"response_body"`   // 响应体
	ResponseHeader          string           `json:"response_header"` // 响应头
	UpdatedAt               utils.FormatDate `json:"updated_at"`      // 更新时间
}

// RequestLogTransformer 负责请求日志资源转换。
type RequestLogTransformer struct {
	BaseResources[*model.RequestLogs, *RequestLogResources]        // 提供单条记录转换和分页集合转换
	language                                                string // 控制个人摘要标签和枚举文案使用的语言
}

// NewRequestLogTransformer 创建请求日志资源转换器。
// locale 为空时使用默认语言。
func NewRequestLogTransformer(locale string) RequestLogTransformer {
	return RequestLogTransformer{
		BaseResources: BaseResources[*model.RequestLogs, *RequestLogResources]{
			NewResource: func() *RequestLogResources {
				return &RequestLogResources{}
			},
		},
		language: i18n.ToErrorLanguage(locale),
	}
}

// buildRequestLogBaseResources 提取请求日志公共字段。
func buildRequestLogBaseResources(data *model.RequestLogs, language string) RequestLogBaseResources {
	return RequestLogBaseResources{
		ID:                  data.ID,
		RequestID:           data.RequestID,
		OperatorID:          data.OperatorID,
		IP:                  data.IP,
		RequestKind:         data.RequestKind,
		Method:              data.Method,
		BaseURL:             data.BaseURL,
		OperationName:       data.OperationName,
		OperationStatus:     data.OperationStatus,
		OperationStatusName: getOperationStatusName(data.OperationStatus, language),
		IsHighRisk:          data.IsHighRisk,
		OperatorAccount:     data.OperatorAccount,
		OperatorName:        data.OperatorName,
		ResponseStatus:      data.ResponseStatus,
		ExecutionTimeUs:     data.ExecutionTimeUs,
		ExecutionTimeScope:  data.ExecutionTimeScope,
		CreatedAt:           data.CreatedAt,
	}
}

// ToStruct 将请求日志模型转换为详情响应。
func (r RequestLogTransformer) ToStruct(data *model.RequestLogs) *RequestLogResources {
	base := buildRequestLogBaseResources(data, r.language)
	return &RequestLogResources{
		RequestLogBaseResources: base,
		JwtID:                   data.JwtID,
		UserAgent:               data.UserAgent,
		OS:                      data.OS,
		Browser:                 data.Browser,
		RequestHeaders:          data.RequestHeaders,
		RequestQuery:            data.RequestQuery,
		RequestBody:             data.RequestBody,
		ChangeDiff:              data.ChangeDiff,
		ResponseBody:            data.ResponseBody,
		ResponseHeader:          data.ResponseHeader,
		UpdatedAt:               data.UpdatedAt,
	}
}

// ToSelfDetail 将请求日志模型转换为当前用户可见的本人日志详情。
func (r RequestLogTransformer) ToSelfDetail(data *model.RequestLogs) *RequestLogSelfDetailResources {
	return &RequestLogSelfDetailResources{
		RequestLogBaseResources: buildRequestLogBaseResources(data, r.language),
		UserAgent:               data.UserAgent,
		OS:                      data.OS,
		Browser:                 data.Browser,
		ChangeSummary:           buildRequestLogSelfChangeSummary(data, r.language),
	}
}

const (
	// requestLogSelfProfilePath 对个人资料更新应用专用的审计字段展示规则。
	requestLogSelfProfilePath = "/admin/v1/admin-user/update-profile"
	// requestLogSelfMenuSyncPath 对菜单权限同步生成个人日志专用摘要。
	requestLogSelfMenuSyncPath = "/admin/v1/menu/update-all-menu-permissions"
	// selfChangeTypeCreated 标记新增的字段或对象。
	selfChangeTypeCreated = 1
	// selfChangeTypeUpdated 标记有新旧值可供展示的更新。
	selfChangeTypeUpdated = 2
	// selfChangeTypeRemoved 标记移除的字段或对象。
	selfChangeTypeRemoved = 3
	// selfChangeTypeChanged 仅向本人提示字段发生了变化。
	selfChangeTypeChanged = 4
	// selfChangeTypeAction 标记操作结果摘要。
	selfChangeTypeAction = 5
	// selfChangeTextMaxRunes 单项展示文本允许保留的最多 Unicode 字符数。
	selfChangeTextMaxRunes = 80
	// selfChangeMaxItems 单条个人日志最多返回的变更摘要数。
	selfChangeMaxItems = 24
)

// requestLogSelfChangeValueMode 决定个人审计差异中字段值的展示或脱敏方式。
type requestLogSelfChangeValueMode uint8

const (
	// selfChangeValuePlain 0=可展示普通值，按需转换为枚举文案。
	selfChangeValuePlain requestLogSelfChangeValueMode = iota
	// selfChangeValuePhone 1=按手机号规则脱敏展示。
	selfChangeValuePhone
	// selfChangeValueEmail 2=按邮箱规则脱敏展示。
	selfChangeValueEmail
	// selfChangeValueHidden 3=隐藏具体值，仅提示变更。
	selfChangeValueHidden
)

// requestLogSelfChangeRule 定义可展示字段的多语言标签、枚举文案和脱敏规则。
type requestLogSelfChangeRule struct {
	labelZh  string                        // 面向本人展示的中文字段名
	labelEn  string                        // 面向本人展示的英文字段名
	mode     requestLogSelfChangeValueMode // 展示方式，0=普通值或枚举文案，1=掩码手机号，2=掩码邮箱，3=仅提示发生变更
	valuesZh map[string]string             // 原始枚举值到可信中文展示文案的映射
	valuesEn map[string]string             // 原始枚举值到可信英文展示文案的映射
}

// requestLogSelfProfileChangeRules 指定个人资料变更在本人日志中的展示方式，手机号和邮箱脱敏，密码和头像仅提示变更。
var requestLogSelfProfileChangeRules = map[string]requestLogSelfChangeRule{
	"nickname":         {labelZh: "昵称", labelEn: "Nickname", mode: selfChangeValuePlain},
	"phone_number":     {labelZh: "手机号", labelEn: "Phone number", mode: selfChangeValuePhone},
	"country_code":     {labelZh: "国家区号", labelEn: "Country code", mode: selfChangeValuePlain},
	"email":            {labelZh: "邮箱", labelEn: "Email", mode: selfChangeValueEmail},
	"avatar":           {labelZh: "头像", labelEn: "Avatar", mode: selfChangeValueHidden},
	"password_changed": {labelZh: "密码", labelEn: "Password", mode: selfChangeValueHidden},
}

// requestLogSelfProductChangeRules 指定本人日志可展示的产品变更字段，价格以分计，状态按启用或禁用展示。
var requestLogSelfProductChangeRules = map[string]requestLogSelfChangeRule{
	"id":          {labelZh: "产品ID", labelEn: "Product ID", mode: selfChangeValuePlain},
	"name":        {labelZh: "产品名称", labelEn: "Product name", mode: selfChangeValuePlain},
	"description": {labelZh: "产品描述", labelEn: "Product description", mode: selfChangeValuePlain},
	"price":       {labelZh: "价格（分）", labelEn: "Price (cents)", mode: selfChangeValuePlain},
	"status": {
		labelZh:  "状态",
		labelEn:  "Status",
		mode:     selfChangeValuePlain,
		valuesZh: map[string]string{"0": "禁用", "1": "启用"},
		valuesEn: map[string]string{"0": "Disabled", "1": "Enabled"},
	},
	"dept_id":    {labelZh: "归属部门ID", labelEn: "Department ID", mode: selfChangeValuePlain},
	"created_by": {labelZh: "创建者ID", labelEn: "Creator ID", mode: selfChangeValuePlain},
}

// requestLogSelfStatusValuesZh 将审计快照中的状态值转换为中文，0=禁用，1=启用。
var requestLogSelfStatusValuesZh = map[string]string{"0": "禁用", "1": "启用"}

// requestLogSelfStatusValuesEn 将审计快照中的状态值转换为英文，0=Disabled，1=Enabled。
var requestLogSelfStatusValuesEn = map[string]string{"0": "Disabled", "1": "Enabled"}

// requestLogSelfBooleanValuesZh 将审计快照中的布尔值转换为中文，0 或 false=否，1 或 true=是。
var requestLogSelfBooleanValuesZh = map[string]string{"0": "否", "1": "是", "false": "否", "true": "是"}

// requestLogSelfBooleanValuesEn 将审计快照中的布尔值转换为英文，0 或 false=No，1 或 true=Yes。
var requestLogSelfBooleanValuesEn = map[string]string{"0": "No", "1": "Yes", "false": "No", "true": "Yes"}

// requestLogSelfAdminUserChangeRules 控制管理员账号变更在本人日志中的展示，联系方式脱敏，部门和角色绑定仅提示变更。
var requestLogSelfAdminUserChangeRules = map[string]requestLogSelfChangeRule{
	"id":               {labelZh: "用户ID", labelEn: "User ID", mode: selfChangeValuePlain},
	"user_id":          {labelZh: "用户ID", labelEn: "User ID", mode: selfChangeValuePlain},
	"username":         {labelZh: "用户名", labelEn: "Username", mode: selfChangeValuePlain},
	"nickname":         {labelZh: "昵称", labelEn: "Nickname", mode: selfChangeValuePlain},
	"phone_number":     {labelZh: "手机号", labelEn: "Phone number", mode: selfChangeValuePhone},
	"country_code":     {labelZh: "国家区号", labelEn: "Country code", mode: selfChangeValuePlain},
	"email":            {labelZh: "邮箱", labelEn: "Email", mode: selfChangeValueEmail},
	"avatar":           {labelZh: "头像", labelEn: "Avatar", mode: selfChangeValueHidden},
	"password_changed": {labelZh: "密码", labelEn: "Password", mode: selfChangeValueHidden},
	"status":           {labelZh: "状态", labelEn: "Status", mode: selfChangeValuePlain, valuesZh: requestLogSelfStatusValuesZh, valuesEn: requestLogSelfStatusValuesEn},
	"is_super_admin":   {labelZh: "超级管理员", labelEn: "Super administrator", mode: selfChangeValuePlain, valuesZh: requestLogSelfBooleanValuesZh, valuesEn: requestLogSelfBooleanValuesEn},
	"dept_ids":         {labelZh: "部门权限", labelEn: "Department access", mode: selfChangeValueHidden},
	"role_ids":         {labelZh: "角色权限", labelEn: "Role access", mode: selfChangeValueHidden},
}

// requestLogSelfRoleChangeRules 指定本人日志可展示的角色字段，菜单授权仅提示发生变更。
var requestLogSelfRoleChangeRules = map[string]requestLogSelfChangeRule{
	"id":          {labelZh: "角色ID", labelEn: "Role ID", mode: selfChangeValuePlain},
	"code":        {labelZh: "角色编码", labelEn: "Role code", mode: selfChangeValuePlain},
	"name":        {labelZh: "角色名称", labelEn: "Role name", mode: selfChangeValuePlain},
	"description": {labelZh: "描述", labelEn: "Description", mode: selfChangeValuePlain},
	"status":      {labelZh: "状态", labelEn: "Status", mode: selfChangeValuePlain, valuesZh: requestLogSelfStatusValuesZh, valuesEn: requestLogSelfStatusValuesEn},
	"sort":        {labelZh: "排序", labelEn: "Sort", mode: selfChangeValuePlain},
	"menu_list":   {labelZh: "菜单权限", labelEn: "Menu access", mode: selfChangeValueHidden},
}

// requestLogSelfDeptChangeRules 指定本人日志可展示的部门字段，包括上级和层级，角色绑定仅提示变更。
var requestLogSelfDeptChangeRules = map[string]requestLogSelfChangeRule{
	"id":          {labelZh: "部门ID", labelEn: "Department ID", mode: selfChangeValuePlain},
	"dept_id":     {labelZh: "部门ID", labelEn: "Department ID", mode: selfChangeValuePlain},
	"code":        {labelZh: "部门编码", labelEn: "Department code", mode: selfChangeValuePlain},
	"name":        {labelZh: "部门名称", labelEn: "Department name", mode: selfChangeValuePlain},
	"pid":         {labelZh: "上级部门ID", labelEn: "Parent department ID", mode: selfChangeValuePlain},
	"pids":        {labelZh: "上级路径", labelEn: "Parent path", mode: selfChangeValuePlain},
	"level":       {labelZh: "层级", labelEn: "Level", mode: selfChangeValuePlain},
	"sort":        {labelZh: "排序", labelEn: "Sort", mode: selfChangeValuePlain},
	"description": {labelZh: "描述", labelEn: "Description", mode: selfChangeValuePlain},
	"user_number": {labelZh: "用户数量", labelEn: "User count", mode: selfChangeValuePlain},
	"role_ids":    {labelZh: "角色权限", labelEn: "Role access", mode: selfChangeValueHidden},
}

// requestLogSelfMenuChangeRules 指定菜单变更在本人日志中的展示方式，接口授权和多语言标题仅提示变更。
var requestLogSelfMenuChangeRules = map[string]requestLogSelfChangeRule{
	"id":                {labelZh: "菜单ID", labelEn: "Menu ID", mode: selfChangeValuePlain},
	"icon":              {labelZh: "图标", labelEn: "Icon", mode: selfChangeValuePlain},
	"title_i18n":        {labelZh: "标题", labelEn: "Title", mode: selfChangeValueHidden},
	"code":              {labelZh: "权限标识", labelEn: "Permission code", mode: selfChangeValuePlain},
	"path":              {labelZh: "路由路径", labelEn: "Route path", mode: selfChangeValuePlain},
	"full_path":         {labelZh: "完整路径", labelEn: "Full path", mode: selfChangeValuePlain},
	"name":              {labelZh: "路由名称", labelEn: "Route name", mode: selfChangeValuePlain},
	"component_key":     {labelZh: "组件", labelEn: "Component", mode: selfChangeValuePlain},
	"status":            {labelZh: "状态", labelEn: "Status", mode: selfChangeValuePlain, valuesZh: requestLogSelfStatusValuesZh, valuesEn: requestLogSelfStatusValuesEn},
	"type":              {labelZh: "类型", labelEn: "Type", mode: selfChangeValuePlain, valuesZh: map[string]string{"1": "目录", "2": "菜单", "3": "按钮"}, valuesEn: map[string]string{"1": "Directory", "2": "Menu", "3": "Button"}},
	"is_show":           {labelZh: "显示", labelEn: "Visible", mode: selfChangeValuePlain, valuesZh: requestLogSelfBooleanValuesZh, valuesEn: requestLogSelfBooleanValuesEn},
	"is_auth":           {labelZh: "鉴权", labelEn: "Authorization", mode: selfChangeValuePlain, valuesZh: requestLogSelfBooleanValuesZh, valuesEn: requestLogSelfBooleanValuesEn},
	"is_new_window":     {labelZh: "新窗口", labelEn: "New window", mode: selfChangeValuePlain, valuesZh: requestLogSelfBooleanValuesZh, valuesEn: requestLogSelfBooleanValuesEn},
	"is_external_links": {labelZh: "外链", labelEn: "External link", mode: selfChangeValuePlain, valuesZh: requestLogSelfBooleanValuesZh, valuesEn: requestLogSelfBooleanValuesEn},
	"sort":              {labelZh: "排序", labelEn: "Sort", mode: selfChangeValuePlain},
	"pid":               {labelZh: "上级菜单ID", labelEn: "Parent menu ID", mode: selfChangeValuePlain},
	"pids":              {labelZh: "上级路径", labelEn: "Parent path", mode: selfChangeValuePlain},
	"level":             {labelZh: "层级", labelEn: "Level", mode: selfChangeValuePlain},
	"redirect":          {labelZh: "重定向", labelEn: "Redirect", mode: selfChangeValuePlain},
	"animate_enter":     {labelZh: "进入动画", labelEn: "Enter animation", mode: selfChangeValuePlain},
	"animate_leave":     {labelZh: "离开动画", labelEn: "Leave animation", mode: selfChangeValuePlain},
	"animate_duration":  {labelZh: "动画时长", labelEn: "Animation duration", mode: selfChangeValuePlain},
	"description":       {labelZh: "描述", labelEn: "Description", mode: selfChangeValuePlain},
	"api_list":          {labelZh: "接口权限", labelEn: "API access", mode: selfChangeValueHidden},
}

// requestLogSelfDictTypeChangeRules 指定本人日志可展示的字典类型字段，多语言名称仅提示变更。
var requestLogSelfDictTypeChangeRules = map[string]requestLogSelfChangeRule{
	"type_code":      {labelZh: "字典类型编码", labelEn: "Dictionary type code", mode: selfChangeValuePlain},
	"type_name_i18n": {labelZh: "字典类型名称", labelEn: "Dictionary type name", mode: selfChangeValueHidden},
	"status":         {labelZh: "状态", labelEn: "Status", mode: selfChangeValuePlain, valuesZh: requestLogSelfStatusValuesZh, valuesEn: requestLogSelfStatusValuesEn},
	"sort":           {labelZh: "排序", labelEn: "Sort", mode: selfChangeValuePlain},
	"remark":         {labelZh: "备注", labelEn: "Remark", mode: selfChangeValuePlain},
}

// requestLogSelfDictItemChangeRules 指定本人日志可展示的字典项字段，包括字典值、启用状态和默认标记。
var requestLogSelfDictItemChangeRules = map[string]requestLogSelfChangeRule{
	"type_code":  {labelZh: "字典类型编码", labelEn: "Dictionary type code", mode: selfChangeValuePlain},
	"label_i18n": {labelZh: "字典标签", labelEn: "Dictionary label", mode: selfChangeValueHidden},
	"value":      {labelZh: "字典值", labelEn: "Dictionary value", mode: selfChangeValuePlain},
	"color":      {labelZh: "颜色", labelEn: "Color", mode: selfChangeValuePlain},
	"tag_type":   {labelZh: "标签类型", labelEn: "Tag type", mode: selfChangeValuePlain},
	"is_default": {labelZh: "默认项", labelEn: "Default item", mode: selfChangeValuePlain, valuesZh: requestLogSelfBooleanValuesZh, valuesEn: requestLogSelfBooleanValuesEn},
	"status":     {labelZh: "状态", labelEn: "Status", mode: selfChangeValuePlain, valuesZh: requestLogSelfStatusValuesZh, valuesEn: requestLogSelfStatusValuesEn},
	"sort":       {labelZh: "排序", labelEn: "Sort", mode: selfChangeValuePlain},
	"remark":     {labelZh: "备注", labelEn: "Remark", mode: selfChangeValuePlain},
}

// requestLogSelfConfigChangeRules 控制系统参数在本人日志中的展示，参数值仅提示发生变更。
var requestLogSelfConfigChangeRules = map[string]requestLogSelfChangeRule{
	"config_key":              {labelZh: "参数键名", labelEn: "Config key", mode: selfChangeValuePlain},
	"config_name_i18n":        {labelZh: "参数名称", labelEn: "Config name", mode: selfChangeValueHidden},
	"config_value":            {labelZh: "参数值", labelEn: "Config value", mode: selfChangeValueHidden},
	"sensitive_value_changed": {labelZh: "敏感参数值", labelEn: "Sensitive config value", mode: selfChangeValueHidden},
	"value_type":              {labelZh: "值类型", labelEn: "Value type", mode: selfChangeValuePlain},
	"group_code":              {labelZh: "参数分组", labelEn: "Config group", mode: selfChangeValuePlain},
	"is_sensitive":            {labelZh: "敏感参数", labelEn: "Sensitive", mode: selfChangeValuePlain, valuesZh: requestLogSelfBooleanValuesZh, valuesEn: requestLogSelfBooleanValuesEn},
	"is_visible":              {labelZh: "系统参数页展示", labelEn: "Visible on config page", mode: selfChangeValuePlain, valuesZh: requestLogSelfBooleanValuesZh, valuesEn: requestLogSelfBooleanValuesEn},
	"manage_tab":              {labelZh: "专属配置Tab", labelEn: "Managed tab", mode: selfChangeValuePlain},
	"status":                  {labelZh: "状态", labelEn: "Status", mode: selfChangeValuePlain, valuesZh: requestLogSelfStatusValuesZh, valuesEn: requestLogSelfStatusValuesEn},
	"sort":                    {labelZh: "排序", labelEn: "Sort", mode: selfChangeValuePlain},
	"remark":                  {labelZh: "备注", labelEn: "Remark", mode: selfChangeValuePlain},
}

// requestLogSelfFileChangeRules 用于比较个人操作前后的文件快照，展示文件名、所属目录和逻辑路径的变化。
var requestLogSelfFileChangeRules = map[string]requestLogSelfChangeRule{
	"origin_name":  {labelZh: "文件名称", labelEn: "File name", mode: selfChangeValuePlain},
	"folder_id":    {labelZh: "文件所在目录ID", labelEn: "File folder ID", mode: selfChangeValuePlain},
	"logical_path": {labelZh: "文件路径", labelEn: "File path", mode: selfChangeValuePlain},
}

// requestLogSelfFolderChangeRules 用于比较个人操作前后的目录快照，展示父目录、名称和路径的变化。
var requestLogSelfFolderChangeRules = map[string]requestLogSelfChangeRule{
	"parent_id":    {labelZh: "上级目录ID", labelEn: "Parent folder ID", mode: selfChangeValuePlain},
	"name":         {labelZh: "目录名称", labelEn: "Folder name", mode: selfChangeValuePlain},
	"logical_path": {labelZh: "目录路径", labelEn: "Folder path", mode: selfChangeValuePlain},
}

// requestLogRawChangeItem 保存审计差异内单个字段的前后值及可选展示值。
type requestLogRawChangeItem struct {
	Field         string          `json:"field"`          // 审计变更的字段名
	Label         string          `json:"label"`          // 字段的显示名称
	Before        json.RawMessage `json:"before"`         // 操作前的值
	After         json.RawMessage `json:"after"`          // 操作后的值
	BeforeDisplay string          `json:"before_display"` // 历史审计随附的变更前显示值，个人日志仍按可信规则决定可展示内容
	AfterDisplay  string          `json:"after_display"`  // 历史审计随附的变更后显示值，个人日志仍按可信规则决定可展示内容
}

// requestLogSelfFilePolicyKind 区分文件快照、目录快照和操作结果的个人审计展示策略。
type requestLogSelfFilePolicyKind uint8

const (
	// requestLogSelfFileSnapshots 0=按文件快照展示变更。
	requestLogSelfFileSnapshots requestLogSelfFilePolicyKind = iota
	// requestLogSelfFolderSnapshots 1=按目录快照展示变更。
	requestLogSelfFolderSnapshots
	// requestLogSelfFileAction 2=从操作结果生成摘要。
	requestLogSelfFileAction
)

// requestLogSelfFileActionKind 标识需要解析的文件或目录操作结果。
type requestLogSelfFileActionKind uint8

const (
	// requestLogSelfActionDeleteFile 0=单个文件移入回收站。
	requestLogSelfActionDeleteFile requestLogSelfFileActionKind = iota
	// requestLogSelfActionBatchDeleteFiles 1=批量文件移入回收站。
	requestLogSelfActionBatchDeleteFiles
	// requestLogSelfActionRestoreFile 2=恢复单个文件。
	requestLogSelfActionRestoreFile
	// requestLogSelfActionBatchRestoreFiles 3=批量恢复文件。
	requestLogSelfActionBatchRestoreFiles
	// requestLogSelfActionDestroyFile 4=永久删除单个文件。
	requestLogSelfActionDestroyFile
	// requestLogSelfActionBatchDestroyFiles 5=批量永久删除文件。
	requestLogSelfActionBatchDestroyFiles
	// requestLogSelfActionCreateFolder 6=新建目录。
	requestLogSelfActionCreateFolder
	// requestLogSelfActionDeleteFolder 7=删除目录。
	requestLogSelfActionDeleteFolder
)

// requestLogSelfFilePolicy 描述某条文件操作路由可以向本人展示的审计内容。
type requestLogSelfFilePolicy struct {
	action      string                       // 本路由期望的审计动作，快照动作与此不匹配时隐藏细节
	kind        requestLogSelfFilePolicyKind // 摘要来源，0=文件前后快照，1=目录前后快照，2=操作结果
	actionKind  requestLogSelfFileActionKind // kind=2 时的动作，0/1=单个/批量移入回收站，2/3=单个/批量恢复，4/5=单个/批量永久删除，6=建目录，7=删目录
	nestedFiles bool                         // 移动文件的变更后快照从 value.files 读取，其他文件快照直接读取数组
}

// requestLogSelfFilePolicies 按文件操作路由匹配审计动作，确定本人日志从快照还是操作结果生成摘要。
var requestLogSelfFilePolicies = map[string]requestLogSelfFilePolicy{
	"/admin/v1/system/file/update":              {action: "update_file", kind: requestLogSelfFileSnapshots},
	"/admin/v1/system/file/move":                {action: "move_files", kind: requestLogSelfFileSnapshots, nestedFiles: true},
	"/admin/v1/system/file/folder/update":       {action: "update_file_folder", kind: requestLogSelfFolderSnapshots},
	"/admin/v1/system/file/folder/move":         {action: "move_file_folder", kind: requestLogSelfFolderSnapshots},
	"/admin/v1/system/file/delete":              {action: "delete_file", kind: requestLogSelfFileAction, actionKind: requestLogSelfActionDeleteFile},
	"/admin/v1/system/file/batch-delete":        {action: "batch_delete_files", kind: requestLogSelfFileAction, actionKind: requestLogSelfActionBatchDeleteFiles},
	"/admin/v1/system/file/trash/restore":       {action: "restore_file", kind: requestLogSelfFileAction, actionKind: requestLogSelfActionRestoreFile},
	"/admin/v1/system/file/trash/batch-restore": {action: "batch_restore_files", kind: requestLogSelfFileAction, actionKind: requestLogSelfActionBatchRestoreFiles},
	"/admin/v1/system/file/trash/destroy":       {action: "destroy_file", kind: requestLogSelfFileAction, actionKind: requestLogSelfActionDestroyFile},
	"/admin/v1/system/file/trash/batch-destroy": {action: "batch_destroy_files", kind: requestLogSelfFileAction, actionKind: requestLogSelfActionBatchDestroyFiles},
	"/admin/v1/system/file/folder/create":       {action: "create_file_folder", kind: requestLogSelfFileAction, actionKind: requestLogSelfActionCreateFolder},
	"/admin/v1/system/file/folder/delete":       {action: "delete_file_folder", kind: requestLogSelfFileAction, actionKind: requestLogSelfActionDeleteFolder},
}

// requestLogSelfAuditEnvelope 解析文件操作审计中变更前后的两侧数据。
type requestLogSelfAuditEnvelope struct {
	Before json.RawMessage `json:"before"` // 操作前的值
	After  json.RawMessage `json:"after"`  // 操作后的值
}

// requestLogSelfAuditSide 保留一侧审计记录的动作、快照或结果。
type requestLogSelfAuditSide struct {
	Action string          `json:"action"` // 日志记录的业务操作标识
	Value  json.RawMessage `json:"value"`  // 该操作对应的业务对象快照
	Result json.RawMessage `json:"result"` // 写操作返回的结果快照
}

// requestLogSelfFileSnapshot 个人日志可展示的文件标识、名称及路径快照。
type requestLogSelfFileSnapshot struct {
	ID          *uint   `json:"id"`           // 文件 ID
	OriginName  *string `json:"origin_name"`  // 上传文件的原始名称
	FolderID    *uint   `json:"folder_id"`    // 所在目录 ID，0 表示根目录
	LogicalPath *string `json:"logical_path"` // 文件管理器中展示的逻辑路径
}

// requestLogSelfFolderSnapshot 个人日志可展示的目录标识、父节点及路径快照。
type requestLogSelfFolderSnapshot struct {
	ID          *uint   `json:"id"`           // 目录 ID
	ParentID    *uint   `json:"parent_id"`    // 上级目录 ID，0 表示根目录
	Name        *string `json:"name"`         // 目录名称
	LogicalPath *string `json:"logical_path"` // 文件管理器中展示的逻辑路径
}

// requestLogSelfFileActionResult 解析文件或目录操作结果中的目标 ID 和处理计数。
type requestLogSelfFileActionResult struct {
	ID        uint   `json:"id"`        // 操作目标 ID
	IDs       []uint `json:"ids"`       // 操作涉及的记录 ID 列表
	Total     int    `json:"total"`     // 记录总数
	Deleted   int    `json:"deleted"`   // 移入回收站的数量
	Destroyed int    `json:"destroyed"` // 永久删除的数量
}

// buildRequestLogSelfChangeSummary 按请求路径把审计差异转换为个人日志可见的变更摘要。
func buildRequestLogSelfChangeSummary(data *model.RequestLogs, language string) *RequestLogSelfChangeSummaryResources {
	if data == nil {
		return nil
	}
	raw := strings.TrimSpace(data.ChangeDiff)
	if raw == "" || raw == "[]" || raw == "{}" || raw == "null" {
		return nil
	}

	path := strings.TrimSpace(data.BaseURL)
	if path == requestLogSelfMenuSyncPath {
		return buildRequestLogSelfMenuSyncSummary(raw, language)
	}
	if rules := requestLogSelfChangeRulesForPath(path); rules != nil {
		return buildRequestLogSelfFieldChangeSummary(raw, rules, language)
	}
	if policy, ok := requestLogSelfFilePolicies[path]; ok {
		return buildRequestLogSelfFileChangeSummary(raw, policy, language)
	}
	return newRequestLogSelfOmittedSummary()
}

// buildRequestLogSelfMenuSyncSummary 将菜单权限同步结果转换为个人日志的本地化摘要。
func buildRequestLogSelfMenuSyncSummary(raw, language string) *RequestLogSelfChangeSummaryResources {
	var changes []requestLogRawChangeItem
	if err := json.Unmarshal([]byte(raw), &changes); err != nil || len(changes) != 1 || changes[0].Field != "action" || len(changes[0].Before) != 0 {
		return newRequestLogSelfOmittedSummary()
	}
	var action string
	if err := json.Unmarshal(changes[0].After, &action); err != nil || action != "sync_all_menu_permissions" {
		return newRequestLogSelfOmittedSummary()
	}
	label := "已刷新菜单权限缓存"
	if i18n.NormalizeLocale(language) == i18n.LocaleEnUS {
		label = "Menu permission cache refreshed"
	}
	summary := newRequestLogSelfChangeSummary(1)
	appendRequestLogSelfChangeItem(summary, RequestLogSelfChangeItemResources{Label: label, ChangeType: selfChangeTypeAction})
	return summary
}

// buildRequestLogSelfFieldChangeSummary 按字段展示规则提取个人日志中可见的前后值。
func buildRequestLogSelfFieldChangeSummary(raw string, rules map[string]requestLogSelfChangeRule, language string) *RequestLogSelfChangeSummaryResources {
	var changes []requestLogRawChangeItem
	if err := json.Unmarshal([]byte(raw), &changes); err != nil || len(changes) == 0 {
		return newRequestLogSelfOmittedSummary()
	}
	summary := newRequestLogSelfChangeSummary(len(changes))
	for _, change := range changes {
		// 未列入个人日志展示规则的字段只计入省略数，原始差异留在管理端审计详情。
		rule, allowed := rules[strings.TrimSpace(change.Field)]
		if !allowed {
			summary.OmittedCount++
			continue
		}
		item, ok := buildRequestLogSelfChangeItem(change, rule, language)
		if !ok {
			summary.OmittedCount++
			continue
		}
		appendRequestLogSelfChangeItem(summary, item)
	}
	return summary
}

// buildRequestLogSelfFileChangeSummary 将文件操作的审计差异转换为个人日志摘要。
func buildRequestLogSelfFileChangeSummary(raw string, policy requestLogSelfFilePolicy, language string) *RequestLogSelfChangeSummaryResources {
	var envelope requestLogSelfAuditEnvelope
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil || len(envelope.After) == 0 {
		return newRequestLogSelfOmittedSummary()
	}
	// 个人日志只展示已识别操作的安全字段。快照与路由策略不匹配时，仅保留变更提示。
	var after requestLogSelfAuditSide
	if err := json.Unmarshal(envelope.After, &after); err != nil || strings.TrimSpace(after.Action) != policy.action {
		return newRequestLogSelfOmittedSummary()
	}
	if policy.kind == requestLogSelfFileAction {
		return buildRequestLogSelfFileActionSummary(after.Result, policy.actionKind, language)
	}

	var before requestLogSelfAuditSide
	if len(envelope.Before) == 0 || bytes.Equal(bytes.TrimSpace(envelope.Before), []byte("null")) ||
		json.Unmarshal(envelope.Before, &before) != nil || strings.TrimSpace(before.Action) != policy.action {
		return newRequestLogSelfOmittedSummary()
	}
	if policy.kind == requestLogSelfFolderSnapshots {
		return buildRequestLogSelfFolderSnapshotSummary(before.Value, after.Value, language)
	}
	return buildRequestLogSelfFileSnapshotSummary(before.Value, after.Value, policy.nestedFiles, language)
}

// buildRequestLogSelfFileSnapshotSummary 比对文件快照，从允许展示的字段中提取变更。
func buildRequestLogSelfFileSnapshotSummary(beforeRaw, afterRaw json.RawMessage, nestedAfter bool, language string) *RequestLogSelfChangeSummaryResources {
	var before []requestLogSelfFileSnapshot
	if err := json.Unmarshal(beforeRaw, &before); err != nil || len(before) == 0 {
		return newRequestLogSelfOmittedSummary()
	}
	var after []requestLogSelfFileSnapshot
	if nestedAfter {
		var wrapper struct {
			Files []requestLogSelfFileSnapshot `json:"files"` // 操作结果中各文件的变更后快照
		}
		if err := json.Unmarshal(afterRaw, &wrapper); err != nil {
			return newRequestLogSelfOmittedSummary()
		}
		after = wrapper.Files
	} else if err := json.Unmarshal(afterRaw, &after); err != nil {
		return newRequestLogSelfOmittedSummary()
	}
	if len(after) == 0 {
		return newRequestLogSelfOmittedSummary()
	}

	summary := newRequestLogSelfChangeSummary(len(before) * len(requestLogSelfFileChangeRules))
	afterByID := make(map[uint]requestLogSelfFileSnapshot, len(after))
	for _, snapshot := range after {
		if !validRequestLogSelfFileSnapshot(snapshot) {
			summary.OmittedCount++
			continue
		}
		if _, duplicate := afterByID[*snapshot.ID]; duplicate {
			summary.OmittedCount++
			continue
		}
		afterByID[*snapshot.ID] = snapshot
	}
	for _, previous := range before {
		if !validRequestLogSelfFileSnapshot(previous) {
			summary.OmittedCount++
			continue
		}
		current, ok := afterByID[*previous.ID]
		if !ok {
			summary.OmittedCount++
			continue
		}
		appendRequestLogSelfPrimitiveChange(summary, "origin_name", *previous.OriginName, *current.OriginName, requestLogSelfFileChangeRules, language)
		appendRequestLogSelfPrimitiveChange(summary, "folder_id", *previous.FolderID, *current.FolderID, requestLogSelfFileChangeRules, language)
		appendRequestLogSelfPrimitiveChange(summary, "logical_path", *previous.LogicalPath, *current.LogicalPath, requestLogSelfFileChangeRules, language)
		delete(afterByID, *previous.ID)
	}
	summary.OmittedCount += len(afterByID)
	return ensureRequestLogSelfSummaryHasResult(summary)
}

// buildRequestLogSelfFolderSnapshotSummary 比对目录快照，从允许展示的字段中提取变更。
func buildRequestLogSelfFolderSnapshotSummary(beforeRaw, afterRaw json.RawMessage, language string) *RequestLogSelfChangeSummaryResources {
	var before requestLogSelfFolderSnapshot
	var after requestLogSelfFolderSnapshot
	if json.Unmarshal(beforeRaw, &before) != nil || json.Unmarshal(afterRaw, &after) != nil ||
		!validRequestLogSelfFolderSnapshot(before) || !validRequestLogSelfFolderSnapshot(after) || *before.ID != *after.ID {
		return newRequestLogSelfOmittedSummary()
	}
	summary := newRequestLogSelfChangeSummary(len(requestLogSelfFolderChangeRules))
	appendRequestLogSelfPrimitiveChange(summary, "parent_id", *before.ParentID, *after.ParentID, requestLogSelfFolderChangeRules, language)
	appendRequestLogSelfPrimitiveChange(summary, "name", *before.Name, *after.Name, requestLogSelfFolderChangeRules, language)
	appendRequestLogSelfPrimitiveChange(summary, "logical_path", *before.LogicalPath, *after.LogicalPath, requestLogSelfFolderChangeRules, language)
	return ensureRequestLogSelfSummaryHasResult(summary)
}

// validRequestLogSelfFileSnapshot 判断文件快照是否满足生成个人日志摘要的条件。
func validRequestLogSelfFileSnapshot(snapshot requestLogSelfFileSnapshot) bool {
	return snapshot.ID != nil && *snapshot.ID > 0 && snapshot.OriginName != nil && snapshot.FolderID != nil && snapshot.LogicalPath != nil
}

// validRequestLogSelfFolderSnapshot 判断目录快照是否满足生成个人日志摘要的条件。
func validRequestLogSelfFolderSnapshot(snapshot requestLogSelfFolderSnapshot) bool {
	return snapshot.ID != nil && *snapshot.ID > 0 && snapshot.ParentID != nil && snapshot.Name != nil && snapshot.LogicalPath != nil
}

// appendRequestLogSelfPrimitiveChange 按字段规则将标量值的前后变化追加到摘要。
func appendRequestLogSelfPrimitiveChange(
	summary *RequestLogSelfChangeSummaryResources,
	field string,
	before, after any,
	rules map[string]requestLogSelfChangeRule,
	language string,
) {
	beforeRaw, beforeErr := json.Marshal(before)
	afterRaw, afterErr := json.Marshal(after)
	if beforeErr != nil || afterErr != nil || bytes.Equal(beforeRaw, afterRaw) {
		return
	}
	item, ok := buildRequestLogSelfChangeItem(requestLogRawChangeItem{
		Field:  field,
		Before: beforeRaw,
		After:  afterRaw,
	}, rules[field], language)
	if !ok {
		summary.OmittedCount++
		return
	}
	appendRequestLogSelfChangeItem(summary, item)
}

// ensureRequestLogSelfSummaryHasResult 在缺少可展示条目时将变更计入省略数。
func ensureRequestLogSelfSummaryHasResult(summary *RequestLogSelfChangeSummaryResources) *RequestLogSelfChangeSummaryResources {
	if len(summary.Items) == 0 && summary.OmittedCount == 0 {
		summary.OmittedCount = 1
	}
	return summary
}

// buildRequestLogSelfFileActionSummary 根据文件操作结果生成一条本地化摘要。
func buildRequestLogSelfFileActionSummary(raw json.RawMessage, kind requestLogSelfFileActionKind, language string) *RequestLogSelfChangeSummaryResources {
	var result requestLogSelfFileActionResult
	if len(raw) == 0 || json.Unmarshal(raw, &result) != nil {
		return newRequestLogSelfOmittedSummary()
	}
	label, ok := requestLogSelfFileActionLabel(result, kind, language)
	if !ok {
		return newRequestLogSelfOmittedSummary()
	}
	summary := newRequestLogSelfChangeSummary(1)
	appendRequestLogSelfChangeItem(summary, RequestLogSelfChangeItemResources{
		Label:      label,
		ChangeType: selfChangeTypeAction,
	})
	return summary
}

// requestLogSelfFileActionLabel 从文件操作类型和结果提取可展示的操作说明。
func requestLogSelfFileActionLabel(result requestLogSelfFileActionResult, kind requestLogSelfFileActionKind, language string) (string, bool) {
	english := i18n.NormalizeLocale(language) == i18n.LocaleEnUS
	if kind == requestLogSelfActionBatchDeleteFiles || kind == requestLogSelfActionBatchRestoreFiles || kind == requestLogSelfActionBatchDestroyFiles {
		count := result.Deleted
		if kind == requestLogSelfActionBatchRestoreFiles {
			count = len(result.IDs)
		}
		if kind == requestLogSelfActionBatchDestroyFiles {
			count = result.Destroyed
		}
		if count <= 0 || count > 10000 {
			return "", false
		}
		if english {
			switch kind {
			case requestLogSelfActionBatchDeleteFiles:
				return fmt.Sprintf("Deleted %d file(s)", count), true
			case requestLogSelfActionBatchRestoreFiles:
				return fmt.Sprintf("Restored %d file(s)", count), true
			default:
				return fmt.Sprintf("Permanently deleted %d file(s)", count), true
			}
		}
		switch kind {
		case requestLogSelfActionBatchDeleteFiles:
			return fmt.Sprintf("已删除 %d 个文件", count), true
		case requestLogSelfActionBatchRestoreFiles:
			return fmt.Sprintf("已恢复 %d 个文件", count), true
		default:
			return fmt.Sprintf("已永久删除 %d 个文件", count), true
		}
	}
	if result.ID == 0 {
		return "", false
	}
	if english {
		switch kind {
		case requestLogSelfActionDeleteFile:
			return fmt.Sprintf("Deleted file (ID %d)", result.ID), true
		case requestLogSelfActionRestoreFile:
			return fmt.Sprintf("Restored file (ID %d)", result.ID), true
		case requestLogSelfActionDestroyFile:
			return fmt.Sprintf("Permanently deleted file (ID %d)", result.ID), true
		case requestLogSelfActionCreateFolder:
			return fmt.Sprintf("Created folder (ID %d)", result.ID), true
		case requestLogSelfActionDeleteFolder:
			return fmt.Sprintf("Deleted folder (ID %d)", result.ID), true
		}
		return "", false
	}
	switch kind {
	case requestLogSelfActionDeleteFile:
		return fmt.Sprintf("已删除文件（ID %d）", result.ID), true
	case requestLogSelfActionRestoreFile:
		return fmt.Sprintf("已恢复文件（ID %d）", result.ID), true
	case requestLogSelfActionDestroyFile:
		return fmt.Sprintf("已永久删除文件（ID %d）", result.ID), true
	case requestLogSelfActionCreateFolder:
		return fmt.Sprintf("已创建目录（ID %d）", result.ID), true
	case requestLogSelfActionDeleteFolder:
		return fmt.Sprintf("已删除目录（ID %d）", result.ID), true
	default:
		return "", false
	}
}

// newRequestLogSelfChangeSummary 创建有条目数量上限的个人日志变更摘要。
func newRequestLogSelfChangeSummary(capacity int) *RequestLogSelfChangeSummaryResources {
	if capacity > selfChangeMaxItems {
		capacity = selfChangeMaxItems
	}
	return &RequestLogSelfChangeSummaryResources{
		HasChanges: true,
		Items:      make([]RequestLogSelfChangeItemResources, 0, capacity),
	}
}

// newRequestLogSelfOmittedSummary 构造表示有变更但详情已省略的摘要。
func newRequestLogSelfOmittedSummary() *RequestLogSelfChangeSummaryResources {
	return &RequestLogSelfChangeSummaryResources{
		HasChanges:   true,
		Items:        []RequestLogSelfChangeItemResources{},
		OmittedCount: 1,
	}
}

// appendRequestLogSelfChangeItem 追加可展示的变更项，超过数量上限时只累计省略数。
func appendRequestLogSelfChangeItem(summary *RequestLogSelfChangeSummaryResources, item RequestLogSelfChangeItemResources) {
	if len(summary.Items) >= selfChangeMaxItems {
		summary.OmittedCount++
		return
	}
	summary.Items = append(summary.Items, item)
}

// requestLogSelfChangeRulesForPath 按请求路径选择个人日志可展示的字段规则。
func requestLogSelfChangeRulesForPath(path string) map[string]requestLogSelfChangeRule {
	switch strings.TrimSpace(path) {
	case requestLogSelfProfilePath:
		return requestLogSelfProfileChangeRules
	case "/admin/v1/product/create", "/admin/v1/product/update", "/admin/v1/product/delete":
		return requestLogSelfProductChangeRules
	case "/admin/v1/admin-user/create", "/admin/v1/admin-user/update", "/admin/v1/admin-user/delete", "/admin/v1/admin-user/bind-role":
		return requestLogSelfAdminUserChangeRules
	case "/admin/v1/role/create", "/admin/v1/role/update", "/admin/v1/role/delete":
		return requestLogSelfRoleChangeRules
	case "/admin/v1/department/create", "/admin/v1/department/update", "/admin/v1/department/delete", "/admin/v1/department/bind-role":
		return requestLogSelfDeptChangeRules
	case "/admin/v1/menu/create", "/admin/v1/menu/update", "/admin/v1/menu/delete":
		return requestLogSelfMenuChangeRules
	case "/admin/v1/system/dict/type/create", "/admin/v1/system/dict/type/update", "/admin/v1/system/dict/type/delete":
		return requestLogSelfDictTypeChangeRules
	case "/admin/v1/system/dict/item/create", "/admin/v1/system/dict/item/update", "/admin/v1/system/dict/item/delete":
		return requestLogSelfDictItemChangeRules
	case "/admin/v1/system/config/create", "/admin/v1/system/config/update", "/admin/v1/system/config/delete":
		return requestLogSelfConfigChangeRules
	default:
		return nil
	}
}

// buildRequestLogSelfChangeItem 根据字段规则生成带标签和前后值的变更项。
func buildRequestLogSelfChangeItem(change requestLogRawChangeItem, rule requestLogSelfChangeRule, language string) (RequestLogSelfChangeItemResources, bool) {
	item := RequestLogSelfChangeItemResources{Label: rule.labelZh}
	if i18n.NormalizeLocale(language) == i18n.LocaleEnUS {
		item.Label = rule.labelEn
	}

	hasBefore := len(change.Before) > 0
	hasAfter := len(change.After) > 0
	if !hasBefore && !hasAfter {
		return RequestLogSelfChangeItemResources{}, false
	}
	// 敏感字段只提示发生变更，旧值、新值和显示文案都不进入个人响应。
	if rule.mode == selfChangeValueHidden {
		item.ChangeType = selfChangeTypeChanged
		return item, true
	}

	var ok bool
	if hasBefore {
		item.BeforeText, ok = formatRequestLogSelfChangeValue(change.Before, change.BeforeDisplay, rule, language)
		if !ok {
			return RequestLogSelfChangeItemResources{}, false
		}
	}
	if hasAfter {
		item.AfterText, ok = formatRequestLogSelfChangeValue(change.After, change.AfterDisplay, rule, language)
		if !ok {
			return RequestLogSelfChangeItemResources{}, false
		}
	}

	switch {
	case !hasBefore:
		item.ChangeType = selfChangeTypeCreated
	case !hasAfter:
		item.ChangeType = selfChangeTypeRemoved
	default:
		item.ChangeType = selfChangeTypeUpdated
	}
	return item, true
}

// formatRequestLogSelfChangeValue 按字段类型和请求语言格式化变更前后的值。
func formatRequestLogSelfChangeValue(raw json.RawMessage, display string, rule requestLogSelfChangeRule, language string) (string, bool) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if i18n.NormalizeLocale(language) == i18n.LocaleEnUS {
			return "Not set", true
		}
		return "未设置", true
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", false
	}

	var text string
	switch typed := value.(type) {
	case string:
		text = typed
	case json.Number:
		text = typed.String()
	case bool:
		if typed {
			text = "true"
		} else {
			text = "false"
		}
	default:
		return "", false
	}
	if localized := requestLogSelfLocalizedValue(text, display, rule, language); localized != "" {
		return localized, true
	}
	if len(rule.valuesZh) > 0 || len(rule.valuesEn) > 0 {
		return "", false
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		// 空值直接使用占位文案，脱敏规则只处理实际字段值。
		if i18n.NormalizeLocale(language) == i18n.LocaleEnUS {
			return "Not set", true
		}
		return "未设置", true
	}

	switch rule.mode {
	case selfChangeValuePhone:
		text = utils.NewPhoneRule().Apply(text)
	case selfChangeValueEmail:
		text = utils.NewEmailRule().Apply(text)
	}
	return truncateRequestLogSelfChangeText(text), true
}

// requestLogSelfLocalizedValue 按语言查找字段枚举值的展示文案。
func requestLogSelfLocalizedValue(value, display string, rule requestLogSelfChangeRule, language string) string {
	values := rule.valuesZh
	if i18n.NormalizeLocale(language) == i18n.LocaleEnUS {
		values = rule.valuesEn
	}
	localized := strings.TrimSpace(values[strings.TrimSpace(value)])
	if localized == "" {
		return ""
	}
	// auditdiff 的 display 只在与服务端规则一致时复用；伪造或旧版本 display
	// 不进入个人响应，英文则始终使用本地可信映射。
	if i18n.NormalizeLocale(language) != i18n.LocaleEnUS && strings.TrimSpace(display) == localized {
		return truncateRequestLogSelfChangeText(strings.TrimSpace(display))
	}
	return truncateRequestLogSelfChangeText(localized)
}

// truncateRequestLogSelfChangeText 限制个人日志中单个变更文本的展示长度。
func truncateRequestLogSelfChangeText(value string) string {
	runes := []rune(value)
	if len(runes) <= selfChangeTextMaxRunes {
		return value
	}
	return string(runes[:selfChangeTextMaxRunes]) + "…"
}

// ToCollection 将请求日志模型集合转换为分页响应。
func (r RequestLogTransformer) ToCollection(page, perPage int, total int64, data []*model.RequestLogs) *Collection {
	response := make([]any, 0, len(data))
	for _, v := range data {
		base := buildRequestLogBaseResources(v, r.language)
		response = append(response, &RequestLogListResources{
			RequestLogBaseResources: base,
		})
	}
	return NewCollection().SetPaginate(page, perPage, total).ToCollection(response)
}

// ToSelfCollection 将本人日志转换为带安全自然语言摘要的分页响应。
func (r RequestLogTransformer) ToSelfCollection(page, perPage int, total int64, data []*model.RequestLogs) *Collection {
	response := make([]any, 0, len(data))
	for _, v := range data {
		response = append(response, &RequestLogSelfListResources{
			RequestLogBaseResources: buildRequestLogBaseResources(v, r.language),
			OS:                      v.OS,
			Browser:                 v.Browser,
			ChangeSummary:           buildRequestLogSelfChangeSummary(v, r.language),
		})
	}
	return NewCollection().SetPaginate(page, perPage, total).ToCollection(response)
}

// getOperationStatusName 根据操作结果是否为零返回当前语言的成功或失败文案。
func getOperationStatusName(code int, language string) string {
	key := e.MsgKeyRequestLogOpStatusSuccess
	if code != 0 {
		key = e.MsgKeyRequestLogOpStatusFailure
	}
	if text, ok := e.NewErrorText(language).TextByKey(key); ok {
		return text
	}
	if code == 0 {
		return "成功"
	}
	return "失败"
}
