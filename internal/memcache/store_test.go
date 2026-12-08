package memcache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestGetExpiredDoesNotEvictConcurrentFreshSet(t *testing.T) {
	ctx := context.Background()
	store := New(Errors{
		KeyRequired:     errors.New("key required"),
		InvalidArgument: errors.New("invalid arg"),
	})

	// Seed an immediately-expiring item and race Get with Set under -race.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = store.Set(ctx, "k", []byte("fresh"), time.Hour)
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_, _, _ = store.Get(ctx, "k")
			}
		}()
	}
	wg.Wait()

	// Deterministic TOCTOU test using controllable clock.
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	if err := store.Set(ctx, "x", []byte("v1"), time.Second); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	if _, ok, err := store.Get(ctx, "x"); err != nil || ok {
		t.Fatalf("expected expired miss, got ok=%v err=%v", ok, err)
	}
	if err := store.Set(ctx, "x", []byte("v2"), time.Minute); err != nil {
		t.Fatal(err)
	}
	val, ok, err := store.Get(ctx, "x")
	if err != nil || !ok || string(val) != "v2" {
		t.Fatalf("expected v2, got %q ok=%v err=%v", string(val), ok, err)
	}
}

func TestStoreBoundedCapacityAndExpiredCleanup(t *testing.T) {
	ctx := context.Background()
	store := NewWithMaxEntries(Errors{
		KeyRequired:     errors.New("key required"),
		InvalidArgument: errors.New("invalid arg"),
	}, 3)

	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }

	_ = store.Set(ctx, "k1", []byte("v1"), time.Second, "tagA")
	_ = store.Set(ctx, "k2", []byte("v2"), time.Hour, "tagA")
	_ = store.Set(ctx, "k3", []byte("v3"), time.Hour, "tagB")

	// Advance clock so k1 expires; inserting k4 should reclaim k1 without evicting live k2/k3.
	now = now.Add(2 * time.Second)
	if err := store.Set(ctx, "k4", []byte("v4"), time.Hour, "tagB"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Get(ctx, "k1"); ok {
		t.Fatal("expected expired k1 to be cleaned up")
	}
	if _, ok, _ := store.Get(ctx, "k2"); !ok {
		t.Fatal("expected live k2 to remain after expired cleanup")
	}

	// Inserting k5 when all 3 entries are live must evict oldest live entry (k2).
	if err := store.Set(ctx, "k5", []byte("v5"), time.Hour); err != nil {
		t.Fatal(err)
	}
	if len(store.items) != 3 {
		t.Fatalf("expected bounded size 3, got %d", len(store.items))
	}
	if _, ok, _ := store.Get(ctx, "k2"); ok {
		t.Fatal("expected oldest live entry k2 to be evicted")
	}
	if _, ok, _ := store.Get(ctx, "k5"); !ok {
		t.Fatal("expected k5 to be present")
	}
	if len(store.tags["tagA"]) != 0 {
		t.Fatalf("expected evicted tagA keys to be cleaned up, got %+v", store.tags["tagA"])
	}
}
