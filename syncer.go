package oro

import (
	"context"
	"database/sql"
	"sort"
	"time"

	"github.com/duxweb/oro/internal/schemameta"
	"github.com/duxweb/oro/internal/schemasnapshot"
	"github.com/duxweb/oro/internal/syncdiff"
)

type schemaSyncer struct {
	rt *Runtime
}

const schemaSnapshotTable = schemasnapshot.Table

type schemaSnapshot = schemasnapshot.Snapshot

func (syncer schemaSyncer) Sync(ctx context.Context, db *DB) error {
	if db == nil || db.runtime == nil || db.runtime.Registry == nil {
		return &Error{Op: "sync", Kind: ErrInvalidArgument}
	}

	schemas := db.runtime.Registry.Schemas()
	schemas = uniqueSyncSchemas(db, schemas)
	for _, schema := range schemas {
		if err := syncer.syncSchema(ctx, db, schema); err != nil {
			return err
		}
	}
	return nil
}

func (syncer schemaSyncer) Plan(ctx context.Context, db *DB) ([]SchemaChange, error) {
	if db == nil || db.runtime == nil || db.runtime.Registry == nil {
		return nil, &Error{Op: "sync.plan", Kind: ErrInvalidArgument}
	}

	schemas := uniqueSyncSchemas(db, db.runtime.Registry.Schemas())
	changes := make([]SchemaChange, 0)
	for _, schema := range schemas {
		planned, err := syncer.planSchema(ctx, db, schema)
		if err != nil {
			return nil, err
		}
		changes = append(changes, planned...)
	}
	return changes, nil
}

func (syncer schemaSyncer) planSchema(ctx context.Context, db *DB, schema *ModelSchema) ([]SchemaChange, error) {
	if schema.ShardGroup != "" {
		connections, err := shardConnections(db, schema)
		if err != nil {
			return nil, err
		}
		changes := make([]SchemaChange, 0)
		for _, connection := range connections {
			planned, err := syncer.planSchemaOnConnection(ctx, db.Connection(connection), schema)
			if err != nil {
				return nil, err
			}
			changes = append(changes, planned...)
		}
		return changes, nil
	}
	return syncer.planSchemaOnConnection(ctx, syncDBForSchema(db, schema), schema)
}

func (syncer schemaSyncer) planSchemaOnConnection(ctx context.Context, db *DB, schema *ModelSchema) ([]SchemaChange, error) {
	conn, err := connectionForQuery(db, db.session.connection)
	if err != nil {
		return nil, err
	}
	inspector := conn.Driver.Inspector(conn.Primary)
	if inspector == nil {
		return nil, &Error{Op: "sync.plan", Kind: ErrInvalidArgument, Table: schema.Table}
	}

	target := tableSpecFromSchema(schema)
	tableNames(db).ApplyTableSpec(&target)
	snapshotTable := tableNames(db).Snapshot()
	var snapshot *TableSpec
	if existing, err := inspector.Table(ctx, snapshotTable); err != nil {
		return nil, conn.Driver.TranslateError(err)
	} else if existing != nil {
		stored, err := loadSchemaSnapshot(ctx, conn.Primary, db.runtime.Executor, conn.Dialect, snapshotTable, schema.Name)
		if err != nil {
			return nil, conn.Driver.TranslateError(err)
		}
		snapshot = snapshotTableSpec(stored)
	}
	current, err := inspector.Table(ctx, target.Name)
	if err != nil {
		return nil, conn.Driver.TranslateError(err)
	}
	return diffTableSpecWithSnapshot(current, target, snapshot), nil
}

