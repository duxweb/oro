# Oro 核心性能与架构复核

2026 年 12 月 5 日，以 `a82b181` 为基线。按核心仓库的非测试 Go 源文件计数（`find . -name '*.go' ! -name '*_test.go' | xargs wc -l`），包括驱动、扩展、示例和内部包。基线 29,926 行，当前 29,065 行，净减 861 行。所有导出 API 保持 100% 向后兼容。

## 本机性能

Apple M4 Pro，Go 1.27.4，每组运行五次（`-benchtime=250ms -count=5`）。除标注 `-cpu=4` 的并发缓存场景外，其余均在单个 Go 逻辑处理器（`-cpu=1`）下测量。表中耗时均为每次操作的中位数。SQLite 基准使用内存数据库且关闭默认事务，表结构与种子数据在计时前预热。

| 场景 | 基线 | 改动后 | 加速 | 分配变化（B/op, allocs/op） |
| --- | ---: | ---: | ---: | ---: |
| `FirstByCode`（单行主键/唯一索引查询） | 5,650 ns | 5,107 ns | 1.11× | 4,716 → 3,988 B，69 → 61 |
| `WhereList`（条件过滤 + 排序 + 20 行扫描） | 25,879 ns | 24,642 ns | 1.05× | 11,596 → 10,756 B，242 → 233 |
| `Create`（单行写入 + `RETURNING` 扫描） | 12,685 ns | 12,087 ns | 1.05× | 7,082 → 6,770 B，121 → 114 |
| `UpdateByCode`（条件更新单行） | 5,819 ns | 5,500 ns | 1.06× | 5,416 → 5,248 B，51 → 46 |
| `Serialize1000`（序列化 1,000 条模型记录） | 7,260.81 µs | 722.16 µs | 10.05× | 13,528,446 → 934,400 B，95,024 → 14,749 |
| `CacheParallel`（256 条键，`-cpu=1`） | 7.48 ns | 6.48 ns | 1.15× | 0 → 0 B，0 → 0 |
| `CacheParallel`（256 条键，`-cpu=4`） | 94.91 ns | 51.99 ns | 1.83× | 0 → 0 B，0 → 0 |
| `SchemaForTable`（65 个已注册模型查表） | 2,267 ns | 6.98 ns | 324.8× | 576 → 0 B，1 → 0 |

SQLite 内存读写场景的大部分耗时位于 `modernc.org/sqlite` 驱动与 SQL 执行层，ORM 层优化主要体现在每次查询减少 5–9 次堆分配以及消除语句缓存锁竞争。真实生产负载中的网络往返、磁盘 I/O 与锁等待仍需结合具体数据库另行采样。

复现命令如下：

```sh
go test -run '^$' -bench 'Benchmark(FirstByCode|WhereList|Create|UpdateByCode|Serialize1000|CacheParallel|SchemaForTable)' -benchmem -benchtime=250ms -count=5 -cpu=1 .
go test -run '^$' -bench 'BenchmarkCacheParallel' -benchmem -benchtime=250ms -count=5 -cpu=4 .
```

## 架构与行为

- **缓存与预编译语句**。`internal/fifocache.Cache` 与 `statementCache` 改用 `sync.RWMutex` 和固定容量环形队列，消除了 `order = order[1:]` 的底层数组泄漏。`statementCache.acquire` 改为返回条目指针并配合无锁原子引用计数释放，消除命中路径上的闭包分配，并将淘汰语句的 `Close()` 移至释放互斥锁之后执行。
- **扫描与序列化**。`modelScanCache` 改用可比较结构体键并校验列名切片，避免每次查询拼接长字符串键；扫描缓冲切片通过 `sync.Pool` 复用并在归还前清空引用。`reflectSerializer` 缓存类型解析结果与结构体字段元数据，避免遍历切片时对每个元素重复解析 Schema 与反射标签。
- **元数据与热路径**。`Registry` 增加按表名索引的只读快路径，使 `SchemaForTable` 从 O(N) 切片复制+遍历变为 O(1) 零分配查询。`schemaForModel[T]` 与 `structTypeOfGeneric[T]` 改用 `reflect.TypeFor[T]()`。`NormalizeConditionOperator` 为常见操作符提供零分配快路径。`normalizeTimeArgsUTC` 仅在遇到非 UTC `time.Time` 时复制参数切片，并消除 `sqlExecutor` 与 `sqlRunner` 之间的重复扫描。`relation_loader` 直接使用 `schema.Type` 并在行循环外缓存字段索引与蛇形列名。
- **方言整合**。将 `driver/{sqlite,mysql,pgsql}/dialect.go` 中重复的 SQL AST 与 DDL 编译逻辑提取到 `internal/sqldialect`，三个驱动仅保留各自的类型映射、Upsert/JSON/全文检索与索引语法钩子，并移除空桩文件 `driver/sqlite/errors.go`、`driver/sqlite/schema.go`，净减 1,800 余行重复方言代码。

