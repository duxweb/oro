package oro

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SimplePage holds one page of results fetched without a COUNT(*) query.
type SimplePage[T any] struct {
	Items   []T
	Page    int
	Size    int
	HasMore bool
}

// CursorPage holds one keyset-paginated page of results with opaque next/prev
// cursors.
type CursorPage[T any] struct {
	Items      []T
	NextCursor string
	PrevCursor string
	HasNext    bool
	HasPrev    bool
	Size       int
}

type cursorPayload struct {
	Dir    string `json:"d"`
	Values []any  `json:"v"`
}

// SimplePaginate fetches page (1-indexed) of size rows by requesting size+1
// rows without executing a COUNT(*) query.
func (query *ModelQuery[T]) SimplePaginate(ctx context.Context, page, size int) (*SimplePage[*T], error) {
	q := query.withContextDB(ctx)
	if err := paginateSpecError(q.spec); err != nil {
		return nil, err
	}
	if page <= 0 {
		return nil, &Error{Op: "simple_paginate", Kind: ErrInvalidArgument, Field: "page"}
	}
	if size <= 0 || size == math.MaxInt {
		return nil, &Error{Op: "simple_paginate", Kind: ErrInvalidArgument, Field: "size"}
	}
	if page > 1 && page-1 > math.MaxInt/size {
		return nil, &Error{Op: "simple_paginate", Kind: ErrInvalidArgument, Field: "page"}
	}

	offset := (page - 1) * size
	items, err := q.Limit(size + 1).Offset(offset).Get(ctx)
	if err != nil {
		return nil, err
	}
	hasMore := false
	if len(items) > size {
		hasMore = true
		items = items[:size]
	}
	return &SimplePage[*T]{
		Items:   items,
		Page:    page,
		Size:    size,
		HasMore: hasMore,
	}, nil
}

