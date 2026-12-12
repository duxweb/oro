package oro

import (
	"context"
	"slices"
)

// LoadByKeys indexes matching rows by a unique model field. The key function
// must read that field, which must be included in any explicit projection.
// Duplicate inputs are fetched once, missing keys are omitted, and an empty
// input does not query the database. If rows share a key, the last row wins.
//
// Each IN list respects the configured relation read batch size. Filters,
// scopes and eager loads are preserved. Limits, offsets, grouping, explicit
// cache keys and cross-shard queries cannot be applied independently per batch.
func (query *ModelQuery[T]) LoadByKeys[K comparable](ctx context.Context, field string, keys []K, key func(*T) K) (map[K]T, error) {
	const op = "load_by_keys"
	if key == nil {
		return nil, &Error{Op: op, Kind: ErrInvalidArgument, Field: field}
	}
	if len(keys) == 0 {
		return map[K]T{}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q := query.withContextDB(ctx)
	if q.allShards {
		return nil, &Error{Op: op, Kind: ErrUnsupported}
	}
	spec, schema, err := modelQuerySpec(ctx, q)
	if err != nil {
		return nil, err
	}
	if spec.Limit != nil || spec.Offset != nil || len(spec.Group) > 0 || len(spec.Having) > 0 || spec.Cache.Key != "" {
		return nil, &Error{Op: op, Kind: ErrInvalidQuery, Model: schema.Name}
	}
	column, ok := schema.FieldByGo[field]
	if !ok || column.Virtual || column.Ignore {
		return nil, &Error{Op: op, Kind: ErrUnknownField, Model: schema.Name, Field: field}
	}
	if err := validateSelectIncludesFields(op, spec, schema, []FieldSchema{column}); err != nil {
		return nil, err
	}
	seen := make(map[K]struct{}, len(keys))
	values := make([]any, 0, len(keys))
	for _, k := range keys {
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			values = append(values, k)
		}
	}
	out := make(map[K]T)
	col := qualifyOrderColumn(spec, schema, column.Column)
	for batch := range slices.Chunk(values, relationBatchSize(q.db)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		part := spec
		part.SystemWhere = AppendScopedConditions(spec.SystemWhere, Field(col).In(batch...))
		rows, err := fetchModelsForSpec(ctx, q, part, schema)
		if err != nil {
			return nil, err
		}
		if err := hydrateLoadedModels(ctx, q, part, schema, rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[key(r)] = *r
		}
	}
	return out, nil
}
