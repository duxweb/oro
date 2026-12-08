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

Measured on **Apple M4 Pro**, **Go 1.27.4**, using the **exact same underlying SQLite driver (`mattn/go-sqlite3`)** across all four ORMs (`benchmarks/ormbench`, `-benchtime=1s -count=5`, medians):

<p align="center">
  <img src="assets/readme/benchmark-chart.svg" alt="Oro SQLite Benchmark Latency Medians vs GORM, XORM, and Bun" width="100%" />
</p>

### Latency Median (`ns/op`, lower is better)

| Benchmark | Oro | GORM | XORM | Bun |
| :--- | ---: | ---: | ---: | ---: |
| `FirstByCode` (point lookup) | **4,991** | 7,418 | 11,334 | 6,364 |
| `WhereList` (20 rows) | **24,801** | 34,338 | 57,510 | 28,454 |
| `DeleteByCode` (hard delete) | **3,646** | 6,731 | 8,199 | 4,516 |
| `UpdateByCode` (single row) | 4,366 | 5,536 | 4,085 | **3,272** |
| `Create` (single insert) | 10,446 | 9,728 | **6,247** | 7,964 |
| `CreateMany100` (100-row batch) | 255,154 | 194,292 | 208,477 | **172,829** |
| `PreloadHasMany` (20 authors + 200 posts) | 215,209 | 176,225 | 190,803 | **134,461** |

### Memory & Allocations Median (`B/op` / `allocs/op`, lower is better)

| Benchmark | Oro | GORM | XORM | Bun |
| :--- | ---: | ---: | ---: | ---: |
| `FirstByCode` | **4,339 B** / 65 | 4,725 B / 91 | 7,314 B / 220 | 6,156 B / **46** |
| `WhereList` | **10,016 B** / 197 | 13,951 B / 339 | 46,292 B / 1,158 | 16,904 B / **184** |
| `DeleteByCode` | **3,642 B** / 28 | 3,923 B / 64 | 5,292 B / 162 | 5,588 B / **21** |
| `UpdateByCode` | 5,554 B / 53 | 4,577 B / 64 | **3,240 B** / 78 | 5,113 B / **17** |
| `Create` | 6,533 B / 113 | 5,094 B / 66 | **3,630 B** / 69 | 5,732 B / **35** |
| `CreateMany100` | 103,968 B / 1,946 | 122,371 B / 1,757 | 176,204 B / 3,850 | **72,934 B** / **1,128** |
| `PreloadHasMany` | 109,511 B / **1,626** | 71,383 B / 2,418 | 173,039 B / 4,673 | **50,384 B** / 1,743 |

- **Read & Delete Hot Paths**: Oro leads `FirstByCode`, `WhereList`, and `DeleteByCode` in both latency and memory footprint.
- **Preload Allocation Efficiency**: Oro achieves the fewest heap allocations (`1,626 allocs/op`) across all four ORMs in `PreloadHasMany` (220 hydrated rows).
- **Honest Write Trade-offs**: `Create` and `CreateMany100` include automatic generated-ID hydration, soft-delete metadata, and extension hook evaluation; for raw write throughput without hooks, use `db.Table(...)` or `db.Raw(...)`.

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

Oro is released under the MIT License. See [`LICENSE`](LICENSE).
