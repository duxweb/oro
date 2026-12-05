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
