<p align="center">
  <img src="assets/readme/hero.svg" alt="Oro — Humane Generic-First ORM for Go" width="100%" />
</p>

<p align="center">
  <a href="https://duxweb.github.io/oro/">Docs</a> &middot;
  <a href="https://duxweb.github.io/oro/zh-cn/">中文文档</a> &middot;
  <a href="#benchmarks">Benchmarks</a> &middot;
  <a href="#quick-start">Quick Start</a> &middot;
  <a href="https://github.com/duxweb/oro/issues">Feedback</a>
</p>

<p align="center">
  English | <a href="README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="https://github.com/duxweb/oro/actions/workflows/pages.yml"><img alt="Docs" src="https://github.com/duxweb/oro/actions/workflows/pages.yml/badge.svg"></a>
  <a href="https://pkg.go.dev/github.com/duxweb/oro"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/duxweb/oro.svg"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-MIT-black.svg"></a>
  <img alt="Go" src="https://img.shields.io/badge/go-1.27+-00ADD8.svg">
</p>

---

## Benchmarks

Measured on **Apple M4 Pro**, **Go 1.27.4**, using the **exact same underlying SQL drivers** (`mattn/go-sqlite3` for SQLite and `go-sql-driver/mysql` for MySQL 8.4.13) across all five ORMs (`benchmarks/ormbench`, `-benchtime=1s -count=5`, medians):

<p align="center">
  <img src="assets/readme/benchmark-chart.svg" alt="Oro Benchmark Latency Medians vs Bun, GORM, XORM, and LaravelGo on MySQL 8.4 and SQLite" width="100%" />
</p>

### MySQL 8.4.13 — Latency & Memory Medians (`ns/op` · `B/op` / `allocs/op`, lower is better)

| Benchmark | Oro | GORM | XORM | Bun | LaravelGo |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `FirstByCode` | **38,886 ns** (**4,393 B** / 53) | 67,080 ns (4,970 B / 85) | 73,152 ns (6,904 B / 188) | 41,949 ns (6,139 B / **36**) | 71,705 ns (4,641 B / 88) |
| `WhereList` (20 rows) | **58,566 ns** (**9,023 B** / 148) | 111,056 ns (13,149 B / 296) | 118,345 ns (37,375 B / 937) | 64,338 ns (15,832 B / **136**) | 127,793 ns (18,014 B / 240) |
| `DeleteByCode` | **119,145 ns** (3,701 B / 30) | 187,738 ns (3,852 B / 61) | 163,829 ns (5,301 B / 161) | 136,359 ns (5,597 B / **21**) | 145,379 ns (**1,817 B** / 42) |
| `UpdateByCode` | **109,770 ns** (5,517 B / 54) | 141,806 ns (4,577 B / 65) | 125,929 ns (**2,968 B** / 67) | 113,292 ns (5,123 B / **18**) | 149,405 ns (3,398 B / 70) |
| `Create` (1 row) | 192,011 ns (8,130 B / 119) | 208,356 ns (4,350 B / 50) | 198,526 ns (**3,739 B** / 74) | **115,391 ns** (5,268 B / **23**) | 194,727 ns (6,345 B / 131) |
| `CreateMany100` | 925,516 ns (**66,947 B** / **815**) | 955,204 ns (110,436 B / 1,128) | 1,042,891 ns (176,311 B / 3,739) | **913,274 ns** (69,974 B / 1,001) | 12,663,174 ns (671,593 B / 13,542) |
| `PreloadHasMany` (220 rows) | 315,618 ns (97,138 B / **1,174**) | 425,807 ns (73,805 B / 2,423) | 353,838 ns (183,963 B / 5,102) | **241,887 ns** (**52,224 B** / 1,741) | 405,517 ns (130,417 B / 1,867) |

### SQLite (`mattn/go-sqlite3`) — Latency & Memory Medians (`ns/op` · `B/op` / `allocs/op`, lower is better)

