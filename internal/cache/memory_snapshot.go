package cache

import "sync/atomic"

// MemorySnapshot 原子保存整份只读映射，读方只会看到完整快照。
type MemorySnapshot[T any] struct {
	items atomic.Pointer[map[string]T] // 指向最近发布的映射，首次发布前为 nil。
}

// Replace 发布整份映射，调用方交出所有权后须保持其内容只读。
func (s *MemorySnapshot[T]) Replace(items map[string]T) {
	s.items.Store(&items)
}

// Get 从最近发布的快照取值，尚未发布或键不存在时返回 false。
func (s *MemorySnapshot[T]) Get(key string) (T, bool) {
	if items := s.items.Load(); items != nil {
		value, found := (*items)[key]
		return value, found
	}
	var zero T
	return zero, false
}
