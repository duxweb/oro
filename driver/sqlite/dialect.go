package sqlite

import (
	"strings"

	"github.com/duxweb/oro"
	"github.com/duxweb/oro/internal/queryutil"
	"github.com/duxweb/oro/internal/sqldialect"
)

type dialect struct {
	disableReturning bool
	unicodeFold      bool
}

var sqliteCompiler = sqldialect.New(sqldialect.Profile{
	Name:               "sqlite",
	QuoteChar:          `"`,
	OffsetWithoutLimit: " limit -1",
	AutoIncrementPK:    "primary key autoincrement",
	ValidateColumnName: true,
	DataType:           sqliteDataType,
	CompileLock:        compileSQLiteLock,
	CompileUpsert:      sqldialect.CompileOnConflictUpsert,
	CompileJSON:        compileSQLiteJSON,
	CompileCreateIndex: compileSQLiteCreateIndex,
})

func (dialect) Name() string {
	return "sqlite"
}

func (d dialect) Capabilities() oro.Capabilities {
	capabilities := oro.Capabilities{
		Returning:       true,
		Upsert:          true,
		Savepoint:       true,
		JSON:            true,
		CheckConstraint: true,
	}
	if d.disableReturning {
		capabilities.Returning = false
	}
	return capabilities
}

func (dialect) QuoteIdent(name string) string {
	return sqliteCompiler.QuoteIdent(name)
}

func (dialect) Placeholder(index int) string {
	return "?"
}

func (dialect) DataType(column oro.ColumnSpec) (string, error) {
	return sqliteDataType(column)
}

func (dialect) NormalizeType(dbType string) (oro.ColumnType, error) {
	return oro.ColumnType{Logical: strings.ToLower(dbType), DBType: dbType}, nil
}

func (d dialect) Compile(stmt oro.Statement) (oro.CompiledSQL, error) {
	if d.unicodeFold {
		compiler := *sqliteCompiler
		compiler.Profile.FoldLikeFunction = "oro_unicode_fold"
		return compiler.Compile(stmt)
	}
	return sqliteCompiler.Compile(stmt)
}

func (dialect) CompileSchema(change oro.SchemaChange) ([]oro.CompiledSQL, error) {
	return sqliteCompiler.CompileSchema(change)
}

var sqliteTypeMap = sqldialect.TypeMap{
	StringDefault: "text",
	Text:          "text",
	Bool:          "integer",
	Int:           "integer",
	Uint:          "integer",
	Int64:         "integer",
	Uint64:        "integer",
	Decimal:       "numeric",
	Float:         "real",
	Double:        "real",
	Binary:        "blob",
	JSON:          "text",
	UUID:          "text",
	DateTime:      "datetime",
}

func sqliteDataType(column oro.ColumnSpec) (string, error) {
	return sqldialect.StandardDataType(column, sqliteTypeMap)
}

func compileSQLiteLock(lock oro.LockSpec) (string, error) {
	if lock.Mode != oro.LockNone && (lock.NoWait || lock.SkipLocked) {
		return "", &oro.Error{Op: "sqlite.lock", Kind: oro.ErrUnsupported}
	}
	return "", nil
}

func compileSQLiteJSON(c *sqldialect.Compiler, condition oro.Condition, start int) (string, []any, int, error) {
	jsonCondition, ok := condition.Value.(oro.JSONCondition)
	if !ok {
		return "", nil, start, &oro.Error{Op: "sqlite.json", Kind: oro.ErrInvalidArgument}
	}
	expr := "json_extract(" + c.QuoteIdent(jsonCondition.Field) + ", ?)"
	path := queryutil.JSONPath(jsonCondition.Parts)
	switch strings.ToLower(jsonCondition.Op) {
	case "=":
		return expr + " = ?", []any{path, jsonCondition.Value}, start + 2, nil
	case "!=":
		return expr + " != ?", []any{path, jsonCondition.Value}, start + 2, nil
	case "is null":
		return expr + " is null", []any{path}, start + 1, nil
	case "is not null":
		return expr + " is not null", []any{path}, start + 1, nil
	case "exists":
		return "json_type(" + c.QuoteIdent(jsonCondition.Field) + ", ?) is not null", []any{path}, start + 1, nil
	case "contains":
		return "", nil, start, &oro.Error{Op: "sqlite.json", Kind: oro.ErrUnsupported}
	case "like":
		return expr + " like ?", []any{path, jsonCondition.Value}, start + 2, nil
	default:
		return "", nil, start, &oro.Error{Op: "sqlite.json", Kind: oro.ErrInvalidArgument}
	}
}

func compileSQLiteCreateIndex(c *sqldialect.Compiler, table string, index oro.IndexSpec) ([]oro.CompiledSQL, error) {
	if table == "" || index.Name == "" || len(index.Fields) == 0 {
		return nil, &oro.Error{Op: "sqlite.schema", Kind: oro.ErrInvalidArgument}
	}
	if index.FullText {
		return nil, &oro.Error{Op: "sqlite.schema", Kind: oro.ErrUnsupported}
	}
	return c.CompileStandardCreateIndex(table, index, true), nil
}
