package oro

import (
	"context"
	"database/sql"
	"sync"
	"testing"

	_ "modernc.org/sqlite"
)

func openStmtCacheDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// stmtUsable reports whether a prepared statement is still open. A closed
// *sql.Stmt fails QueryContext with "sql: statement is closed" before touching
// the driver, so this distinguishes live from closed statements.
func stmtUsable(stmt *sql.Stmt) bool {
	rows, err := stmt.QueryContext(context.Background())
	if err != nil {
		return false
	}
	_ = rows.Close()
	return true
}

// TestStatementCacheClosesEvictedIdle proves an idle (refs==0) statement is
// actually closed when evicted — i.e. eviction does not leak prepared
// statements — and that the cache stays bounded by maxSize.
func TestStatementCacheClosesEvictedIdle(t *testing.T) {
	db := openStmtCacheDB(t)
	ctx := context.Background()
	cache := newStatementCache(2)

	e0, err := cache.acquire(ctx, db, "select 0")
	if err != nil {
		t.Fatal(err)
	}
	s0 := e0.stmt
	cache.release(e0) // refs back to 0; s0 stays cached and usable
	if !stmtUsable(s0) {
		t.Fatal("s0 should still be open while cached")
	}

	// Two more distinct queries push the cache past capacity, evicting s0.
	e1, err := cache.acquire(ctx, db, "select 1")
	if err != nil {
		t.Fatal(err)
	}
	cache.release(e1)
	e2, err := cache.acquire(ctx, db, "select 2")
	if err != nil {
		t.Fatal(err)
	}
	cache.release(e2)

	if stmtUsable(s0) {
		t.Fatal("evicted idle statement must be closed (statement leak)")
	}

	cache.mu.Lock()
	items := len(cache.items)
	listLen := 0
	for n := cache.head; n != nil; n = n.next {
		listLen++
	}
	cache.mu.Unlock()
	if items > 2 || listLen != items {
		t.Fatalf("cache must stay bounded by maxSize: items=%d listLen=%d", items, listLen)
	}
}

func TestStatementCacheLRUPreservesHotEntry(t *testing.T) {
	db := openStmtCacheDB(t)
	ctx := context.Background()
	cache := newStatementCache(2)

	hot, err := cache.acquire(ctx, db, "select 100")
	if err != nil {
		t.Fatal(err)
	}
	hotStmt := hot.stmt
	cache.release(hot)

	cold, err := cache.acquire(ctx, db, "select 200")
	if err != nil {
		t.Fatal(err)
	}
	coldStmt := cold.stmt
	cache.release(cold)

	// Touch hot entry so cold becomes LRU.
	hot2, err := cache.acquire(ctx, db, "select 100")
	if err != nil {
		t.Fatal(err)
	}
	if hot2.stmt != hotStmt {
		t.Fatal("expected hot statement hit")
	}
	cache.release(hot2)

	// Insert a 3rd distinct statement; cold must be evicted, hot must survive.
	burst, err := cache.acquire(ctx, db, "select 300")
	if err != nil {
		t.Fatal(err)
	}
	cache.release(burst)

	if stmtUsable(coldStmt) {
		t.Fatal("LRU cold statement must be evicted and closed")
	}
	if !stmtUsable(hotStmt) {
		t.Fatal("hot statement must remain cached and usable")
	}
}

func TestStatementCacheConcurrentColdPrepareSingleflight(t *testing.T) {
	db := openStmtCacheDB(t)
	ctx := context.Background()
	cache := newStatementCache(8)

	const workers = 16
	var wg sync.WaitGroup
	stmts := make([]*sql.Stmt, workers)
	errs := make([]error, workers)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			entry, err := cache.acquire(ctx, db, "select 42")
			if err != nil {
				errs[idx] = err
				return
			}
			stmts[idx] = entry.stmt
			cache.release(entry)
		}(i)
	}
	close(start)
	wg.Wait()

	var first *sql.Stmt
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if stmts[i] == nil {
			t.Fatalf("worker %d got nil stmt", i)
		}
		if first == nil {
			first = stmts[i]
		} else if stmts[i] != first {
			t.Fatalf("worker %d got different *sql.Stmt; expected singleflight sharing", i)
		}
	}
}

// TestStatementCacheDefersCloseWhileInFlight proves a statement evicted while
// still referenced is not closed out from under its user (no use-after-close),
// and is closed by the last release.
func TestStatementCacheDefersCloseWhileInFlight(t *testing.T) {
	db := openStmtCacheDB(t)
	ctx := context.Background()
	cache := newStatementCache(1)

	e0, err := cache.acquire(ctx, db, "select 0") // refs = 1, in flight
	if err != nil {
		t.Fatal(err)
	}
	s0 := e0.stmt

	// A second distinct query evicts s0 while it is still referenced.
	e1, err := cache.acquire(ctx, db, "select 1")
	if err != nil {
		t.Fatal(err)
	}
	cache.release(e1)

	if !stmtUsable(s0) {
		t.Fatal("in-flight evicted statement must stay open until released")
	}

	cache.release(e0) // last reference released -> now closed
	if stmtUsable(s0) {
		t.Fatal("evicted statement must be closed after its last release")
	}
}

// TestStatementCacheCloseClosesAll proves teardown closes every cached
// statement.
func TestStatementCacheCloseClosesAll(t *testing.T) {
	db := openStmtCacheDB(t)
	ctx := context.Background()
	cache := newStatementCache(4)

	e0, err := cache.acquire(ctx, db, "select 0")
	if err != nil {
		t.Fatal(err)
	}
	s0 := e0.stmt
	cache.release(e0)
	e1, err := cache.acquire(ctx, db, "select 1")
	if err != nil {
		t.Fatal(err)
	}
	s1 := e1.stmt
	cache.release(e1)

	if err := cache.close(); err != nil {
		t.Fatal(err)
	}
	if stmtUsable(s0) || stmtUsable(s1) {
		t.Fatal("close() must close all cached statements")
	}

	cache.mu.Lock()
	items := len(cache.items)
	cache.mu.Unlock()
	if items != 0 {
		t.Fatalf("close() must clear the cache, got %d items", items)
	}
}
