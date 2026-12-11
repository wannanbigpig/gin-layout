package convert

import "time"

// GetString 从任意值中取出字符串，类型不匹配时返回空串。
func GetString(val interface{}) (s string) {
	s, _ = val.(string)
	return
}

// GetBool 取出 bool 类型的值，类型不匹配时返回 false。
func GetBool(val interface{}) (b bool) {
	b, _ = val.(bool)
	return
}

// GetInt 取出 int 类型的值，类型不匹配时返回 0。
func GetInt(val interface{}) (i int) {
	i, _ = val.(int)
	return
}

// GetInt64 取出 int64 类型的值，类型不匹配时返回 0。
func GetInt64(val interface{}) (i64 int64) {
	i64, _ = val.(int64)
	return
}

// GetUint 取出 uint 类型的值，类型不匹配时返回 0。
func GetUint(val interface{}) (ui uint) {
	ui, _ = val.(uint)
	return
}

// GetUint8 取出 uint8 类型的值，类型不匹配时返回 0。
func GetUint8(val interface{}) (ui uint8) {
	ui, _ = val.(uint8)
	return
}

// GetUint64 取出 uint64 类型的值，类型不匹配时返回 0。
func GetUint64(val interface{}) (ui64 uint64) {
	ui64, _ = val.(uint64)
	return
}

// GetFloat64 取出 float64 类型的值，类型不匹配时返回 0。
func GetFloat64(val interface{}) (f64 float64) {
	f64, _ = val.(float64)
	return
}

// GetTime 取出 time.Time 类型的值，类型不匹配时返回零值时间。
func GetTime(val interface{}) (t time.Time) {
	t, _ = val.(time.Time)
	return
}

// GetDuration 取出 time.Duration 类型的值，类型不匹配时返回 0。
func GetDuration(val interface{}) (d time.Duration) {
	d, _ = val.(time.Duration)
	return
}
