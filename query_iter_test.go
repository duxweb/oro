package oro_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	oro "github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/oro/extensions/softdelete"
	"github.com/duxweb/oro/extensions/tenant"
)

type iterCategory struct {
	oro.Model
	TenantID uint64
	Title    string
}

func (iterCategory) Define(s *oro.SchemaBuilder) {
	s.Table("iter_categories")
	s.Field("TenantID").Column("tenant_id").UnsignedBigInt()
	s.Tenant("TenantID")
	s.Field("Title").String()
}

type iterItem struct {
	oro.Model
	softdelete.SoftDeleteFields
	TenantID   uint64
	CategoryID uint64
	Name       string
	Status     string
	Hooked     bool `oro:"-"`
}

func (iterItem) Define(s *oro.SchemaBuilder) {
	s.Table("iter_items")
	s.Field("TenantID").Column("tenant_id").UnsignedBigInt()
	s.Tenant("TenantID")
	softdelete.Define(s)
	s.Field("CategoryID").Column("category_id").UnsignedBigInt()
	s.Field("Name").String()
	s.Field("Status").String()
}

func (item iterItem) Category() oro.Relation {
	return oro.BelongsTo(item, "Category", "iterCategory").
		ForeignKey("CategoryID").
		ReferenceKey("ID")
}

func (item *iterItem) AfterFind(_ context.Context, _ *oro.Hook) error {
	item.Hooked = true
	return nil
}

func openIterTestDB(t *testing.T) (*oro.DB, context.Context) {
	t.Helper()
	ctx := tenant.With(context.Background(), oro.Map{"TenantID": uint64(1)})
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
		Extensions: []oro.Extension{
			tenant.Extension(),
			softdelete.Extension(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(ctx) })
	if err := db.Register(iterCategory{}, iterItem{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	cat1, err := db.Use[iterCategory]().Create(ctx, &iterCategory{Title: "books"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 7; i++ {
		status := "active"
		if i%2 == 0 {
			status = "featured"
		}
		item, err := db.Use[iterItem]().Create(ctx, &iterItem{
			CategoryID: cat1.ID,
			Name:       "item-" + string(rune('0'+i)),
			Status:     status,
		})
		if err != nil {
			t.Fatal(err)
		}
		if i == 4 {
			// Soft-delete item-4 to verify SystemWhere soft-delete isolation.
			if _, err := db.Use[iterItem]().Where("ID", item.ID).Delete(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Insert rows for another tenant to verify SystemWhere tenant isolation.
	ctx2 := tenant.With(context.Background(), oro.Map{"TenantID": uint64(2)})
	cat2, err := db.Use[iterCategory]().Create(ctx2, &iterCategory{Title: "other-tenant"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[iterItem]().Create(ctx2, &iterItem{
		CategoryID: cat2.ID,
		Name:       "tenant2-item",
		Status:     "active",
	}); err != nil {
		t.Fatal(err)
	}
	return db, ctx
}

func TestChunkSeqFullAndEarlyBreak(t *testing.T) {
	db, ctx := openIterTestDB(t)

	var got []string
	chunks := 0
	for batch, err := range db.Use[iterItem]().OrderBy("ID").With("Category").ChunkSeq(ctx, 2) {
		if err != nil {
			t.Fatal(err)
		}
		chunks++
		for _, item := range batch {
			if !item.Hooked {
				t.Fatalf("expected AfterFind hook on %s", item.Name)
			}
			cat, err := item.Category().One[iterCategory]()
			if err != nil || cat == nil || cat.Title != "books" {
				t.Fatalf("expected preloaded Category on %s, got %#v err=%v", item.Name, cat, err)
			}
			got = append(got, item.Name)
		}
	}
	// 7 created minus 1 soft-deleted = 6 items -> 3 full chunks of 2 (plus 1 empty probe = 4 queries, 3 yielded chunks)
	if len(got) != 6 || chunks != 3 {
		t.Fatalf("expected 6 items in 3 chunks, got %d items in %d chunks: %v", len(got), chunks, got)
	}

	// Verify early break stops immediately without issuing further chunk queries.
	var selectCount atomic.Int32
	unsub := db.On(oro.BeforeSQL, func(_ context.Context, event *oro.Event) error {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(event.SQL)), "select") {
			selectCount.Add(1)
		}
		return nil
	})
	defer unsub()

	yielded := 0
	for batch, err := range db.Use[iterItem]().OrderBy("ID").ChunkSeq(ctx, 2) {
		if err != nil {
			t.Fatal(err)
		}
		yielded += len(batch)
		break
	}
	if yielded != 2 || selectCount.Load() != 1 {
		t.Fatalf("expected early break after 1 query & 2 rows, got queries=%d rows=%d", selectCount.Load(), yielded)
	}

	// Invalid size yields ErrInvalidArgument
	for _, err := range db.Use[iterItem]().ChunkSeq(ctx, 0) {
		if !errors.Is(err, oro.ErrInvalidArgument) {
			t.Fatalf("expected ErrInvalidArgument, got %v", err)
		}
	}
}

func TestChunkByIDSeqKeysetPreloadSystemWhereAndHooks(t *testing.T) {
	db, ctx := openIterTestDB(t)

	var sqls []string
	unsub := db.On(oro.BeforeSQL, func(_ context.Context, event *oro.Event) error {
		sqls = append(sqls, strings.ToLower(event.SQL))
		return nil
	})
	defer unsub()

	var names []string
	for batch, err := range db.Use[iterItem]().
		Where("Status", "active").
		OrWhere("Status", "featured").
		With("Category").
		ChunkByIDSeq(ctx, 2) {
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range batch {
			if !item.Hooked {
				t.Fatalf("expected AfterFind hook on %s", item.Name)
			}
			cat, err := item.Category().One[iterCategory]()
			if err != nil || cat == nil || cat.Title != "books" {
				t.Fatalf("expected preloaded Category on %s: %v", item.Name, err)
			}
			if item.Name == "tenant2-item" || item.Name == "item-4" {
				t.Fatalf("SystemWhere leaked row: %s", item.Name)
			}
			names = append(names, item.Name)
		}
	}
	if len(names) != 6 {
		t.Fatalf("expected 6 items, got %d: %v", len(names), names)
	}

	// Confirm keyset predicate (id > ?) was used and OFFSET was NOT used.
	sawKeyset := false
	for _, q := range sqls {
		if strings.Contains(q, "offset") {
			t.Fatalf("ChunkByIDSeq must not use OFFSET, saw SQL: %s", q)
		}
		if strings.Contains(q, `"id" > ?`) || strings.Contains(q, "id > ?") {
			sawKeyset = true
		}
	}
	if !sawKeyset {
		t.Fatalf("expected keyset predicate id > ? in SQLs: %v", sqls)
	}
}

func TestLazyByIDAndEarlyBreak(t *testing.T) {
	db, ctx := openIterTestDB(t)

	var names []string
	for item, err := range db.Use[iterItem]().LazyByID(ctx, 2) {
		if err != nil {
			t.Fatal(err)
		}
		if !item.Hooked {
			t.Fatalf("expected AfterFind hook on %s", item.Name)
		}
		names = append(names, item.Name)
		if len(names) == 3 {
			break
		}
	}
	if len(names) != 3 {
		t.Fatalf("expected 3 items before break, got %v", names)
	}
}
