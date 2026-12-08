package oro_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	oro "github.com/duxweb/oro"
	orosqlite "github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/oro/extensions/tenant"
	"github.com/duxweb/oro/internal/sqldialect"
)

type phase4Author struct {
	oro.Model
	TenantID uint64
	Name     string
}

func (phase4Author) Define(s *oro.SchemaBuilder) {
	s.Table("phase4_authors")
	s.Field("TenantID").UnsignedBigInt()
	s.Field("Name").String()
}

func (a phase4Author) Books() oro.Relation {
	return oro.HasMany(a, "Books", "phase4Book").ForeignKey("AuthorID").ReferenceKey("ID")
}

func (a phase4Author) Profile() oro.Relation {
	return oro.HasOne(a, "Profile", "phase4Profile").ForeignKey("AuthorID").ReferenceKey("ID")
}

type phase4Profile struct {
	oro.Model
	AuthorID oro.Null[uint64]
	Bio      string
}

func (phase4Profile) Define(s *oro.SchemaBuilder) {
	s.Table("phase4_profiles")
	s.Field("AuthorID").UnsignedBigInt().Nullable()
	s.Field("Bio").String()
}

type phase4Book struct {
	oro.Model
	TenantID  uint64
	AuthorID  uint64
	Title     string
	Version   int64
	DeletedAt oro.Null[time.Time]
}

func (phase4Book) Define(s *oro.SchemaBuilder) {
	s.Table("phase4_books")
	s.Field("TenantID").UnsignedBigInt()
	s.Field("AuthorID").UnsignedBigInt()
	s.Field("Title").String()
	s.Field("Version").BigInt().OptimisticLock()
	s.Field("DeletedAt").SoftDelete()
}

func (b phase4Book) Author() oro.Relation {
	return oro.BelongsTo(b, "Author", "phase4Author").ForeignKey("AuthorID").ReferenceKey("ID")
}

func (b phase4Book) Tags() oro.Relation {
	return oro.ManyToMany(b, "Tags", "phase4Tag").
		Through("phase4_book_tags").
		SourceForeignKey("BookID").
		TargetForeignKey("TagID")
}

type phase4Tag struct {
	oro.Model
	Name string
}

func (phase4Tag) Define(s *oro.SchemaBuilder) {
	s.Table("phase4_tags")
	s.Field("Name").String()
}

type phase4BookTag struct {
	oro.Model
	BookID uint64
	TagID  uint64
}

func (phase4BookTag) Define(s *oro.SchemaBuilder) {
	s.Table("phase4_book_tags")
	s.Field("BookID").UnsignedBigInt()
	s.Field("TagID").UnsignedBigInt()
}