| Benchmark | Oro | GORM | XORM | Bun | LaravelGo |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `FirstByCode` | 11,348 ns (**4,343 B** / 65) | 14,879 ns (4,735 B / 91) | 18,792 ns (7,317 B / 220) | **6,785 ns** (6,159 B / **46**) | 9,931 ns (5,075 B / 109) |
| `WhereList` (20 rows) | **26,259 ns** (**10,022 B** / 197) | 35,912 ns (13,981 B / 339) | 60,777 ns (46,318 B / 1,158) | 29,085 ns (16,904 B / **184**) | 43,744 ns (31,911 B / 583) |
| `DeleteByCode` | 3,915 ns (3,644 B / 28) | 6,720 ns (3,924 B / 64) | 7,852 ns (5,294 B / 162) | 4,708 ns (5,590 B / **21**) | **3,435 ns** (**1,786 B** / 42) |
| `UpdateByCode` | 4,568 ns (5,558 B / 53) | 5,437 ns (4,580 B / 64) | 4,139 ns (**3,242 B** / 78) | **3,669 ns** (5,116 B / **17**) | 5,503 ns (3,392 B / 69) |
| `Create` (1 row) | 10,075 ns (6,534 B / 113) | 9,034 ns (5,094 B / 66) | **5,774 ns** (**3,630 B** / 69) | 10,970 ns (5,732 B / **35**) | 12,565 ns (4,995 B / 117) |
| `CreateMany100` | 262,038 ns (104,007 B / 1,946) | **202,637 ns** (122,403 B / 1,757) | 407,872 ns (176,228 B / 3,847) | 271,895 ns (**72,930 B** / **1,125**) | 2,615,555 ns (536,887 B / 12,296) |
| `PreloadHasMany` (220 rows) | 223,093 ns (109,557 B / **1,626**) | 176,649 ns (71,478 B / 2,418) | 191,003 ns (173,143 B / 4,673) | **131,501 ns** (**50,384 B** / 1,743) | 212,242 ns (127,331 B / 1,866) |

- **MySQL 8.4 Leadership**: Oro ranks **#1 in latency on 4 of 7 MySQL benchmarks** (`FirstByCode`, `WhereList`, `UpdateByCode`, `DeleteByCode`) and **#2 on the remaining 3**, with the lowest memory/allocations on `CreateMany100` (`66,947 B / 815 allocs`) and fewest allocations on `PreloadHasMany` (`1,174 allocs/op`).
- **SQLite List & Memory Efficiency**: Under fair `mattn/go-sqlite3`, Oro leads `WhereList` in both latency and memory, leads `FirstByCode` in memory, and achieves the fewest allocations in `PreloadHasMany` (`1,626 allocs/op`).
- **Honest Trade-offs**: `Create` and `CreateMany100` in Oro include automatic generated-ID hydration, soft-delete metadata, and extension hook evaluation; for raw write throughput without hooks, use `db.Table(...)` or `db.Raw(...)`.

See [`benchmarks/ormbench/README.md`](benchmarks/ormbench/README.md) for reproduction commands and full methodology.

---

## Why Oro

Oro is a **pre-1.0 public preview** requiring **Go 1.27+** (for method-level generics). It avoids struct-tag mini-languages, mandatory code generation, ambiguous zero-value writes, and import-cycle-inducing relation fields.

| Common ORM friction | Oro's answer |
| :--- | :--- |
| Schema metadata hidden in struct tags | A model-local `Define(*oro.SchemaBuilder)` method with a typed schema builder. |
| Generated clients and entity packages | Plain Go structs and direct generic query entries (`db.Use[T]()`). |
| Zero-value updates are ambiguous | Updates use `oro.Map`; writes state explicitly which fields change. |
| Associations create import cycles | Relations are methods returning `oro.Relation`, not embedded struct fields. |
| Dynamic table code loses structure | `db.Table(...).MapTo[T]()` maps rows into DTOs without `db` tags. |
| Raw SQL ignores table prefixes | `db.TableName(...)` exposes the current prefixed table name. |
| Multi-DB support is bolted on later | Named connections, read replicas, tenancy, sharding, and drivers are first-class. |

Oro keeps the public entrypoints intentionally small:

```go
db.Use[Product]()      // model query, Go field names
db.Table("products")   // table query, database column names
db.Raw("select ...")   // raw SQL
```

---

## Architecture

<p align="center">
  <img src="assets/readme/architecture.svg" alt="Oro Two-Layer AST Pipeline Architecture" width="100%" />
</p>

Oro adapters (`driver/sqlite`, `driver/mysql`, `driver/pgsql`) wrap standard `database/sql` without forcing a concrete driver — applications choose the real SQL driver via normal blank imports.

For Unicode simple case folding with the default `sqlite.Open` driver, replace the blank import of `modernc.org/sqlite` with `_ "github.com/duxweb/oro/driver/sqlite/unicodefold"`. This enables a deterministic function on both sides of `ILike`, `NotILike`, `ContainsFold`, `StartsWithFold` and `EndsWithFold`. Native SQLite (including wrapped or custom drivers) normally folds ASCII only. MySQL uses the column collation and PostgreSQL uses native `ILIKE`.


