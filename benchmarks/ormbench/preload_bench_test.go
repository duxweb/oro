package ormbench

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	oro "github.com/duxweb/oro"
	"github.com/uptrace/bun"
	laraveldb "go.laravel.com/db"
	laravelmodel "go.laravel.com/model"
	"gorm.io/gorm"
	"xorm.io/xorm"
)

const (
	preloadSeedAuthors = 50
	preloadPostsPer    = 10
	preloadLimit       = 20
)

type oroBenchAuthor struct {
	oro.Model
	Name string
}

func (oroBenchAuthor) Define(s *oro.SchemaBuilder) {
	s.Table("bench_authors")
	s.Field("Name").String()
}

func (a oroBenchAuthor) Posts() oro.Relation {
	return oro.HasMany(a, "Posts", "oroBenchPost").
		ForeignKey("AuthorID").
		ReferenceKey("ID")
}

type oroBenchPost struct {
	oro.Model
	AuthorID uint64
	Title    string
}

func (oroBenchPost) Define(s *oro.SchemaBuilder) {
	s.Table("bench_posts")
	s.Field("AuthorID").UnsignedBigInt().Index()
	s.Field("Title").String()
}

type gormBenchAuthor struct {
	ID    uint64          `gorm:"primaryKey"`
	Name  string          `gorm:"size:128"`
	Posts []gormBenchPost `gorm:"foreignKey:AuthorID;references:ID"`
}

func (gormBenchAuthor) TableName() string { return "bench_authors" }

type gormBenchPost struct {
	ID       uint64 `gorm:"primaryKey"`
	AuthorID uint64 `gorm:"index"`
	Title    string `gorm:"size:191"`
}

func (gormBenchPost) TableName() string { return "bench_posts" }

type xormBenchAuthor struct {
	ID    uint64          `xorm:"'id' pk autoincr"`
	Name  string          `xorm:"'name' varchar(128)"`
	Posts []xormBenchPost `xorm:"-"`
}

func (xormBenchAuthor) TableName() string { return "bench_authors" }

type xormBenchPost struct {
	ID       uint64 `xorm:"'id' pk autoincr"`
	AuthorID uint64 `xorm:"'author_id' index"`
	Title    string `xorm:"'title' varchar(191)"`
}

func (xormBenchPost) TableName() string { return "bench_posts" }

type bunBenchAuthor struct {
	bun.BaseModel `bun:"table:bench_authors,alias:a"`
	ID            uint64          `bun:",pk,autoincrement"`
	Name          string          `bun:"type:varchar(128)"`
	Posts         []*bunBenchPost `bun:"rel:has-many,join:id=author_id"`
}

type bunBenchPost struct {
	bun.BaseModel `bun:"table:bench_posts,alias:bp"`
	ID            uint64 `bun:",pk,autoincrement"`
	AuthorID      uint64
	Title         string `bun:"type:varchar(191)"`
}

type laravelBenchAuthor struct {
	ID    int64
	Name  string
	Posts []laravelBenchPost `model:"has_many,foreign_key=author_id,local_key=id"`
}

func (laravelBenchAuthor) TableName() string { return "bench_authors" }

type laravelBenchPost struct {
	ID       int64
	AuthorID int64
	Title    string
}

func (laravelBenchPost) TableName() string { return "bench_posts" }

func (config benchDriverConfig) resetPreloadSQL() []string {
	switch config.name {
	case "pgsql":
		return []string{"drop table if exists bench_posts cascade", "drop table if exists bench_authors cascade", "drop table if exists oro_schema cascade"}
	default:
		return []string{"drop table if exists bench_posts", "drop table if exists bench_authors", "drop table if exists oro_schema"}
	}
}

func BenchmarkPreloadHasMany(b *testing.B) {
	runCases(b, []benchCase{
		{name: "Oro", run: benchOroPreloadHasMany},
		{name: "GORM", run: benchGORMPreloadHasMany},
		{name: "XORM", run: benchXORMPreloadHasMany},
		{name: "Bun", run: benchBunPreloadHasMany},
		{name: "LaravelGo", run: benchLaravelPreloadHasMany},
	})
}

