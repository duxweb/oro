package oro_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	oro "github.com/duxweb/oro"
	orosqlite "github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/oro/extensions/tenant"
	"github.com/duxweb/oro/internal/sqldialect"
)

type customScanTag string

func (t *customScanTag) Scan(src any) error {
	if src == nil {
		*t = ""
		return nil
	}
	switch v := src.(type) {
	case string:
		*t = customScanTag("scanned:" + v)
	case []byte:
		*t = customScanTag("scanned:" + string(v))
	default:
		*t = customScanTag(fmt.Sprint(v))
	}
	return nil
}

type phase2ScanRow struct {
	oro.Model
	Name      string
	Count     int
	Score     float64
	Active    bool
	Payload   []byte
	Note      oro.Null[string]
	OptCount  oro.Null[int64]
	OptTime   oro.Null[time.Time]
	CustomTag customScanTag
	SQLNull   sql.NullString
}

func (phase2ScanRow) Define(s *oro.SchemaBuilder) {
	s.Table("phase2_scan_rows")
	s.Field("Name").String()
	s.Field("Count").Int()
	s.Field("Score").Double()
	s.Field("Active").Bool()
	s.Field("Payload").Binary().Nullable()
	s.Field("Note").String().Nullable()
	s.Field("OptCount").BigInt().Nullable()
	s.Field("OptTime").Timestamp().Nullable()
	s.Field("CustomTag").String().Nullable()
	s.Field("SQLNull").String().Nullable()
}

func TestPhase2DirectTypedScanAndNullReset(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: orosqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)

	if err := db.Register(phase2ScanRow{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 8, 10, 20, 30, 0, time.UTC)
	_, err = db.Raw(
		`insert into "phase2_scan_rows" ("name", "count", "score", "active", "payload", "note", "opt_count", "opt_time", "custom_tag", "sql_null", "created_at", "updated_at") values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"row1", 42, 3.5, 1, []byte("abc"), "hello", int64(99), now, "tag1", "ok", now, now,
	).Exec(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Raw(
		`insert into "phase2_scan_rows" ("name", "count", "score", "active", "payload", "note", "opt_count", "opt_time", "custom_tag", "sql_null", "created_at", "updated_at") values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"row2", -7, 0.0, 0, nil, nil, nil, nil, nil, nil, now, now,
	).Exec(ctx)
	if err != nil {
		t.Fatal(err)
	}

	rows, err := db.Use[phase2ScanRow]().OrderBy("ID").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}

	r1 := rows[0]
	if r1.Name != "row1" || r1.Count != 42 || r1.Score != 3.5 || !r1.Active || string(r1.Payload) != "abc" {
		t.Fatalf("unexpected row1 primitives: %+v", r1)
	}
	if !r1.Note.Valid || r1.Note.Value != "hello" || !r1.OptCount.Valid || r1.OptCount.Value != 99 || !r1.OptTime.Valid {
		t.Fatalf("unexpected row1 nullables: %+v", r1)
	}
	if r1.CustomTag != "scanned:tag1" || !r1.SQLNull.Valid || r1.SQLNull.String != "ok" {
		t.Fatalf("unexpected row1 scanners: %+v", r1)
	}

	r2 := rows[1]
	if r2.Name != "row2" || r2.Count != -7 || r2.Active || r2.Payload != nil {
		t.Fatalf("unexpected row2 primitives: %+v", r2)
	}
	if r2.Note.Valid || r2.OptCount.Valid || r2.OptTime.Valid || r2.CustomTag != "" || r2.SQLNull.Valid {
		t.Fatalf("expected NULL fields to be reset on row2: %+v", r2)
	}
}

type phase2TenantItem struct {
	oro.Model
	TenantID uint64
	Title    string
}

func (phase2TenantItem) Define(s *oro.SchemaBuilder) {
	s.Table("phase2_tenant_items")
	s.Tenant("TenantID")
	s.Field("TenantID").UnsignedBigInt()
	s.Field("Title").String()
}

func TestPhase2TenantFastBatchCreateMany(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Extensions:             []oro.Extension{tenant.Extension()},
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: orosqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)

	if err := db.Register(phase2TenantItem{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	// Missing tenant must fail with ErrTenantRequired even on batch fast path.
	_, err = db.Use[phase2TenantItem]().CreateMany(ctx, []*phase2TenantItem{{Title: "no-tenant"}})
	if !errors.Is(err, oro.ErrTenantRequired) {
		t.Fatalf("expected ErrTenantRequired, got %v", err)
	}

	// Tenant-scoped batch insert should inject TenantID=7 for all rows.
	t7 := tenant.Use(db, oro.Map{"TenantID": uint64(7)})
	items := []*phase2TenantItem{
		{TenantID: 999, Title: "a"},
		{TenantID: 0, Title: "b"},
		{TenantID: 1, Title: "c"},
	}
	res, err := t7.Use[phase2TenantItem]().CreateMany(ctx, items)
	if err != nil {
		t.Fatal(err)
	}
	if res.RowsAffected != 3 {
		t.Fatalf("expected 3 rows affected, got %d", res.RowsAffected)
	}

	// Tenant 7 sees all 3 rows; Tenant 8 sees 0 rows.
	got7, err := t7.Use[phase2TenantItem]().OrderBy("ID").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got7) != 3 {
		t.Fatalf("expected 3 rows for tenant 7, got %d", len(got7))
	}
	for _, row := range got7 {
		if row.TenantID != 7 {
			t.Fatalf("expected TenantID=7, got %d", row.TenantID)
		}
	}

	t8 := tenant.Use(db, oro.Map{"TenantID": uint64(8)})
	got8, err := t8.Use[phase2TenantItem]().Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got8) != 0 {
		t.Fatalf("expected 0 rows for tenant 8, got %d", len(got8))
	}
}

