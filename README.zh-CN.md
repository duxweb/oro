<p align="center">
  <img src="assets/readme/hero-zh.svg" alt="Oro — 面向 Go 的泛型优先 ORM" width="100%" />
</p>

<p align="center">
  <a href="https://duxweb.github.io/oro/zh-cn/">中文文档</a> &middot;
  <a href="https://duxweb.github.io/oro/">English Docs</a> &middot;
  <a href="#性能基准">性能基准</a> &middot;
  <a href="#快速开始">快速开始</a> &middot;
  <a href="https://github.com/duxweb/oro/issues">反馈</a>
</p>

<p align="center">
  <a href="README.md">English</a> | 简体中文
</p>

<p align="center">
  <a href="https://github.com/duxweb/oro/actions/workflows/pages.yml"><img alt="Docs" src="https://github.com/duxweb/oro/actions/workflows/pages.yml/badge.svg"></a>
  <a href="https://pkg.go.dev/github.com/duxweb/oro"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/duxweb/oro.svg"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-MIT-black.svg"></a>
  <img alt="Go" src="https://img.shields.io/badge/go-1.27+-00ADD8.svg">
</p>

---

## 性能基准

测试环境：**Apple M4 Pro**，**Go 1.27.4**，五个 ORM 使用**完全相同的底层数据库驱动**（SQLite 为 `mattn/go-sqlite3`，MySQL 8.4.13 为 `go-sql-driver/mysql`），运行 `benchmarks/ormbench`（`-benchtime=1s -count=5`，取中位数）：

<p align="center">
  <img src="assets/readme/benchmark-chart.svg" alt="Oro 与 Bun、GORM、XORM、LaravelGo 的 MySQL 8.4 与 SQLite 延迟中位数对比" width="100%" />
</p>

### MySQL 8.4.13 — 延迟与内存分配中位数（`ns/op` · `B/op` / `allocs/op`，越低越好）

| 基准项 | Oro | GORM | XORM | Bun | LaravelGo |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `FirstByCode` | **38,886 ns** (**4,393 B** / 53) | 67,080 ns (4,970 B / 85) | 73,152 ns (6,904 B / 188) | 41,949 ns (6,139 B / **36**) | 71,705 ns (4,641 B / 88) |
| `WhereList`（20 条） | **58,566 ns** (**9,023 B** / 148) | 111,056 ns (13,149 B / 296) | 118,345 ns (37,375 B / 937) | 64,338 ns (15,832 B / **136**) | 127,793 ns (18,014 B / 240) |
| `DeleteByCode` | **119,145 ns** (3,701 B / 30) | 187,738 ns (3,852 B / 61) | 163,829 ns (5,301 B / 161) | 136,359 ns (5,597 B / **21**) | 145,379 ns (**1,817 B** / 42) |
| `UpdateByCode` | **109,770 ns** (5,517 B / 54) | 141,806 ns (4,577 B / 65) | 125,929 ns (**2,968 B** / 67) | 113,292 ns (5,123 B / **18**) | 149,405 ns (3,398 B / 70) |
| `Create`（1 条） | 192,011 ns (8,130 B / 119) | 208,356 ns (4,350 B / 50) | 198,526 ns (**3,739 B** / 74) | **115,391 ns** (5,268 B / **23**) | 194,727 ns (6,345 B / 131) |
| `CreateMany100` | 925,516 ns (**66,947 B** / **815**) | 955,204 ns (110,436 B / 1,128) | 1,042,891 ns (176,311 B / 3,739) | **913,274 ns** (69,974 B / 1,001) | 12,663,174 ns (671,593 B / 13,542) |
| `PreloadHasMany`（220 条） | 315,618 ns (97,138 B / **1,174**) | 425,807 ns (73,805 B / 2,423) | 353,838 ns (183,963 B / 5,102) | **241,887 ns** (**52,224 B** / 1,741) | 405,517 ns (130,417 B / 1,867) |

### SQLite（`mattn/go-sqlite3`）— 延迟与内存分配中位数（`ns/op` · `B/op` / `allocs/op`，越低越好）

