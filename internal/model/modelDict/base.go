package modelDict

import "github.com/wannanbigpig/gin-layout/internal/global"

// Dict 将数值枚举映射为中文展示文案。
type Dict map[uint8]string

// Map 按枚举值查找字典文案，未定义的值显示为短横线。
func (d Dict) Map(k uint8) string {
	if d == nil {
		return "-"
	}

	if v, ok := d[k]; ok {
		return v
	}

	return "-"
}

// IsMap 将 0 映射为“否”、1 映射为“是”。
var IsMap Dict = map[uint8]string{
	global.No:  "否",
	global.Yes: "是",
}
