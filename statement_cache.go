package oro

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
)

// statementCache is a bounded LRU cache of prepared statements with reference
// counting and singleflight deduplication for concurrent cold prepares. A
// statement evicted while still in flight is not closed immediately (which
// would race a concurrent execution into "statement is closed"); instead it is
// marked and closed by the last in-flight user.
type statementCache struct {
	mu       sync.Mutex
	maxSize  int
	items    map[string]*cachedStatement
	head     *cachedStatement // most recently used
	tail     *cachedStatement // least recently used
	inflight map[string]*inflightPrepare
}

type cachedStatement struct {
	key     string
	stmt    *sql.Stmt
	refs    atomic.Int32
	evicted atomic.Bool
	closed  atomic.Bool
	prev    *cachedStatement
	next    *cachedStatement
}

type inflightPrepare struct {
	done chan struct{}
	err  error
}

func newStatementCache(maxSize int) *statementCache {
	if maxSize <= 0 {
		return nil
	}
	return &statementCache{
		maxSize:  maxSize,
		items:    make(map[string]*cachedStatement, maxSize),
		inflight: make(map[string]*inflightPrepare),
	}
}

// acquire returns a cached prepared statement entry that the caller MUST pass
// to release once it has finished issuing the query/exec. Returns (nil, nil)
// when the cache is disabled so callers can fall back to an unprepared call.
func (cache *statementCache) acquire(ctx context.Context, db *sql.DB, query string) (*cachedStatement, error) {
	if cache == nil || db == nil || query == "" {
		return nil, nil
	}

	for {
		cache.mu.Lock()
		if entry, ok := cache.items[query]; ok {
			entry.refs.Add(1)
			cache.moveToFrontLocked(entry)
			cache.mu.Unlock()
			return entry, nil
		}
		if flight, ok := cache.inflight[query]; ok {
			cache.mu.Unlock()
			select {
			case <-flight.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if flight.err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if errors.Is(flight.err, context.Canceled) || errors.Is(flight.err, context.DeadlineExceeded) {
					continue
				}
				return nil, flight.err
			}
			continue
		}

		flight := &inflightPrepare{done: make(chan struct{})}
		cache.inflight[query] = flight
		cache.mu.Unlock()

		stmt, err := db.PrepareContext(ctx, query)
		if err != nil {
			cache.mu.Lock()
			delete(cache.inflight, query)
			flight.err = err
			close(flight.done)
			cache.mu.Unlock()
			return nil, err
		}

		cache.mu.Lock()
		delete(cache.inflight, query)
		if entry, ok := cache.items[query]; ok {
			entry.refs.Add(1)
			cache.moveToFrontLocked(entry)
			close(flight.done)
			cache.mu.Unlock()
			_ = stmt.Close()
			return entry, nil
		}
		entry := &cachedStatement{key: query, stmt: stmt}
		entry.refs.Store(1)
		toClose := cache.evictLocked()
		cache.items[query] = entry
		cache.pushFrontLocked(entry)
		close(flight.done)
		cache.mu.Unlock()

		for _, evictedStmt := range toClose {
			_ = evictedStmt.Close()
		}
		return entry, nil
	}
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

func (cache *statementCache) pushFrontLocked(entry *cachedStatement) {
	entry.prev = nil
	entry.next = cache.head
	if cache.head != nil {
		cache.head.prev = entry
	} else {
		cache.tail = entry
	}
	cache.head = entry
}

func (cache *statementCache) removeLocked(entry *cachedStatement) {
	if entry.prev != nil {
		entry.prev.next = entry.next
	} else {
		cache.head = entry.next
	}
	if entry.next != nil {
		entry.next.prev = entry.prev
	} else {
		cache.tail = entry.prev
	}
	entry.prev = nil
	entry.next = nil
}

func (cache *statementCache) moveToFrontLocked(entry *cachedStatement) {
	if cache.head == entry {
		return
	}
	cache.removeLocked(entry)
	cache.pushFrontLocked(entry)
}

// evictLocked drops least-recently-used entries until there is room for one
// more and returns any statements that can be closed immediately after
// unlocking.
func (cache *statementCache) evictLocked() []*sql.Stmt {
	var toClose []*sql.Stmt
	for len(cache.items) >= cache.maxSize && cache.maxSize > 0 && cache.tail != nil {
		oldest := cache.tail
		cache.removeLocked(oldest)
		delete(cache.items, oldest.key)
		oldest.evicted.Store(true)
		if oldest.refs.Load() <= 0 && oldest.closed.CompareAndSwap(false, true) && oldest.stmt != nil {
			toClose = append(toClose, oldest.stmt)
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
		entry.prev = nil
		entry.next = nil
		entries = append(entries, entry)
	}
	cache.items = make(map[string]*cachedStatement, cache.maxSize)
	cache.head = nil
	cache.tail = nil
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