| 基准项 | Oro | GORM | XORM | Bun | LaravelGo |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `FirstByCode` | 11,348 ns (**4,343 B** / 65) | 14,879 ns (4,735 B / 91) | 18,792 ns (7,317 B / 220) | **6,785 ns** (6,159 B / **46**) | 9,931 ns (5,075 B / 109) |
| `WhereList`（20 条） | **26,259 ns** (**10,022 B** / 197) | 35,912 ns (13,981 B / 339) | 60,777 ns (46,318 B / 1,158) | 29,085 ns (16,904 B / **184**) | 43,744 ns (31,911 B / 583) |
| `DeleteByCode` | 3,915 ns (3,644 B / 28) | 6,720 ns (3,924 B / 64) | 7,852 ns (5,294 B / 162) | 4,708 ns (5,590 B / **21**) | **3,435 ns** (**1,786 B** / 42) |
| `UpdateByCode` | 4,568 ns (5,558 B / 53) | 5,437 ns (4,580 B / 64) | 4,139 ns (**3,242 B** / 78) | **3,669 ns** (5,116 B / **17**) | 5,503 ns (3,392 B / 69) |
| `Create`（1 条） | 10,075 ns (6,534 B / 113) | 9,034 ns (5,094 B / 66) | **5,774 ns** (**3,630 B** / 69) | 10,970 ns (5,732 B / **35**) | 12,565 ns (4,995 B / 117) |
| `CreateMany100` | 262,038 ns (104,007 B / 1,946) | **202,637 ns** (122,403 B / 1,757) | 407,872 ns (176,228 B / 3,847) | 271,895 ns (**72,930 B** / **1,125**) | 2,615,555 ns (536,887 B / 12,296) |
| `PreloadHasMany`（220 条） | 223,093 ns (109,557 B / **1,626**) | 176,649 ns (71,478 B / 2,418) | 191,003 ns (173,143 B / 4,673) | **131,501 ns** (**50,384 B** / 1,743) | 212,242 ns (127,331 B / 1,866) |

- **MySQL 8.4 全面领先**：在真实 MySQL 8.4 上，Oro 在 **7 项基准中拿下 4 项延迟第一**（`FirstByCode`、`WhereList`、`UpdateByCode`、`DeleteByCode`），其余 3 项均列第二，并在 `CreateMany100`（`66,947 B / 815 allocs`）与 `PreloadHasMany`（`1,174 allocs/op`）上实现全场最低堆分配。
- **SQLite 列表与内存效率**：在公平 `mattn/go-sqlite3` 驱动下，Oro 在 `WhereList` 延迟与内存上双第一，`FirstByCode` 内存最低，且 `PreloadHasMany` 堆分配次数全场最少（`1,626 allocs/op`）。
- **写入路径权衡**：`Create` 与 `CreateMany100` 包含自动 ID 回填、软删除元数据与扩展钩子求值；若需绕过钩子追求原始写吞吐，可直接使用 `db.Table(...)` 或 `db.Raw(...)`。

完整复现命令与测试方法见 [`benchmarks/ormbench/README.md`](benchmarks/ormbench/README.md)。

---

## 为什么是 Oro

Oro 目前是 **pre-1.0 公开预览版**，需要 **Go 1.27+**（使用 Go 方法级泛型）。它告别重度结构体标签 DSL、强制代码生成、模糊的零值写入以及导致循环依赖的嵌入关联字段。

| 常见 ORM 痛点 | Oro 的做法 |
| :--- | :--- |
| Schema 元数据藏在复杂 struct tag 中 | 在模型本地通过 `Define(*oro.SchemaBuilder)` 显式声明结构。 |
| 依赖代码生成客户端与实体包 | 直接使用普通 Go 结构体与泛型查询入口（`db.Use[T]()`）。 |
| 零值更新语义模糊 | 更新统一使用 `oro.Map`，明确写出要修改的字段。 |
| 关联字段容易造成包循环依赖 | 关联以返回 `oro.Relation` 的方法声明，不侵入结构体字段。 |
| 动态表查询缺少类型映射 | `db.Table(...).MapTo[T]()` 无需 `db` tag 即可映射为 DTO。 |
| 原生 SQL 容易忽略表前缀 | `db.TableName(...)` 直接返回带当前前缀的真实表名。 |
| 多库、多租户、分表能力后补 | 命名连接、读写分离、多租户、分表与多驱动均为一等能力。 |

