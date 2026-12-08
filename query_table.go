package oro

import (
	"context"
	"time"
)

// TableQuery is a clone-on-write query builder for direct table access.
type TableQuery struct {
	db        *DB
	spec      QuerySpec
	shard     Map
	allShards bool
}

func (query *TableQuery) cloneWith(fn func(*QuerySpec)) *TableQuery {
	clone := *query
	fn(&clone.spec)
	return &clone
}

// Where adds AND conditions to the table query.
func (query *TableQuery) Where(field any, args ...any) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendWhere("and", field, args...) })
}

// OrWhere adds OR conditions to the table query.
func (query *TableQuery) OrWhere(field any, args ...any) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendWhere("or", field, args...) })
}

// WhereGroup adds a grouped AND condition built by fn.
func (query *TableQuery) WhereGroup(fn func(w *WhereBuilder)) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendWhereGroup("and", fn) })
}

// OrWhereGroup adds a grouped OR condition built by fn.
func (query *TableQuery) OrWhereGroup(fn func(w *WhereBuilder)) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendWhereGroup("or", fn) })
}

// WhereWhen applies fn only when condition is true.
func (query *TableQuery) WhereWhen(condition bool, fn func(w *WhereBuilder)) *TableQuery {
	if !condition {
		return query
	}
	return query.WhereGroup(fn)
}

// WhereRaw adds a raw SQL WHERE fragment with bound arguments.
func (query *TableQuery) WhereRaw(sql string, args ...any) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendWhereCondition(RawCondition(sql, args...)) })
}

// WhereColumn compares two columns in the WHERE clause.
func (query *TableQuery) WhereColumn(left string, args ...string) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendWhereCondition(buildColumnCondition(left, args...)) })
}

// WhereIn adds an IN subquery condition.
func (query *TableQuery) WhereIn(field string, source QuerySource) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendWhereCondition(buildInCondition(field, source)) })
}

// WhereExists adds an EXISTS subquery condition.
func (query *TableQuery) WhereExists(source QuerySource) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendWhereCondition(buildExistsCondition(source)) })
}

// Select sets explicit columns, expressions, or aggregates to read.
func (query *TableQuery) Select(items ...any) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendSelect(items...) })
}

// As sets a table alias for the query.
func (query *TableQuery) As(alias string) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.Alias = alias })
}

// UsePrimary forces reads to use the primary connection.
func (query *TableQuery) UsePrimary() *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.UsePrimary = true })
}

// Cache enables query result caching for ttl.
func (query *TableQuery) Cache(ttl time.Duration) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.setCache(ttl) })
}

// CacheKey sets an explicit cache key.
func (query *TableQuery) CacheKey(key string) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.Cache.Key = key })
}

// CacheTags adds cache invalidation tags.
func (query *TableQuery) CacheTags(tags ...string) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendCacheTags(tags...) })
}

// Timeout sets a per-query timeout.
func (query *TableQuery) Timeout(timeout time.Duration) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.Timeout = int64(timeout) })
}

// Join adds an inner join.
func (query *TableQuery) Join(source any, fn func(j *Join)) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendJoin(JoinInner, source, fn) })
}

// LeftJoin adds a left join.
func (query *TableQuery) LeftJoin(source any, fn func(j *Join)) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendJoin(JoinLeft, source, fn) })
}

// RightJoin adds a right join.
func (query *TableQuery) RightJoin(source any, fn func(j *Join)) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendJoin(JoinRight, source, fn) })
}

// FullJoin adds a full join.
func (query *TableQuery) FullJoin(source any, fn func(j *Join)) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendJoin(JoinFull, source, fn) })
}

// CrossJoin adds a cross join.
func (query *TableQuery) CrossJoin(table string) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendJoin(JoinCross, table, nil) })
}

// JoinRaw adds a raw join fragment.
func (query *TableQuery) JoinRaw(sql string, args ...any) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendJoinRaw(sql, args...) })
}

