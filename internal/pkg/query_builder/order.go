package query_builder

const (
	SortAscending  uint8 = 1 // 按字段值从小到大排序
	SortDescending uint8 = 2 // 按字段值从大到小排序
)

// SortDirection 将 API 的排序编号映射为 SQL 关键字，未指定或非法的值交由列表采用默认顺序。
func SortDirection(order uint8) string {
	switch order {
	case SortAscending:
		return "ASC"
	case SortDescending:
		return "DESC"
	default:
		return ""
	}
}

// ResolveListOrder 只允许调用方声明的数据库列参与排序，并用 id 保证跨页顺序稳定。
func ResolveListOrder(sortBy string, sortOrder uint8, defaultOrder string, allowed ...string) string {
	direction := SortDirection(sortOrder)
	if sortBy == "" || direction == "" {
		return defaultOrder
	}
	for _, field := range allowed {
		if sortBy == field {
			order := field + " " + direction
			if field != "id" {
				order += ", id DESC"
			}
			return order
		}
	}
	return defaultOrder
}