func uniqueSyncSchemas(db *DB, schemas []*ModelSchema) []*ModelSchema {
	if len(schemas) < 2 {
		return schemas
	}
	sorted := make([]*ModelSchema, 0, len(schemas))
	for _, schema := range schemas {
		if schema != nil {
			sorted = append(sorted, schema)
		}
	}
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Connection != sorted[j].Connection {
			return sorted[i].Connection < sorted[j].Connection
		}
		if sorted[i].ShardGroup != sorted[j].ShardGroup {
			return sorted[i].ShardGroup < sorted[j].ShardGroup
		}
		if sorted[i].Table != sorted[j].Table {
			return sorted[i].Table < sorted[j].Table
		}
		return sorted[i].Name < sorted[j].Name
	})
	merged := make(map[string]*ModelSchema, len(sorted))
	order := make([]string, 0, len(sorted))
	for _, schema := range sorted {
		key := schema.Connection + "|" + schema.ShardGroup + "|" + tableNames(db).Physical(schema.Table)
		if existing := merged[key]; existing != nil {
			mergeSyncSchema(existing, schema)
			continue
		}
		copied := copySyncSchema(schema)
		merged[key] = copied
		order = append(order, key)
	}
	sort.Strings(order)
	out := make([]*ModelSchema, 0, len(order))
	for _, key := range order {
		out = append(out, merged[key])
	}
	return out
}

func copySyncSchema(schema *ModelSchema) *ModelSchema {
	copied := *schema
	copied.Fields = append([]FieldSchema(nil), schema.Fields...)
	copied.Primary = append([]string(nil), schema.Primary...)
	copied.Indexes = append([]IndexSpec(nil), schema.Indexes...)
	return &copied
}

func mergeSyncSchema(target *ModelSchema, source *ModelSchema) {
	fields := map[string]bool{}
	for _, field := range target.Fields {
		fields[field.Column] = true
	}
	for _, field := range source.Fields {
		if fields[field.Column] {
			continue
		}
		target.Fields = append(target.Fields, field)
		fields[field.Column] = true
	}
	primary := map[string]bool{}
	for _, field := range target.Primary {
		primary[field] = true
	}
	for _, field := range source.Primary {
		if !primary[field] {
			target.Primary = append(target.Primary, field)
			primary[field] = true
		}
	}
	indexes := map[string]bool{}
	for _, index := range target.Indexes {
		indexes[index.Name] = true
	}
	for _, index := range source.Indexes {
		if !indexes[index.Name] {
			target.Indexes = append(target.Indexes, index)
			indexes[index.Name] = true
		}
	}
}

func (syncer schemaSyncer) syncSchema(ctx context.Context, db *DB, schema *ModelSchema) error {
	if schema.ShardGroup != "" {
		connections, err := shardConnections(db, schema)
		if err != nil {
			return err
		}
		for _, connection := range connections {
			if err := syncer.syncSchemaOnConnection(ctx, db.Connection(connection), schema); err != nil {
				return err
			}
		}
		return nil
	}
	return syncer.syncSchemaOnConnection(ctx, syncDBForSchema(db, schema), schema)
}

func syncDBForSchema(db *DB, schema *ModelSchema) *DB {
	if db == nil || schema == nil || db.session.manualConnection || schema.Connection == "" {
		return db
	}
	return db.Connection(schema.Connection)
}

