package oro

import "context"

type Extension interface {
	Name() string
	Install(db *DB) error
}

type QueryExtension interface {
	Extension
	ApplyQuery(ctx context.Context, db *DB, spec *QuerySpec) error
}

type WriteExtension interface {
	Extension
	ApplyWrite(ctx context.Context, db *DB, spec *WriteSpec) error
}

type ConnectionExtension interface {
	Extension
	ApplyConnection(ctx context.Context, db *DB, spec *QuerySpec) error
}

type ShardValueExtension interface {
	Extension
	ShardValues(ctx context.Context, db *DB) (Map, bool, error)
}

type CacheKeyExtension interface {
	Extension
	CacheKeyValues(ctx context.Context, db *DB) (Map, bool, error)
}

type EventExtension interface {
	Extension
	Events() map[EventName]EventHandler
}

type StatefulExtension interface {
	Extension
	State() any
}

// ModelTransformExtension transforms model instances after they are mapped from
// database rows (reads, preloaded relations, Create, and Upsert).
// HandlesModel lets Oro skip non-matching models with zero overhead and keeps
// CreateMany batching intact for unaffected models.
type ModelTransformExtension interface {
	Extension
	HandlesModel(schema *ModelSchema) bool
	AfterModelLoad(ctx context.Context, db *DB, schema *ModelSchema, model any) error
}

type ExtensionFunc struct {
	ExtensionName string
	Fn            func(db *DB) error
}

func (extension ExtensionFunc) Name() string {
	return extension.ExtensionName
}

func (extension ExtensionFunc) Install(db *DB) error {
	if extension.Fn == nil {
		return nil
	}
	return extension.Fn(db)
}

func installExtensions(db *DB, extensions []Extension) error {
	installed := make(map[string]struct{}, len(extensions))
	for _, extension := range extensions {
		if extension == nil {
			return &Error{Op: "extension.install", Kind: ErrInvalidArgument}
		}
		name := extension.Name()
		if name == "" {
			return &Error{Op: "extension.install", Kind: ErrInvalidArgument}
		}
		if _, exists := installed[name]; exists {
			return &Error{Op: "extension.install", Kind: ErrConflict, Field: name}
		}
		if err := extension.Install(db); err != nil {
			return &Error{Op: "extension.install", Kind: ErrHook, Field: name, Cause: err}
		}
		if eventExtension, ok := extension.(EventExtension); ok {
			for eventName, handler := range eventExtension.Events() {
				db.On(eventName, handler)
			}
		}
		if statefulExtension, ok := extension.(StatefulExtension); ok {
			db.session.extensions = cloneExtensionState(db.session.extensions)
			db.session.extensions[name] = statefulExtension.State()
		}
		installed[name] = struct{}{}
	}
	return nil
}

func cloneExtensionState(values map[string]any) map[string]any {
	cloned := make(map[string]any, len(values)+1)
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}

func applyConnectionExtensions(ctx context.Context, db *DB, spec *QuerySpec) error {
	if db == nil || db.runtime == nil {
		return nil
	}
	for _, extension := range db.runtime.Config.Extensions {
		hook, ok := extension.(ConnectionExtension)
		if !ok {
			continue
		}
		if err := hook.ApplyConnection(ctx, db, spec); err != nil {
			return err
		}
	}
	return nil
}

func applyQueryExtensions(ctx context.Context, db *DB, spec *QuerySpec) error {
	if db == nil || db.runtime == nil {
		return nil
	}
	for _, extension := range db.runtime.Config.Extensions {
		hook, ok := extension.(QueryExtension)
		if !ok {
			continue
		}
		if err := hook.ApplyQuery(ctx, db, spec); err != nil {
			return err
		}
	}
	return nil
}

func applyWriteExtensions(ctx context.Context, db *DB, spec *WriteSpec) error {
	if db == nil || db.runtime == nil {
		return nil
	}
	for _, extension := range db.runtime.Config.Extensions {
		hook, ok := extension.(WriteExtension)
		if !ok {
			continue
		}
		if err := hook.ApplyWrite(ctx, db, spec); err != nil {
			return err
		}
	}
	return nil
}

func hasWriteExtensions(db *DB) bool {
	if db == nil || db.runtime == nil {
		return false
	}
	for _, extension := range db.runtime.Config.Extensions {
		if _, ok := extension.(WriteExtension); ok {
			return true
		}
	}
	return false
}

type perRowWriteExtension interface {
	TransformsWriteValues() bool
}

func hasPerRowWriteExtensions(db *DB, schema *ModelSchema) bool {
	if db == nil || db.runtime == nil {
		return false
	}
	for _, extension := range db.runtime.Config.Extensions {
		if hook, ok := extension.(perRowWriteExtension); ok && hook.TransformsWriteValues() {
			if mte, ok := extension.(ModelTransformExtension); ok && schema != nil {
				if !mte.HandlesModel(schema) {
					continue
				}
			}
			return true
		}
	}
	return false
}

func hasModelTransformExtensions(db *DB, schema *ModelSchema) bool {
	if db == nil || db.runtime == nil || schema == nil {
		return false
	}
	for _, extension := range db.runtime.Config.Extensions {
		if hook, ok := extension.(ModelTransformExtension); ok && hook.HandlesModel(schema) {
			return true
		}
	}
	return false
}

func applyModelTransformExtensions(ctx context.Context, db *DB, schema *ModelSchema, model any) error {
	if db == nil || db.runtime == nil || schema == nil || model == nil {
		return nil
	}
	for _, extension := range db.runtime.Config.Extensions {
		hook, ok := extension.(ModelTransformExtension)
		if !ok || !hook.HandlesModel(schema) {
			continue
		}
		if err := hook.AfterModelLoad(ctx, db, schema, model); err != nil {
			return err
		}
	}
	return nil
}

func extensionShardValues(ctx context.Context, db *DB) (Map, error) {
	if db == nil || db.runtime == nil {
		return nil, nil
	}
	values := Map{}
	for _, extension := range db.runtime.Config.Extensions {
		hook, ok := extension.(ShardValueExtension)
		if !ok {
			continue
		}
		next, ok, err := hook.ShardValues(ctx, db)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		for key, value := range next {
			values[key] = value
		}
	}
	if len(values) == 0 {
		return nil, nil
	}
	return values, nil
}

func extensionCacheKeyValues(ctx context.Context, db *DB) (Map, error) {
	if db == nil || db.runtime == nil {
		return nil, nil
	}
	values := Map{}
	for _, extension := range db.runtime.Config.Extensions {
		hook, ok := extension.(CacheKeyExtension)
		if !ok {
			continue
		}
		next, ok, err := hook.CacheKeyValues(ctx, db)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		values[extension.Name()] = next
	}
	if len(values) == 0 {
		return nil, nil
	}
	return values, nil
}
