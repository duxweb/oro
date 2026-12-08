package oro

import (
	"context"
	"database/sql"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxweb/oro/internal/fifocache"
)

type modelColumnMapper struct {
	fieldIndex []int
	fieldName  string
	dbType     string
	fieldType  reflect.Type
	fieldKind  reflect.Kind
}

type modelScanCacheKey struct {
	schema   *ModelSchema
	destType reflect.Type
	sql      string
	columns  int
}

type cachedModelScanPlan struct {
	mappers     []modelColumnMapper
	columnNames []string
	columns     int
}

type modelScanCache struct {
	items *fifocache.Cache[modelScanCacheKey, cachedModelScanPlan]
}

func newModelScanCache(maxSize int) *modelScanCache {
	if maxSize <= 0 {
		return nil
	}
	return &modelScanCache{items: fifocache.New[modelScanCacheKey, cachedModelScanPlan](maxSize, nil)}
}

func (cache *modelScanCache) get(key modelScanCacheKey) (cachedModelScanPlan, bool) {
	if cache == nil || cache.items == nil || key.sql == "" {
		return cachedModelScanPlan{}, false
	}
	return cache.items.Get(key)
}

func (cache *modelScanCache) set(key modelScanCacheKey, plan cachedModelScanPlan) {
	if cache == nil || cache.items == nil || key.sql == "" {
		return
	}
	cache.items.Set(key, plan)
}

type modelScanBuffer struct {
	values []any
	dests  []any
}

var modelScanBufferPool = sync.Pool{
	New: func() any {
		return &modelScanBuffer{}
	},
}

func acquireModelScanBuffer(size int) *modelScanBuffer {
	buf := modelScanBufferPool.Get().(*modelScanBuffer)
	if cap(buf.values) < size {
		buf.values = make([]any, size)
		buf.dests = make([]any, size)
		for i := range buf.values {
			buf.dests[i] = &buf.values[i]
		}
		return buf
	}
	buf.values = buf.values[:size]
	buf.dests = buf.dests[:size]
	for i := range buf.values {
		buf.dests[i] = &buf.values[i]
	}
	return buf
}

func releaseModelScanBuffer(buf *modelScanBuffer) {
	if buf == nil {
		return
	}
	clear(buf.values)
	modelScanBufferPool.Put(buf)
}

func structRowsDirectAvailable(db *DB, spec QuerySpec) bool {
	if db == nil || db.runtime == nil || cacheEnabled(db, spec) {
		return false
	}
	return usesDefaultExecutor(db) && usesDefaultMapper(db)
}

func usesDefaultMapper(db *DB) bool {
	if db == nil || db.runtime == nil {
		return false
	}
	switch db.runtime.Mapper.(type) {
	case reflectMapper:
		return true
	default:
		return false
	}
}

func queryModelRowsDirect[T any](ctx context.Context, db *DB, spec QuerySpec, schema *ModelSchema) ([]*T, error) {
	return queryStructRowsDirect[T](ctx, db, spec, schema)
}

