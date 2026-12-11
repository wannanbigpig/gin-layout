package resources

// AIProviderItem 是供应商管理页可以读取的字段。
type AIProviderItem struct {
	ID        uint   `json:"id"`          // 供应商配置 ID
	Name      string `json:"name"`        // 后台显示名称
	Protocol  uint8  `json:"protocol"`    // 1=OpenAI 兼容 Chat Completions，2=Anthropic Messages
	BaseURL   string `json:"base_url"`    // HTTPS API 根地址
	Model     string `json:"model"`       // 模型标识
	Enabled   uint8  `json:"enabled"`     // 0=停用，1=启用
	IsDefault uint8  `json:"is_default"`  // 0=普通供应商，1=当前默认供应商
	HasAPIKey bool   `json:"has_api_key"` // 是否已保存加密凭据
}