// OrderBy orders by columns ascending.
func (query *TableQuery) OrderBy(fields ...string) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendOrder(false, fields...) })
}

// OrderByDesc orders by columns descending.
func (query *TableQuery) OrderByDesc(fields ...string) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendOrder(true, fields...) })
}

// OrderByRaw adds a raw ORDER BY expression.
func (query *TableQuery) OrderByRaw(sql string, args ...any) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendOrderRaw(sql, args...) })
}

// GroupBy groups results by columns.
func (query *TableQuery) GroupBy(fields ...string) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendGroup(fields...) })
}

// Having adds AND conditions to the HAVING clause.
func (query *TableQuery) Having(field string, args ...any) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendHaving(field, args...) })
}

// HavingColumn compares two columns in the HAVING clause.
func (query *TableQuery) HavingColumn(left string, args ...string) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendHavingCondition(buildColumnCondition(left, args...)) })
}

// HavingIn adds an IN subquery to the HAVING clause.
func (query *TableQuery) HavingIn(field string, source QuerySource) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendHavingCondition(buildInCondition(field, source)) })
}

// HavingExists adds an EXISTS subquery to the HAVING clause.
func (query *TableQuery) HavingExists(source QuerySource) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendHavingCondition(buildExistsCondition(source)) })
}

// HavingRaw adds a raw HAVING fragment with bound arguments.
func (query *TableQuery) HavingRaw(sql string, args ...any) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.appendHavingCondition(RawCondition(sql, args...)) })
}

// Limit sets the maximum number of rows.
func (query *TableQuery) Limit(limit int) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.Limit = &limit })
}

// Offset sets the number of rows to skip.
func (query *TableQuery) Offset(offset int) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.Offset = &offset })
}

// LockForUpdate adds a FOR UPDATE lock.
func (query *TableQuery) LockForUpdate(options ...LockOption) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.setLock(LockUpdate, options) })
}

// LockForShare adds a FOR SHARE lock.
func (query *TableQuery) LockForShare(options ...LockOption) *TableQuery {
	return query.cloneWith(func(s *QuerySpec) { s.setLock(LockShare, options) })
}

// Shard pins the query to a shard group resolved from values.
func (query *TableQuery) Shard(group string, values Map) *TableQuery {
	clone := *query
	clone.spec.ShardGroup = group
	clone.shard = copyMap(values)
	clone.allShards = false
	return &clone
}

// AllShards runs the read across all shards in group.
func (query *TableQuery) AllShards(group string) *TableQuery {
	clone := *query
	clone.spec.ShardGroup = group
	clone.shard = nil
	clone.allShards = true
	return &clone
}

// First returns the first matching row or nil when no row is found.
func (query *TableQuery) First(ctx context.Context) (Map, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		if len(query.spec.Order) == 0 {
			return nil, &Error{Op: "first", Kind: ErrOrderRequired, Table: query.spec.Table, Field: query.spec.ShardGroup}
		}
		rows, err := query.Limit(1).Get(ctx)
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		return rows[0], nil
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return nil, err
	}
	return queryFirstRowPrepared(ctx, query.db, spec)
}

// Get returns all matching rows as Map values.
func (query *TableQuery) Get(ctx context.Context) ([]Map, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return queryAllShardRows(ctx, query)
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return nil, err
	}
	return queryRowsPrepared(ctx, query.db, spec)
}

// Stream opens a streaming iterator for matching rows.
func (query *TableQuery) Stream(ctx context.Context) (Stream[Map], error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return nil, &Error{Op: "stream", Kind: ErrUnsupported, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return nil, err
	}
	rows, err := streamQueryPrepared(ctx, query.db, spec)
	if err != nil {
		return nil, err
	}
	return &mapStream{rows: rows}, nil
}