func (syncer schemaSyncer) syncSchemaOnConnection(ctx context.Context, db *DB, schema *ModelSchema) error {
	conn, err := connectionForQuery(db, db.session.connection)
	if err != nil {
		return err
	}
	inspector := conn.Driver.Inspector(conn.Primary)
	if inspector == nil {
		return &Error{Op: "sync", Kind: ErrInvalidArgument, Table: schema.Table}
	}

	target := tableSpecFromSchema(schema)
	tableNames(db).ApplyTableSpec(&target)
	snapshotTable := tableNames(db).Snapshot()
	if err := ensureSchemaSnapshotTable(ctx, conn.Primary, db.runtime.Executor, conn.Dialect, snapshotTable); err != nil {
		return conn.Driver.TranslateError(err)
	}
	snapshot, err := loadSchemaSnapshot(ctx, conn.Primary, db.runtime.Executor, conn.Dialect, snapshotTable, schema.Name)
	if err != nil {
		return conn.Driver.TranslateError(err)
	}
	current, err := inspector.Table(ctx, target.Name)
	if err != nil {
		return conn.Driver.TranslateError(err)
	}

	changes := diffTableSpecWithSnapshot(current, target, snapshotTableSpec(snapshot))
	if len(changes) == 0 && snapshot != nil {
		return nil
	}
	for _, change := range changes {
		sqlStatements, err := conn.Dialect.CompileSchema(change)
		if err != nil {
			return err
		}
		for _, compiled := range sqlStatements {
			if _, err := db.runtime.Executor.Exec(ctx, conn.Primary, compiled); err != nil {
				return conn.Driver.TranslateError(err)
			}
		}
	}
	if err := saveSchemaSnapshot(ctx, conn.Primary, db.runtime.Executor, conn.Dialect, snapshotTable, schema.Name, target); err != nil {
		return conn.Driver.TranslateError(err)
	}
	return nil
}

func tableSpecFromSchema(schema *ModelSchema) TableSpec {
	return schemameta.TableSpecFromSchema(schema)
}

func diffTableSpec(current *TableSpec, target TableSpec) []SchemaChange {
	return syncdiff.Diff(current, target)
}

func diffTableSpecWithSnapshot(current *TableSpec, target TableSpec, snapshot *TableSpec) []SchemaChange {
	return syncdiff.DiffWithSnapshot(current, target, snapshot)
}

func ensureSchemaSnapshotTable(ctx context.Context, exec ExecContext, executor Executor, dialect Dialect, table string) error {
	compiled, err := schemasnapshot.CreateTableSQL(dialect, table)
	if err != nil {
		return err
	}
	_, err = executor.Exec(ctx, exec, compiled)
	return err
}

func loadSchemaSnapshot(ctx context.Context, exec ExecContext, executor Executor, dialect Dialect, table string, model string) (*schemaSnapshot, error) {
	result, err := executor.Query(ctx, exec, schemasnapshot.SelectSQL(dialect, table, model))
	if err != nil {
		return nil, err
	}
	if result == nil || len(result.Rows) == 0 {
		return nil, nil
	}
	return schemasnapshot.FromRows(model, result.Rows), nil
}

func saveSchemaSnapshot(ctx context.Context, exec ExecContext, executor Executor, dialect Dialect, snapshotTable string, model string, table TableSpec) error {
	if sqlDB, ok := exec.(*sql.DB); ok {
		tx, err := sqlDB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := writeSchemaSnapshot(ctx, tx, executor, dialect, snapshotTable, model, table); err != nil {
			_ = tx.Rollback()
			return err
		}
		return tx.Commit()
	}
	return writeSchemaSnapshot(ctx, exec, executor, dialect, snapshotTable, model, table)
}

func writeSchemaSnapshot(ctx context.Context, exec ExecContext, executor Executor, dialect Dialect, snapshotTable string, model string, table TableSpec) error {
	if _, err := executor.Exec(ctx, exec, schemasnapshot.DeleteSQL(dialect, snapshotTable, model)); err != nil {
		return err
	}

	now := time.Now().UTC()
	const snapshotBatchColumns = 100
	for start := 0; start < len(table.Columns); start += snapshotBatchColumns {
		end := min(start+snapshotBatchColumns, len(table.Columns))
		compiled := schemasnapshot.BatchInsertSQL(dialect, snapshotTable, model, table, table.Columns[start:end], now)
		if _, err := executor.Exec(ctx, exec, compiled); err != nil {
			return err
		}
	}
	return nil
}

func snapshotTableSpec(snapshot *schemaSnapshot) *TableSpec {
	return schemasnapshot.TableSpec(snapshot)
}

func boolInt(value bool) int {
	return schemasnapshot.BoolInt(value)
}

func truthy(value any) bool {
	return schemasnapshot.Truthy(value)
}
