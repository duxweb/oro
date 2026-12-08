package oro

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/duxweb/oro/internal/fifocache"
)

type scanFieldKind uint8

const (
	scanKindDiscard scanFieldKind = iota
	scanKindFallback
	scanKindScanner
	scanKindString
	scanKindInt
	scanKindInt8
	scanKindInt16
	scanKindInt32
	scanKindInt64
	scanKindUint
	scanKindUint8
	scanKindUint16
	scanKindUint32
	scanKindUint64
	scanKindFloat32
	scanKindFloat64
	scanKindBool
	scanKindTime
	scanKindBytes
	scanKindNullString
	scanKindNullInt
	scanKindNullInt64
	scanKindNullUint
	scanKindNullUint64
	scanKindNullFloat64
	scanKindNullBool
	scanKindNullTime
)

var (
	sqlScannerType  = reflect.TypeFor[sql.Scanner]()
	byteSliceType   = reflect.TypeFor[[]byte]()
	nullStringType  = reflect.TypeFor[Null[string]]()
	nullIntType     = reflect.TypeFor[Null[int]]()
	nullInt64Type   = reflect.TypeFor[Null[int64]]()
	nullUintType    = reflect.TypeFor[Null[uint]]()
	nullUint64Type  = reflect.TypeFor[Null[uint64]]()
	nullFloat64Type = reflect.TypeFor[Null[float64]]()
	nullBoolType    = reflect.TypeFor[Null[bool]]()
	nullTimeType    = reflect.TypeFor[Null[time.Time]]()
	discardSlot     = discardScanner{}
)

type discardScanner struct{}

func (discardScanner) Scan(any) error { return nil }

type fastScanSlot struct {
	ptr    unsafe.Pointer
	kind   scanFieldKind
	dbType string
	loc    *time.Location
}

