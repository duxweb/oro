package oro

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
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
	if size <= 0 {
		return nil, &Error{Op: "simple_paginate", Kind: ErrInvalidArgument, Field: "size"}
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
	if size <= 0 {
		return nil, &Error{Op: "cursor_paginate", Kind: ErrInvalidArgument, Field: "size"}
	}
	if err := paginateSpecError(q.spec); err != nil {
		return nil, err
	}

	spec, schema, err := modelQuerySpec(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(schema.Primary) != 1 {
		return nil, &Error{Op: "cursor_paginate", Kind: ErrInvalidArgument, Model: schema.Name}
	}
	pkField, ok := schema.FieldByGo[schema.Primary[0]]
	if !ok {
		return nil, &Error{Op: "cursor_paginate", Kind: ErrUnknownField, Model: schema.Name, Field: schema.Primary[0]}
	}

	orderItems, orderFields, err := resolveCursorOrder(schema, spec.Order, pkField)
	if err != nil {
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
		columns := make([]string, len(orderItems))
		ops := make([]string, len(orderItems))
		for i := range pageSpec.Order {
			if isPrev {
				pageSpec.Order[i].Desc = !pageSpec.Order[i].Desc
			}
			columns[i] = pageSpec.Order[i].Expr
			if pageSpec.Order[i].Desc {
				ops[i] = "<"
			} else {
				ops[i] = ">"
			}
		}
		tupleCond := buildCursorTupleCondition(columns, ops, cursorValues)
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

func resolveCursorOrder(schema *ModelSchema, existing []OrderExpr, pkField FieldSchema) ([]OrderExpr, []FieldSchema, error) {
	items := make([]OrderExpr, 0, len(existing)+1)
	if len(existing) == 0 {
		items = append(items, OrderExpr{Expr: pkField.Column, Desc: false})
	} else {
		for _, item := range existing {
			if item.Raw {
				return nil, nil, &Error{Op: "cursor_paginate", Kind: ErrUnsupported, Model: schema.Name, Field: item.Expr}
			}
			items = append(items, item)
		}
		last := items[len(items)-1]
		if last.Expr != pkField.Column {
			items = append(items, OrderExpr{Expr: pkField.Column, Desc: last.Desc})
		}
	}

	fields := make([]FieldSchema, 0, len(items))
	for _, item := range items {
		field, ok := schema.FieldByDB[item.Expr]
		if !ok {
			field, ok = schema.FieldByGo[item.Expr]
		}
		if !ok {
			return nil, nil, &Error{Op: "cursor_paginate", Kind: ErrUnknownField, Model: schema.Name, Field: item.Expr}
		}
		fields = append(fields, field)
	}
	return items, fields, nil
}

func buildCursorTupleCondition(columns []string, ops []string, values []any) Condition {
	if len(columns) == 1 {
		return Condition{Bool: "and", Field: columns[0], Op: ops[0], Value: values[0]}
	}
	branches := make([]Condition, 0, len(columns))
	for i := range columns {
		if i == 0 {
			branches = append(branches, Condition{
				Bool:  "and",
				Field: columns[0],
				Op:    ops[0],
				Value: values[0],
			})
			continue
		}
		group := make([]Condition, 0, i+1)
		for j := 0; j < i; j++ {
			group = append(group, Condition{
				Bool:  "and",
				Field: columns[j],
				Op:    "=",
				Value: values[j],
			})
		}
		group = append(group, Condition{
			Bool:  "and",
			Field: columns[i],
			Op:    ops[i],
			Value: values[i],
		})
		branches = append(branches, Condition{
			Bool:       "or",
			Op:         "group",
			Conditions: group,
		})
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
		return rv.Elem().Interface()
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
		if vField, ok := targetType.FieldByName("Value"); ok {
			if validField, ok2 := targetType.FieldByName("Valid"); ok2 && validField.Type.Kind() == reflect.Bool {
				targetType = vField.Type
			}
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