func TestPhase4StructuralSystemWhereCompilation(t *testing.T) {
	compiler := sqldialect.New(sqldialect.Profile{
		Name:                 "pgsql",
		QuoteChar:            `"`,
		NumberedPlaceholders: true,
	})

	sel, err := compiler.CompileSelect(oro.SelectAST{
		Table: "orders",
		Where: []oro.Condition{
			{Bool: "and", Field: "code", Op: "=", Value: "A1"},
			{Bool: "or", Field: "code", Op: "=", Value: "B2"},
		},
		SystemWhere: []oro.Condition{
			{Bool: "and", Field: "tenant_id", Op: "=", Value: 7},
			{Bool: "and", Field: "deleted_at", Op: "is null"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantWhere := `where ("code" = $1 or "code" = $2) and ("tenant_id" = $3 and "deleted_at" is null)`
	if !strings.Contains(sel.SQL, wantWhere) {
		t.Fatalf("unexpected select SQL:\ngot:  %s\nwant substring: %s", sel.SQL, wantWhere)
	}
	if len(sel.Args) != 3 || sel.Args[0] != "A1" || sel.Args[1] != "B2" || sel.Args[2] != 7 {
		t.Fatalf("unexpected select args: %#v", sel.Args)
	}

	upd, err := compiler.CompileUpdate(oro.UpdateAST{
		Table:  "orders",
		Values: oro.Map{"status": "done"},
		Where: []oro.Condition{
			{Bool: "and", Field: "code", Op: "=", Value: "A1"},
			{Bool: "or", Field: "code", Op: "=", Value: "B2"},
		},
		SystemWhere: []oro.Condition{
			{Bool: "and", Field: "tenant_id", Op: "=", Value: 7},
			{Bool: "and", Field: "version", Op: "=", Value: 2},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantUpdWhere := `where ("code" = $2 or "code" = $3) and ("tenant_id" = $4 and "version" = $5)`
	if !strings.Contains(upd.SQL, wantUpdWhere) {
		t.Fatalf("unexpected update SQL:\ngot:  %s\nwant substring: %s", upd.SQL, wantUpdWhere)
	}
	if len(upd.Args) != 5 || upd.Args[0] != "done" || upd.Args[3] != 7 || upd.Args[4] != 2 {
		t.Fatalf("unexpected update args: %#v", upd.Args)
	}

	del, err := compiler.CompileDelete(oro.DeleteAST{
		Table: "orders",
		Where: []oro.Condition{
			{Bool: "and", Field: "code = ? or code = ?", Op: "raw", Value: []any{"A1", "B2"}},
		},
		SystemWhere: []oro.Condition{
			{Bool: "and", Field: "tenant_id", Op: "=", Value: 7},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantDelWhere := `where (code = $1 or code = $2) and ("tenant_id" = $3)`
	if !strings.Contains(del.SQL, wantDelWhere) {
		t.Fatalf("unexpected delete SQL:\ngot:  %s\nwant substring: %s", del.SQL, wantDelWhere)
	}
	if len(del.Args) != 3 || del.Args[2] != 7 {
		t.Fatalf("unexpected delete args: %#v", del.Args)
	}
}

func TestPhase4DirectPreloadRelationsAndScopes(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: orosqlite.Open(":memory:")},
		},
		Extensions: []oro.Extension{
			tenant.Extension(tenant.Fields("TenantID")),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	if err := db.Register(phase4Author{}, phase4Profile{}, phase4Book{}, phase4Tag{}, phase4BookTag{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	ctx1 := tenant.With(ctx, oro.Map{"TenantID": uint64(1)})
	ctx2 := tenant.With(ctx, oro.Map{"TenantID": uint64(2)})

	a1, err := db.Use[phase4Author]().Create(ctx1, &phase4Author{Name: "Alice"})
	if err != nil {
		t.Fatal(err)
	}
	a2, err := db.Use[phase4Author]().Create(ctx2, &phase4Author{Name: "Bob"})
	if err != nil {
		t.Fatal(err)
	}

	// Profile with valid AuthorID + orphan NULL AuthorID.
	if _, err := db.Use[phase4Profile]().Create(ctx, &phase4Profile{AuthorID: oro.Null[uint64]{Value: a1.ID, Valid: true}, Bio: "Alice Bio"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[phase4Profile]().Create(ctx, &phase4Profile{AuthorID: oro.Null[uint64]{}, Bio: "Orphan"}); err != nil {
		t.Fatal(err)
	}

	b1, err := db.Use[phase4Book]().Create(ctx1, &phase4Book{AuthorID: a1.ID, Title: "Go", Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	b2, err := db.Use[phase4Book]().Create(ctx1, &phase4Book{AuthorID: a1.ID, Title: "Deleted", Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[phase4Book]().Where("ID", b2.ID).Delete(ctx1); err != nil {
		t.Fatal(err)
	}
	// Cross-tenant book with same AuthorID must never leak into tenant 1 preload.
	if _, err := db.Use[phase4Book]().Create(ctx2, &phase4Book{AuthorID: a1.ID, Title: "Tenant2Leak", Version: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[phase4Book]().Create(ctx2, &phase4Book{AuthorID: a2.ID, Title: "BobBook", Version: 1}); err != nil {
		t.Fatal(err)
	}

	tag1, err := db.Use[phase4Tag]().Create(ctx, &phase4Tag{Name: "systems"})
	if err != nil {
		t.Fatal(err)
	}
	tag2, err := db.Use[phase4Tag]().Create(ctx, &phase4Tag{Name: "orm"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[phase4BookTag]().Create(ctx, &phase4BookTag{BookID: b1.ID, TagID: tag1.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[phase4BookTag]().Create(ctx, &phase4BookTag{BookID: b1.ID, TagID: tag2.ID}); err != nil {
		t.Fatal(err)
	}

	// HasMany + HasOne + nested ManyToMany with OR callback (must still enforce tenant + soft-delete + FK scope).
	authors, err := db.Use[phase4Author]().
		With("Profile").
		With("Books", func(q *oro.RelationQuery) {
			q.Where("Title", "Go").OrWhere("Title", "Tenant2Leak").OrWhere("Title", "Deleted").With("Tags")
		}).
		Get(ctx1)
	if err != nil {
		t.Fatal(err)
	}
	if len(authors) != 1 || authors[0].ID != a1.ID {
		t.Fatalf("expected 1 tenant-1 author, got %+v", authors)
	}
	profile, err := authors[0].Profile().One[phase4Profile]()
	if err != nil || profile == nil || profile.Bio != "Alice Bio" {
		t.Fatalf("unexpected profile: %+v err=%v", profile, err)
	}
	books, err := authors[0].Books().Many[phase4Book]()
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 || books[0].ID != b1.ID || books[0].Title != "Go" {
		t.Fatalf("expected only active tenant-1 book, got %+v", books)
	}
	tags, err := books[0].Tags().Many[phase4Tag]()
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 2 {
		t.Fatalf("expected 2 tags via nested ManyToMany, got %+v", tags)
	}

	// BelongsTo direct preload.
	loadedBooks, err := db.Use[phase4Book]().With("Author").Get(ctx1)
	if err != nil {
		t.Fatal(err)
	}
	if len(loadedBooks) != 1 {
		t.Fatalf("expected 1 book, got %d", len(loadedBooks))
	}
	owner, err := loadedBooks[0].Author().One[phase4Author]()
	if err != nil || owner == nil || owner.ID != a1.ID || owner.Name != "Alice" {
		t.Fatalf("unexpected belongsTo author: %+v err=%v", owner, err)
	}

	// Optimistic lock + Restore with OR must preserve SystemWhere isolation.
	affected, err := db.Use[phase4Book]().Where("ID", b1.ID).OrWhere("Title", "Go").
		Update(ctx1, oro.Map{"Title": "Stale"}, oro.CheckVersion(999))
	if !errors.Is(err, oro.ErrStaleData) || affected != 0 {
		t.Fatalf("expected ErrStaleData, got affected=%d err=%v", affected, err)
	}
	restored, err := db.Use[phase4Book]().Where("ID", b2.ID).OrWhere("Title", "Deleted").Restore(ctx1)
	if err != nil || restored != 1 {
		t.Fatalf("expected 1 restored row, got %d err=%v", restored, err)
	}
}
