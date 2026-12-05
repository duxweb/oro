package sqlite

import (
	"fmt"
	"strings"

	"github.com/duxweb/oro"
	"github.com/duxweb/oro/internal/queryutil"
	"github.com/duxweb/oro/internal/sqldialect"
)

type dialect struct {
	disableReturning bool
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

func (dialect) Compile(stmt oro.Statement) (oro.CompiledSQL, error) {
	return sqliteCompiler.Compile(stmt)
}

func (dialect) CompileSchema(change oro.SchemaChange) ([]oro.CompiledSQL, error) {
	return sqliteCompiler.CompileSchema(change)
}

func sqliteDataType(column oro.ColumnSpec) (string, error) {
	switch column.Type {
	case "string":
		if column.Size > 0 {
			return fmt.Sprintf("varchar(%d)", column.Size), nil
		}
		return "text", nil
	case "text":
		return "text", nil
	case "bool", "uint", "uint64", "uint32", "int", "int64", "int32":
		return "integer", nil
	case "decimal":
		if column.Precision <= 0 {
			return "numeric", nil
		}
		return fmt.Sprintf("numeric(%d,%d)", column.Precision, column.Scale), nil
	case "float", "double":
		return "real", nil
	case "binary":
		return "blob", nil
	case "json", "string_array", "int_array", "uuid":
		return "text", nil
	case "time.Time":
		return "datetime", nil
	case "date":
		return "date", nil
	case "time":
		return "time", nil
	case "enum", "email", "url", "ip", "mac", "phone", "slug", "color", "point":
		if column.Size > 0 {
			return fmt.Sprintf("varchar(%d)", column.Size), nil
		}
		return "text", nil
	default:
		if strings.Contains(column.Type, "time.Time") {
			return "datetime", nil
		}
		if strings.Contains(column.Type, "Decimal") {
			if column.Precision > 0 {
				return fmt.Sprintf("numeric(%d,%d)", column.Precision, column.Scale), nil
			}
			return "numeric", nil
		}
		if strings.Contains(column.Type, "JSON") {
			return "text", nil
		}
		return "text", nil
	}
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
	columns := make([]string, 0, len(index.Fields))
	for _, field := range index.Fields {
		columns = append(columns, c.QuoteIdent(field))
	}
	unique := ""
	if index.Unique {
		unique = "unique "
	}
	return []oro.CompiledSQL{{
		SQL: "create " + unique + "index if not exists " + c.QuoteIdent(index.Name) + " on " + c.QuoteIdent(table) + " (" + strings.Join(columns, ", ") + ")",
	}}, nil
}
