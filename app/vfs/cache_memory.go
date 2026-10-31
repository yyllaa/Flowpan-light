package vfs

import (
	"container/list"
	"sync"
	"sync/atomic"
	"time"
)

const MemoryCacheLimit int64 = 1 << 30
const memoryIdleTTL = time.Minute

type memoryKey struct {
	owner uint64
	chunk chunkKey
}
type memoryBlock struct {
	key  memoryKey
	data []byte
	at   time.Time
}
type memoryCache struct {
	mu          sync.Mutex
	limit, used int64
	owners      map[uint64]int64
	items       map[memoryKey]*list.Element
	lru         *list.List
}

func newMemoryCache(limit int64) *memoryCache {
	return &memoryCache{limit: limit, owners: make(map[uint64]int64), items: make(map[memoryKey]*list.Element), lru: list.New()}
}

var processMemory = newMemoryCache(MemoryCacheLimit)
var memoryCleaner sync.Once
var readerSequence atomic.Uint64

func startMemoryCleaner() {
	memoryCleaner.Do(func() {
		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for now := range ticker.C {
				processMemory.sweep(now)
			}
		}()
	})
}

func (m *memoryCache) remove(el *list.Element) {
	b := el.Value.(memoryBlock)
	n := int64(len(b.data))
	m.used -= n
	m.owners[b.key.owner] -= n
	if m.owners[b.key.owner] == 0 {
		delete(m.owners, b.key.owner)
	}
	delete(m.items, b.key)
	m.lru.Remove(el)
}

func (m *memoryCache) get(key memoryKey) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	el := m.items[key]
	if el == nil {
		return nil
	}
	b := el.Value.(memoryBlock)
	if time.Since(b.at) >= memoryIdleTTL {
		m.remove(el)
		return nil
	}
	b.at = time.Now()
	el.Value = b
	m.lru.MoveToFront(el)
	return b.data
}

func (m *memoryCache) put(key memoryKey, data []byte, ownerLimit int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := int64(len(data))
	if n == 0 || n > ownerLimit || n > m.limit {
		return
	}
	if el := m.items[key]; el != nil {
		m.remove(el)
	}
	// Respect the existing per-mount setting as well as the process-wide ceiling.
	for el := m.lru.Back(); m.owners[key.owner]+n > ownerLimit && el != nil; {
		prev := el.Prev()
		if el.Value.(memoryBlock).key.owner == key.owner {
			m.remove(el)
		}
		el = prev
	}
	for m.used+n > m.limit {
		m.remove(m.lru.Back())
	}
	m.items[key] = m.lru.PushFront(memoryBlock{key, data, time.Now()})
	m.used += n
	m.owners[key.owner] += n
}

func (m *memoryCache) invalidate(owner uint64, id int64, all bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, el := range m.items {
		if key.owner == owner && (all || key.chunk.id == id) {
			m.remove(el)
		}
	}
}

func (m *memoryCache) sweep(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for el := m.lru.Back(); el != nil; {
		prev := el.Prev()
		if now.Sub(el.Value.(memoryBlock).at) >= memoryIdleTTL {
			m.remove(el)
		}
		el = prev
	}
}
