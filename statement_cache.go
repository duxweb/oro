package oro

import (
	"context"
	"database/sql"
	"sync"
	"sync/atomic"
)

// statementCache is a bounded FIFO cache of prepared statements with reference
// counting. A statement evicted while still in flight is not closed immediately
// (which would race a concurrent execution into "statement is closed"); instead
// it is marked and closed by the last in-flight user. This avoids both the
// use-after-close race and leaking evicted statements.
type statementCache struct {
	mu      sync.RWMutex
	maxSize int
	items   map[string]*cachedStatement
	ring    []string
	head    int
	count   int
}

type cachedStatement struct {
	stmt    *sql.Stmt
	refs    atomic.Int32
	evicted atomic.Bool
	closed  atomic.Bool
}

func newStatementCache(maxSize int) *statementCache {
	if maxSize <= 0 {
		return nil
	}
	return &statementCache{
		maxSize: maxSize,
		items:   make(map[string]*cachedStatement, maxSize),
		ring:    make([]string, maxSize),
	}
}

// acquire returns a cached prepared statement entry that the caller MUST pass
// to release once it has finished issuing the query/exec. Returns (nil, nil)
// when the cache is disabled so callers can fall back to an unprepared call.
func (cache *statementCache) acquire(ctx context.Context, db *sql.DB, query string) (*cachedStatement, error) {
	if cache == nil || db == nil || query == "" {
		return nil, nil
	}

	cache.mu.RLock()
	if entry, ok := cache.items[query]; ok {
		entry.refs.Add(1)
		cache.mu.RUnlock()
		return entry, nil
	}
	cache.mu.RUnlock()

	stmt, err := db.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}

	cache.mu.Lock()
	if entry, ok := cache.items[query]; ok {
		// Lost a race: another goroutine cached the same statement first.
		entry.refs.Add(1)
		cache.mu.Unlock()
		_ = stmt.Close()
		return entry, nil
	}
	entry := &cachedStatement{stmt: stmt}
	entry.refs.Store(1)
	toClose := cache.evictLocked()
	cache.items[query] = entry
	tail := (cache.head + cache.count) % cache.maxSize
	cache.ring[tail] = query
	cache.count++
	cache.mu.Unlock()

	for _, evictedStmt := range toClose {
		_ = evictedStmt.Close()
	}
	return entry, nil
}

func (cache *statementCache) release(entry *cachedStatement) {
	if entry == nil {
		return
	}
	if entry.refs.Add(-1) <= 0 && entry.evicted.Load() {
		if entry.closed.CompareAndSwap(false, true) && entry.stmt != nil {
			_ = entry.stmt.Close()
		}
	}
}

// evictLocked drops oldest entries until there is room for one more and returns
// any statements that can be closed immediately after unlocking.
func (cache *statementCache) evictLocked() []*sql.Stmt {
	var toClose []*sql.Stmt
	for cache.count >= cache.maxSize && cache.maxSize > 0 {
		oldest := cache.ring[cache.head]
		cache.ring[cache.head] = ""
		cache.head++
		if cache.head == cache.maxSize {
			cache.head = 0
		}
		cache.count--
		entry, ok := cache.items[oldest]
		if !ok {
			continue
		}
		delete(cache.items, oldest)
		entry.evicted.Store(true)
		if entry.refs.Load() <= 0 && entry.closed.CompareAndSwap(false, true) && entry.stmt != nil {
			toClose = append(toClose, entry.stmt)
		}
	}
	return toClose
}

func (cache *statementCache) close() error {
	if cache == nil {
		return nil
	}
	cache.mu.Lock()
	entries := make([]*cachedStatement, 0, len(cache.items))
	for _, entry := range cache.items {
		entries = append(entries, entry)
	}
	cache.items = make(map[string]*cachedStatement, cache.maxSize)
	clear(cache.ring)
	cache.head = 0
	cache.count = 0
	cache.mu.Unlock()

	var closeErr error
	for _, entry := range entries {
		if entry == nil || entry.stmt == nil {
			continue
		}
		entry.evicted.Store(true)
		if entry.closed.CompareAndSwap(false, true) {
			if err := entry.stmt.Close(); err != nil && closeErr == nil {
				closeErr = err
			}
		}
	}
	return closeErr
}
