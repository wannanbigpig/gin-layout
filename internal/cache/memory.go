package cache

import (
	"bytes"
	"container/list"
	"context"
	"strings"
	"sync"
	"time"
)

// entry 保存内存缓存中一项数据及其过期时间。
type entry struct {
	key     string    // 业务缓存键，淘汰时用于移除对应索引。
	value   []byte    // 存储持有的字节副本，与调用方的缓冲区隔离。
	expires time.Time // 过期时间，零值表示不按时间过期。
}

// memoryStore 按最近访问顺序淘汰条目的进程内缓存。
type memoryStore struct {
	mu        sync.Mutex               // 保护条目索引、访问顺序和过期清理时间。
	capacity  int                      // 缓存最多容纳的条目数。
	items     map[string]*list.Element // 从缓存键到访问链表节点的索引。
	recent    list.List                // 表头为最近访问的条目，容量不足时淘汰表尾。
	nextSweep time.Time                // 下次写入时允许全量清理过期条目的最早时间。
}

// IsMemory 判断缓存是否只对当前进程可见。
func (c *Cache) IsMemory() bool {
	_, ok := c.Store.(*memoryStore)
	return ok
}

// NewMemory 创建按最近访问顺序淘汰的内存缓存，容量必须为正数。
func NewMemory(capacity int) *Cache {
	if capacity < 1 {
		panic("memory cache capacity must be positive")
	}
	return &Cache{Store: &memoryStore{capacity: capacity, items: make(map[string]*list.Element)}}
}

// Get 返回未过期数据的副本，并更新该键的访问顺序。
func (s *memoryStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	element := s.items[key]
	if element == nil {
		return nil, false, nil
	}
	item := element.Value.(entry)
	if !item.expires.IsZero() && !time.Now().Before(item.expires) {
		s.remove(element)
		return nil, false, nil
	}
	s.recent.MoveToFront(element)
	return bytes.Clone(item.value), true, nil
}

// Set 保存数据的副本，达到容量上限时淘汰最久未访问的条目。
func (s *memoryStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl < 0 {
		return errTTL
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if !now.Before(s.nextSweep) {
		for _, el := range s.items {
			until := el.Value.(entry).expires
			if !until.IsZero() && !now.Before(until) {
				s.remove(el)
			}
		}
		s.nextSweep = now.Add(time.Minute)
	}
	item := entry{key: key, value: bytes.Clone(value)}
	if ttl != 0 {
		item.expires = now.Add(ttl)
	}
	if element := s.items[key]; element != nil {
		element.Value = item
		s.recent.MoveToFront(element)
		return nil
	}
	if len(s.items) >= s.capacity {
		s.remove(s.recent.Back())
	}
	s.items[key] = s.recent.PushFront(item)
	return nil
}

// remove 在持锁期间从索引和访问链表同时移除条目。
func (s *memoryStore) remove(element *list.Element) {
	delete(s.items, element.Value.(entry).key)
	s.recent.Remove(element)
}

// Delete 删除给定键对应的内存条目。
func (s *memoryStore) Delete(ctx context.Context, keys ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		if el := s.items[key]; el != nil {
			s.remove(el)
		}
	}
	return nil
}

// DeletePrefix 删除以指定非空前缀开头的内存条目。
func (s *memoryStore) DeletePrefix(ctx context.Context, prefix string) error {
	if prefix == "" {
		return errPrefix
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, el := range s.items {
		if strings.HasPrefix(key, prefix) {
			s.remove(el)
		}
	}
	return nil
}
