package resources

import (
	"encoding/json"
	"strings"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// SysMessageBaseResources 表示系统消息公共响应字段。
type SysMessageBaseResources struct {
	ID          uint              `json:"id"`           // 消息 ID
	Category    string            `json:"category"`     // 消息分类，内置 export=导出，system=系统，todo=待办
	Topic       uint8             `json:"topic"`        // 内置主题，0=未指定，1=导出结果，2=导出进度，3=手动通知，4=待办即将到期，5=待办逾期，6=工单流转
	Title       string            `json:"title"`        // 消息标题
	Content     string            `json:"content"`      // 正文内容
	Payload     map[string]any    `json:"payload"`      // 随记录携带的业务数据
	ActionURL   string            `json:"action_url"`   // 点击后跳转的地址
	ActionLabel string            `json:"action_label"` // 跳转操作的显示文字
	IsRead      bool              `json:"is_read"`      // 当前用户的阅读状态，false=未读，true=已读
	ReadAt      *utils.FormatDate `json:"read_at"`      // 标记为已读的时间
	CreatedAt   utils.FormatDate  `json:"created_at"`   // 记录创建时间
	UpdatedAt   utils.FormatDate  `json:"updated_at"`   // 记录最近更新时间
}

// SysMessageManageListResources 表示管理员通知管理列表项。
type SysMessageManageListResources struct {
	BatchID         string            `json:"batch_id"`         // 标识同一次发送产生的消息批次
	SenderID        uint              `json:"sender_id"`        // 发送消息的管理员 ID
	Category        string            `json:"category"`         // 消息分类，内置 export=导出，system=系统，todo=待办
	Title           string            `json:"title"`            // 消息标题
	Content         string            `json:"content"`          // 正文内容
	ActionURL       string            `json:"action_url"`       // 点击后跳转的地址
	ActionLabel     string            `json:"action_label"`     // 跳转操作的显示文字
	RecipientType   uint8             `json:"recipient_type"`   // 预留的消息批次接收范围，0=未指定，1=全部用户，2=指定用户。当前投递按用户分行记录
	RecipientIDs    []uint            `json:"recipient_ids"`    // 消息接收人的管理员 ID 列表
	RecipientCount  int64             `json:"recipient_count"`  // 此批次的接收人数
	SendImmediately bool              `json:"send_immediately"` // 发送方式，true=立即发送，false=定时发送
	SendAt          *utils.FormatDate `json:"send_at"`          // 计划发送时间
	SentAt          *utils.FormatDate `json:"sent_at"`          // 实际发送时间
	Status          string            `json:"status"`           // 消息批次状态的预留字段，当前通知接口未使用此响应结构，未定义枚举值
	CreatedAt       utils.FormatDate  `json:"created_at"`       // 记录创建时间
	UpdatedAt       utils.FormatDate  `json:"updated_at"`       // 记录最近更新时间
}

// ManualSendResultResources 表示管理员发送通知结果。
type ManualSendResultResources struct {
	BatchID         string            `json:"batch_id"`         // 标识同一次发送产生的消息批次
	Category        string            `json:"category"`         // 消息分类，内置 export=导出，system=系统，todo=待办
	Title           string            `json:"title"`            // 消息标题
	Content         string            `json:"content"`          // 正文内容
	ActionURL       string            `json:"action_url"`       // 点击后跳转的地址
	ActionLabel     string            `json:"action_label"`     // 跳转操作的显示文字
	RecipientType   uint8             `json:"recipient_type"`   // 预留的消息批次接收范围，0=未指定，1=全部用户，2=指定用户。当前投递按用户分行记录
	RecipientIDs    []uint            `json:"recipient_ids"`    // 消息接收人的管理员 ID 列表
	RecipientCount  int64             `json:"recipient_count"`  // 此批次的接收人数
	SendImmediately bool              `json:"send_immediately"` // 发送方式，true=立即发送，false=定时发送
	SendAt          *utils.FormatDate `json:"send_at"`          // 计划发送时间
	SentAt          *utils.FormatDate `json:"sent_at"`          // 实际发送时间
	Status          string            `json:"status"`           // 消息批次状态的预留字段，当前通知接口未使用此响应结构，未定义枚举值
}

// SysMessageListResources 表示系统消息列表项。
type SysMessageListResources struct {
	SysMessageBaseResources // 消息内容、跳转入口及已读状态
}

// SysMessageResources 表示系统消息详情。
type SysMessageResources struct {
	SysMessageBaseResources // 消息内容、跳转入口及已读状态
}

// SysMessageTransformer 将站内消息记录转换为消息列表或详情使用的响应。
type SysMessageTransformer struct {
	BaseResources[*model.SysMessage, *SysMessageResources] // 提供单条记录转换和分页集合转换
}

// NewSysMessageTransformer 创建站内消息的资源转换器。
func NewSysMessageTransformer() SysMessageTransformer {
	return SysMessageTransformer{
		BaseResources: BaseResources[*model.SysMessage, *SysMessageResources]{
			NewResource: func() *SysMessageResources {
				return &SysMessageResources{}
			},
		},
	}
}

// buildSysMessageBaseResources 提取消息详情与列表共用的字段及跳转信息。
func buildSysMessageBaseResources(data *model.SysMessage) SysMessageBaseResources {
	return SysMessageBaseResources{
		ID:          data.ID,
		Category:    strings.TrimSpace(data.Category),
		Topic:       data.Topic,
		Title:       strings.TrimSpace(data.Title),
		Content:     strings.TrimSpace(data.Content),
		Payload:     decodeSysMessagePayload(data.Payload),
		ActionURL:   resolveSysMessageActionURL(data),
		ActionLabel: resolveSysMessageActionLabel(data),
		IsRead:      data.IsRead == model.MessageRead,
		ReadAt:      data.ReadAt,
		CreatedAt:   data.CreatedAt,
		UpdatedAt:   data.UpdatedAt,
	}
}

// ToStruct 将站内消息记录转换为详情响应。
func (r SysMessageTransformer) ToStruct(data *model.SysMessage) *SysMessageResources {
	return &SysMessageResources{SysMessageBaseResources: buildSysMessageBaseResources(data)}
}

// ToCollection 将站内消息记录转换为分页列表。
func (r SysMessageTransformer) ToCollection(page, perPage int, total int64, data []*model.SysMessage) *Collection {
	items := make([]any, 0, len(data))
	for _, item := range data {
		items = append(items, &SysMessageListResources{
			SysMessageBaseResources: buildSysMessageBaseResources(item),
		})
	}
	return NewCollection().SetPaginate(page, perPage, total).ToCollection(items)
}

// resolveSysMessageActionURL 依次从消息字段、负载下载地址和跳转地址中解析操作链接。
func resolveSysMessageActionURL(data *model.SysMessage) string {
	if url := strings.TrimSpace(data.ActionURL); url != "" {
		return url
	}
	payload := decodeSysMessagePayload(data.Payload)
	if url, ok := payload["download_url"].(string); ok {
		url = strings.TrimSpace(url)
		if url != "" {
			return url
		}
	}
	if url, ok := payload["action_url"].(string); ok {
		return strings.TrimSpace(url)
	}
	return ""
}

// resolveSysMessageActionLabel 优先使用消息操作标签，未设置时读取负载中的标签。
func resolveSysMessageActionLabel(data *model.SysMessage) string {
	if label := strings.TrimSpace(data.ActionLabel); label != "" {
		return label
	}
	payload := decodeSysMessagePayload(data.Payload)
	if label, ok := payload["action_label"].(string); ok {
		return strings.TrimSpace(label)
	}
	return ""
}

// decodeSysMessagePayload 解析消息的 JSON 负载，空值或格式错误时返回空映射。
func decodeSysMessagePayload(raw string) map[string]any {
	payload := make(map[string]any)
	if strings.TrimSpace(raw) == "" {
		return payload
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return map[string]any{}
	}
	return payload
}

// DecodeSysMessageRecipientIDs 解析通知受众的 ID 列表，空值或格式错误时返回空列表。
func DecodeSysMessageRecipientIDs(raw string) []uint {
	if strings.TrimSpace(raw) == "" {
		return []uint{}
	}
	var ids []uint
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return []uint{}
	}
	return ids
}
