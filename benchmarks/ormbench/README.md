# Oro ORM Benchmarks

This directory is a standalone Go module (`github.com/duxweb/oro/benchmarks/ormbench`) so benchmark-only dependencies do not pollute the root `github.com/duxweb/oro` module.

Compared libraries:

- **Oro** (`github.com/duxweb/oro` via local `replace`)
- **GORM** (`gorm.io/gorm` v1.31.1)
- **XORM** (`xorm.io/xorm` v1.3.11)
- **Bun** (`github.com/uptrace/bun` v1.2.18)
- **LaravelGo** (`go.laravel.com/model` + `go.laravel.com/db` v0.2.0)

## Methodology & Fairness

- Every ORM runs against the **exact same underlying SQL driver** (`github.com/mattn/go-sqlite3` v1.14.34 for SQLite, `github.com/go-sql-driver/mysql` v1.10.1 for MySQL, `github.com/jackc/pgx/v5` v5.12.0 for PostgreSQL).
- Each benchmark uses identical table schemas (`products` with soft-delete and unique `code` index; `bench_authors` + `bench_posts` for `PreloadHasMany`), identical seed data (1,000 products / 50 authors × 10 posts), and `SkipDefaultTransaction: true` where supported.
- XORM does not provide a built-in `HasMany` eager preloader; its `BenchmarkPreloadHasMany` uses the idiomatic 2-query `In("author_id", ids)` batch preload pattern to avoid N+1 queries.
- All published numbers are **medians of 5 runs** (`-benchtime=1s -count=5`, `-benchmem`).

## Reference Results — SQLite (Fair `mattn/go-sqlite3`)

- **Hardware**: Apple M4 Pro (14-core CPU, 64 GB RAM), macOS `darwin/arm64`
- **Go**: `go1.27.4`
- **Command**:
  ```bash
  cd benchmarks/ormbench
  CGO_ENABLED=1 ORO_BENCH_DRIVER=sqlite ORO_BENCH_SQLITE_DRIVER=mattn \
    GOWORK=off go test -bench=. -benchmem -run '^$' -benchtime=1s -count=5 -timeout=0
  ```

### SQLite Latency Median (`ns/op`, lower is better)

| Benchmark | Oro | GORM | XORM | Bun | LaravelGo |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `FirstByCode` (point lookup) | 11,348 | 14,879 | 18,792 | **6,785** | 9,931 |
| `WhereList` (filtered + ordered, 20 rows) | **26,259** | 35,912 | 60,777 | 29,085 | 43,744 |
| `DeleteByCode` (hard delete) | 3,915 | 6,720 | 7,852 | 4,708 | **3,435** |
| `UpdateByCode` (single row update) | 4,568 | 5,437 | 4,139 | **3,669** | 5,503 |
| `Create` (single insert) | 10,075 | 9,034 | **5,774** | 10,970 | 12,565 |
| `CreateMany100` (100-row batch insert) | 262,038 | **202,637** | 407,872 | 271,895 | 2,615,555 |
| `PreloadHasMany` (20 authors + 200 posts) | 223,093 | 176,649 | 191,003 | **131,501** | 212,242 |

### SQLite Memory & Allocations Median (`B/op` / `allocs/op`, lower is better)

| Benchmark | Oro | GORM | XORM | Bun | LaravelGo |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `FirstByCode` | **4,343 B** / 65 | 4,735 B / 91 | 7,317 B / 220 | 6,159 B / **46** | 5,075 B / 109 |
| `WhereList` | **10,022 B** / 197 | 13,981 B / 339 | 46,318 B / 1,158 | 16,904 B / **184** | 31,911 B / 583 |
| `DeleteByCode` | 3,644 B / 28 | 3,924 B / 64 | 5,294 B / 162 | 5,590 B / **21** | **1,786 B** / 42 |
| `UpdateByCode` | 5,558 B / 53 | 4,580 B / 64 | **3,242 B** / 78 | 5,116 B / **17** | 3,392 B / 69 |
| `Create` | 6,534 B / 113 | 5,094 B / 66 | **3,630 B** / 69 | 5,732 B / **35** | 4,995 B / 117 |
| `CreateMany100` | 104,007 B / 1,946 | 122,403 B / 1,757 | 176,228 B / 3,847 | **72,930 B** / **1,125** | 536,887 B / 12,296 |
| `PreloadHasMany` | 109,557 B / **1,626** | 71,478 B / 2,418 | 173,143 B / 4,673 | **50,384 B** / 1,743 | 127,331 B / 1,866 |

## Reference Results — MySQL 8.4.13 (`go-sql-driver/mysql`)

