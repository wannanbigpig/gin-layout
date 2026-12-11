package utils

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// JSONValue 保留任意 JSON 值，空切片对应 SQL NULL，文本 null 对应 JSON null。
type JSONValue json.RawMessage

// MarshalJSON 直接输出 JSON，不将存储文本编码成字符串。
func (v JSONValue) MarshalJSON() ([]byte, error) {
	return json.RawMessage(v).MarshalJSON()
}

// UnmarshalJSON 保存请求中的原始 JSON 值。
func (v *JSONValue) UnmarshalJSON(data []byte) error {
	return (*json.RawMessage)(v).UnmarshalJSON(data)
}

// Scan 从数据库复制 JSON 文本，避免保留驱动的临时缓冲区。
func (v *JSONValue) Scan(value any) error {
	switch data := value.(type) {
	case nil:
		*v = nil
	case []byte:
		*v = append((*v)[:0], data...)
	case string:
		*v = append((*v)[:0], data...)
	default:
		return fmt.Errorf("cannot scan %T as JSON", value)
	}
	return nil
}

// Value 以文本绑定 JSON 参数，使 MySQL 将它作为 JSON 解析。
func (v JSONValue) Value() (driver.Value, error) {
	if len(v) == 0 {
		return nil, nil
	}
	if !json.Valid(v) {
		return nil, fmt.Errorf("invalid JSON value")
	}
	return string(v), nil
}

// GormDataType 声明该类型对应数据库 JSON 字段。
func (v JSONValue) GormDataType() string {
	return "json"
}
