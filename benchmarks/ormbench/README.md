# Oro ORM Benchmarks

This directory is a standalone Go module (`github.com/duxweb/oro/benchmarks/ormbench`) so benchmark-only dependencies do not pollute the root `github.com/duxweb/oro` module.

Compared libraries:

- **Oro** (`github.com/duxweb/oro` via local `replace`)
- **GORM** (`gorm.io/gorm` v1.31.1)
- **XORM** (`xorm.io/xorm` v1.3.11)
- **Bun** (`github.com/uptrace/bun` v1.2.18)

## Methodology & Fairness

- Every ORM runs against the **exact same underlying SQL driver** (`github.com/mattn/go-sqlite3` v1.14.34 for SQLite, `github.com/go-sql-driver/mysql` v1.10.0 for MySQL, `github.com/jackc/pgx/v5` v5.10.0 for PostgreSQL).
- Each benchmark uses identical table schemas (`products` with soft-delete and unique `code` index; `bench_authors` + `bench_posts` for `PreloadHasMany`), identical seed data (1,000 products / 50 authors × 10 posts), and `SkipDefaultTransaction: true` where supported.
- XORM does not provide a built-in `HasMany` eager preloader; its `BenchmarkPreloadHasMany` uses the idiomatic 2-query `In("author_id", ids)` batch preload pattern to avoid N+1 queries.
- All published numbers are **medians of 5 runs** (`-benchtime=1s -count=5`).

## Latest Reference Results (SQLite, Fair `mattn/go-sqlite3`)

- **Hardware**: Apple M4 Pro (14-core CPU, 64 GB RAM), macOS `darwin/arm64`
- **Go**: `go1.27.4`
- **Command**:
  ```bash
  cd benchmarks/ormbench
  CGO_ENABLED=1 ORO_BENCH_DRIVER=sqlite ORO_BENCH_SQLITE_DRIVER=mattn \
    go test -bench=. -benchmem -run '^$' -benchtime=1s -count=5 -timeout=0
  ```

### Latency Median (`ns/op`, lower is better)

| Benchmark | Oro | GORM | XORM | Bun |
| --- | ---: | ---: | ---: | ---: |
| `FirstByCode` (point lookup) | **4,991** | 7,418 | 11,334 | 6,364 |
| `WhereList` (filtered + ordered, 20 rows) | **24,801** | 34,338 | 57,510 | 28,454 |
| `DeleteByCode` (hard delete) | **3,646** | 6,731 | 8,199 | 4,516 |
| `UpdateByCode` (single row update) | 4,366 | 5,536 | 4,085 | **3,272** |
| `Create` (single insert) | 10,446 | 9,728 | **6,247** | 7,964 |
| `CreateMany100` (100-row batch insert) | 255,154 | 194,292 | 208,477 | **172,829** |
| `PreloadHasMany` (20 authors + 200 posts) | 215,209 | 176,225 | 190,803 | **134,461** |

### Memory & Allocations Median (`B/op` / `allocs/op`, lower is better)

| Benchmark | Oro | GORM | XORM | Bun |
| --- | ---: | ---: | ---: | ---: |
| `FirstByCode` | **4,339 B** / 65 | 4,725 B / 91 | 7,314 B / 220 | 6,156 B / **46** |
| `WhereList` | **10,016 B** / 197 | 13,951 B / 339 | 46,292 B / 1,158 | 16,904 B / **184** |
| `DeleteByCode` | **3,642 B** / 28 | 3,923 B / 64 | 5,292 B / 162 | 5,588 B / **21** |
| `UpdateByCode` | 5,554 B / 53 | 4,577 B / 64 | **3,240 B** / 78 | 5,113 B / **17** |
| `Create` | 6,533 B / 113 | 5,094 B / 66 | **3,630 B** / 69 | 5,732 B / **35** |
| `CreateMany100` | 103,968 B / 1,946 | 122,371 B / 1,757 | 176,204 B / 3,850 | **72,934 B** / **1,128** |
| `PreloadHasMany` | 109,511 B / **1,626** | 71,383 B / 2,418 | 173,039 B / 4,673 | **50,384 B** / 1,743 |

### Key Takeaways

- **Read & Delete Hot Paths**: Oro is the fastest ORM in `FirstByCode` (**1.49× faster than GORM**, **1.28× faster than Bun**, **2.27× faster than XORM**), `WhereList` (**1.38× faster than GORM**, **1.15× faster than Bun**, **2.32× faster than XORM**, and lowest memory), and `DeleteByCode` (**1.85× faster than GORM**, **1.24× faster than Bun**, lowest memory).
- **Preload Allocation Efficiency**: In `PreloadHasMany` (220 hydrated rows across 2 queries), Oro achieves the **fewest heap allocations (`1,626 allocs/op`)** among all four ORMs thanks to direct typed-slice preloading.
- **Write Trade-offs**: `Create` and `CreateMany100` in Oro include automatic RETURNING / generated-ID hydration and soft-delete / extension hook evaluation; for raw write throughput without hooks, see `db.Table(...)` or raw SQL handles.

## Running Against Other Drivers

Driver options:

- `ORO_BENCH_DRIVER=sqlite|mysql|pgsql`
- `ORO_BENCH_SQLITE_DRIVER=modernc|mattn`
- `ORO_BENCH_DSN=...`

Default DSNs:

- SQLite: in-memory shared-cache database
- MySQL: `root:root@tcp(localhost:3306)/duxorm?parseTime=true&multiStatements=true&clientFoundRows=true`
- PostgreSQL: `postgres://root@localhost/duxorm?sslmode=disable`

```bash
# MySQL
cd benchmarks/ormbench
ORO_BENCH_DRIVER=mysql \
  go test -bench=. -benchmem -run '^$' -benchtime=1s -count=5 -timeout=0

# PostgreSQL
cd benchmarks/ormbench
ORO_BENCH_DRIVER=pgsql \
  go test -bench=. -benchmem -run '^$' -benchtime=1s -count=5 -timeout=0
```

## CI Regression Workflow

A manual GitHub Actions workflow (`.github/workflows/benchmark.yml`) is included so maintainers can trigger reproducible SQLite regression runs on demand before releases.
