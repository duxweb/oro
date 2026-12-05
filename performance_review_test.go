package oro_test

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	oro "github.com/duxweb/oro"
	orosqlite "github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/oro/internal/fifocache"
)

type perfProduct struct {
	oro.Model
	Code   string
	Name   string
	Price  uint
	Secret string
}

func (perfProduct) Define(s *oro.SchemaBuilder) {
	s.Table("perf_products")
	s.Field("Code").String().Unique()
	s.Field("Name").String()
	s.Field("Price").Uint()
	s.Field("Secret").String().Hidden()
}

func openPerfDB(b *testing.B, ctx context.Context) *oro.DB {
	b.Helper()
	db, err := oro.Open(oro.Config{
		SkipDefaultTransaction: true,
		Connections: map[string]oro.ConnectionConfig{
			"default": {
				Driver: orosqlite.Open(":memory:"),
			},
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	if err := db.Register(perfProduct{}); err != nil {
		b.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		b.Fatal(err)
	}
	return db
}

func seedPerfProducts(b *testing.B, ctx context.Context, db *oro.DB, count int) {
	b.Helper()
	items := make([]*perfProduct, 0, count)
	for i := 0; i < count; i++ {
		items = append(items, &perfProduct{
			Code:   fmt.Sprintf("P%06d", i),
			Name:   fmt.Sprintf("Product %d", i),
			Price:  uint(i % 1000),
			Secret: "hidden-token",
		})
	}
	if _, err := db.Use[perfProduct]().CreateMany(ctx, items); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkFirstByCode(b *testing.B) {
	ctx := context.Background()
	db := openPerfDB(b, ctx)
	defer db.Close(ctx)
	seedPerfProducts(b, ctx, db, 1000)

	codes := make([]string, 1000)
	for i := range codes {
		codes[i] = fmt.Sprintf("P%06d", i)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		item, err := db.Use[perfProduct]().Where("Code", codes[i%len(codes)]).First(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if item == nil {
			b.Fatal("expected item")
		}
	}
}

func BenchmarkWhereList(b *testing.B) {
	ctx := context.Background()
	db := openPerfDB(b, ctx)
	defer db.Close(ctx)
	seedPerfProducts(b, ctx, db, 1000)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items, err := db.Use[perfProduct]().
			Where("Price", ">=", uint(i%100)).
			OrderBy("ID").
			Limit(20).
			Get(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(items) == 0 {
			b.Fatal("expected items")
		}
	}
}

func BenchmarkCreate(b *testing.B) {
	ctx := context.Background()
	db := openPerfDB(b, ctx)
	defer db.Close(ctx)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := db.Use[perfProduct]().Create(ctx, &perfProduct{
			Code:   fmt.Sprintf("C%09d", i),
			Name:   "Created",
			Price:  uint(i % 1000),
			Secret: "sec",
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUpdateByCode(b *testing.B) {
	ctx := context.Background()
	db := openPerfDB(b, ctx)
	defer db.Close(ctx)
	seedPerfProducts(b, ctx, db, 1000)

	codes := make([]string, 1000)
	for i := range codes {
		codes[i] = fmt.Sprintf("P%06d", i)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		affected, err := db.Use[perfProduct]().
			Where("Code", codes[i%len(codes)]).
			Update(ctx, oro.Map{"Price": uint(i)})
		if err != nil {
			b.Fatal(err)
		}
		if affected != 1 {
			b.Fatalf("expected 1 affected, got %d", affected)
		}
	}
}

func BenchmarkSerialize1000(b *testing.B) {
	now := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	items := make([]*perfProduct, 1000)
	for i := range items {
		items[i] = &perfProduct{
			Model:  oro.Model{ID: uint64(i + 1), CreatedAt: now, UpdatedAt: now},
			Code:   fmt.Sprintf("P%06d", i),
			Name:   fmt.Sprintf("Product %d", i),
			Price:  uint(i % 1000),
			Secret: "secret-value",
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := oro.Serialize(items)
		if out == nil {
			b.Fatal("expected output")
		}
	}
}

func BenchmarkCacheParallel(b *testing.B) {
	cache := fifocache.New[string, int](256, nil)
	keys := make([]string, 256)
	for i := range keys {
		keys[i] = fmt.Sprintf("stmt:%03d", i)
		cache.Set(keys[i], i)
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			if _, ok := cache.Get(keys[i&255]); !ok {
				b.Fatal("expected hit")
			}
			i++
		}
	})
}

type perfDummy[A, B any] struct {
	oro.Model
	Title string
}

func (perfDummy[A, B]) Define(s *oro.SchemaBuilder) {
	var a A
	var b B
	s.Table("dummy_" + reflect.TypeOf(a).Name() + "_" + reflect.TypeOf(b).Name())
	s.Field("Title").String()
}

type (
	pm0 struct{}
	pm1 struct{}
	pm2 struct{}
	pm3 struct{}
	pm4 struct{}
	pm5 struct{}
	pm6 struct{}
	pm7 struct{}
)

func registerPerfDummyRow[A any](b *testing.B, db *oro.DB) {
	b.Helper()
	if err := db.Register(
		perfDummy[A, pm0]{}, perfDummy[A, pm1]{}, perfDummy[A, pm2]{}, perfDummy[A, pm3]{},
		perfDummy[A, pm4]{}, perfDummy[A, pm5]{}, perfDummy[A, pm6]{}, perfDummy[A, pm7]{},
	); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkSchemaForTable(b *testing.B) {
	ctx := context.Background()
	db := openPerfDB(b, ctx)
	defer db.Close(ctx)

	// Register 64 distinct models to simulate a medium application.
	registerPerfDummyRow[pm0](b, db)
	registerPerfDummyRow[pm1](b, db)
	registerPerfDummyRow[pm2](b, db)
	registerPerfDummyRow[pm3](b, db)
	registerPerfDummyRow[pm4](b, db)
	registerPerfDummyRow[pm5](b, db)
	registerPerfDummyRow[pm6](b, db)
	registerPerfDummyRow[pm7](b, db)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		schema := oro.SchemaForTable(db, "perf_products")
		if schema == nil {
			b.Fatal("expected schema")
		}
	}
}
