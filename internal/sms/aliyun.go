package sms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	openapi "github.com/alibabacloud-go/darabonba-openapi/v2/client"
	"github.com/alibabacloud-go/tea/dara"
)

const (
	// aliyunSMSEndpoint 是当前供应商配置支持的正式服务地址。
	aliyunSMSEndpoint = "https://dysmsapi.aliyuncs.com"
	// aliyunSMSResponseLimit 限制供应商返回的响应正文大小。
	aliyunSMSResponseLimit = 1 << 20
)

// AliyunProvider 使用阿里云 OpenAPI SDK 处理短信签名和请求。
type AliyunProvider struct {
	client *openapi.Client // 按 ACS3 协议签名并调用 SendSms。
}

// aliyunSMSHTTPClient 为 SDK 提供有响应长度限制的 HTTP 客户端。
type aliyunSMSHTTPClient struct {
	client *http.Client // 实际执行 HTTP 请求的客户端。
}

// Call 执行 SDK 已签名的请求，关闭网络响应后只将限长的正文交给 SDK。
func (c aliyunSMSHTTPClient) Call(request *http.Request, _ *http.Transport) (*http.Response, error) {
	response, err := c.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, aliyunSMSResponseLimit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > aliyunSMSResponseLimit || len(bytes.TrimSpace(body)) == 0 {
		return nil, errors.New("阿里云短信响应正文为空或超过上限")
	}
	response.Body = io.NopCloser(bytes.NewReader(body))
	return response, nil
}

// NewAliyunProvider 解析并校验阿里云短信配置，创建发送客户端。
func NewAliyunProvider(raw json.RawMessage) (Provider, error) {
	return newAliyunProvider(raw, aliyunSMSHTTPClient{client: &http.Client{
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}})
}

// newAliyunProvider 创建供应商实例，并允许测试使用隔离的 HTTP 传输。
func newAliyunProvider(raw json.RawMessage, transport dara.HttpClient) (*AliyunProvider, error) {
	var cfg AliyunConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("阿里云短信配置格式错误: %w", err)
	}
	if !cfg.Enabled {
		return nil, errors.New("阿里云短信供应商未启用")
	}
	if strings.TrimSpace(cfg.AccessKeyID) == "" || strings.TrimSpace(cfg.AccessKeySecret) == "" {
		return nil, errors.New("阿里云短信 AccessKey 未配置")
	}
	if strings.TrimSpace(cfg.Endpoint) == "" {
		cfg.Endpoint = aliyunSMSEndpoint
	}
	if cfg.Endpoint != aliyunSMSEndpoint {
		return nil, errors.New("阿里云短信 Endpoint 必须是完整官方 URL https://dysmsapi.aliyuncs.com，不能填写 Region ID")
	}
	client, err := openapi.NewClient(&openapi.Config{
		AccessKeyId:     dara.String(cfg.AccessKeyID),
		AccessKeySecret: dara.String(cfg.AccessKeySecret),
		Endpoint:        dara.String(strings.TrimPrefix(cfg.Endpoint, "https://")),
		RegionId:        dara.String("cn-hangzhou"),
		Protocol:        dara.String("HTTPS"),
		HttpClient:      transport,
	})
	if err != nil {
		return nil, errors.New("初始化阿里云短信客户端失败")
	}
	client.DisableSDKError = dara.Bool(true)
	return &AliyunProvider{client: client}, nil
}

// aliyunSendResponse 接收阿里云返回的业务码及请求和消息标识。
type aliyunSendResponse struct {
	Code      string `json:"Code"`      // 阿里云业务响应码，OK=已受理。
	RequestID string `json:"RequestId"` // 供应商用于排查该次请求的标识。
	BizID     string `json:"BizId"`     // 供应商业务流水号，可用于查询发送详情。
}

// Send 通过 SDK 提交表单请求，返回已受理、确认失败或状态未知。
func (p *AliyunProvider) Send(ctx context.Context, input SendInput) (SendResult, error) {
	if p == nil || p.client == nil {
		return SendResult{}, errors.New("阿里云短信供应商未初始化")
	}
	templateParam, err := json.Marshal(input.Variables)
	if err != nil {
		return SendResult{}, err
	}
	// 使用 OpenAPI SDK 的表单模式，避免号码和模板变量出现在 RPC 请求 URL。
	request := &openapi.OpenApiRequest{Body: map[string]string{
		"PhoneNumbers":  strings.TrimPrefix(input.PhoneNumber, "+86"),
		"SignName":      input.SignName,
		"TemplateCode":  input.TemplateCode,
		"TemplateParam": string(templateParam),
	}}
	params := &openapi.Params{
		Action:      dara.String("SendSms"),
		Version:     dara.String("2017-05-25"),
		Protocol:    dara.String("HTTPS"),
		Pathname:    dara.String("/"),
		Method:      dara.String("POST"),
		AuthType:    dara.String("AK"),
		Style:       dara.String("RPC"),
		ReqBodyType: dara.String("formData"),
		BodyType:    dara.String("json"),
	}
	// SendSms 无幂等保证。业务层负责决定未知结果的后续动作。
	output, err := p.client.CallApiWithCtx(ctx, params, request, &dara.RuntimeOptions{
		Autoretry: dara.Bool(false), MaxAttempts: dara.Int(1),
	})
	if err != nil {
		var rejection dara.ResponseError
		if errors.As(err, &rejection) && dara.IntValue(rejection.GetStatusCode()) >= http.StatusBadRequest {
			details := rejection.GetData()
			result := SendResult{
				State: SendStateFailed, ProviderCode: dara.StringValue(rejection.GetCode()),
				ProviderRequestID: dara.ToString(dara.Default(details["RequestId"], details["requestId"])),
				ProviderMessageID: dara.ToString(dara.Default(details["BizId"], details["bizId"])),
			}
			statusCode := dara.IntValue(rejection.GetStatusCode())
			// 服务错误也可能发生在短信受理之后，保留诊断标识以便核实，避免后续据此重发。
			if statusCode >= http.StatusInternalServerError && statusCode < 600 {
				result.State = SendStateUnknown
				return result, errors.New("阿里云短信请求状态未知")
			}
			return result, errors.New("阿里云短信发送失败")
		}
		// SDK 错误可能含 HTTP 请求和响应细节，保留结果分类并使用固定文案。
		return SendResult{State: SendStateUnknown}, errors.New("阿里云短信请求状态未知")
	}
	var response struct {
		Body       aliyunSendResponse `json:"body"`
		StatusCode int                `json:"statusCode"`
	}
	if err := dara.Convert(output, &response); err != nil {
		return SendResult{State: SendStateUnknown}, errors.New("阿里云短信响应格式错误")
	}
	payload := response.Body
	result := SendResult{ProviderRequestID: payload.RequestID, ProviderMessageID: payload.BizID, ProviderCode: payload.Code}
	if response.StatusCode != http.StatusOK || payload.Code != "OK" {
		result.State = SendStateFailed
		return result, errors.New("阿里云短信发送失败")
	}
	result.State = SendStateAccepted
	return result, nil
}