## 缺陷修复与回归实测

| 位置 | 缺陷与复现场景 | 修复与验证结果 |
| --- | --- | --- |
| 查询构建与隐藏列 | 复用基础 `ModelQuery`/`TableQuery`/`RawQuery` 并发追加条件时发生切片底层数组覆盖；`applyModelSelectVisibility` 在无表前缀时直接别名 `schema.DefaultExprs` 并追加隐藏列。 | 所有克隆追加前执行三索引切片裁剪（`s[:len(s):len(s)]`）；追加隐藏列前独立拷贝 `schema.DefaultExprs`。并发分支回归测试在 `-race` 下通过。 |
| 序列化与 `HasOne` | `Serialize()` 未在递归返回时移出 `seen`，导致多个父对象共享同一子指针时后续项被置为 `nil`；空 `HasOne` 关系被序列化为 `[]`。 | 改为仅维护递归栈（返回时清理 `seen`），保留环检测同时正确序列化共享指针；空 `HasOne` 统一输出 `nil`/`null`。 |
| 事务保存点与超时回滚 | 同级手动保存点与嵌套事务共用深度命名导致名称冲突；调用方 `ctx` 已取消或超时导致回滚保存点失败。 | 在事务根状态上维护单调递增保存点计数器；回滚路径使用 `context.WithoutCancel(ctx)` 配合 5 秒有界超时。 |
| 跨方言 SQL / DDL | 空 `group`/`not` 导致前导 `WHERE and ...`；复合主键输出多个列级 `primary key`；`countCondition.Op` 未做白名单校验；PG `compileSet`/`compileOrder` 未重排占位符、`rebasePlaceholders` 会误改单引号字面量或 JSONB `?`、`pgsqlJSONPath` 未转义特殊字符。 | 在 `internal/sqldialect` 中统一修正条件连接判空、复合主键表级 `PRIMARY KEY (...)`、`IsSafeConditionOperator` 校验、引号感知占位符重排及 PG 数组路径转义，并补充单元测试。 |
| SQLite / 内存缓存 / 扫描日志 / 同步 | `driver/sqlite/inspector.go` 扫描出错时泄漏 `rows`；SQLite 唯一约束/约束/锁错误未归类；`internal/memcache` 过期清理存在 TOCTOU 竞态；`model_scan` 直接扫描路径绕过 `Logger`；非 `RETURNING` 写入回读未强制走主库；`syncer` 快照写入非原子且表顺序不确定。 | 补充 `defer rows.Close()` 与 SQLite 错误分类；`memcache.Get` 持写锁二次校验过期状态；直接扫描路径补齐 `sqlExecutor.log`；写入回读强制 `UsePrimary: true`；`syncer` 排序并事务化保存快照。 |

## 验证范围

核心仓库及全部子包均通过 `go test -race -count=1 ./...` 和 `go vet ./...`。基准测试与回归测试均在本地 macOS (Apple M4 Pro) 上基于内存 SQLite 与纯内存驱动编译/执行验证；外部独立 MySQL 与 PostgreSQL 实例的集成测试未在本轮离线环境执行。

## 架构深度重构

- **统一查询与表写入管线**：`ModelQuery.Find` 改为直接复用标准 `Where(pk, id).First(ctx)` 管线（跨分片缺省按主键排序），自动统一 `.With(...)` 预加载、`AllShards`、直接扫描与 `Logger` 行为。`TableQuery` 的 `Create`/`CreateMany`/`CreateManyResult`/`Upsert`/`UpsertMany`/`Update`/`Delete` 全面接入 `WriteOption`（`Only`/`Omit`）与无条件写保护；`Update`/`Delete` 补齐 `applyQueryExtensions`，`extensions/tenant.ApplyWrite` 在 `spec.Model == nil` 时通过 `SchemaForTable` 解析表模型并强制租户隔离。
- **消除注册表短名覆盖与懒加载关系陷阱**：`internal/registry.Registry` 以 `(typ.PkgPath(), typ.Name())` 作为主键索引，仅在无歧义时保留短名与 `typ.String()` 查表回退，多包同名结构体不再互相覆盖。`schemaForModel[T]` 懒加载路径在入表前通过 `attachModelRelations` 扫描并挂载关系定义，未显式调用 `db.Register` 时 `.With(...)` 亦可正常工作。
- **修复条件字段转换、自定义主键与批量写入事务一致性**：修复 `convertModelBasicCondition` 中 `WhereColumn` 左侧带表限定符时跳过右侧 Go 字段名转换的问题；`relation_writer` 全量改用源/目标 Schema 配置主键字段替代硬编码 `"ID"`；`CreateMany`/`CreateManyResult`/`UpsertMany` 将 `applyModelAfterWriteWithState` 统一纳入 `runModelWrite` 事务边界，并在支持 `RETURNING` 的方言优先使用 `RETURNING` 获取真实主键、对非 `RETURNING` 路径补齐 `LastInsertID` 与 `RowsAffected` 一致性校验。
