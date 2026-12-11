package utils

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	// 外发 HTTP 请求使用的默认超时。
	defaultHTTPTimeout = 30 * time.Second
	// defaultMaxBodySize 限制读取 HTTP 响应体的最大字节数（10 MiB）。
	defaultMaxBodySize = 10 << 20
)

// HttpRequest 封装带状态的 HTTP 请求客户端。
type HttpRequest struct {
	http.Client // 实际发起请求的 HTTP 客户端。
	// 收到的 HTTP 响应，调用方按请求结果读取。
	Response *http.Response
	// 构造请求或执行 Do 时产生的错误。读取响应体的错误由 ParseBytes 直接返回。
	Error error
}

// JsonRequest 发送默认 Content-Type 为 application/json 的请求。
func (hr *HttpRequest) JsonRequest(method string, url string, body io.Reader, args ...any) *HttpRequest {
	var options map[string]string
	if args != nil {
		var ok bool
		if options, ok = args[0].(map[string]string); ok {
			options["Content-Type"] = "application/json"
		}
	} else {
		options = map[string]string{
			"Content-Type": "application/json",
		}
	}
	return hr.Request(method, url, body, options)
}

// GetRequest 发送 GET 请求并拼接查询参数。
func (hr *HttpRequest) GetRequest(url string, params *url.Values, args ...any) *HttpRequest {
	r := url
	if params != nil {
		r = url + "?" + params.Encode()
	}

	return hr.Request("GET", r, nil, args...)
}

// Request 构造并发送 HTTP 请求。
func (hr *HttpRequest) Request(method string, url string, body io.Reader, args ...any) *HttpRequest {
	if hr.Client.Timeout == 0 {
		hr.Client.Timeout = defaultHTTPTimeout
	}

	req, err := http.NewRequest(method, url, body)
	if err != nil {
		hr.Error = err
		return hr
	}

	if args != nil {
		if options, ok := args[0].(map[string]string); ok {
			for k, v := range options {
				req.Header.Set(k, v)
			}
		}
	}

	hr.Response, hr.Error = hr.Do(req)

	return hr
}

// ParseJson 将响应体解析为目标 JSON 结构。
func (hr *HttpRequest) ParseJson(payload any) error {
	bytes, err := hr.ParseBytes()
	if err != nil {
		return err
	}
	return json.Unmarshal(bytes, &payload)
}

// ParseBytes 读取并返回原始响应体字节。
func (hr *HttpRequest) ParseBytes() (body []byte, err error) {
	if hr.Error != nil {
		return nil, hr.Error
	}
	if hr.Response == nil || hr.Response.Body == nil {
		return nil, errors.New("http response body is nil")
	}

	defer func() {
		if closeErr := hr.Response.Body.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()

	reader := io.LimitReader(hr.Response.Body, defaultMaxBodySize+1)
	body, err = io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	if len(body) > defaultMaxBodySize {
		return nil, errors.New("http response body too large")
	}
	return body, nil
}

// Raw 以字符串形式返回原始响应体。
func (hr *HttpRequest) Raw() (string, error) {
	str, err := hr.ParseBytes()
	if err != nil {
		return "", err
	}
	return string(str), nil
}