func benchOroPreloadHasMany(b *testing.B) {
	ctx := context.Background()
	config := currentBenchConfig()
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: config.oroDriver()},
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer closeOroBenchDB(b, ctx, db)

	for _, statement := range config.resetPreloadSQL() {
		if _, err := db.Raw(statement).Exec(ctx); err != nil {
			b.Fatal(err)
		}
	}
	if err := db.Register(oroBenchAuthor{}, oroBenchPost{}); err != nil {
		b.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		b.Fatal(err)
	}

	authors := make([]*oroBenchAuthor, 0, preloadSeedAuthors)
	for i := 0; i < preloadSeedAuthors; i++ {
		authors = append(authors, &oroBenchAuthor{Name: fmt.Sprintf("Author %03d", i)})
	}
	if _, err := db.Use[oroBenchAuthor]().CreateMany(ctx, authors); err != nil {
		b.Fatal(err)
	}
	posts := make([]*oroBenchPost, 0, preloadSeedAuthors*preloadPostsPer)
	for _, a := range authors {
		for j := 0; j < preloadPostsPer; j++ {
			posts = append(posts, &oroBenchPost{
				AuthorID: a.ID,
				Title:    fmt.Sprintf("Post %d-%02d", a.ID, j),
			})
		}
	}
	if _, err := db.Use[oroBenchPost]().CreateMany(ctx, posts); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := db.Use[oroBenchAuthor]().
			With("Posts").
			OrderBy("ID").
			Limit(preloadLimit).
			Get(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(got) != preloadLimit {
			b.Fatalf("unexpected preload result: authors=%d", len(got))
		}
		posts, err := got[0].Posts().Many[oroBenchPost]()
		if err != nil || len(posts) != preloadPostsPer {
			b.Fatalf("unexpected preload posts: err=%v count=%d", err, len(posts))
		}
	}
}

func benchGORMPreloadHasMany(b *testing.B) {
	config := currentBenchConfig()
	db, err := gorm.Open(config.gormDialector(), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		b.Fatal(err)
	}
	defer closeGORMBenchDB(b, db)

	for _, statement := range config.resetPreloadSQL() {
		if err := db.Exec(statement).Error; err != nil {
			b.Fatal(err)
		}
	}
	if err := db.AutoMigrate(&gormBenchAuthor{}, &gormBenchPost{}); err != nil {
		b.Fatal(err)
	}

	authors := make([]gormBenchAuthor, 0, preloadSeedAuthors)
	for i := 0; i < preloadSeedAuthors; i++ {
		authors = append(authors, gormBenchAuthor{Name: fmt.Sprintf("Author %03d", i)})
	}
	if err := db.CreateInBatches(&authors, len(authors)).Error; err != nil {
		b.Fatal(err)
	}
	posts := make([]gormBenchPost, 0, preloadSeedAuthors*preloadPostsPer)
	for _, a := range authors {
		for j := 0; j < preloadPostsPer; j++ {
			posts = append(posts, gormBenchPost{
				AuthorID: a.ID,
				Title:    fmt.Sprintf("Post %d-%02d", a.ID, j),
			})
		}
	}
	if err := db.CreateInBatches(&posts, 500).Error; err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var got []gormBenchAuthor
		if err := db.Preload("Posts").Order("id").Limit(preloadLimit).Find(&got).Error; err != nil {
			b.Fatal(err)
		}
		if len(got) != preloadLimit || len(got[0].Posts) != preloadPostsPer {
			b.Fatalf("unexpected preload result: authors=%d posts=%d", len(got), len(got[0].Posts))
		}
	}
}

func benchXORMPreloadHasMany(b *testing.B) {
	config := currentBenchConfig()
	engine, err := xorm.NewEngine(config.xormDriverName(), config.xormDSN())
	if err != nil {
		b.Fatal(err)
	}
	engine.ShowSQL(false)
	defer closeXORMBenchDB(b, engine)

	for _, statement := range config.resetPreloadSQL() {
		if _, err := engine.Exec(statement); err != nil {
			b.Fatal(err)
		}
	}
	if err := engine.Sync(new(xormBenchAuthor), new(xormBenchPost)); err != nil {
		b.Fatal(err)
	}

	authors := make([]xormBenchAuthor, 0, preloadSeedAuthors)
	for i := 0; i < preloadSeedAuthors; i++ {
		authors = append(authors, xormBenchAuthor{Name: fmt.Sprintf("Author %03d", i)})
	}
	if _, err := engine.Insert(&authors); err != nil {
		b.Fatal(err)
	}
	var seeded []xormBenchAuthor
	if err := engine.Asc("id").Find(&seeded); err != nil {
		b.Fatal(err)
	}
	posts := make([]xormBenchPost, 0, preloadSeedAuthors*preloadPostsPer)
	for _, a := range seeded {
		for j := 0; j < preloadPostsPer; j++ {
			posts = append(posts, xormBenchPost{
				AuthorID: a.ID,
				Title:    fmt.Sprintf("Post %d-%02d", a.ID, j),
			})
		}
	}
	if _, err := engine.Insert(&posts); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var got []xormBenchAuthor
		if err := engine.Asc("id").Limit(preloadLimit).Find(&got); err != nil {
			b.Fatal(err)
		}
		ids := make([]uint64, len(got))
		indexByID := make(map[uint64]int, len(got))
		for idx, a := range got {
			ids[idx] = a.ID
			indexByID[a.ID] = idx
		}
		var childPosts []xormBenchPost
		if err := engine.In("author_id", ids).Find(&childPosts); err != nil {
			b.Fatal(err)
		}
		for _, p := range childPosts {
			if idx, ok := indexByID[p.AuthorID]; ok {
				got[idx].Posts = append(got[idx].Posts, p)
			}
		}
		if len(got) != preloadLimit || len(got[0].Posts) != preloadPostsPer {
			b.Fatalf("unexpected preload result: authors=%d posts=%d", len(got), len(got[0].Posts))
		}
	}
}

