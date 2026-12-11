package article

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/aiprovider"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// suggestionClient 复用连接池，限制供应商耗时并禁止携带密钥跟随重定向。
var suggestionClient = &http.Client{
	Timeout:       60 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport: &http.Transport{
		DialContext:       (&net.Dialer{Timeout: 10 * time.Second, ControlContext: checkProviderPeer}).DialContext,
		ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 90 * time.Second,
	},
}

// nonPublicProviderRanges 补充排除共享地址及能映射到内部 IPv4 的特殊 IPv6 网段。
var nonPublicProviderRanges = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"),
}

// checkProviderPeer 在实际拨号时检查解析结果，避免配置的域名把后端请求引向内部服务。
func checkProviderPeer(_ context.Context, _, address string, _ syscall.RawConn) error {
	endpoint, err := netip.ParseAddrPort(address)
	if err == nil {
		ip := endpoint.Addr().Unmap()
		if ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
			for _, prefix := range nonPublicProviderRanges {
				if prefix.Contains(ip) {
					return e.NewBusinessError(e.InvalidParameter, "供应商地址须为公网 HTTPS 服务")
				}
			}
			return nil
		}
	}
	return e.NewBusinessError(e.InvalidParameter, "供应商地址须为公网 HTTPS 服务")
}

// assistantMessage 是两种供应商协议共同使用的文本对话消息。
type assistantMessage struct {
	Role    string `json:"role"`    // system 为任务要求，user 为作者主动提交的内容
	Content string `json:"content"` // 消息正文
}

// writingInstruction 为一次明确选择的操作给出输出格式，稿件作为独立的用户消息传递。
func writingInstruction(action uint8) string {
	switch action {
	case form.ArticleAssistPolish:
		return "润色用户提交的文章正文。保留原意、原文语言、Markdown 结构、代码和所有 attachment: 引用。只返回完整的新正文。"
	case form.ArticleAssistSummary:
		return "按原文语言提炼摘要，只返回摘要纯文本，最多 1000 个字符。"
	case form.ArticleAssistTags:
		return "给文章推荐最多 8 个简短标签。只返回由非空标签名称构成的 JSON 字符串数组，每个名称最多 100 个字符。"
	default:
		return ""
	}
}

// requestSuggestion 调用 OpenAI 兼容或 Anthropic 接口，仅处理完整文本，不透传上游错误正文。
func requestSuggestion(ctx context.Context, client *http.Client, cfg *aiprovider.RuntimeConfig, input *form.ArticleAssist) (*resources.ArticleAssist, error) {
	instruction := writingInstruction(input.Action)
	if instruction == "" {
		return nil, e.NewBusinessError(e.InvalidParameter)
	}
	base, err := url.Parse(cfg.BaseURL)
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "AI 供应商地址配置不正确")
	}
	message, err := json.Marshal(struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}{input.Title, input.Content})
	if err != nil {
		return nil, err
	}
	messages := []assistantMessage{{Role: "user", Content: string(message)}}
	payload := map[string]any{"model": cfg.Model, "messages": messages}
	var endpoint *url.URL
	switch cfg.Protocol {
	case aiprovider.ProtocolOpenAI:
		endpoint = base.JoinPath("chat", "completions")
		payload["messages"] = append([]assistantMessage{{Role: "system", Content: instruction}}, messages...)
	case aiprovider.ProtocolAnthropic:
		endpoint = base.JoinPath("messages")
		payload["system"] = instruction
		payload["max_tokens"] = 8192
	default:
		return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "暂不支持此 AI 供应商协议")
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(encoded))
	if err != nil {
		return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "AI 供应商配置不正确")
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.Protocol == aiprovider.ProtocolOpenAI {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	} else {
		req.Header.Set("x-api-key", cfg.APIKey)
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "AI 供应商连接失败，请检查地址或稍后重试")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, e.NewBusinessError(e.ServiceDependencyNotReady, "AI 供应商拒绝请求，请检查模型、凭据或配额")
	}
	// 模型正文已限制为 10 万字符，额外空间用于多字节字符和协议元数据。
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit {
		return nil, invalidSuggestion()
	}
	var result struct {
		Choices []struct {
			Message      assistantMessage `json:"message"`
			FinishReason string           `json:"finish_reason"`
		} `json:"choices"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
	}
	if json.Unmarshal(data, &result) != nil {
		return nil, invalidSuggestion()
	}
	var output strings.Builder
	if cfg.Protocol == aiprovider.ProtocolOpenAI && len(result.Choices) > 0 && result.Choices[0].FinishReason == "stop" {
		output.WriteString(result.Choices[0].Message.Content)
	}
	if cfg.Protocol == aiprovider.ProtocolAnthropic && (result.StopReason == "end_turn" || result.StopReason == "stop_sequence") {
		for _, part := range result.Content {
			if part.Type == "text" {
				output.WriteString(part.Text)
			}
		}
	}
	return parseSuggestion(input.Action, output.String())
}

// invalidSuggestion 返回不包含正文或供应商错误详情的提示，供作者安全重试。
func invalidSuggestion() error {
	return e.NewBusinessError(e.ServiceDependencyNotReady, "AI 供应商未返回符合要求的完整建议，请重试")
}

// parseSuggestion 校验建议类型、长度和标签名称，不修改文章或创建标签。
func parseSuggestion(action uint8, raw string) (*resources.ArticleAssist, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return nil, invalidSuggestion()
	}
	result := &resources.ArticleAssist{Tags: []string{}}
	if action != form.ArticleAssistTags {
		count := utf8.RuneCountInString(text)
		if count > 100000 || (action == form.ArticleAssistSummary && count > 1000) {
			return nil, invalidSuggestion()
		}
		result.Text = text
		return result, nil
	}
	var names []string
	if json.Unmarshal([]byte(text), &names) != nil || len(names) == 0 || len(names) > 8 {
		return nil, invalidSuggestion()
	}
	seen := map[string]bool{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || utf8.RuneCountInString(name) > 100 {
			return nil, invalidSuggestion()
		}
		if !seen[name] {
			result.Tags = append(result.Tags, name)
			seen[name] = true
		}
	}
	return result, nil
}