func (s *fastScanSlot) Scan(src any) error {
	if src == nil {
		switch s.kind {
		case scanKindBytes:
			*(*[]byte)(s.ptr) = nil
		case scanKindNullString:
			*(*Null[string])(s.ptr) = Null[string]{}
		case scanKindNullInt:
			*(*Null[int])(s.ptr) = Null[int]{}
		case scanKindNullInt64:
			*(*Null[int64])(s.ptr) = Null[int64]{}
		case scanKindNullUint:
			*(*Null[uint])(s.ptr) = Null[uint]{}
		case scanKindNullUint64:
			*(*Null[uint64])(s.ptr) = Null[uint64]{}
		case scanKindNullFloat64:
			*(*Null[float64])(s.ptr) = Null[float64]{}
		case scanKindNullBool:
			*(*Null[bool])(s.ptr) = Null[bool]{}
		case scanKindNullTime:
			*(*Null[time.Time])(s.ptr) = Null[time.Time]{}
		}
		return nil
	}

	switch s.kind {
	case scanKindString:
		v, err := scanAsString(src)
		if err != nil {
			return err
		}
		*(*string)(s.ptr) = v
		return nil
	case scanKindInt:
		v, err := scanAsInt64(src)
		if err != nil {
			return err
		}
		if v < math.MinInt || v > math.MaxInt {
			return fmt.Errorf("int overflow: %d", v)
		}
		*(*int)(s.ptr) = int(v)
		return nil
	case scanKindInt8:
		v, err := scanAsInt64(src)
		if err != nil {
			return err
		}
		if v < math.MinInt8 || v > math.MaxInt8 {
			return fmt.Errorf("int8 overflow: %d", v)
		}
		*(*int8)(s.ptr) = int8(v)
		return nil
	case scanKindInt16:
		v, err := scanAsInt64(src)
		if err != nil {
			return err
		}
		if v < math.MinInt16 || v > math.MaxInt16 {
			return fmt.Errorf("int16 overflow: %d", v)
		}
		*(*int16)(s.ptr) = int16(v)
		return nil
	case scanKindInt32:
		v, err := scanAsInt64(src)
		if err != nil {
			return err
		}
		if v < math.MinInt32 || v > math.MaxInt32 {
			return fmt.Errorf("int32 overflow: %d", v)
		}
		*(*int32)(s.ptr) = int32(v)
		return nil
	case scanKindInt64:
		v, err := scanAsInt64(src)
		if err != nil {
			return err
		}
		*(*int64)(s.ptr) = v
		return nil
	case scanKindUint:
		v, err := scanAsUint64(src)
		if err != nil {
			return err
		}
		if v > math.MaxUint {
			return fmt.Errorf("uint overflow: %d", v)
		}
		*(*uint)(s.ptr) = uint(v)
		return nil
	case scanKindUint8:
		v, err := scanAsUint64(src)
		if err != nil {
			return err
		}
		if v > math.MaxUint8 {
			return fmt.Errorf("uint8 overflow: %d", v)
		}
		*(*uint8)(s.ptr) = uint8(v)
		return nil
	case scanKindUint16:
		v, err := scanAsUint64(src)
		if err != nil {
			return err
		}
		if v > math.MaxUint16 {
			return fmt.Errorf("uint16 overflow: %d", v)
		}
		*(*uint16)(s.ptr) = uint16(v)
		return nil
	case scanKindUint32:
		v, err := scanAsUint64(src)
		if err != nil {
			return err
		}
		if v > math.MaxUint32 {
			return fmt.Errorf("uint32 overflow: %d", v)
		}
		*(*uint32)(s.ptr) = uint32(v)
		return nil
	case scanKindUint64:
		v, err := scanAsUint64(src)
		if err != nil {
			return err
		}
		*(*uint64)(s.ptr) = v
		return nil
	case scanKindFloat32:
		v, err := scanAsFloat64(src)
		if err != nil {
			return err
		}
		if math.Abs(v) > math.MaxFloat32 && !math.IsInf(v, 0) && !math.IsNaN(v) {
			return fmt.Errorf("float32 overflow: %g", v)
		}
		*(*float32)(s.ptr) = float32(v)
		return nil
	case scanKindFloat64:
		v, err := scanAsFloat64(src)
		if err != nil {
			return err
		}
		*(*float64)(s.ptr) = v
		return nil
	case scanKindBool:
		v, err := scanAsBool(src)
		if err != nil {
			return err
		}
		*(*bool)(s.ptr) = v
		return nil
	case scanKindTime:
		v, err := scanAsTime(src, s.loc)
		if err != nil {
			return err
		}
		*(*time.Time)(s.ptr) = v
		return nil
	case scanKindBytes:
		v, err := scanAsBytes(src)
		if err != nil {
			return err
		}
		*(*[]byte)(s.ptr) = v
		return nil
	case scanKindNullString:
		v, err := scanAsString(src)
		if err != nil {
			return err
		}
		*(*Null[string])(s.ptr) = Null[string]{Value: v, Valid: true}
		return nil
	case scanKindNullInt:
		v, err := scanAsInt64(src)
		if err != nil {
			return err
		}
		if v < math.MinInt || v > math.MaxInt {
			return fmt.Errorf("int overflow: %d", v)
		}
		*(*Null[int])(s.ptr) = Null[int]{Value: int(v), Valid: true}
		return nil
	case scanKindNullInt64:
		v, err := scanAsInt64(src)
		if err != nil {
			return err
		}
		*(*Null[int64])(s.ptr) = Null[int64]{Value: v, Valid: true}
		return nil
	case scanKindNullUint:
		v, err := scanAsUint64(src)
		if err != nil {
			return err
		}
		if v > math.MaxUint {
			return fmt.Errorf("uint overflow: %d", v)
		}
		*(*Null[uint])(s.ptr) = Null[uint]{Value: uint(v), Valid: true}
		return nil
	case scanKindNullUint64:
		v, err := scanAsUint64(src)
		if err != nil {
			return err
		}
		*(*Null[uint64])(s.ptr) = Null[uint64]{Value: v, Valid: true}
		return nil
	case scanKindNullFloat64:
		v, err := scanAsFloat64(src)
		if err != nil {
			return err
		}
		*(*Null[float64])(s.ptr) = Null[float64]{Value: v, Valid: true}
		return nil
	case scanKindNullBool:
		v, err := scanAsBool(src)
		if err != nil {
			return err
		}
		*(*Null[bool])(s.ptr) = Null[bool]{Value: v, Valid: true}
		return nil
	case scanKindNullTime:
		v, err := scanAsTime(src, s.loc)
		if err != nil {
			return err
		}
		*(*Null[time.Time])(s.ptr) = Null[time.Time]{Value: v, Valid: true}
		return nil
	default:
		return fmt.Errorf("unsupported scan kind %d", s.kind)
	}
}

func scanAsString(src any) (string, error) {
	switch v := src.(type) {
	case string:
		return v, nil
	case []byte:
		return string(v), nil
	default:
		return toString(src)
	}
}

