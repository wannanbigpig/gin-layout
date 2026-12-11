package model

// AIProvider 保存管理端配置的模型端点和加密凭据。
type AIProvider struct {
	BaseModel               // 主键与创建、更新时间
	Name             string // 后台显示名称
	Protocol         uint8  // 调用协议：1=OpenAI 兼容 Chat Completions，2=Anthropic Messages
	BaseURL          string // HTTPS API 根路径，含所需版本前缀
	Model            string // 供应商模型标识
	APIKeyCiphertext string `json:"-"` // 仅服务端解密的 API 密钥
	Enabled          uint8  // 启用状态：0=停用，1=启用
}

// NewAIProvider 创建并绑定 AI 供应商模型。
func NewAIProvider() *AIProvider { return BindModel(&AIProvider{}) }

// TableName 返回 AI 供应商配置表名。
func (*AIProvider) TableName() string { return "ai_provider" }