---

## Quick Start

Install Oro and your preferred `database/sql` driver:

```bash
go get github.com/duxweb/oro
```

Minimal working example with in-memory SQLite:

```go
package main

import (
    "context"
    "log"

    oro "github.com/duxweb/oro"
    "github.com/duxweb/oro/driver/sqlite"
    _ "modernc.org/sqlite" // or _ "github.com/mattn/go-sqlite3"
)

type Product struct {
    oro.Model
    Code  string
    Price uint
}

func (Product) Define(s *oro.SchemaBuilder) {
    s.Table("products")
    s.Field("Code").String().Unique()
    s.Field("Price").Uint().Default(0)
}

func main() {
    ctx := context.Background()

    db, err := oro.Open(oro.Config{
        Connections: map[string]oro.ConnectionConfig{
            "default": {Driver: sqlite.Open(":memory:")},
        },
    })
    if err != nil {
        log.Fatal(err)
    }
    defer db.Close(ctx)

    if err := db.Register(Product{}); err != nil {
        log.Fatal(err)
    }
    if err := db.Sync(ctx); err != nil {
        log.Fatal(err)
    }

    created, err := db.Use[Product]().Create(ctx, &Product{Code: "P001", Price: 100})
    if err != nil {
        log.Fatal(err)
    }

    found, err := db.Use[Product]().
        Where(oro.Field("Price").Gte(100)).
        Where("Code", "P001").
        First(ctx)
    if err != nil {
        log.Fatal(err)
    }

    log.Printf("created=%d found=%s", created.ID, found.Code)
}
```

---

## Capability Matrix

| Capability | Highlights |
| :--- | :--- |
| **Explicit Schema & Sync** | `Define(s *oro.SchemaBuilder)` for types, defaults, indexes, unique/fulltext, optimistic locks; non-destructive `db.Sync(ctx)` with schema snapshots. |
| **Typed Queries & DTO Mapping** | `Where`, `WhereGroup`, `WhereWhen`, `OrderBy`; `Paginate`, `SimplePaginate`, `CursorPaginate` (keyset cursors), Go `iter.Seq2` streaming (`ChunkSeq`, `ChunkByIDSeq`, `LazyByID`); `First`/`Find` return `nil, nil` on miss; `MapTo[T]()` for table & raw SQL DTOs. |
| **Cycle-Free Relations** | Methods returning `oro.Relation` (`HasMany`, `HasOne`, `BelongsTo`, `ManyToMany`), eager `With`, `WhereHas`, `WithCount`, `WithExists`. |
| **Explicit Writes & Transactions** | `Create`, `CreateMany`, `Update(ctx, oro.Map{...})`, `oro.Increment`/`Decrement`, `LockForUpdate`, retries, isolation levels, nested savepoints, and `TransactionContext`/`WithTx` context propagation. |
| **Multi-Driver & Extensions** | SQLite, MySQL, PostgreSQL; named connections, read replicas, table prefixes; first-party `tenant`, `sharding`, `softdelete`, `audit`, `encrypted` (AES-256-GCM + key rotation), `metrics`, `logroll`. |

### Comparison

| Project | Workflow | Strength | Tradeoff | Oro position |
| :--- | :--- | :--- | :--- | :--- |
| GORM | Struct models + tags + AutoMigrate | Mature, broad ecosystem | Tag-heavy metadata and broad association behavior | Keeps auto-sync style, makes schema and writes explicit |
| Ent | Schema definitions + code generation | Strong compile-time graph API | Codegen is central | No codegen, smaller public surface |
| Bun | SQL-first builder + models | Fast and close to SQL | Less model-level automation | Keeps SQL clarity, adds schema sync and relation methods |
| XORM | Traditional ORM mapping | Simple model CRUD | Older API shape | More explicit generics and sync rules |
| **Oro** | Plain structs + `Define` + generic queries | Clear boundaries, no codegen, multi-driver | Requires Go 1.27+ generics | Designed for modern Go applications |

---

## Documentation & License

- English docs: <https://duxweb.github.io/oro/>
- 中文文档: <https://duxweb.github.io/oro/zh-cn/>
- AI/LLM index: <https://duxweb.github.io/oro/llms.txt>
- Examples: [`examples/`](examples/)
- Benchmarks: [`benchmarks/ormbench/`](benchmarks/ormbench/)
- AI Agent Skill: `npx skills add duxweb/oro`

Oro is released under the MIT License. See [`LICENSE`](LICENSE).
