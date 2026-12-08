package oro_test

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	oro "github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
	_ "modernc.org/sqlite"
)

type p0Article struct {
	oro.Model
	Title     string
	Status    string
	Version   int
	Note      oro.Null[string]
	Ext       sql.NullString
	DeletedAt oro.Null[time.Time]
}

func (p0Article) Define(s *oro.SchemaBuilder) {
	s.Table("p0_articles")
	s.Field("Title").String()
	s.Field("Status").String()
	s.Field("Version").Int().OptimisticLock()
	s.Field("Note").String().Nullable()
	s.Field("Ext").String().Nullable()
	s.Field("DeletedAt").SoftDelete()
}

func (a *p0Article) Comments() oro.Relation {
	return oro.HasMany(a, "Comments", "p0Comment").ForeignKey("ArticleID").ReferenceKey("ID")
}

type p0Comment struct {
	oro.Model
	ArticleID uint64
	Body      string
	Tag       string
	DeletedAt oro.Null[time.Time]
}

func (p0Comment) Define(s *oro.SchemaBuilder) {
	s.Table("p0_comments")
	s.Field("ArticleID").UnsignedBigInt()
	s.Field("Body").String()
	s.Field("Tag").String()
	s.Field("DeletedAt").SoftDelete()
}

func openP0TestDB(t *testing.T) (*oro.DB, context.Context) {
	t.Helper()
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(ctx) })
	if err := db.Register(p0Article{}, p0Comment{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	return db, ctx
}

func TestP0SoftDeleteOrPrecedenceAndForceDeleteAndRestore(t *testing.T) {
	db, ctx := openP0TestDB(t)

	a1, err := db.Use[p0Article]().Create(ctx, &p0Article{Title: "Active", Status: "pub", Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	a2, err := db.Use[p0Article]().Create(ctx, &p0Article{Title: "Trashed", Status: "draft", Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[p0Article]().Where("ID", a2.ID).Delete(ctx); err != nil {
		t.Fatal(err)
	}

	// OR precedence must not leak soft-deleted row.
	rows, err := db.Use[p0Article]().Where("Title", "Active").OrWhere("Title", "Trashed").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != a1.ID {
		t.Fatalf("soft-delete OR leaked trashed row: %+v", rows)
	}

	// Optimistic lock with OR must not update mismatched version.
	affected, err := db.Use[p0Article]().Where("Title", "Active").OrWhere("Status", "pub").
		Update(ctx, oro.Map{"Status": "archived"}, oro.CheckVersion(999))
	if !errors.Is(err, oro.ErrStaleData) || affected != 0 {
		t.Fatalf("expected ErrStaleData and 0 affected on version mismatch with OR, got affected=%d err=%v", affected, err)
	}

	// Relation callback with OR must not leak other article's comments.
	if _, err := db.Use[p0Comment]().Create(ctx, &p0Comment{ArticleID: a1.ID, Body: "c1", Tag: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[p0Comment]().Create(ctx, &p0Comment{ArticleID: 99999, Body: "other", Tag: "y"}); err != nil {
		t.Fatal(err)
	}
	loaded, err := db.Use[p0Article]().Where("ID", a1.ID).With("Comments", func(q *oro.RelationQuery) {
		q.Where("Tag", "x").OrWhere("Tag", "y")
	}).Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 1 {
		t.Fatalf("expected 1 article, got %d", len(loaded))
	}
	comments, err := loaded[0].Comments().Many[p0Comment]()
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 || comments[0].ArticleID != a1.ID {
		t.Fatalf("relation callback OR leaked foreign comments: %+v", comments)
	}

	// ForceDelete must permanently delete already soft-deleted rows.
	deleted, err := db.Use[p0Article]().Where("ID", a2.ID).ForceDelete(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("expected ForceDelete to remove 1 soft-deleted row, got %d", deleted)
	}
	remaining, err := db.Use[p0Article]().WithDeleted().Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if remaining != 1 {
		t.Fatalf("expected 1 total row after ForceDelete, got %d", remaining)
	}

	// Restore with OR must only restore deleted rows matching the OR predicate.
	a3, err := db.Use[p0Article]().Create(ctx, &p0Article{Title: "Del1", Status: "s1", Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[p0Article]().Where("ID", a3.ID).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	restored, err := db.Use[p0Article]().Where("Title", "Active").OrWhere("Title", "Del1").Restore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if restored != 1 {
		t.Fatalf("expected 1 restored row, got %d", restored)
	}
}

func TestP0TableQueryUpdateAndDeleteRespectSoftDelete(t *testing.T) {
	db, ctx := openP0TestDB(t)

	a1, err := db.Use[p0Article]().Create(ctx, &p0Article{Title: "Live", Status: "v1", Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	a2, err := db.Use[p0Article]().Create(ctx, &p0Article{Title: "SoftDel", Status: "v1", Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[p0Article]().Where("ID", a2.ID).Delete(ctx); err != nil {
		t.Fatal(err)
	}

	updated, err := db.Table("p0_articles").Where("status", "v1").Update(ctx, oro.Map{"status": "v2"})
	if err != nil {
		t.Fatal(err)
	}
	if updated != 1 {
		t.Fatalf("expected TableQuery.Update to affect only 1 live row, got %d", updated)
	}

	deleted, err := db.Table("p0_articles").Where("id", a2.ID).Delete(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 0 {
		t.Fatalf("expected TableQuery.Delete to skip soft-deleted row, got %d", deleted)
	}

	// Live row still intact.
	live, err := db.Use[p0Article]().Where("ID", a1.ID).First(ctx)
	if err != nil || live.Status != "v2" {
		t.Fatalf("expected live row updated to v2, got %+v err=%v", live, err)
	}
}

func TestP0NullScanResetsNullAndScanner(t *testing.T) {
	db, ctx := openP0TestDB(t)

	a, err := db.Use[p0Article]().Create(ctx, &p0Article{Title: "NullCheck", Status: "ok", Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	// First returns NULL fields as zero/invalid (not stale).
	got, err := db.Use[p0Article]().Where("ID", a.ID).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Note.Valid || got.Note.Value != "" {
		t.Fatalf("expected Null[string] invalid on NULL, got %+v", got.Note)
	}
	if got.Ext.Valid || got.Ext.String != "" {
		t.Fatalf("expected sql.NullString invalid on NULL, got %+v", got.Ext)
	}
}

func TestP0RegisterAndSchemaOfConcurrentNoRaceAndAttachesRelations(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(ctx) })

	// SchemaOf must attach relations consistently.
	schema, err := db.SchemaOf(p0Article{})
	if err != nil {
		t.Fatal(err)
	}
	if len(schema.Relations) != 1 || schema.Relations[0].Name != "Comments" {
		t.Fatalf("expected SchemaOf to attach Comments relation, got %+v", schema.Relations)
	}

	// Concurrent Register + SchemaOf reads under -race must not race on schema.Relations.
	db2, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db2.Close(ctx) })

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = db2.Register(p0Article{}, p0Comment{})
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			if s, err := db2.SchemaOf(p0Article{}); err == nil && s != nil {
				_ = len(s.Relations)
			}
		}
	}()
	wg.Wait()
}