// Chunk iterates matching rows in batches.
func (query *TableQuery) Chunk(ctx context.Context, size int, fn func([]Map) error) error {
	query = query.withContextDB(ctx)
	if query.allShards {
		return &Error{Op: "chunk", Kind: ErrUnsupported, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if err := chunkSpecError(query.spec); err != nil {
		return err
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return err
	}
	spec, err = applyTableChunkOrder(ctx, query.db, spec)
	if err != nil {
		return err
	}
	spec.Limit = &size
	return chunkMaps(ctx, spec, func(chunkSpec QuerySpec) ([]Map, error) {
		return queryRowsPrepared(ctx, query.db, chunkSpec)
	}, fn)
}

// Each calls fn for every matching row.
func (query *TableQuery) Each(ctx context.Context, fn func(Map) error) error {
	if fn == nil {
		return &Error{Op: "each", Kind: ErrInvalidArgument}
	}
	return query.Chunk(ctx, eachSize(query.db.runtime.Config), func(rows []Map) error {
		for _, row := range rows {
			if err := fn(row); err != nil {
				return err
			}
		}
		return nil
	})
}

// Paginate creates a paginator for the query.
func (query *TableQuery) Paginate(size int) *Paginator[Map] {
	specErr := paginateSpecError(query.spec)
	return &Paginator[Map]{
		size: size,
		err:  specErr,
		count: func(ctx context.Context) (int64, error) {
			return query.Count(ctx)
		},
		items: func(ctx context.Context, limit int, offset int) ([]Map, error) {
			return query.Limit(limit).Offset(offset).Get(ctx)
		},
	}
}

// Count returns the number of matching rows or groups.
func (query *TableQuery) Count(ctx context.Context) (int64, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		rows, err := queryAllShardCounts(ctx, query)
		if err != nil {
			return 0, err
		}
		var total int64
		for _, row := range rows {
			value, err := rowInt64(row, "total")
			if err != nil {
				return 0, err
			}
			total += value
		}
		return total, nil
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return 0, err
	}
	// Finalize before wrapping so scoping (tenant/soft-delete) lands inside the
	// grouped-count subquery instead of the discarded outer wrapper.
	if err := finalizeReadSpec(ctx, query.db, &spec); err != nil {
		return 0, err
	}
	spec, err = countQuerySpec(spec)
	if err != nil {
		return 0, err
	}

	row, err := queryFirstRowPrepared(ctx, query.db, spec)
	if err != nil || row == nil {
		return 0, err
	}
	return rowInt64(row, "total")
}

// Exists reports whether the query has at least one matching row.
func (query *TableQuery) Exists(ctx context.Context) (bool, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		rows, err := queryAllShardExists(ctx, query)
		if err != nil {
			return false, err
		}
		return len(rows) > 0, nil
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return false, err
	}
	spec.Select = []SelectExpr{{Expr: "1", Raw: true}}
	spec.Order = nil
	limit := 1
	spec.Limit = &limit
	spec.Offset = nil

	row, err := queryFirstRowPrepared(ctx, query.db, spec)
	if err != nil {
		return false, err
	}
	return row != nil, nil
}

