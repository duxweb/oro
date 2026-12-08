package memcache

import (
	"container/list"
	"context"
	"sync"
	"time"
)

const DefaultMaxEntries = 10000

type Store struct {
	mu         sync.RWMutex
	items      map[string]item
	tags       map[string]map[string]bool
	order      *list.List
	maxEntries int
	now        func() time.Time
	errs       Errors
}

type Errors struct {
	KeyRequired     error
	InvalidArgument error
}

type item struct {
	value     []byte
	expiresAt time.Time
	tags      []string
	elem      *list.Element
}

func New(errs Errors) *Store {
	return NewWithMaxEntries(errs, DefaultMaxEntries)
}

func NewWithMaxEntries(errs Errors, maxEntries int) *Store {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEntries
	}
	return &Store{
		items:      map[string]item{},
		tags:       map[string]map[string]bool{},
		order:      list.New(),
		maxEntries: maxEntries,
		now:        time.Now,
		errs:       errs,
	}
}

func (store *Store) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if key == "" {
		return nil, false, store.errs.KeyRequired
	}
	store.mu.RLock()
	item, ok := store.items[key]
	store.mu.RUnlock()
	if !ok {
		return nil, false, nil
	}
	if !item.expiresAt.IsZero() && !store.now().Before(item.expiresAt) {
		store.mu.Lock()
		current, exists := store.items[key]
		if !exists {
			store.mu.Unlock()
			return nil, false, nil
		}
		if !current.expiresAt.IsZero() && !store.now().Before(current.expiresAt) {
			store.forgetLocked(key)
			store.mu.Unlock()
			return nil, false, nil
		}
		value := append([]byte(nil), current.value...)
		store.mu.Unlock()
		return value, true, nil
	}
	return append([]byte(nil), item.value...), true, nil
}

func (store *Store) Set(ctx context.Context, key string, value []byte, ttl time.Duration, tags ...string) error {
	if key == "" {
		return store.errs.KeyRequired
	}
	if ttl <= 0 {
		return store.errs.InvalidArgument
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	now := store.now()
	store.forgetLocked(key)
	store.pruneHeadExpiredLocked(now, 8)
	if store.maxEntries > 0 && len(store.items) >= store.maxEntries {
		store.pruneExpiredLocked(now)
		for len(store.items) >= store.maxEntries {
			front := store.order.Front()
			if front == nil {
				break
			}
			oldestKey, _ := front.Value.(string)
			store.forgetLocked(oldestKey)
		}
	}
	elem := store.order.PushBack(key)
	item := item{
		value:     append([]byte(nil), value...),
		expiresAt: now.Add(ttl),
		tags:      append([]string(nil), tags...),
		elem:      elem,
	}
	store.items[key] = item
	for _, tag := range tags {
		if tag == "" {
			continue
		}
		if store.tags[tag] == nil {
			store.tags[tag] = map[string]bool{}
		}
		store.tags[tag][key] = true
	}
	return nil
}

func (store *Store) Forget(ctx context.Context, key string) error {
	if key == "" {
		return store.errs.KeyRequired
	}
	store.mu.Lock()
	store.forgetLocked(key)
	store.mu.Unlock()
	return nil
}

func (store *Store) ForgetTag(ctx context.Context, tag string) error {
	if tag == "" {
		return store.errs.KeyRequired
	}
	store.mu.Lock()
	keys := store.tags[tag]
	for key := range keys {
		store.forgetLocked(key)
	}
	delete(store.tags, tag)
	store.mu.Unlock()
	return nil
}

func (store *Store) forgetLocked(key string) {
	item, ok := store.items[key]
	if ok {
		if item.elem != nil {
			store.order.Remove(item.elem)
		}
		for _, tag := range item.tags {
			if keys := store.tags[tag]; keys != nil {
				delete(keys, key)
				if len(keys) == 0 {
					delete(store.tags, tag)
				}
			}
		}
	}
	delete(store.items, key)
}

func (store *Store) pruneHeadExpiredLocked(now time.Time, limit int) {
	for i := 0; i < limit; i++ {
		front := store.order.Front()
		if front == nil {
			return
		}
		key, _ := front.Value.(string)
		entry, ok := store.items[key]
		if !ok {
			store.order.Remove(front)
			continue
		}
		if entry.expiresAt.IsZero() || now.Before(entry.expiresAt) {
			return
		}
		store.forgetLocked(key)
	}
}

func (store *Store) pruneExpiredLocked(now time.Time) {
	for elem := store.order.Front(); elem != nil; {
		next := elem.Next()
		key, _ := elem.Value.(string)
		entry, ok := store.items[key]
		if !ok {
			store.order.Remove(elem)
		} else if !entry.expiresAt.IsZero() && !now.Before(entry.expiresAt) {
			store.forgetLocked(key)
		}
		elem = next
	}
}