公开查询入口刻意保持克制：

```go
db.Use[Product]()      // 模型查询，使用 Go 字段名
db.Table("products")   // 裸表查询，使用数据库列名
db.Raw("select ...")   // 原生 SQL
```

---

## 架构

<p align="center">
  <img src="assets/readme/architecture.svg" alt="Oro 双层 AST 管线架构" width="100%" />
</p>

Oro 适配器（`driver/sqlite`、`driver/mysql`、`driver/pgsql`）仅封装标准库 `database/sql`，不强制绑定具体驱动，业务侧通过常规匿名 import 自由选择底层驱动。

---

## 快速开始

安装 Oro 与所需的 `database/sql` 驱动：

```bash
go get github.com/duxweb/oro
```

使用内存 SQLite 的最小可运行示例：

```go
package main

import (
    "context"
    "log"

    oro "github.com/duxweb/oro"
    "github.com/duxweb/oro/driver/sqlite"
    _ "modernc.org/sqlite" // 或 _ "github.com/mattn/go-sqlite3"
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

## 能力矩阵

| 能力 | 核心特性 |
| :--- | :--- |
| **显式 Schema 与自动同步** | `Define(s *oro.SchemaBuilder)` 定义字段、默认值、索引、唯一/全文索引与乐观锁；`db.Sync(ctx)` 基于快照做非破坏性同步。 |
| **泛型查询与 DTO 映射** | `Where`、`WhereGroup`、`WhereWhen`、排序；`Paginate`、`SimplePaginate`、`CursorPaginate`（游标分页）与 Go 原生 `iter.Seq2` 流式迭代（`ChunkSeq`、`ChunkByIDSeq`、`LazyByID`）；查无记录返回 `nil, nil`；`MapTo[T]()` 支持裸表与原生 SQL DTO 映射。 |
| **无循环依赖关联** | 以返回 `oro.Relation` 的方法定义 `HasMany`/`HasOne`/`BelongsTo`/`ManyToMany`，支持 `With`、`WhereHas`、`WithCount`、`WithExists`。 |
| **显式写入与事务** | `Create`、`CreateMany`、`Update(ctx, oro.Map{...})`、`oro.Increment`/`Decrement`、`LockForUpdate`、重试、隔离级别、嵌套保存点与 `TransactionContext`/`WithTx` 上下文事务传播。 |
| **多驱动与官方扩展** | 支持 SQLite、MySQL、PostgreSQL；命名连接、读写分离、表前缀；内置 `tenant`、`sharding`、`softdelete`、`audit`、`encrypted`（AES-256-GCM 字段加密与密钥轮换）、`metrics`、`logroll`。 |

### 与主流方案对比

| 项目 | 工作流 | 优势 | 权衡 | Oro 定位 |
| :--- | :--- | :--- | :--- | :--- |
| GORM | 结构体 + Tag + AutoMigrate | 生态成熟 | Tag 元数据重、关联隐式行为多 | 保留自动同步体验，让 Schema 与写入更显式 |
| Ent | Schema 定义 + 代码生成 | 编译期图查询强 | 强依赖代码生成流程 | 零代码生成、更小的公开 API 表面 |
| Bun | SQL 优先构建器 + 模型 | 贴近 SQL、速度快 | 模型层自动化较少 | 保持 SQL 透明度，同时提供结构同步与方法关联 |
| XORM | 传统 ORM 映射 | 基础 CRUD 简单 | API 形态偏旧 | 更清晰的泛型入口与显式同步规则 |
| **Oro** | 普通结构体 + `Define` + 泛型查询 | 边界清晰、无代码生成、多驱动 | 需要 Go 1.27+ 方法泛型 | 面向现代 Go 业务应用设计 |

---

## 文档与许可证

- 中文文档：<https://duxweb.github.io/oro/zh-cn/>
- English docs: <https://duxweb.github.io/oro/>
- AI/LLM 索引：<https://duxweb.github.io/oro/llms.txt>
- 示例代码：[`examples/`](examples/)
- 性能基准：[`benchmarks/ormbench/`](benchmarks/ormbench/)
- AI Agent Skill：`npx skills add duxweb/oro`

Oro 使用 MIT 许可证发布，见 [`LICENSE`](LICENSE)。
