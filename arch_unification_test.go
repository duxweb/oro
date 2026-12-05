package oro_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	oro "github.com/duxweb/oro"
	orosqlite "github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/oro/extensions/tenant"
	"github.com/duxweb/oro/internal/registry"
)

type archAuthor struct {
	oro.Model
	Name string
}

func (archAuthor) Define(s *oro.SchemaBuilder) {
	s.Table("arch_authors")
	s.Field("Name").String()
}

func (a archAuthor) Posts() oro.Relation {
	return oro.HasMany(a, "Posts", "archPost").
		ForeignKey("AuthorID").
		ReferenceKey("ID")
}

type archPost struct {
	oro.Model
	AuthorID uint64
	Title    string
}

func (archPost) Define(s *oro.SchemaBuilder) {
	s.Table("arch_posts")
	s.Field("AuthorID").Uint()
	s.Field("Title").String()
}

type archTenantDoc struct {
	oro.Model
	TenantID uint64
	Title    string
	Note     string
}

func (archTenantDoc) Define(s *oro.SchemaBuilder) {
	s.Table("arch_tenant_docs")
	s.Field("TenantID").UnsignedBigInt()
	s.Field("Title").String()
	s.Field("Note").String()
}

type archMetric struct {
	oro.Model
	TotalCount  int64
	TargetCount int64
}

func (archMetric) Define(s *oro.SchemaBuilder) {
	s.Table("arch_metrics")
	s.Field("TotalCount").BigInt()
	s.Field("TargetCount").BigInt()
}

type archCustomArticle struct {
	Code  string
	Title string
}

func (archCustomArticle) Define(s *oro.SchemaBuilder) {
	s.Table("arch_custom_articles")
	s.Field("Code").String().Primary()
	s.Field("Title").String()
}

func (a archCustomArticle) Tags() oro.Relation {
	return oro.ManyToMany(a, "Tags", "archCustomTag").
		Through("arch_custom_article_tags").
		SourceForeignKey("ArticleCode").
		TargetForeignKey("TagCode")
}

type archCustomTag struct {
	TagCode string
	Label   string
}

func (archCustomTag) Define(s *oro.SchemaBuilder) {
	s.Table("arch_custom_tags")
	s.Field("TagCode").String().Primary()
	s.Field("Label").String()
}

type archApplyFail struct {
	err error
}

func (a archApplyFail) ApplyOro(ctx *oro.ApplyContext) error {
	if ctx.Mode == oro.ApplyAfterWrite {
		return a.err
	}
	return nil
}

// Config intentionally shares the short struct name "Config" with oro.Config
// to test cross-package registry disambiguation.
type Config struct{}

func openArchSQLite(t *testing.T, extensions ...oro.Extension) *oro.DB {
	t.Helper()
	db, err := oro.Open(oro.Config{
		Pool: oro.PoolConfig{MaxOpenConns: 1},
		Connections: map[string]oro.ConnectionConfig{
			"default": {
				Driver: orosqlite.Open(":memory:"),
			},
		},
		Extensions: extensions,
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close(context.Background())
	})
	return db
}