func benchBunPreloadHasMany(b *testing.B) {
	ctx := context.Background()
	config := currentBenchConfig()
	sqlDB, err := sql.Open(config.sqlDriverName(), config.sqlDSN())
	if err != nil {
		b.Fatal(err)
	}
	db := bun.NewDB(sqlDB, config.bunDialect())
	defer closeBunBenchDB(b, db)

	for _, statement := range config.resetPreloadSQL() {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			b.Fatal(err)
		}
	}
	if _, err := db.NewCreateTable().Model((*bunBenchAuthor)(nil)).IfNotExists().Exec(ctx); err != nil {
		b.Fatal(err)
	}
	if _, err := db.NewCreateTable().Model((*bunBenchPost)(nil)).IfNotExists().Exec(ctx); err != nil {
		b.Fatal(err)
	}
	if _, err := db.NewCreateIndex().Model((*bunBenchPost)(nil)).Index("idx_bench_posts_author_id").Column("author_id").Exec(ctx); err != nil {
		b.Fatal(err)
	}

	authors := make([]bunBenchAuthor, 0, preloadSeedAuthors)
	for i := 0; i < preloadSeedAuthors; i++ {
		authors = append(authors, bunBenchAuthor{Name: fmt.Sprintf("Author %03d", i)})
	}
	if _, err := db.NewInsert().Model(&authors).Exec(ctx); err != nil {
		b.Fatal(err)
	}
	posts := make([]bunBenchPost, 0, preloadSeedAuthors*preloadPostsPer)
	for _, a := range authors {
		for j := 0; j < preloadPostsPer; j++ {
			posts = append(posts, bunBenchPost{
				AuthorID: a.ID,
				Title:    fmt.Sprintf("Post %d-%02d", a.ID, j),
			})
		}
	}
	if _, err := db.NewInsert().Model(&posts).Exec(ctx); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var got []bunBenchAuthor
		if err := db.NewSelect().Model(&got).Relation("Posts").Order("a.id ASC").Limit(preloadLimit).Scan(ctx); err != nil {
			b.Fatal(err)
		}
		if len(got) != preloadLimit || len(got[0].Posts) != preloadPostsPer {
			b.Fatalf("unexpected preload result: authors=%d posts=%d", len(got), len(got[0].Posts))
		}
	}
}

func benchLaravelPreloadHasMany(b *testing.B) {
	ctx, conn := openLaravelRawConn(b, context.Background())
	defer closeLaravelBenchDB(b, conn)

	for _, statement := range currentBenchConfig().resetPreloadSQL() {
		if _, err := conn.Exec(ctx, statement); err != nil {
			b.Fatal(err)
		}
	}
	idCol := "integer primary key autoincrement"
	switch conn.Dialect() {
	case laraveldb.Postgres:
		idCol = "bigserial primary key"
	case laraveldb.MySQL, laraveldb.MariaDB:
		idCol = "bigint unsigned auto_increment primary key"
	}
	for _, stmt := range []string{
		"create table bench_authors (id " + idCol + ", name varchar(128) not null)",
		"create table bench_posts (id " + idCol + ", author_id bigint not null, title varchar(191) not null)",
		"create index idx_bench_posts_author_id on bench_posts (author_id)",
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			b.Fatal(err)
		}
	}

	authors := make([]laravelBenchAuthor, 0, preloadSeedAuthors)
	for i := 0; i < preloadSeedAuthors; i++ {
		authors = append(authors, laravelBenchAuthor{Name: fmt.Sprintf("Author %03d", i)})
	}
	if err := laravelmodel.CreateMany(ctx, authors); err != nil {
		b.Fatal(err)
	}
	seeded, err := laravelmodel.Query[laravelBenchAuthor]().OrderBy("id").Get(ctx)
	if err != nil {
		b.Fatal(err)
	}
	posts := make([]laravelBenchPost, 0, preloadSeedAuthors*preloadPostsPer)
	for _, a := range seeded {
		for j := 0; j < preloadPostsPer; j++ {
			posts = append(posts, laravelBenchPost{
				AuthorID: a.ID,
				Title:    fmt.Sprintf("Post %d-%02d", a.ID, j),
			})
		}
	}
	if err := laravelmodel.CreateMany(ctx, posts); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := laravelmodel.Query[laravelBenchAuthor]().
			With("posts").
			OrderBy("id").
			Limit(preloadLimit).
			Get(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(got) != preloadLimit || len(got[0].Posts) != preloadPostsPer {
			b.Fatalf("unexpected preload result: authors=%d posts=%d", len(got), len(got[0].Posts))
		}
	}
}