// Sum returns the decimal sum of field.
func (query *TableQuery) Sum(ctx context.Context, field string) (Decimal, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return Decimal("0"), &Error{Op: "aggregate", Kind: ErrUnsupported, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if err := ensureAggregateSpec(query.spec); err != nil {
		return Decimal("0"), err
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return Decimal("0"), err
	}
	return aggregateDecimal(ctx, query.db, spec, "sum", field)
}

// Avg returns the decimal average of field.
func (query *TableQuery) Avg(ctx context.Context, field string) (Decimal, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return Decimal("0"), &Error{Op: "aggregate", Kind: ErrUnsupported, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if err := ensureAggregateSpec(query.spec); err != nil {
		return Decimal("0"), err
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return Decimal("0"), err
	}
	return aggregateDecimal(ctx, query.db, spec, "avg", field)
}

// Min returns the nullable minimum value of field.
func (query *TableQuery) Min[T any](ctx context.Context, field string) (Null[T], error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return NullZero[T](), &Error{Op: "aggregate", Kind: ErrUnsupported, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if err := ensureAggregateSpec(query.spec); err != nil {
		return NullZero[T](), err
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return NullZero[T](), err
	}
	return aggregateNull[T](ctx, query.db, spec, "min", field)
}

// Max returns the nullable maximum value of field.
func (query *TableQuery) Max[T any](ctx context.Context, field string) (Null[T], error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return NullZero[T](), &Error{Op: "aggregate", Kind: ErrUnsupported, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if err := ensureAggregateSpec(query.spec); err != nil {
		return NullZero[T](), err
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return NullZero[T](), err
	}
	return aggregateNull[T](ctx, query.db, spec, "max", field)
}

// Create inserts one row and returns generated values.
func (query *TableQuery) Create(ctx context.Context, values Map, options ...WriteOption) (Map, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return nil, &Error{Op: "create", Kind: ErrShardRequired, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if len(values) == 0 {
		return nil, &Error{Op: "create", Kind: ErrInvalidArgument, Table: query.spec.Table}
	}
	writeOptions := applyWriteOptions(options)
	filtered := filterTableWriteMap(values, writeOptions)
	if len(filtered) == 0 {
		return nil, &Error{Op: "create", Kind: ErrInvalidArgument, Table: query.spec.Table}
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return nil, err
	}
	rows, err := createRows(ctx, query.db, WriteSpec{
		QuerySpec: spec,
		Values:    []Map{filtered},
	})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, &Error{Op: "create", Kind: ErrScan, Table: query.spec.Table}
	}
	return rows[0], nil
}

// Upsert inserts or updates one row using a conflict option.
func (query *TableQuery) Upsert(ctx context.Context, values Map, options ...WriteOption) (Map, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return nil, &Error{Op: "upsert", Kind: ErrShardRequired, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if len(values) == 0 {
		return nil, &Error{Op: "upsert", Kind: ErrInvalidArgument, Table: query.spec.Table}
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return nil, err
	}
	writeOptions := applyWriteOptions(options)
	if writeOptions.conflict == nil {
		return nil, &Error{Op: "upsert", Kind: ErrInvalidArgument, Table: query.spec.Table}
	}
	filtered := filterTableWriteMap(values, writeOptions)
	if len(filtered) == 0 {
		return nil, &Error{Op: "upsert", Kind: ErrInvalidArgument, Table: query.spec.Table}
	}
	rows, err := upsertRows(ctx, query.db, WriteSpec{
		QuerySpec: spec,
		Values:    []Map{filtered},
		Conflict:  *writeOptions.conflict,
	})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, &Error{Op: "upsert", Kind: ErrScan, Table: query.spec.Table}
	}
	return rows[0], nil
}

// FirstOrCreate returns the first row matching conflictColumns or creates it.
// Existing query conditions are preserved for both lookup reads, so call it on a
// base query unless extra filters are intentional.
// Both reads use the primary connection and bypass query result caching.
func (query *TableQuery) FirstOrCreate(ctx context.Context, values Map, conflictColumns ...string) (Map, bool, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return nil, false, &Error{Op: "first_or_create", Kind: ErrShardRequired, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if len(values) == 0 || len(conflictColumns) == 0 {
		return nil, false, &Error{Op: "first_or_create", Kind: ErrInvalidArgument, Table: query.spec.Table}
	}
	lookup := query.UsePrimary()
	lookup.spec.Cache = CacheSpec{}
	for _, column := range conflictColumns {
		value, ok := values[column]
		if !ok || value == nil {
			return nil, false, &Error{Op: "first_or_create", Kind: ErrInvalidArgument, Table: query.spec.Table, Field: column}
		}
		lookup = lookup.Where(column, value)
	}
	found, err := lookup.First(ctx)
	if err != nil {
		return nil, false, err
	}
	if found != nil {
		return found, false, nil
	}

	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return nil, false, err
	}
	affected, err := upsertRowsAffected(ctx, query.db, WriteSpec{
		QuerySpec: spec,
		Values:    []Map{copyMap(values)},
		Conflict: ConflictSpec{
			Columns:   append([]string(nil), conflictColumns...),
			DoNothing: true,
		},
	})
	if err != nil {
		return nil, false, err
	}
	found, err = lookup.First(ctx)
	if err != nil {
		return nil, false, err
	}
	if found == nil {
		return nil, false, &Error{Op: "first_or_create", Kind: ErrScan, Table: query.spec.Table}
	}
	return found, affected > 0, nil
}

// CreateMany inserts rows in batches and returns generated primary IDs.
func (query *TableQuery) CreateMany(ctx context.Context, values []Map, options ...WriteOption) (*CreateResult, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return nil, &Error{Op: "create", Kind: ErrShardRequired, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if len(values) == 0 {
		return &CreateResult{}, nil
	}

	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return nil, err
	}
	writeOptions := applyWriteOptions(options)
	filteredValues, err := filterTableWriteMaps(values, writeOptions, "create", query.spec.Table)
	if err != nil {
		return nil, err
	}
	result := &CreateResult{}
	for _, chunk := range chunkMapsForCreate(filteredValues, createBatchSize(query.db.runtime.Config, writeOptions)) {
		if !mapsHaveSameKeys(chunk) {
			for _, value := range chunk {
				created, err := query.Create(ctx, value)
				if err != nil {
					return nil, err
				}
				if result.PrimaryKey == "" {
					result.PrimaryKey, _ = tablePrimaryKey(ctx, query.db, spec)
				}
				if result.PrimaryKey != "" {
					result.primaryIDs = appendPrimaryIDs(result.primaryIDs, []any{created[result.PrimaryKey]})
				}
				result.RowsAffected++
			}
			continue
		}
		created, err := createResultRows(ctx, query.db, WriteSpec{
			QuerySpec: spec,
			Values:    chunk,
		})
		if err != nil {
			return nil, err
		}
		if result.PrimaryKey == "" {
			result.PrimaryKey = created.PrimaryKey
		}
		result.primaryIDs = appendPrimaryIDs(result.primaryIDs, created.primaryIDs)
		result.RowsAffected += created.RowsAffected
	}
	return result, nil
}

// CreateManyResult inserts rows in batches and returns generated rows.
func (query *TableQuery) CreateManyResult(ctx context.Context, values []Map, options ...WriteOption) ([]Map, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return nil, &Error{Op: "create", Kind: ErrShardRequired, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if len(values) == 0 {
		return []Map{}, nil
	}

	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return nil, err
	}
	writeOptions := applyWriteOptions(options)
	filteredValues, err := filterTableWriteMaps(values, writeOptions, "create", query.spec.Table)
	if err != nil {
		return nil, err
	}
	rows := make([]Map, 0, len(filteredValues))
	for _, chunk := range chunkMapsForCreate(filteredValues, createBatchSize(query.db.runtime.Config, writeOptions)) {
		if !mapsHaveSameKeys(chunk) {
			for _, value := range chunk {
				created, err := query.Create(ctx, value)
				if err != nil {
					return nil, err
				}
				rows = append(rows, created)
			}
			continue
		}
		created, err := createRows(ctx, query.db, WriteSpec{
			QuerySpec: spec,
			Values:    chunk,
		})
		if err != nil {
			return nil, err
		}
		rows = append(rows, created...)
	}
	return rows, nil
}

// UpsertMany upserts rows in multi-row batches and returns affected rows.
func (query *TableQuery) UpsertMany(ctx context.Context, values []Map, options ...WriteOption) (int64, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return 0, &Error{Op: "upsert", Kind: ErrShardRequired, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if len(values) == 0 {
		return 0, nil
	}
	writeOptions := applyWriteOptions(options)
	if writeOptions.conflict == nil {
		return 0, &Error{Op: "upsert", Kind: ErrInvalidArgument, Table: query.spec.Table}
	}
	filteredValues, err := filterTableWriteMaps(values, writeOptions, "upsert", query.spec.Table)
	if err != nil {
		return 0, err
	}
	if err := requireSameMapKeys(filteredValues, "upsert", query.spec.Table); err != nil {
		return 0, err
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return 0, err
	}
	batchSize := createBatchSize(query.db.runtime.Config, writeOptions)
	var affected int64
	err = runTableWrite(ctx, query.db, spec, func(writeDB *DB) error {
		for _, chunk := range chunkMapsForCreate(filteredValues, batchSize) {
			result, err := upsertRowsAffected(ctx, writeDB, WriteSpec{
				QuerySpec: spec,
				Values:    chunk,
				Conflict:  *writeOptions.conflict,
			})
			if err != nil {
				return err
			}
			affected += result
		}
		return nil
	})
	return affected, err
}

// Update updates matching rows with explicit Map values.
func (query *TableQuery) Update(ctx context.Context, values Map, options ...WriteOption) (int64, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return 0, &Error{Op: "update", Kind: ErrShardRequired, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if len(values) == 0 {
		return 0, &Error{Op: "update", Kind: ErrInvalidArgument, Table: query.spec.Table}
	}
	if len(query.spec.Where) == 0 {
		return 0, &Error{Op: "update", Kind: ErrUnsafeUpdate, Table: query.spec.Table}
	}
	writeOptions := applyWriteOptions(options)
	filtered := filterTableWriteMap(values, writeOptions)
	if len(filtered) == 0 {
		return 0, &Error{Op: "update", Kind: ErrInvalidArgument, Table: query.spec.Table}
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return 0, err
	}
	if err := applyQueryExtensions(ctx, query.db, &spec); err != nil {
		return 0, err
	}
	applyTableSoftDeleteScope(query.db, &spec)
	return updateRows(ctx, query.db, WriteSpec{
		QuerySpec: spec,
		Values:    []Map{filtered},
	})
}

// Delete deletes matching rows.
func (query *TableQuery) Delete(ctx context.Context) (int64, error) {
	query = query.withContextDB(ctx)
	if query.allShards {
		return 0, &Error{Op: "delete", Kind: ErrShardRequired, Table: query.spec.Table, Field: query.spec.ShardGroup}
	}
	if len(query.spec.Where) == 0 {
		return 0, &Error{Op: "delete", Kind: ErrUnsafeDelete, Table: query.spec.Table}
	}
	spec, err := tableShardSpec(ctx, query)
	if err != nil {
		return 0, err
	}
	if err := applyQueryExtensions(ctx, query.db, &spec); err != nil {
		return 0, err
	}
	applyTableSoftDeleteScope(query.db, &spec)
	return deleteRows(ctx, query.db, WriteSpec{QuerySpec: spec})
}

func filterTableWriteMap(values Map, options writeOptions) Map {
	if len(values) == 0 {
		return nil
	}
	only := optionSet(options.only)
	omit := optionSet(options.omit)
	filtered := make(Map, len(values))
	for key, value := range values {
		if len(only) > 0 && !only[key] {
			continue
		}
		if omit[key] {
			continue
		}
		filtered[key] = value
	}
	return filtered
}

func filterTableWriteMaps(values []Map, options writeOptions, op string, table string) ([]Map, error) {
	filtered := make([]Map, 0, len(values))
	for _, value := range values {
		item := filterTableWriteMap(value, options)
		if len(item) == 0 {
			return nil, &Error{Op: op, Kind: ErrInvalidArgument, Table: table}
		}
		filtered = append(filtered, item)
	}
	return filtered, nil
}