func TestPhase2SyncerSkipsNoOpSnapshotAndBatchesInsert(t *testing.T) {
	ctx := context.Background()
	var snapshotInserts atomic.Int64
	var snapshotDeletes atomic.Int64

	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Logger: oro.LoggerFunc(func(_ context.Context, event oro.LogEvent) {
			sqlLower := strings.ToLower(event.SQL)
			if strings.Contains(sqlLower, "oro_schema") {
				if strings.HasPrefix(sqlLower, "insert into") {
					snapshotInserts.Add(1)
				} else if strings.HasPrefix(sqlLower, "delete from") {
					snapshotDeletes.Add(1)
				}
			}
		}),
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: orosqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)

	if err := db.Register(phase2ScanRow{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	// First sync should batch all columns into a single INSERT into oro_schema.
	if got := snapshotInserts.Load(); got != 1 {
		t.Fatalf("expected 1 batched snapshot INSERT on first sync, got %d", got)
	}

	// Second sync with 0 schema changes must skip rewriting oro_schema entirely.
	snapshotInserts.Store(0)
	snapshotDeletes.Store(0)
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if snapshotInserts.Load() != 0 || snapshotDeletes.Load() != 0 {
		t.Fatalf("expected 0 snapshot writes on no-op sync, got inserts=%d deletes=%d", snapshotInserts.Load(), snapshotDeletes.Load())
	}
}

type phase2Author struct {
	oro.Model
	Name string
}

func (phase2Author) Define(s *oro.SchemaBuilder) {
	s.Table("phase2_authors")
	s.Field("Name").String()
}

func (author phase2Author) Books() oro.Relation {
	return oro.HasMany(author, "Books", "phase2Book").ForeignKey("AuthorID").ReferenceKey("ID")
}

type phase2Book struct {
	oro.Model
	AuthorID uint64
	Title    string
}

func (phase2Book) Define(s *oro.SchemaBuilder) {
	s.Table("phase2_books")
	s.Field("AuthorID").UnsignedBigInt()
	s.Field("Title").String()
}

func BenchmarkPhase2CreateManyTenant100(b *testing.B) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Extensions:             []oro.Extension{tenant.Extension()},
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: orosqlite.Open(":memory:")},
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close(ctx)
	if err := db.Register(phase2TenantItem{}); err != nil {
		b.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		b.Fatal(err)
	}
	tdb := tenant.Use(db, oro.Map{"TenantID": uint64(42)})

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		batch := make([]*phase2TenantItem, 100)
		for j := range batch {
			batch[j] = &phase2TenantItem{Title: "item"}
		}
		if _, err := tdb.Use[phase2TenantItem]().CreateMany(ctx, batch); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPhase2PreloadHasMany(b *testing.B) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: orosqlite.Open(":memory:")},
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close(ctx)
	if err := db.Register(phase2Author{}, phase2Book{}); err != nil {
		b.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		b.Fatal(err)
	}

	authors := make([]*phase2Author, 50)
	for i := range authors {
		authors[i] = &phase2Author{Name: fmt.Sprintf("Author %d", i)}
	}
	if _, err := db.Use[phase2Author]().CreateMany(ctx, authors); err != nil {
		b.Fatal(err)
	}
	books := make([]*phase2Book, 0, 250)
	for _, a := range authors {
		for j := 0; j < 5; j++ {
			books = append(books, &phase2Book{AuthorID: a.ID, Title: "Book"})
		}
	}
	if _, err := db.Use[phase2Book]().CreateMany(ctx, books); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		loaded, err := db.Use[phase2Author]().With("Books").OrderBy("ID").Get(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(loaded) != 50 {
			b.Fatalf("expected 50 authors, got %d", len(loaded))
		}
	}
}

func BenchmarkPhase2CompileSelect(b *testing.B) {
	compiler := sqldialect.New(sqldialect.Profile{
		Name:      "sqlite",
		QuoteChar: `"`,
	})
	limit := 20
	offset := 40
	stmt := oro.SelectAST{
		Table: "perf_products",
		Select: []oro.SelectExpr{
			{Expr: "id"},
			{Expr: "code"},
			{Expr: "name"},
			{Expr: "price"},
		},
		Where: []oro.Condition{
			{Field: "price", Op: ">=", Value: 100},
			{Field: "code", Op: "=", Value: "P000001"},
		},
		Order:  []oro.OrderExpr{{Expr: "id"}},
		Limit:  &limit,
		Offset: &offset,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		compiled, err := compiler.CompileSelect(stmt)
		if err != nil {
			b.Fatal(err)
		}
		if compiled.SQL == "" {
			b.Fatal("empty sql")
		}
	}
}
