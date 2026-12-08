package oro

import (
	"context"
	"iter"
)

// ChunkSeq streams matching models in batches of size using Go's native
// iter.Seq2 iterator. Iteration stops immediately when the caller breaks out
// of the range loop.
func (query *ModelQuery[T]) ChunkSeq(ctx context.Context, size int) iter.Seq2[[]*T, error] {
	return func(yield func([]*T, error) bool) {
		q := query.withContextDB(ctx)
		if q.allShards {
			yield(nil, &Error{Op: "chunk", Kind: ErrUnsupported})
			return
		}
		if size <= 0 {
			yield(nil, &Error{Op: "chunk", Kind: ErrInvalidArgument, Field: "size"})
			return
		}
		if err := chunkSpecError(q.spec); err != nil {
			yield(nil, err)
			return
		}
		spec, schema, err := modelQuerySpec(ctx, q)
		if err != nil {
			yield(nil, err)
			return
		}
		if len(spec.Order) == 0 {
			for _, fieldName := range schema.Primary {
				field := schema.FieldByGo[fieldName]
				spec.Order = append(spec.Order, OrderExpr{Expr: field.Column})
			}
		}
		if len(spec.Order) == 0 {
			yield(nil, &Error{Op: "chunk", Kind: ErrOrderRequired, Model: schema.Name})
			return
		}

		for offset := 0; ; {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			chunkSpec := cloneQuerySpec(spec)
			limit := size
			off := offset
			chunkSpec.Limit = &limit
			chunkSpec.Offset = &off

			models, err := fetchModelsForSpec(ctx, q, chunkSpec, schema)
			if err != nil {
				yield(nil, err)
				return
			}
			if len(models) == 0 {
				return
			}
			if err := hydrateLoadedModels(ctx, q, chunkSpec, schema, models); err != nil {
				yield(nil, err)
				return
			}
			if !yield(models, nil) {
				return
			}
			if len(models) < size {
				return
			}
			offset += len(models)
		}
	}
}

// ChunkByIDSeq streams matching models in keyset-paginated batches of size
// (WHERE pk > lastID ORDER BY pk ASC LIMIT size) over single-primary-key
// models. It preserves SystemWhere (tenant/soft-delete), With(...) eager
// preloading, and afterFind hooks.
func (query *ModelQuery[T]) ChunkByIDSeq(ctx context.Context, size int) iter.Seq2[[]*T, error] {
	return func(yield func([]*T, error) bool) {
		q := query.withContextDB(ctx)
		if q.allShards {
			yield(nil, &Error{Op: "chunk_by_id", Kind: ErrUnsupported})
			return
		}
		if size <= 0 {
			yield(nil, &Error{Op: "chunk_by_id", Kind: ErrInvalidArgument, Field: "size"})
			return
		}
		if err := chunkSpecError(q.spec); err != nil {
			yield(nil, err)
			return
		}
		spec, schema, err := modelQuerySpec(ctx, q)
		if err != nil {
			yield(nil, err)
			return
		}
		if len(schema.Primary) != 1 {
			yield(nil, &Error{Op: "chunk_by_id", Kind: ErrInvalidArgument, Model: schema.Name})
			return
		}
		pkField, ok := schema.FieldByGo[schema.Primary[0]]
		if !ok {
			yield(nil, &Error{Op: "chunk_by_id", Kind: ErrUnknownField, Model: schema.Name, Field: schema.Primary[0]})
			return
		}
		spec.Order = []OrderExpr{{Expr: pkField.Column}}

		var lastID any
		hasLastID := false
		for {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			chunkSpec := cloneQuerySpec(spec)
			limit := size
			chunkSpec.Limit = &limit
			chunkSpec.Offset = nil
			if hasLastID {
				chunkSpec.SystemWhere = AppendScopedConditions(
					chunkSpec.SystemWhere,
					Condition{Field: pkField.Column, Op: ">", Value: lastID},
				)
			}

			models, err := fetchModelsForSpec(ctx, q, chunkSpec, schema)
			if err != nil {
				yield(nil, err)
				return
			}
			if len(models) == 0 {
				return
			}
			if err := hydrateLoadedModels(ctx, q, chunkSpec, schema, models); err != nil {
				yield(nil, err)
				return
			}
			nextID, err := modelFieldValueByIndex(models[len(models)-1], pkField.Name, pkField.Index)
			if err != nil {
				yield(nil, err)
				return
			}
			lastID = nextID
			hasLastID = true

			if !yield(models, nil) {
				return
			}
			if len(models) < size {
				return
			}
		}
	}
}

// LazyByID yields one model at a time by streaming keyset-paginated chunks of
// size via ChunkByIDSeq.
func (query *ModelQuery[T]) LazyByID(ctx context.Context, size int) iter.Seq2[*T, error] {
	return func(yield func(*T, error) bool) {
		for chunk, err := range query.ChunkByIDSeq(ctx, size) {
			if err != nil {
				yield(nil, err)
				return
			}
			for _, item := range chunk {
				if !yield(item, nil) {
					return
				}
			}
		}
	}
}

func fetchModelsForSpec[T any](ctx context.Context, query *ModelQuery[T], spec QuerySpec, schema *ModelSchema) ([]*T, error) {
	if structRowsDirectAvailable(query.db, spec) {
		return queryModelRowsDirect[T](ctx, query.db, spec, schema)
	}
	rows, err := queryRowsPrepared(ctx, query.db, spec)
	if err != nil {
		return nil, err
	}
	models := make([]*T, 0, len(rows))
	for _, row := range rows {
		model := new(T)
		if err := query.db.runtime.Mapper.MapModel(schema, row, model); err != nil {
			return nil, err
		}
		models = append(models, model)
	}
	return models, nil
}

func hydrateLoadedModels[T any](ctx context.Context, query *ModelQuery[T], spec QuerySpec, schema *ModelSchema, models []*T) error {
	if len(models) == 0 {
		return nil
	}
	if err := loadModelRelations(ctx, query.db, schema, models, spec.With); err != nil {
		return err
	}
	for _, model := range models {
		if err := query.afterFind(ctx, schema, model); err != nil {
			return err
		}
		if err := query.afterApply(ctx, schema, model); err != nil {
			return err
		}
	}
	return nil
}