// CursorPaginate performs keyset pagination using an opaque URL-safe base64
// JSON cursor. It defaults to single primary key ASC and automatically appends
// the primary key as a tie-breaker in the same direction if it is not already
// the last order column.
func (query *ModelQuery[T]) CursorPaginate(ctx context.Context, cursor string, size int) (*CursorPage[*T], error) {
	q := query.withContextDB(ctx)
	if q.allShards {
		return nil, &Error{Op: "cursor_paginate", Kind: ErrUnsupported}
	}
	if size <= 0 || size == math.MaxInt {
		return nil, &Error{Op: "cursor_paginate", Kind: ErrInvalidArgument, Field: "size"}
	}
	if err := paginateSpecError(q.spec); err != nil {
		return nil, err
	}

	spec, schema, err := modelQuerySpec(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(spec.Group) > 0 || len(spec.Having) > 0 {
		return nil, &Error{Op: "cursor_paginate", Kind: ErrInvalidQuery, Model: schema.Name}
	}
	if len(schema.Primary) != 1 {
		return nil, &Error{Op: "cursor_paginate", Kind: ErrInvalidArgument, Model: schema.Name}
	}
	pkField, ok := schema.FieldByGo[schema.Primary[0]]
	if !ok {
		return nil, &Error{Op: "cursor_paginate", Kind: ErrUnknownField, Model: schema.Name, Field: schema.Primary[0]}
	}

	orderItems, orderFields, err := resolveCursorOrder(spec, schema, pkField)
	if err != nil {
		return nil, err
	}
	if err := validateSelectIncludesFields("cursor_paginate", spec, schema, orderFields); err != nil {
		return nil, err
	}

	var decoded *cursorPayload
	var cursorValues []any
	if cursor != "" {
		decoded, cursorValues, err = decodeCursor(cursor, schema, orderFields)
		if err != nil {
			return nil, err
		}
	}

	pageSpec := cloneQuerySpec(spec)
	pageSpec.Order = make([]OrderExpr, len(orderItems))
	copy(pageSpec.Order, orderItems)
	fetchLimit := size + 1
	pageSpec.Limit = &fetchLimit
	pageSpec.Offset = nil

	isPrev := decoded != nil && decoded.Dir == "prev"
	if decoded != nil {
		dialectName := ""
		if conn, connErr := connectionForQuery(q.db, pageSpec.Connection); connErr == nil && conn != nil && conn.Dialect != nil {
			dialectName = conn.Dialect.Name()
		}
		columns := make([]string, len(orderItems))
		descs := make([]bool, len(orderItems))
		for i := range pageSpec.Order {
			if isPrev {
				pageSpec.Order[i].Desc = !pageSpec.Order[i].Desc
			}
			columns[i] = pageSpec.Order[i].Expr
			descs[i] = pageSpec.Order[i].Desc
		}
		tupleCond := buildCursorTupleCondition(columns, descs, cursorValues, dialectName)
		pageSpec.SystemWhere = AppendScopedConditions(pageSpec.SystemWhere, tupleCond)
	}

	models, err := fetchModelsForSpec(ctx, q, pageSpec, schema)
	if err != nil {
		return nil, err
	}
	hasMore := false
	if len(models) > size {
		hasMore = true
		models = models[:size]
	}
	if isPrev {
		slices.Reverse(models)
	}
	if err := hydrateLoadedModels(ctx, q, pageSpec, schema, models); err != nil {
		return nil, err
	}

	var hasNext, hasPrev bool
	switch {
	case decoded == nil:
		hasNext = hasMore
		hasPrev = false
	case isPrev:
		hasPrev = hasMore
		hasNext = len(models) > 0
	default:
		hasNext = hasMore
		hasPrev = len(models) > 0
	}

	var nextCursor, prevCursor string
	if hasNext && len(models) > 0 {
		vals, err := extractCursorValues(models[len(models)-1], orderFields)
		if err != nil {
			return nil, err
		}
		nextCursor, err = encodeCursor("next", vals)
		if err != nil {
			return nil, err
		}
	}
	if hasPrev && len(models) > 0 {
		vals, err := extractCursorValues(models[0], orderFields)
		if err != nil {
			return nil, err
		}
		prevCursor, err = encodeCursor("prev", vals)
		if err != nil {
			return nil, err
		}
	}

	return &CursorPage[*T]{
		Items:      models,
		NextCursor: nextCursor,
		PrevCursor: prevCursor,
		HasNext:    hasNext,
		HasPrev:    hasPrev,
		Size:       size,
	}, nil
}

func resolveCursorOrder(spec QuerySpec, schema *ModelSchema, pkField FieldSchema) ([]OrderExpr, []FieldSchema, error) {
	items := make([]OrderExpr, 0, len(spec.Order)+1)
	fields := make([]FieldSchema, 0, len(spec.Order)+1)
	if len(spec.Order) == 0 {
		items = append(items, OrderExpr{Expr: qualifyOrderColumn(spec, schema, pkField.Column), Desc: false})
		fields = append(fields, pkField)
		return items, fields, nil
	}

	for _, item := range spec.Order {
		if item.Raw {
			return nil, nil, &Error{Op: "cursor_paginate", Kind: ErrUnsupported, Model: schema.Name, Field: item.Expr}
		}
		col, ok := stripBaseTableQualifier(item.Expr, spec, schema)
		if !ok {
			return nil, nil, &Error{Op: "cursor_paginate", Kind: ErrUnknownField, Model: schema.Name, Field: item.Expr}
		}
		field, ok := schema.FieldByDB[col]
		if !ok {
			field, ok = schema.FieldByGo[col]
		}
		if !ok {
			return nil, nil, &Error{Op: "cursor_paginate", Kind: ErrUnknownField, Model: schema.Name, Field: item.Expr}
		}
		items = append(items, OrderExpr{
			Expr: qualifyOrderColumn(spec, schema, field.Column),
			Desc: item.Desc,
		})
		fields = append(fields, field)
	}

	if fields[len(fields)-1].Column != pkField.Column {
		last := items[len(items)-1]
		items = append(items, OrderExpr{
			Expr: qualifyOrderColumn(spec, schema, pkField.Column),
			Desc: last.Desc,
		})
		fields = append(fields, pkField)
	}
	return items, fields, nil
}

func nullsFirstForDirection(dialectName string, desc bool) bool {
	switch strings.ToLower(dialectName) {
	case "pgsql", "postgres", "postgresql":
		return desc
	default:
		// SQLite, MySQL, MariaDB: ASC places NULLs first, DESC places NULLs last.
		return !desc
	}
}

func buildCursorStrictCompare(column string, desc bool, value any, dialectName string) (Condition, bool) {
	nullsFirst := nullsFirstForDirection(dialectName, desc)
	op := ">"
	if desc {
		op = "<"
	}
	if value == nil {
		if nullsFirst {
			// NULLs come first, so all non-NULL values follow NULL.
			return Condition{Bool: "and", Field: column, Op: "is not null"}, true
		}
		// NULLs come last, so no value strictly follows NULL.
		return Condition{}, false
	}
	if nullsFirst {
		// NULLs already came before non-NULL values.
		return Condition{Bool: "and", Field: column, Op: op, Value: value}, true
	}
	// NULLs come after all non-NULL values, so both (col op value) and (col IS NULL) follow.
	return Condition{
		Bool: "and",
		Op:   "group",
		Conditions: []Condition{
			{Bool: "and", Field: column, Op: op, Value: value},
			{Bool: "or", Field: column, Op: "is null"},
		},
	}, true
}

func buildCursorTupleCondition(columns []string, descs []bool, values []any, dialectName string) Condition {
	branches := make([]Condition, 0, len(columns))
	for i := range columns {
		strictCond, possible := buildCursorStrictCompare(columns[i], descs[i], values[i], dialectName)
		if !possible {
			continue
		}
		branchBool := "or"
		if len(branches) == 0 {
			branchBool = "and"
		}
		if i == 0 {
			strictCond.Bool = branchBool
			branches = append(branches, strictCond)
			continue
		}
		group := make([]Condition, 0, i+1)
		for j := 0; j < i; j++ {
			if values[j] == nil {
				group = append(group, Condition{
					Bool:  "and",
					Field: columns[j],
					Op:    "is null",
				})
			} else {
				group = append(group, Condition{
					Bool:  "and",
					Field: columns[j],
					Op:    "=",
					Value: values[j],
				})
			}
		}
		strictCond.Bool = "and"
		group = append(group, strictCond)
		branches = append(branches, Condition{
			Bool:       branchBool,
			Op:         "group",
			Conditions: group,
		})
	}
	if len(branches) == 0 {
		return Condition{Bool: "and", Op: "raw", Value: RawSpec{SQL: "1 = 0"}}
	}
	if len(branches) == 1 {
		branches[0].Bool = "and"
		return branches[0]
	}
	return Condition{
		Bool:       "and",
		Op:         "group",
		Conditions: branches,
	}
}

func extractCursorValues(model any, fields []FieldSchema) ([]any, error) {
	values := make([]any, 0, len(fields))
	for _, field := range fields {
		val, err := modelFieldValueByIndex(model, field.Name, field.Index)
		if err != nil {
			return nil, err
		}
		values = append(values, unwrapCursorValue(val))
	}
	return values, nil
}

func unwrapCursorValue(val any) any {
	if val == nil {
		return nil
	}
	rv := reflect.ValueOf(val)
	if rv.Kind() == reflect.Ptr {
		if rv.IsNil() {
			return nil
		}
		val = rv.Elem().Interface()
		rv = rv.Elem()
	}
	if valuer, ok := val.(driver.Valuer); ok {
		if v, err := valuer.Value(); err == nil {
			return v
		}
	}
	if rv.Kind() == reflect.Struct {
		validField := rv.FieldByName("Valid")
		vField := rv.FieldByName("Value")
		if validField.IsValid() && validField.Kind() == reflect.Bool && vField.IsValid() {
			if !validField.Bool() {
				return nil
			}
			return vField.Interface()
		}
	}
	return val
}

func nullableStructValueType(t reflect.Type) (reflect.Type, bool) {
	validField, ok := t.FieldByName("Valid")
	if !ok || validField.Type.Kind() != reflect.Bool {
		return nil, false
	}
	if vField, ok := t.FieldByName("Value"); ok {
		return vField.Type, true
	}
	if vField, ok := t.FieldByName("V"); ok {
		return vField.Type, true
	}
	if t.NumField() == 2 {
		for i := 0; i < 2; i++ {
			f := t.Field(i)
			if f.Name != "Valid" && f.IsExported() {
				return f.Type, true
			}
		}
	}
	return nil, false
}

func encodeCursor(dir string, values []any) (string, error) {
	raw, err := json.Marshal(cursorPayload{Dir: dir, Values: values})
	if err != nil {
		return "", &Error{Op: "cursor_paginate", Kind: ErrInvalidArgument, Field: "cursor", Cause: err}
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeCursor(cursor string, schema *ModelSchema, fields []FieldSchema) (*cursorPayload, []any, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return nil, nil, &Error{Op: "cursor_paginate", Kind: ErrInvalidArgument, Field: "cursor", Cause: err}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var payload cursorPayload
	if err := dec.Decode(&payload); err != nil {
		return nil, nil, &Error{Op: "cursor_paginate", Kind: ErrInvalidArgument, Field: "cursor", Cause: err}
	}
	if payload.Dir != "next" && payload.Dir != "prev" {
		return nil, nil, &Error{Op: "cursor_paginate", Kind: ErrInvalidArgument, Field: "cursor"}
	}
	if len(payload.Values) != len(fields) {
		return nil, nil, &Error{Op: "cursor_paginate", Kind: ErrInvalidArgument, Field: "cursor"}
	}

	coerced := make([]any, len(fields))
	for i, field := range fields {
		ft := fieldTypeByIndex(schema, field.Index)
		val, err := coerceCursorValue(payload.Values[i], ft)
		if err != nil {
			return nil, nil, &Error{Op: "cursor_paginate", Kind: ErrInvalidArgument, Field: "cursor", Cause: err}
		}
		coerced[i] = val
	}
	return &payload, coerced, nil
}

func coerceCursorValue(raw any, targetType reflect.Type) (any, error) {
	if raw == nil {
		return nil, nil
	}
	if targetType == nil {
		if num, ok := raw.(json.Number); ok {
			if i, err := num.Int64(); err == nil {
				return i, nil
			}
			return num.Float64()
		}
		return raw, nil
	}
	for targetType.Kind() == reflect.Ptr {
		targetType = targetType.Elem()
	}
	if targetType.Kind() == reflect.Struct && targetType != timeType {
		if inner, ok := nullableStructValueType(targetType); ok {
			targetType = inner
		}
	}

	if targetType == timeType {
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("expected RFC3339 time string, got %T", raw)
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t, nil
		}
		return time.Parse(time.RFC3339, s)
	}

	switch targetType.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		num, ok := raw.(json.Number)
		if !ok {
			return nil, fmt.Errorf("expected number, got %T", raw)
		}
		return strconv.ParseInt(num.String(), 10, 64)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		num, ok := raw.(json.Number)
		if !ok {
			return nil, fmt.Errorf("expected unsigned number, got %T", raw)
		}
		return strconv.ParseUint(num.String(), 10, 64)
	case reflect.Float32, reflect.Float64:
		num, ok := raw.(json.Number)
		if !ok {
			return nil, fmt.Errorf("expected float, got %T", raw)
		}
		return strconv.ParseFloat(num.String(), 64)
	case reflect.String:
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("expected string, got %T", raw)
		}
		return s, nil
	case reflect.Bool:
		b, ok := raw.(bool)
		if !ok {
			return nil, fmt.Errorf("expected bool, got %T", raw)
		}
		return b, nil
	default:
		if num, ok := raw.(json.Number); ok {
			if i, err := num.Int64(); err == nil {
				return i, nil
			}
			return num.Float64()
		}
		return raw, nil
	}
}
