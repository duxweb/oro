package oro_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	oro "github.com/duxweb/oro"
	orosqlite "github.com/duxweb/oro/driver/sqlite"
)

type regSimple struct {
	oro.Model
	Name string
}

func (regSimple) Define(s *oro.SchemaBuilder) {
	s.Table("reg_simples")
	s.Field("Name").String()
}

type regParent struct {
	oro.Model
	Name string
}

func (regParent) Define(s *oro.SchemaBuilder) {
	s.Table("reg_parents")
	s.Field("Name").String()
}

func (p regParent) Profile() oro.Relation {
	return oro.HasOne(p, "Profile", "regProfile").
		ForeignKey("ParentID").
		ReferenceKey("ID")
}

type regProfile struct {
	oro.Model
	ParentID uint64
	Bio      string
}

func (regProfile) Define(s *oro.SchemaBuilder) {
	s.Table("reg_profiles")
	s.Field("ParentID").Uint()
	s.Field("Bio").String()
}

type regHiddenItem struct {
	oro.Model
	Code   string
	Secret string
}

func (regHiddenItem) Define(s *oro.SchemaBuilder) {
	s.Table("reg_hidden_items")
	s.Field("Code").String().Unique()
	s.Field("Secret").String().Hidden()
}

func TestCloneOnWriteSliceAliasingAndDefaultExprs(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Pool:                   oro.PoolConfig{MaxOpenConns: 1},
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: orosqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	if err := db.Register(regHiddenItem{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if _, err := db.Use[regHiddenItem]().Create(ctx, &regHiddenItem{
			Code:   fmt.Sprintf("K%d", i),
			Secret: fmt.Sprintf("S%d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Build a base query with 2 conditions so slice cap > len (typical growth).
	base := db.Use[regHiddenItem]().Where("ID", ">", uint64(0)).Where("Code", "!=", "NONE")
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for g := 0; g < 8; g++ {
		code := fmt.Sprintf("K%d", g%4)
		wantSecret := fmt.Sprintf("S%d", g%4)
		includeSecret := g%2 == 0
		wg.Add(1)
		go func() {
			defer wg.Done()
			q := base.Where("Code", code)
			if includeSecret {
				q = q.SelectHidden("Secret")
			}
			got, err := q.First(ctx)
			if err != nil {
				errs <- err
				return
			}
			if got == nil || got.Code != code {
				errs <- fmt.Errorf("got %+v, want code %s", got, code)
				return
			}
			if includeSecret && got.Secret != wantSecret {
				errs <- fmt.Errorf("expected secret %s, got %q", wantSecret, got.Secret)
			}
			if !includeSecret && got.Secret != "" {
				errs <- fmt.Errorf("hidden field leaked into default select: %q", got.Secret)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestSerializeSharedPointerAndCycleSafety(t *testing.T) {
	type sharedNode struct {
		Name string      `json:"name"`
		Next *sharedNode `json:"next,omitempty"`
	}
	type holder struct {
		Title  string      `json:"title"`
		Shared *sharedNode `json:"shared"`
	}

	leaf := &sharedNode{Name: "common"}
	items := []*holder{
		{Title: "first", Shared: leaf},
		{Title: "second", Shared: leaf},
	}
	serialized := oro.Serialize(items).([]any)
	if len(serialized) != 2 {
		t.Fatalf("expected 2 items, got %d", len(serialized))
	}
	for i, raw := range serialized {
		m := raw.(oro.Map)
		sh, ok := m["shared"].(oro.Map)
		if !ok || sh["name"] != "common" {
			t.Fatalf("item %d lost shared pointer: %#v", i, m["shared"])
		}
	}

	// True cycle must still terminate cleanly.
	a := &sharedNode{Name: "a"}
	b := &sharedNode{Name: "b", Next: a}
	a.Next = b
	cyc := oro.Serialize(a).(oro.Map)
	if cyc["name"] != "a" {
		t.Fatalf("unexpected cycle root: %#v", cyc)
	}
}

func TestSerializeEmptyHasOneIsNil(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Pool:                   oro.PoolConfig{MaxOpenConns: 1},
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: orosqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	if err := db.Register(regParent{}, regProfile{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[regParent]().Create(ctx, &regParent{Name: "solo"}); err != nil {
		t.Fatal(err)
	}

	got, err := db.Use[regParent]().With("Profile").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	serialized := oro.Serialize(got).(oro.Map)
	val, exists := serialized["profile"]
	if !exists {
		t.Fatalf("expected profile key in serialized output: %#v", serialized)
	}
	if val != nil {
		b, _ := json.Marshal(val)
		t.Fatalf("expected empty HasOne to serialize as nil/null, got %s", string(b))
	}
}

func TestSavepointUniqueNamesAndExpiredContextRollback(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Pool:                   oro.PoolConfig{MaxOpenConns: 1},
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: orosqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	if err := db.Register(regSimple{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	// Sibling savepoints must not collide.
	err = db.Transaction(ctx, func(tx *oro.DB) error {
		if _, err := tx.Use[regSimple]().Create(ctx, &regSimple{Name: "outer"}); err != nil {
			return err
		}
		sp1, err := tx.Savepoint(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Use[regSimple]().Create(ctx, &regSimple{Name: "sp1"}); err != nil {
			return err
		}
		sp2, err := tx.Savepoint(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Use[regSimple]().Create(ctx, &regSimple{Name: "sp2"}); err != nil {
			return err
		}
		// Roll back sp2 with an already-canceled context; must still succeed.
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		if err := sp2.Rollback(canceledCtx); err != nil {
			return fmt.Errorf("sp2 rollback with canceled ctx failed: %w", err)
		}
		if err := sp1.Release(ctx); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	rows, err := db.Use[regSimple]().OrderBy("ID").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Name != "outer" || rows[1].Name != "sp1" {
		t.Fatalf("unexpected rows after sibling savepoints: %+v", rows)
	}
}

type captureLogger struct {
	count atomic.Int64
}

func (l *captureLogger) Log(_ context.Context, _ oro.LogEvent) {
	l.count.Add(1)
}

func TestDirectModelScanCallsLogger(t *testing.T) {
	ctx := context.Background()
	logger := &captureLogger{}
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Logger:                 logger,
		LogLevel:               oro.LogLevelDebug,
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: orosqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	if err := db.Register(regSimple{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[regSimple]().Create(ctx, &regSimple{Name: "logged"}); err != nil {
		t.Fatal(err)
	}

	before := logger.count.Load()
	got, err := db.Use[regSimple]().Where("Name", "logged").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("expected row")
	}
	if logger.count.Load() <= before {
		t.Fatalf("expected direct model scan to emit log event, count stayed at %d", before)
	}
}

func TestNonReturningCreateReadbackUsesPrimary(t *testing.T) {
	ctx := context.Background()
	// Primary and Read are separate in-memory SQLite DBs; Read lacks the newly inserted row.
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Connections: map[string]oro.ConnectionConfig{
			"default": {
				Driver: orosqlite.Open(":memory:", orosqlite.DisableReturning()),
				Reads:  []oro.Driver{orosqlite.Open(":memory:")},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	if err := db.Register(regSimple{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	created, err := db.Use[regSimple]().Create(ctx, &regSimple{Name: "primary-only"})
	if err != nil {
		t.Fatalf("expected non-returning readback to read from primary, got: %v", err)
	}
	if created.ID == 0 || created.Name != "primary-only" {
		t.Fatalf("unexpected created model: %+v", created)
	}
}

func TestSQLiteErrorTranslation(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Pool:                   oro.PoolConfig{MaxOpenConns: 1},
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: orosqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	if err := db.Register(regHiddenItem{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Use[regHiddenItem]().Create(ctx, &regHiddenItem{Code: "DUP", Secret: "a"}); err != nil {
		t.Fatal(err)
	}
	_, err = db.Use[regHiddenItem]().Create(ctx, &regHiddenItem{Code: "DUP", Secret: "b"})
	if !errors.Is(err, oro.ErrConflict) {
		t.Fatalf("expected oro.ErrConflict for duplicate unique insert, got: %v", err)
	}
}
