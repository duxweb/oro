package fifocache

import "sync"

type Cache[K comparable, V any] struct {
	mu      sync.RWMutex
	maxSize int
	items   map[K]V
	ring    []K
	head    int
	count   int
	onEvict func(V)
}

func New[K comparable, V any](maxSize int, onEvict func(V)) *Cache[K, V] {
	if maxSize <= 0 {
		return nil
	}
	return &Cache[K, V]{
		maxSize: maxSize,
		items:   make(map[K]V, maxSize),
		ring:    make([]K, maxSize),
		onEvict: onEvict,
	}
}

func (cache *Cache[K, V]) Get(key K) (V, bool) {
	var zero V
	if cache == nil {
		return zero, false
	}
	cache.mu.RLock()
	value, ok := cache.items[key]
	cache.mu.RUnlock()
	return value, ok
}

func (cache *Cache[K, V]) Set(key K, value V) {
	if cache == nil {
		return
	}
	cache.mu.Lock()
	evicted, hasEvicted := cache.setLocked(key, value)
	onEvict := cache.onEvict
	cache.mu.Unlock()
	if hasEvicted && onEvict != nil {
		onEvict(evicted)
	}
}

func (cache *Cache[K, V]) SetIfAbsent(key K, value V) (V, bool) {
	var zero V
	if cache == nil {
		return zero, false
	}
	cache.mu.Lock()
	if existing, ok := cache.items[key]; ok {
		cache.mu.Unlock()
		return existing, true
	}
	evicted, hasEvicted := cache.setLocked(key, value)
	onEvict := cache.onEvict
	cache.mu.Unlock()
	if hasEvicted && onEvict != nil {
		onEvict(evicted)
	}
	return value, false
}

func (cache *Cache[K, V]) Clear() []V {
	if cache == nil {
		return nil
	}
	cache.mu.Lock()
	values := make([]V, 0, len(cache.items))
	for _, value := range cache.items {
		values = append(values, value)
	}
	cache.items = make(map[K]V, cache.maxSize)
	clear(cache.ring)
	cache.head = 0
	cache.count = 0
	cache.mu.Unlock()
	return values
}

func (cache *Cache[K, V]) setLocked(key K, value V) (V, bool) {
	var zero V
	if _, ok := cache.items[key]; ok {
		cache.items[key] = value
		return zero, false
	}
	var evicted V
	hasEvicted := false
	if cache.count >= cache.maxSize && cache.maxSize > 0 {
		oldest := cache.ring[cache.head]
		var zeroKey K
		cache.ring[cache.head] = zeroKey
		cache.head++
		if cache.head == cache.maxSize {
			cache.head = 0
		}
		cache.count--
		if oldValue, ok := cache.items[oldest]; ok {
			evicted = oldValue
			hasEvicted = true
		}
		delete(cache.items, oldest)
	}
	cache.items[key] = value
	tail := (cache.head + cache.count) % cache.maxSize
	cache.ring[tail] = key
	cache.count++
	return evicted, hasEvicted
}