func scanAsInt64(src any) (int64, error) {
	switch v := src.(type) {
	case int64:
		return v, nil
	case int:
		return int64(v), nil
	case uint64:
		if v > math.MaxInt64 {
			return 0, fmt.Errorf("int64 overflow: %d", v)
		}
		return int64(v), nil
	default:
		return toInt64(src)
	}
}

func scanAsUint64(src any) (uint64, error) {
	switch v := src.(type) {
	case int64:
		if v < 0 {
			return 0, fmt.Errorf("cannot convert negative int64 %d to uint", v)
		}
		return uint64(v), nil
	case uint64:
		return v, nil
	case int:
		if v < 0 {
			return 0, fmt.Errorf("cannot convert negative int %d to uint", v)
		}
		return uint64(v), nil
	default:
		return toUint64(src)
	}
}

func scanAsFloat64(src any) (float64, error) {
	switch v := src.(type) {
	case float64:
		return v, nil
	case float32:
		return float64(v), nil
	case int64:
		return float64(v), nil
	default:
		return toFloat64(src)
	}
}

func scanAsBool(src any) (bool, error) {
	switch v := src.(type) {
	case bool:
		return v, nil
	case int64:
		return v != 0, nil
	case uint64:
		return v != 0, nil
	default:
		return toBool(src)
	}
}

func scanAsTime(src any, loc *time.Location) (time.Time, error) {
	switch v := src.(type) {
	case time.Time:
		return timeInLocation(v, loc), nil
	case string:
		if parsed, ok := parseTimeString(v); ok {
			return timeInLocation(parsed, loc), nil
		}
		return time.Time{}, fmt.Errorf("cannot parse time %q", v)
	case []byte:
		if parsed, ok := parseTimeString(string(v)); ok {
			return timeInLocation(parsed, loc), nil
		}
		return time.Time{}, fmt.Errorf("cannot parse time %q", string(v))
	default:
		return time.Time{}, fmt.Errorf("cannot convert %T to time.Time", src)
	}
}

func scanAsBytes(src any) ([]byte, error) {
	switch v := src.(type) {
	case []byte:
		return append([]byte(nil), v...), nil
	case string:
		return []byte(v), nil
	default:
		return toBytes(src)
	}
}

type modelColumnMapper struct {
	fieldIndex []int
	fieldName  string
	dbType     string
	fieldType  reflect.Type
	fieldKind  reflect.Kind
	directKind scanFieldKind
	offset     uintptr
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
	hasFallback bool
	hasScanner  bool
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
	slots  []fastScanSlot
}

var modelScanBufferPool = sync.Pool{
	New: func() any {
		return &modelScanBuffer{}
	},
}

func acquireModelScanBuffer(mappers []modelColumnMapper, loc *time.Location) *modelScanBuffer {
	size := len(mappers)
	buf := modelScanBufferPool.Get().(*modelScanBuffer)
	if cap(buf.dests) < size {
		buf.values = make([]any, size)
		buf.dests = make([]any, size)
		buf.slots = make([]fastScanSlot, size)
	} else {
		buf.values = buf.values[:size]
		buf.dests = buf.dests[:size]
		buf.slots = buf.slots[:size]
	}
	for i := range mappers {
		m := &mappers[i]
		switch m.directKind {
		case scanKindDiscard:
			buf.dests[i] = discardSlot
		case scanKindFallback:
			buf.dests[i] = &buf.values[i]
		case scanKindScanner:
			buf.dests[i] = nil
		default:
			slot := &buf.slots[i]
			slot.ptr = nil
			slot.kind = m.directKind
			slot.dbType = m.dbType
			slot.loc = loc
			buf.dests[i] = slot
		}
	}
	return buf
}