func TestFindWithEagerPreloading(t *testing.T) {
	ctx := context.Background()
	db := openArchSQLite(t)
	if err := db.Register(archAuthor{}, archPost{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatalf("sync: %v", err)
	}

	author, err := db.Use[archAuthor]().Create(ctx, &archAuthor{Name: "Ada"})
	if err != nil {
		t.Fatalf("create author: %v", err)
	}
	if _, err := db.Use[archPost]().Create(ctx, &archPost{AuthorID: author.ID, Title: "First"}); err != nil {
		t.Fatalf("create post 1: %v", err)
	}
	if _, err := db.Use[archPost]().Create(ctx, &archPost{AuthorID: author.ID, Title: "Second"}); err != nil {
		t.Fatalf("create post 2: %v", err)
	}

	found, err := db.Use[archAuthor]().With("Posts").Find(ctx, author.ID)
	if err != nil {
		t.Fatalf("find with posts: %v", err)
	}
	if found == nil || found.ID != author.ID {
		t.Fatalf("unexpected found author: %#v", found)
	}
	posts, err := found.Posts().Many[archPost]()
	if err != nil || len(posts) != 2 {
		t.Fatalf("expected 2 preloaded posts on Find, err=%v len=%d", err, len(posts))
	}
}

func TestTableQueryTenantEnforcementAndWriteOptions(t *testing.T) {
	ctx := context.Background()
	db := openArchSQLite(t, tenant.Extension(tenant.Fields("TenantID")))
	if err := db.Register(archTenantDoc{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatalf("sync: %v", err)
	}

	// TableQuery writes without tenant must fail with ErrTenantRequired.
	if _, err := db.Table("arch_tenant_docs").Create(ctx, oro.Map{"title": "no-tenant"}); !errors.Is(err, oro.ErrTenantRequired) {
		t.Fatalf("expected ErrTenantRequired on table Create, got %v", err)
	}
	if _, err := db.Table("arch_tenant_docs").Where("title", "no-tenant").Update(ctx, oro.Map{"title": "x"}); !errors.Is(err, oro.ErrTenantRequired) {
		t.Fatalf("expected ErrTenantRequired on table Update, got %v", err)
	}
	if _, err := db.Table("arch_tenant_docs").Where("title", "no-tenant").Delete(ctx); !errors.Is(err, oro.ErrTenantRequired) {
		t.Fatalf("expected ErrTenantRequired on table Delete, got %v", err)
	}

	t1 := tenant.Use(db, oro.Map{"TenantID": uint64(1)})
	t2 := tenant.Use(db, oro.Map{"TenantID": uint64(2)})

	// Create via TableQuery injects tenant_id and honors WriteOption Omit.
	created1, err := t1.Table("arch_tenant_docs").Create(ctx, oro.Map{"title": "doc-1", "note": "secret"}, oro.Omit("note"))
	if err != nil {
		t.Fatalf("t1 table create: %v", err)
	}
	if created1["tenant_id"] != int64(1) && created1["tenant_id"] != uint64(1) {
		t.Fatalf("expected tenant_id=1, got %#v", created1["tenant_id"])
	}
	if created1["note"] == "secret" {
		t.Fatalf("expected Omit(note) to exclude note, got %#v", created1["note"])
	}

	if _, err := t2.Table("arch_tenant_docs").Create(ctx, oro.Map{"title": "doc-2", "note": "keep"}); err != nil {
		t.Fatalf("t2 table create: %v", err)
	}

	// Cross-tenant TableQuery Update must affect 0 rows.
	updated, err := t1.Table("arch_tenant_docs").Where("title", "doc-2").Update(ctx, oro.Map{"title": "hijacked", "note": "ignored"}, oro.Only("title"))
	if err != nil {
		t.Fatalf("t1 cross-tenant update: %v", err)
	}
	if updated != 0 {
		t.Fatalf("expected 0 cross-tenant updated rows, got %d", updated)
	}

	// Same-tenant TableQuery Update honors WriteOption Only.
	updated, err = t2.Table("arch_tenant_docs").Where("title", "doc-2").Update(ctx, oro.Map{"title": "doc-2-v2", "note": "should-not-change"}, oro.Only("title"))
	if err != nil {
		t.Fatalf("t2 update: %v", err)
	}
	if updated != 1 {
		t.Fatalf("expected 1 updated row, got %d", updated)
	}
	row2, err := t2.Table("arch_tenant_docs").Where("title", "doc-2-v2").First(ctx)
	if err != nil || row2 == nil || row2["note"] != "keep" {
		t.Fatalf("expected note to remain 'keep', got %#v err=%v", row2, err)
	}

	// Cross-tenant TableQuery Delete must affect 0 rows.
	deleted, err := t1.Table("arch_tenant_docs").Where("title", "doc-2-v2").Delete(ctx)
	if err != nil {
		t.Fatalf("t1 cross-tenant delete: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("expected 0 cross-tenant deleted rows, got %d", deleted)
	}

	// Same-tenant TableQuery Delete deletes only tenant's row.
	deleted, err = t2.Table("arch_tenant_docs").Where("title", "doc-2-v2").Delete(ctx)
	if err != nil || deleted != 1 {
		t.Fatalf("expected t2 delete=1, got %d err=%v", deleted, err)
	}
}

func TestRegistryQualifiedKeysPreventShortNameCollision(t *testing.T) {
	reg := registry.New[string]()
	oroSchema := "oro.Config"
	testSchema := "oro_test.Config"

	reg.Register(&oroSchema, oro.Config{})

	// Unambiguous short name resolves when only one package registered it.
	if got, ok := reg.GetIdentifier("Config"); !ok || *got != oroSchema {
		t.Fatalf("expected unambiguous short lookup to return %q, got %v ok=%v", oroSchema, got, ok)
	}

	// Registering same short name from a second package must NOT clobber the first.
	reg.Register(&testSchema, Config{})

	if _, ok := reg.GetIdentifier("Config"); ok {
		t.Fatalf("expected ambiguous short name lookup to return false")
	}

	oroType := reflect.TypeOf(oro.Config{})
	testType := reflect.TypeOf(Config{})

	if got, ok := reg.GetQualified(oroType.PkgPath(), oroType.Name()); !ok || *got != oroSchema {
		t.Fatalf("GetQualified(oro.Config) = %v, %v", got, ok)
	}
	if got, ok := reg.GetQualified(testType.PkgPath(), testType.Name()); !ok || *got != testSchema {
		t.Fatalf("GetQualified(oro_test.Config) = %v, %v", got, ok)
	}
	if got, ok := reg.GetIdentifier(registry.QualifiedIdentifier(oroType)); !ok || *got != oroSchema {
		t.Fatalf("GetIdentifier(qualified oro.Config) = %v, %v", got, ok)
	}
	if got, ok := reg.GetIdentifier(registry.QualifiedIdentifier(testType)); !ok || *got != testSchema {
		t.Fatalf("GetIdentifier(qualified oro_test.Config) = %v, %v", got, ok)
	}
	if got, ok := reg.Get(oro.Config{}); !ok || *got != oroSchema {
		t.Fatalf("Get(oro.Config) = %v, %v", got, ok)
	}
	if got, ok := reg.Get(Config{}); !ok || *got != testSchema {
		t.Fatalf("Get(oro_test.Config) = %v, %v", got, ok)
	}
}

func TestLazyModelRegistrationSupportsWith(t *testing.T) {
	ctx := context.Background()
	db := openArchSQLite(t)

	// Create tables via raw SQL WITHOUT calling db.Register(archAuthor{}, archPost{}).
	if _, err := db.Raw(`create table arch_authors (id integer primary key autoincrement, name text, created_at datetime, updated_at datetime)`).Exec(ctx); err != nil {
		t.Fatalf("create authors table: %v", err)
	}
	if _, err := db.Raw(`create table arch_posts (id integer primary key autoincrement, author_id integer, title text, created_at datetime, updated_at datetime)`).Exec(ctx); err != nil {
		t.Fatalf("create posts table: %v", err)
	}

	author, err := db.Use[archAuthor]().Create(ctx, &archAuthor{Name: "Lazy"})
	if err != nil {
		t.Fatalf("lazy create author: %v", err)
	}
	if _, err := db.Use[archPost]().Create(ctx, &archPost{AuthorID: author.ID, Title: "Lazy Post"}); err != nil {
		t.Fatalf("lazy create post: %v", err)
	}

	loaded, err := db.Use[archAuthor]().With("Posts").First(ctx)
	if err != nil {
		t.Fatalf("lazy With(Posts): %v", err)
	}
	posts, err := loaded.Posts().Many[archPost]()
	if err != nil || len(posts) != 1 || posts[0].Title != "Lazy Post" {
		t.Fatalf("expected 1 lazily preloaded post, err=%v posts=%#v", err, posts)
	}
}

func TestWhereColumnQualifiedLeftConvertsRightField(t *testing.T) {
	ctx := context.Background()
	db := openArchSQLite(t)
	if err := db.Register(archMetric{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatalf("sync: %v", err)
	}

	if _, err := db.Use[archMetric]().Create(ctx, &archMetric{TotalCount: 10, TargetCount: 5}); err != nil {
		t.Fatalf("create metric 1: %v", err)
	}
	if _, err := db.Use[archMetric]().Create(ctx, &archMetric{TotalCount: 3, TargetCount: 8}); err != nil {
		t.Fatalf("create metric 2: %v", err)
	}

	rows, err := db.Use[archMetric]().WhereColumn("arch_metrics.total_count", ">", "TargetCount").Get(ctx)
	if err != nil {
		t.Fatalf("WhereColumn qualified left + Go right: %v", err)
	}
	if len(rows) != 1 || rows[0].TotalCount != 10 {
		t.Fatalf("expected 1 row with TotalCount=10, got %#v", rows)
	}
}

func TestRelationWriterCustomPrimaryKey(t *testing.T) {
	ctx := context.Background()
	db := openArchSQLite(t)
	if err := db.Register(archCustomArticle{}, archCustomTag{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if _, err := db.Raw(`create table arch_custom_article_tags (article_code text, tag_code text, sort integer)`).Exec(ctx); err != nil {
		t.Fatalf("create pivot: %v", err)
	}

	article, err := db.Use[archCustomArticle]().Create(ctx, &archCustomArticle{Code: "ART-1", Title: "Custom PK"})
	if err != nil {
		t.Fatalf("create article: %v", err)
	}
	tag1, err := db.Use[archCustomTag]().Create(ctx, &archCustomTag{TagCode: "TAG-1", Label: "Go"})
	if err != nil {
		t.Fatalf("create tag 1: %v", err)
	}
	tag2, err := db.Use[archCustomTag]().Create(ctx, &archCustomTag{TagCode: "TAG-2", Label: "ORM"})
	if err != nil {
		t.Fatalf("create tag 2: %v", err)
	}

	if err := db.Relation(article.Tags()).Attach(ctx, tag1, oro.Map{"Sort": 1}); err != nil {
		t.Fatalf("attach tag1: %v", err)
	}
	if err := db.Relation(article.Tags()).UpdateThrough(ctx, tag1, oro.Map{"Sort": 9}); err != nil {
		t.Fatalf("update through: %v", err)
	}
	if err := db.Relation(article.Tags()).Sync(ctx, []*archCustomTag{tag2}); err != nil {
		t.Fatalf("sync tags: %v", err)
	}

	pivotRows, err := db.Table("arch_custom_article_tags").Get(ctx)
	if err != nil {
		t.Fatalf("get pivot rows: %v", err)
	}
	if len(pivotRows) != 1 || pivotRows[0]["article_code"] != "ART-1" || pivotRows[0]["tag_code"] != "TAG-2" {
		t.Fatalf("unexpected pivot rows after Sync: %#v", pivotRows)
	}

	if err := db.Relation(article.Tags()).Detach(ctx, tag2); err != nil {
		t.Fatalf("detach tag2: %v", err)
	}
	pivotRows, err = db.Table("arch_custom_article_tags").Get(ctx)
	if err != nil || len(pivotRows) != 0 {
		t.Fatalf("expected 0 pivot rows after Detach, got %#v err=%v", pivotRows, err)
	}
}

func TestCreateManyAfterWriteRollbackConsistency(t *testing.T) {
	ctx := context.Background()
	db := openArchSQLite(t)
	if err := db.Register(archAuthor{}, archPost{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatalf("sync: %v", err)
	}

	sentinel := errors.New("after write failed")
	_, err := db.Use[archAuthor]().Apply(archApplyFail{err: sentinel}).CreateMany(ctx, []*archAuthor{
		{Name: "A"},
		{Name: "B"},
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}

	count, err := db.Use[archAuthor]().Count(ctx)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected CreateMany to roll back on ApplyAfterWrite error, got %d rows", count)
	}
}
