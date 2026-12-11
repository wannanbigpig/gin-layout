package errors

import (
	"fmt"
	"strings"
)

// code_*.go 按模块声明响应中的数值业务码。各码的中英文含义由同模块的 zh-cn_*.go、
// en-us_*.go 维护，gen-error-codes 读取数值常量及对应中文文案生成前端错误码目录。

// ErrorText 根据语言返回业务错误文案。
type ErrorText struct {
	Language string // 选择错误码文案使用的语言
}

// NewErrorText 创建错误文案解析器。
func NewErrorText(language string) *ErrorText {
	return &ErrorText{
		Language: language,
	}
}

// Text 按错误码和语言返回错误消息。
func (et *ErrorText) Text(code int) (str string) {
	var ok bool
	switch et.Language {
	case "zh_CN":
		str, ok = zhCNText[code]
	case "en":
		str, ok = enUSText[code]
	default:
		str, ok = zhCNText[code]
	}
	if !ok {
		return "unknown error"
	}
	return
}

// TextByKey 按语言和文案 key 返回错误消息。
func (et *ErrorText) TextByKey(key string, args ...any) (string, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", false
	}

	var (
		template string
		ok       bool
	)
	switch et.Language {
	case "zh_CN":
		template, ok = zhCNTextKey[key]
	case "en":
		template, ok = enUSTextKey[key]
	default:
		template, ok = zhCNTextKey[key]
	}
	if !ok {
		return "", false
	}
	if len(args) == 0 {
		return template, true
	}
	return fmt.Sprintf(template, args...), true
}