- **Database**: MySQL `8.4.13` on local `127.0.0.1:3306`
- **Hardware / Go**: Apple M4 Pro, `go1.27.4`, `-benchtime=1s -count=5`
- **Command**:
  ```bash
  cd benchmarks/ormbench
  ORO_BENCH_DRIVER=mysql \
    ORO_BENCH_DSN="root:root@tcp(127.0.0.1:3306)/duxorm_bench?parseTime=true&multiStatements=true&clientFoundRows=true" \
    GOWORK=off go test -bench=. -benchmem -run '^$' -benchtime=1s -count=5 -timeout=0
  ```

### MySQL 8.4 Latency Median (`ns/op`, lower is better)

| Benchmark | Oro | GORM | XORM | Bun | LaravelGo |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `FirstByCode` (point lookup) | **38,886** | 67,080 | 73,152 | 41,949 | 71,705 |
| `WhereList` (filtered + ordered, 20 rows) | **58,566** | 111,056 | 118,345 | 64,338 | 127,793 |
| `DeleteByCode` (hard delete) | **119,145** | 187,738 | 163,829 | 136,359 | 145,379 |
| `UpdateByCode` (single row update) | **109,770** | 141,806 | 125,929 | 113,292 | 149,405 |
| `Create` (single insert) | 192,011 | 208,356 | 198,526 | **115,391** | 194,727 |
| `CreateMany100` (100-row batch insert) | 925,516 | 955,204 | 1,042,891 | **913,274** | 12,663,174 |
| `PreloadHasMany` (20 authors + 200 posts) | 315,618 | 425,807 | 353,838 | **241,887** | 405,517 |

### MySQL 8.4 Memory & Allocations Median (`B/op` / `allocs/op`, lower is better)

| Benchmark | Oro | GORM | XORM | Bun | LaravelGo |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `FirstByCode` | **4,393 B** / 53 | 4,970 B / 85 | 6,904 B / 188 | 6,139 B / **36** | 4,641 B / 88 |
| `WhereList` | **9,023 B** / 148 | 13,149 B / 296 | 37,375 B / 937 | 15,832 B / **136** | 18,014 B / 240 |
| `DeleteByCode` | 3,701 B / 30 | 3,852 B / 61 | 5,301 B / 161 | 5,597 B / **21** | **1,817 B** / 42 |
| `UpdateByCode` | 5,517 B / 54 | 4,577 B / 65 | **2,968 B** / 67 | 5,123 B / **18** | 3,398 B / 70 |
| `Create` | 8,130 B / 119 | 4,350 B / 50 | **3,739 B** / 74 | 5,268 B / **23** | 6,345 B / 131 |
| `CreateMany100` | **66,947 B** / **815** | 110,436 B / 1,128 | 176,311 B / 3,739 | 69,974 B / 1,001 | 671,593 B / 13,542 |
| `PreloadHasMany` | 97,138 B / **1,174** | 73,805 B / 2,423 | 183,963 B / 5,102 | **52,224 B** / 1,741 | 130,417 B / 1,867 |

### Key Takeaways

- **MySQL 8.4 Leadership**: On real networked MySQL 8.4, Oro is **#1 in latency across 4 of 7 benchmarks** (`FirstByCode`, `WhereList`, `UpdateByCode`, `DeleteByCode`) and **#2 in the remaining 3** (`Create`, `CreateMany100`, `PreloadHasMany`), while achieving the **lowest memory in `FirstByCode`, `WhereList`, and `CreateMany100`** and the **fewest heap allocations in `CreateMany100` (`815 allocs/op`) and `PreloadHasMany` (`1,174 allocs/op`)**.
- **SQLite List & Memory Efficiency**: Under fair `mattn/go-sqlite3`, Oro is **#1 in `WhereList` latency and memory**, **#1 in `FirstByCode` memory**, and achieves the **fewest heap allocations in `PreloadHasMany` (`1,626 allocs/op`)**.
- **Batch Inserts vs Loop Inserts**: Oro, GORM, XORM, and Bun emit multi-row `INSERT` statements for `CreateMany100`; `go.laravel.com/model.CreateMany` currently inserts rows individually, which explains its higher `CreateMany100` latency on both SQLite and MySQL.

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
# PostgreSQL
cd benchmarks/ormbench
ORO_BENCH_DRIVER=pgsql \
  GOWORK=off go test -bench=. -benchmem -run '^$' -benchtime=1s -count=5 -timeout=0
```

## CI Regression Workflow

A manual GitHub Actions workflow (`.github/workflows/benchmark.yml`) is included so maintainers can trigger reproducible SQLite regression runs on demand before releases.