func releaseModelScanBuffer(buf *modelScanBuffer) {
	if buf == nil {
		return
	}
	clear(buf.values)
	clear(buf.dests)
	clear(buf.slots)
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
	loc := rows.db.runtime.Config.location()
	plan, buf, err := modelScanPlan(rows, schema, destType, loc)
	if err != nil {
		return nil, err
	}
	defer releaseModelScanBuffer(buf)

	models := make([]*T, 0, resultCapacity(spec.Limit))
	for rows.Next() {
		model := new(T)
		if err := scanTypedStructRow(rows, model, plan, buf, loc); err != nil {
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
	loc := rows.db.runtime.Config.location()
	plan, buf, err := modelScanPlan(rows, schema, destType, loc)
	if err != nil {
		return err
	}
	defer releaseModelScanBuffer(buf)
	index := 0
	for rows.Next() {
		if index >= len(models) {
			return &Error{Op: "create", Kind: ErrScan, Model: spec.ModelName, Table: spec.Table}
		}
		if err := scanTypedStructRow(rows, models[index], plan, buf, loc); err != nil {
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
	loc := rows.db.runtime.Config.location()
	plan, buf, err := modelScanPlan(rows, schema, destType, loc)
	if err != nil {
		return nil, err
	}
	defer releaseModelScanBuffer(buf)

	models := make([]*T, 0)
	for rows.Next() {
		model := new(T)
		if err := scanTypedStructRow(rows, model, plan, buf, loc); err != nil {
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

func modelScanPlan(rows *modelRows, schema *ModelSchema, destType reflect.Type, loc *time.Location) (cachedModelScanPlan, *modelScanBuffer, error) {
	columns, err := rows.Columns()
	if err != nil {
		return cachedModelScanPlan{}, nil, &Error{Op: "scan", Kind: ErrScan, Cause: err}
	}
	if key, ok := modelScanPlanKey(schema, destType, rows.compiled.SQL, columns); ok {
		if plan, ok := rows.db.runtime.ScanCache.get(key); ok && slices.Equal(plan.columnNames, columns) {
			return plan, acquireModelScanBuffer(plan.mappers, loc), nil
		}
		plan, buf, err := buildModelScanPlan(rows, schema, destType, columns, loc)
		if err != nil {
			return cachedModelScanPlan{}, nil, err
		}
		rows.db.runtime.ScanCache.set(key, plan)
		return plan, buf, nil
	}
	return buildModelScanPlan(rows, schema, destType, columns, loc)
}

func buildModelScanPlan(rows *modelRows, schema *ModelSchema, destType reflect.Type, columns []string, loc *time.Location) (cachedModelScanPlan, *modelScanBuffer, error) {
	columnTypes, _ := rows.ColumnTypes()
	mappers := make([]modelColumnMapper, len(columns))
	dtoFields := map[string]reflect.StructField(nil)
	if schema == nil {
		dtoFields = structFieldsByColumn(destType)
	}
	hasFallback := false
	hasScanner := false
	for index, column := range columns {
		applyColumnMapper(&mappers[index], schema, dtoFields, column)
		if index < len(columnTypes) && columnTypes[index] != nil {
			mappers[index].dbType = strings.ToLower(columnTypes[index].DatabaseTypeName())
		}
		classifyScanMapper(&mappers[index], destType)
		switch mappers[index].directKind {
		case scanKindFallback:
			hasFallback = true
		case scanKindScanner:
			hasScanner = true
		}
	}
	plan := cachedModelScanPlan{
		mappers:     mappers,
		columnNames: append([]string(nil), columns...),
		columns:     len(columns),
		hasFallback: hasFallback,
		hasScanner:  hasScanner,
	}
	return plan, acquireModelScanBuffer(mappers, loc), nil
}

func classifyScanMapper(mapper *modelColumnMapper, destType reflect.Type) {
	if len(mapper.fieldIndex) == 0 || mapper.fieldType == nil {
		mapper.directKind = scanKindDiscard
		return
	}
	offset, ok := directStructFieldOffset(destType, mapper.fieldIndex)
	if !ok {
		mapper.directKind = scanKindFallback
		return
	}
	mapper.offset = offset
	ft := mapper.fieldType
	switch ft {
	case timeType:
		mapper.directKind = scanKindTime
		return
	case byteSliceType:
		mapper.directKind = scanKindBytes
		return
	case nullStringType:
		mapper.directKind = scanKindNullString
		return
	case nullIntType:
		mapper.directKind = scanKindNullInt
		return
	case nullInt64Type:
		mapper.directKind = scanKindNullInt64
		return
	case nullUintType:
		mapper.directKind = scanKindNullUint
		return
	case nullUint64Type:
		mapper.directKind = scanKindNullUint64
		return
	case nullFloat64Type:
		mapper.directKind = scanKindNullFloat64
		return
	case nullBoolType:
		mapper.directKind = scanKindNullBool
		return
	case nullTimeType:
		mapper.directKind = scanKindNullTime
		return
	}
	if isNullStruct(ft) {
		mapper.directKind = scanKindFallback
		return
	}
	if reflect.PointerTo(ft).Implements(sqlScannerType) {
		mapper.directKind = scanKindScanner
		return
	}
	switch ft.Kind() {
	case reflect.String:
		mapper.directKind = scanKindString
	case reflect.Int:
		mapper.directKind = scanKindInt
	case reflect.Int8:
		mapper.directKind = scanKindInt8
	case reflect.Int16:
		mapper.directKind = scanKindInt16
	case reflect.Int32:
		mapper.directKind = scanKindInt32
	case reflect.Int64:
		mapper.directKind = scanKindInt64
	case reflect.Uint:
		mapper.directKind = scanKindUint
	case reflect.Uint8:
		mapper.directKind = scanKindUint8
	case reflect.Uint16:
		mapper.directKind = scanKindUint16
	case reflect.Uint32:
		mapper.directKind = scanKindUint32
	case reflect.Uint64:
		mapper.directKind = scanKindUint64
	case reflect.Float32:
		mapper.directKind = scanKindFloat32
	case reflect.Float64:
		mapper.directKind = scanKindFloat64
	case reflect.Bool:
		mapper.directKind = scanKindBool
	default:
		mapper.directKind = scanKindFallback
	}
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

func scanTypedStructRow[T any](rows *modelRows, model *T, plan cachedModelScanPlan, buf *modelScanBuffer, loc *time.Location) error {
	if model == nil {
		return &Error{Op: "map", Kind: ErrInvalidArgument}
	}
	basePtr := unsafe.Pointer(model)
	mappers := plan.mappers
	for i := range mappers {
		m := &mappers[i]
		if m.directKind > scanKindScanner {
			buf.slots[i].ptr = unsafe.Add(basePtr, m.offset)
		} else if m.directKind == scanKindScanner {
			buf.dests[i] = reflect.NewAt(m.fieldType, unsafe.Add(basePtr, m.offset)).Interface()
		}
	}
	if err := rows.Scan(buf.dests...); err != nil {
		return &Error{Op: "scan", Kind: ErrScan, Cause: err}
	}
	if !plan.hasFallback {
		return nil
	}
	structValue := reflect.ValueOf(model).Elem()
	for i, mapper := range mappers {
		if mapper.directKind != scanKindFallback {
			continue
		}
		fieldValue, ok := fieldByIndexSafe(structValue, mapper.fieldIndex)
		if !ok || !fieldValue.IsValid() || !fieldValue.CanSet() {
			continue
		}
		if err := assignScannedModelValue(fieldValue, buf.values[i], mapper, loc); err != nil {
			return &Error{Op: "map", Kind: ErrScan, Field: mapper.fieldName, Cause: err}
		}
	}
	return nil
}

// scanDirectStructRow scans the current SQL row directly into a struct at
// basePtr using the cached column-to-field plan, avoiding intermediate Map
// allocation when the target reflect.Type is known at runtime (e.g. relation
// preloading).
func scanDirectStructRow(rows *modelRows, basePtr unsafe.Pointer, structValue reflect.Value, plan cachedModelScanPlan, buf *modelScanBuffer, loc *time.Location) error {
	mappers := plan.mappers
	for i := range mappers {
		m := &mappers[i]
		if m.directKind > scanKindScanner {
			buf.slots[i].ptr = unsafe.Add(basePtr, m.offset)
		} else if m.directKind == scanKindScanner {
			buf.dests[i] = reflect.NewAt(m.fieldType, unsafe.Add(basePtr, m.offset)).Interface()
		}
	}
	if err := rows.Scan(buf.dests...); err != nil {
		return &Error{Op: "scan", Kind: ErrScan, Cause: err}
	}
	if !plan.hasFallback {
		return nil
	}
	for i, mapper := range mappers {
		if mapper.directKind != scanKindFallback {
			continue
		}
		fieldValue, ok := fieldByIndexSafe(structValue, mapper.fieldIndex)
		if !ok || !fieldValue.IsValid() || !fieldValue.CanSet() {
			continue
		}
		if err := assignScannedModelValue(fieldValue, buf.values[i], mapper, loc); err != nil {
			return &Error{Op: "map", Kind: ErrScan, Field: mapper.fieldName, Cause: err}
		}
	}
	return nil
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
	loc := rows.db.runtime.Config.location()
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
		if err := assignScannedModelValue(fieldValue, values[index], mapper, loc); err != nil {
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