func queryStructRowsDirect[T any](ctx context.Context, db *DB, spec QuerySpec, schema *ModelSchema) ([]*T, error) {
	rows, err := openModelRowsPrepared(ctx, db, spec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	destType, err := structTypeOfGeneric[T]()
	if err != nil {
		return nil, err
	}
	mappers, buf, err := modelScanPlan(rows, schema, destType)
	if err != nil {
		return nil, err
	}
	defer releaseModelScanBuffer(buf)

	models := make([]*T, 0, resultCapacity(spec.Limit))
	for rows.Next() {
		model := new(T)
		if err := scanStructRow(rows, model, schema, mappers, buf.values, buf.dests); err != nil {
			return nil, err
		}
		models = append(models, model)
	}
	if err := rows.Err(); err != nil {
		return nil, &Error{Op: "query", Kind: err, Cause: err}
	}
	return models, nil
}

func queryModelFirstDirect[T any](ctx context.Context, db *DB, spec QuerySpec, schema *ModelSchema) (*T, error) {
	return queryStructFirstDirect[T](ctx, db, spec, schema)
}

func queryStructFirstDirect[T any](ctx context.Context, db *DB, spec QuerySpec, schema *ModelSchema) (*T, error) {
	limit := 1
	spec.Limit = &limit
	models, err := queryStructRowsDirect[T](ctx, db, spec, schema)
	if err != nil || len(models) == 0 {
		return nil, err
	}
	return models[0], nil
}

func createModelsDirect[T any](ctx context.Context, db *DB, conn *Connection, spec WriteSpec, schema *ModelSchema, compiled CompiledSQL, models []*T) error {
	rows, err := openCompiledRowsWithExec(ctx, db, execForQueryRuntime(db, conn), spec.QuerySpec, compiled, "create", conn)
	if err != nil {
		return err
	}
	defer rows.Close()

	destType, err := structTypeOfGeneric[T]()
	if err != nil {
		return err
	}
	mappers, buf, err := modelScanPlan(rows, schema, destType)
	if err != nil {
		return err
	}
	defer releaseModelScanBuffer(buf)
	index := 0
	for rows.Next() {
		if index >= len(models) {
			return &Error{Op: "create", Kind: ErrScan, Model: spec.ModelName, Table: spec.Table}
		}
		if err := scanStructRow(rows, models[index], schema, mappers, buf.values, buf.dests); err != nil {
			return err
		}
		index++
	}
	if err := rows.Err(); err != nil {
		return &Error{Op: "create", Kind: err, Cause: err}
	}
	if index != len(models) {
		return &Error{Op: "create", Kind: ErrScan, Model: spec.ModelName, Table: spec.Table}
	}
	return nil
}

func queryRawStructRowsDirect[T any](ctx context.Context, db *DB, raw RawSpec, timeout time.Duration, schema *ModelSchema) ([]*T, error) {
	rows, err := openRawRowsDirect(ctx, db, raw, timeout)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	destType, err := structTypeOfGeneric[T]()
	if err != nil {
		return nil, err
	}
	mappers, buf, err := modelScanPlan(rows, schema, destType)
	if err != nil {
		return nil, err
	}
	defer releaseModelScanBuffer(buf)

	models := make([]*T, 0)
	for rows.Next() {
		model := new(T)
		if err := scanStructRow(rows, model, schema, mappers, buf.values, buf.dests); err != nil {
			return nil, err
		}
		models = append(models, model)
	}
	if err := rows.Err(); err != nil {
		return nil, &Error{Op: "query", Kind: err, Cause: err}
	}
	return models, nil
}

func queryRawStructFirstDirect[T any](ctx context.Context, db *DB, raw RawSpec, timeout time.Duration, schema *ModelSchema) (*T, error) {
	models, err := queryRawStructRowsDirect[T](ctx, db, raw, timeout, schema)
	if err != nil || len(models) == 0 {
		return nil, err
	}
	return models[0], nil
}

func openModelRows(ctx context.Context, db *DB, spec QuerySpec) (*modelRows, error) {
	spec = cloneQuerySpec(spec)
	return openModelRowsPrepared(ctx, db, spec)
}

func openModelRowsPrepared(ctx context.Context, db *DB, spec QuerySpec) (*modelRows, error) {
	if spec.SelectErr != nil {
		return nil, spec.SelectErr
	}
	conn, err := connectionForQuery(db, spec.Connection)
	if err != nil {
		return nil, err
	}
	if err := validateQueryLock(db, conn, spec.Lock); err != nil {
		return nil, err
	}
	if err := validateQueryJoins(conn, spec.Joins); err != nil {
		return nil, err
	}
	if err := resolveQuerySources(ctx, db, &spec); err != nil {
		return nil, err
	}
	tableNames(db).ApplyQuery(&spec)

	compiled, err := compileSelectSQL(db, conn, spec)
	if err != nil {
		return nil, err
	}
	return openCompiledRows(ctx, db, conn, spec, compiled, "select")
}

func openRawRowsDirect(ctx context.Context, db *DB, raw RawSpec, timeout time.Duration) (*modelRows, error) {
	conn, err := connectionForQuery(db, db.session.connection)
	if err != nil {
		return nil, err
	}
	spec := QuerySpec{
		Connection: db.session.connection,
		Timeout:    int64(timeout),
	}
	return openCompiledRows(ctx, db, conn, spec, CompiledSQL{SQL: raw.SQL, Args: raw.Args}, "raw")
}

func openCompiledRows(ctx context.Context, db *DB, conn *Connection, spec QuerySpec, compiled CompiledSQL, operation string) (*modelRows, error) {
	return openCompiledRowsWithExec(ctx, db, execForReadRuntime(db, conn, spec), spec, compiled, operation, conn)
}

func openCompiledRowsWithExec(ctx context.Context, db *DB, exec ExecContext, spec QuerySpec, compiled CompiledSQL, operation string, conn *Connection) (*modelRows, error) {
	ctx, cancel := withOperationTimeout(ctx, queryTimeout(db, spec))
	querier, ok := exec.(sqlQuerier)
	if !ok {
		cancel()
		return nil, &Error{Op: operation, Kind: ErrInvalidArgument}
	}
	if err := emitSQLEvent(ctx, db, spec, BeforeSQL, compiled, operation, 0, 0, nil); err != nil {
		cancel()
		return nil, err
	}
	startedAt := time.Now()
	rows, err := querier.QueryContext(ctx, compiled.SQL, compiled.Args...)
	if err != nil {
		cancel()
		queryErr := wrapContextError(operation, err)
		if conn != nil {
			queryErr = translateQueryError(conn, queryErr)
		}
		if db != nil && db.runtime != nil && db.runtime.Logger != nil {
			sqlExecutor{rt: db.runtime}.log(ctx, operation, compiled, 0, startedAt, queryErr)
		}
		_ = emitSQLEvent(ctx, db, spec, AfterSQL, compiled, operation, 0, time.Since(startedAt), queryErr)
		return nil, queryErr
	}
	return &modelRows{Rows: rows, ctx: ctx, cancel: cancel, db: db, spec: spec, compiled: compiled, operation: operation, startedAt: startedAt}, nil
}

type modelRows struct {
	*sql.Rows
	ctx       context.Context
	cancel    context.CancelFunc
	db        *DB
	spec      QuerySpec
	compiled  CompiledSQL
	operation string
	startedAt time.Time
	count     int64
	closed    bool
}

func (rows *modelRows) Close() error {
	if rows.closed {
		return nil
	}
	rows.closed = true
	err := rows.Rows.Close()
	if rows.db != nil && rows.db.runtime != nil && rows.db.runtime.Logger != nil {
		sqlExecutor{rt: rows.db.runtime}.log(rows.ctx, rows.operation, rows.compiled, rows.count, rows.startedAt, err)
	}
	_ = emitSQLEvent(rows.ctx, rows.db, rows.spec, AfterSQL, rows.compiled, rows.operation, rows.count, time.Since(rows.startedAt), err)
	rows.cancel()
	return err
}

func (rows *modelRows) Next() bool {
	ok := rows.Rows.Next()
	if ok {
		rows.count++
	}
	return ok
}

func modelScanPlan(rows *modelRows, schema *ModelSchema, destType reflect.Type) ([]modelColumnMapper, *modelScanBuffer, error) {
	columns, err := rows.Columns()
	if err != nil {
		return nil, nil, &Error{Op: "scan", Kind: ErrScan, Cause: err}
	}
	if key, ok := modelScanPlanKey(schema, destType, rows.compiled.SQL, columns); ok {
		if plan, ok := rows.db.runtime.ScanCache.get(key); ok && slices.Equal(plan.columnNames, columns) {
			return plan.mappers, acquireModelScanBuffer(plan.columns), nil
		}
		mappers, buf, err := buildModelScanPlan(rows, schema, destType, columns)
		if err != nil {
			return nil, nil, err
		}
		rows.db.runtime.ScanCache.set(key, cachedModelScanPlan{
			mappers:     mappers,
			columnNames: append([]string(nil), columns...),
			columns:     len(columns),
		})
		return mappers, buf, nil
	}
	return buildModelScanPlan(rows, schema, destType, columns)
}

func buildModelScanPlan(rows *modelRows, schema *ModelSchema, destType reflect.Type, columns []string) ([]modelColumnMapper, *modelScanBuffer, error) {
	columnTypes, _ := rows.ColumnTypes()
	mappers := make([]modelColumnMapper, len(columns))
	dtoFields := map[string]reflect.StructField(nil)
	if schema == nil {
		dtoFields = structFieldsByColumn(destType)
	}
	for index, column := range columns {
		applyColumnMapper(&mappers[index], schema, dtoFields, column)
		if index < len(columnTypes) && columnTypes[index] != nil {
			mappers[index].dbType = strings.ToLower(columnTypes[index].DatabaseTypeName())
		}
	}
	return mappers, acquireModelScanBuffer(len(columns)), nil
}

func applyColumnMapper(mapper *modelColumnMapper, schema *ModelSchema, dtoFields map[string]reflect.StructField, column string) {
	if schema != nil {
		field, ok := schema.FieldByDB[column]
		if ok && len(field.Index) > 0 {
			mapper.fieldIndex = field.Index
			mapper.fieldName = field.Name
			if fieldType := fieldTypeByIndex(schema, field.Index); fieldType != nil {
				mapper.fieldType = fieldType
				mapper.fieldKind = fieldType.Kind()
			}
		}
		return
	}

	field, ok := dtoFields[column]
	if !ok || len(field.Index) == 0 {
		return
	}
	mapper.fieldIndex = field.Index
	mapper.fieldName = field.Name
	mapper.fieldType = field.Type
	mapper.fieldKind = field.Type.Kind()
}

func structFieldsByColumn(destType reflect.Type) map[string]reflect.StructField {
	fields := map[string]reflect.StructField{}
	if destType == nil {
		return fields
	}
	for _, field := range reflect.VisibleFields(destType) {
		if !field.IsExported() {
			continue
		}
		fields[Snake(field.Name)] = field
	}
	return fields
}

func modelScanPlanKey(schema *ModelSchema, destType reflect.Type, sql string, columns []string) (modelScanCacheKey, bool) {
	if sql == "" || len(columns) == 0 {
		return modelScanCacheKey{}, false
	}
	if schema == nil && destType == nil {
		return modelScanCacheKey{}, false
	}
	return modelScanCacheKey{
		schema:   schema,
		destType: destType,
		sql:      sql,
		columns:  len(columns),
	}, true
}

func scanModelRow[T any](rows *modelRows, model *T, schema *ModelSchema, mappers []modelColumnMapper, values []any, dests []any) error {
	return scanStructRow(rows, model, schema, mappers, values, dests)
}

func scanStructRow(rows *modelRows, dest any, schema *ModelSchema, mappers []modelColumnMapper, values []any, dests []any) error {
	if err := rows.Scan(dests...); err != nil {
		return &Error{Op: "scan", Kind: ErrScan, Cause: err}
	}
	destValue := reflect.ValueOf(dest)
	if !destValue.IsValid() || destValue.Kind() != reflect.Pointer || destValue.IsNil() {
		return &Error{Op: "map", Kind: ErrInvalidArgument}
	}
	structValue := destValue.Elem()
	if structValue.Kind() != reflect.Struct {
		return &Error{Op: "map", Kind: ErrInvalidArgument}
	}
	for index, mapper := range mappers {
		if len(mapper.fieldIndex) == 0 {
			continue
		}
		fieldValue, ok := fieldByIndexSafe(structValue, mapper.fieldIndex)
		if !ok {
			continue
		}
		if !fieldValue.IsValid() || !fieldValue.CanSet() {
			continue
		}
		if err := assignScannedModelValue(fieldValue, values[index], mapper, rows.db.runtime.Config.location()); err != nil {
			return &Error{Op: "map", Kind: ErrScan, Field: mapper.fieldName, Cause: err}
		}
	}
	return nil
}

func structTypeOfGeneric[T any]() (reflect.Type, error) {
	destType := reflect.TypeFor[T]()
	if destType.Kind() != reflect.Struct {
		return nil, &Error{Op: "map", Kind: ErrInvalidArgument}
	}
	return destType, nil
}

func fieldTypeByIndex(schema *ModelSchema, index []int) reflect.Type {
	if schema == nil || schema.Type == nil || len(index) == 0 {
		return nil
	}
	fieldType := schema.Type
	for _, fieldIndex := range index {
		if fieldType.Kind() == reflect.Pointer {
			fieldType = fieldType.Elem()
		}
		if fieldType.Kind() != reflect.Struct || fieldIndex < 0 || fieldIndex >= fieldType.NumField() {
			return nil
		}
		fieldType = fieldType.Field(fieldIndex).Type
	}
	return fieldType
}

func assignScannedModelValue(dest reflect.Value, value any, mapper modelColumnMapper, loc *time.Location) error {
	if value == nil {
		if isNullStruct(dest.Type()) {
			return assignNullValue(dest, nil, loc)
		}
		if scanner, ok := scannerFor(dest); ok {
			return scanner.Scan(nil)
		}
		if dest.Kind() == reflect.Pointer || dest.Kind() == reflect.Interface || dest.Kind() == reflect.Slice || dest.Kind() == reflect.Map {
			dest.Set(reflect.Zero(dest.Type()))
		}
		return nil
	}
	if mapper.fieldType == timeType {
		switch typedValue := value.(type) {
		case time.Time:
			setTimeValue(dest, timeInLocation(typedValue, loc))
			return nil
		case string:
			if parsed, ok := parseTimeString(typedValue); ok {
				setTimeValue(dest, timeInLocation(parsed, loc))
				return nil
			}
		}
	}
	switch mapper.fieldKind {
	case reflect.String:
		if typedValue, ok := value.(string); ok {
			dest.SetString(typedValue)
			return nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		switch typedValue := value.(type) {
		case int64:
			if typedValue >= 0 {
				uintValue := uint64(typedValue)
				if !dest.OverflowUint(uintValue) {
					dest.SetUint(uintValue)
					return nil
				}
			}
		case uint64:
			if !dest.OverflowUint(typedValue) {
				dest.SetUint(typedValue)
				return nil
			}
		case int:
			if typedValue >= 0 {
				uintValue := uint64(typedValue)
				if !dest.OverflowUint(uintValue) {
					dest.SetUint(uintValue)
					return nil
				}
			}
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if typedValue, ok := value.(int64); ok && !dest.OverflowInt(typedValue) {
			dest.SetInt(typedValue)
			return nil
		}
	case reflect.Bool:
		if typedValue, ok := value.(bool); ok {
			dest.SetBool(typedValue)
			return nil
		}
	case reflect.Float32, reflect.Float64:
		if typedValue, ok := value.(float64); ok && !dest.OverflowFloat(typedValue) {
			dest.SetFloat(typedValue)
			return nil
		}
	}
	return assignValueInLocation(dest, normalizeScannedValue(value, mapper.dbType), loc)
}
