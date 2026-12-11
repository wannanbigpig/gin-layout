package form

// AIProviderFields 是供应商配置写入字段，默认供应商通过独立操作设置。
type AIProviderFields struct {
	Name     string `json:"name" binding:"required,max=100"`       // 后台显示名称
	Protocol uint8  `json:"protocol" binding:"required,oneof=1 2"` // 1=OpenAI 兼容 Chat Completions，2=Anthropic Messages
	BaseURL  string `json:"base_url" binding:"required,max=500"`   // HTTPS API 根地址
	Model    string `json:"model" binding:"required,max=200"`      // 模型标识
	APIKey   string `json:"api_key" binding:"max=4096"`            // 创建或更换 HTTPS 源时必填；同源编辑时省略或传空沿用已存凭据
	Enabled  *uint8 `json:"enabled" binding:"omitempty,oneof=0 1"` // 0=停用，1=启用；省略时创建默认启用、修改保留原状态
}

// AIProviderUpdate 指定要修改的供应商配置。
type AIProviderUpdate struct {
	AIProviderFields      // 要保存的供应商属性
	ID               uint `json:"id" binding:"required,gt=0"` // 供应商配置 ID
}
