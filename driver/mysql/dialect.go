package mysql

import (
	"fmt"
	"sort"
	"strings"

	"github.com/duxweb/oro"
	"github.com/duxweb/oro/internal/queryutil"
	"github.com/duxweb/oro/internal/sqldialect"
)

type dialect struct{}

var mysqlCompiler = sqldialect.New(sqldialect.Profile{
	Name:                 "mysql",
	QuoteChar:            "`",
	OffsetWithoutLimit:   " limit 18446744073709551615",
	AutoIncrementPK:      "primary key auto_increment",
	InlineColumnComment:  true,
	DropIndexOnTable:     true,
	DataType:             mysqlDataType,
	CompileLock:          func(lock oro.LockSpec) (string, error) { return sqldialect.CompileStandardLock("mysql.lock", lock) },
	CompileUpsert:        compileMySQLUpsert,
	CompileJSON:          compileMySQLJSON,
	CompileFullText:      compileMySQLFullText,
	CompileFullTextScore: compileMySQLFullTextScore,
	CompileCreateIndex:   compileMySQLCreateIndex,
})

func (dialect) Name() string {
	return "mysql"
}

func (dialect) Capabilities() oro.Capabilities {
	return oro.Capabilities{
		Upsert:         true,
		Savepoint:      true,
		LockForUpdate:  true,
		LockForShare:   true,
		LockNoWait:     true,
		LockSkipLocked: true,
		JSON:           true,
		FullText:       true,
	}
}

func (dialect) QuoteIdent(name string) string {
	return mysqlCompiler.QuoteIdent(name)
}

func (dialect) Placeholder(index int) string {
	return "?"
}

func (dialect) DataType(column oro.ColumnSpec) (string, error) {
	return mysqlDataType(column)
}

func (dialect) NormalizeType(dbType string) (oro.ColumnType, error) {
	return oro.ColumnType{Logical: strings.ToLower(dbType), DBType: dbType}, nil
}

func (dialect) Compile(stmt oro.Statement) (oro.CompiledSQL, error) {
	return mysqlCompiler.Compile(stmt)
}

func (dialect) CompileSchema(change oro.SchemaChange) ([]oro.CompiledSQL, error) {
	return mysqlCompiler.CompileSchema(change)
}

func mysqlDataType(column oro.ColumnSpec) (string, error) {
	switch column.Type {
	case "string":
		if column.Size > 0 {
			return fmt.Sprintf("varchar(%d)", column.Size), nil
		}
		return "varchar(255)", nil
	case "text":
		return "longtext", nil
	case "bool":
		return "boolean", nil
	case "int", "int32":
		return "int", nil
	case "uint", "uint32":
		return "int unsigned", nil
	case "uint64":
		return "bigint unsigned", nil
	case "int64":
		return "bigint", nil
	case "decimal":
		if column.Precision <= 0 {
			return "decimal", nil
		}
		return fmt.Sprintf("decimal(%d,%d)", column.Precision, column.Scale), nil
	case "float":
		return "float", nil
	case "double":
		return "double", nil
	case "binary":
		return "longblob", nil
	case "json", "string_array", "int_array":
		return "json", nil
	case "uuid":
		return "char(36)", nil
	case "time.Time":
		return "datetime", nil
	case "date":
		return "date", nil
	case "time":
		return "time", nil
	case "enum", "email", "url", "ip", "mac", "phone", "slug", "color":
		if column.Size > 0 {
			return fmt.Sprintf("varchar(%d)", column.Size), nil
		}
		return "varchar(255)", nil
	case "point":
		return "point", nil
	default:
		if strings.Contains(column.Type, "time.Time") {
			return "datetime", nil
		}
		if strings.Contains(column.Type, "Decimal") {
			if column.Precision > 0 {
				return fmt.Sprintf("decimal(%d,%d)", column.Precision, column.Scale), nil
			}
			return "decimal", nil
		}
		if strings.Contains(column.Type, "JSON") {
			return "json", nil
		}
		return "longtext", nil
	}
}

func compileMySQLUpsert(c *sqldialect.Compiler, stmt oro.InsertAST) (oro.CompiledSQL, error) {
	compiled, err := c.CompileInsert(oro.InsertAST{
		Table:  stmt.Table,
		Values: stmt.Values,
	})
	if err != nil {
		return oro.CompiledSQL{}, err
	}
	updateSQL, updateArgs, err := compileMySQLConflictUpdate(c, stmt.Conflict, stmt.Values[0])
	if err != nil {
		return oro.CompiledSQL{}, err
	}
	return oro.CompiledSQL{
		SQL:  compiled.SQL + updateSQL,
		Args: append(compiled.Args, updateArgs...),
	}, nil
}

func compileMySQLConflictUpdate(c *sqldialect.Compiler, conflict oro.ConflictSpec, row oro.Map) (string, []any, error) {
	if conflict.DoNothing {
		if len(conflict.Columns) == 0 {
			return "", nil, &oro.Error{Op: "mysql.upsert", Kind: oro.ErrInvalidArgument}
		}
		column := conflict.Columns[0]
		return " on duplicate key update " + c.QuoteIdent(column) + " = " + c.QuoteIdent(column), nil, nil
	}
	if len(conflict.UpdateMap) > 0 {
		columnNames := sqldialect.SortedKeys(conflict.UpdateMap)
		sets := make([]string, 0, len(columnNames))
		args := make([]any, 0, len(columnNames))
		for _, column := range columnNames {
			setSQL, setArgs, _ := c.CompileSet(column, conflict.UpdateMap[column], 1)
			sets = append(sets, setSQL)
			args = append(args, setArgs...)
		}
		return " on duplicate key update " + strings.Join(sets, ", "), args, nil
	}
	fields := sqldialect.ConflictUpdateColumns(conflict.Update, row)
	if conflict.UpdateAll {
		fields = sqldialect.ConflictUpdateAllColumns(row, conflict.Columns, conflict.UpdateExcept)
	}
	if len(fields) == 0 {
		if len(conflict.Columns) == 0 {
			return "", nil, &oro.Error{Op: "mysql.upsert", Kind: oro.ErrInvalidArgument}
		}
		column := conflict.Columns[0]
		return " on duplicate key update " + c.QuoteIdent(column) + " = " + c.QuoteIdent(column), nil, nil
	}
	columnNames := append([]string(nil), fields...)
	sort.Strings(columnNames)
	sets := make([]string, 0, len(columnNames))
	for _, column := range columnNames {
		quoted := c.QuoteIdent(column)
		sets = append(sets, quoted+" = VALUES("+quoted+")")
	}
	return " on duplicate key update " + strings.Join(sets, ", "), nil, nil
}

func compileMySQLFullText(c *sqldialect.Compiler, condition oro.Condition, start int) (string, []any, int, error) {
	expr, ok := condition.Value.(oro.FullTextExpr)
	if !ok || len(expr.Fields) == 0 {
		return "", nil, start, &oro.Error{Op: "mysql.fulltext", Kind: oro.ErrInvalidArgument}
	}
	fields := make([]string, 0, len(expr.Fields))
	for _, field := range expr.Fields {
		fields = append(fields, c.QuoteIdent(field))
	}
	return "match(" + strings.Join(fields, ", ") + ") against (?)", []any{expr.Query}, start + 1, nil
}

func compileMySQLFullTextScore(c *sqldialect.Compiler, item oro.SelectExpr, start int) (string, []any, int, error) {
	expr, ok := item.Args[0].(oro.FullTextExpr)
	if !ok || len(expr.Fields) == 0 {
		return "", nil, start, &oro.Error{Op: "mysql.fulltext", Kind: oro.ErrInvalidArgument}
	}
	fields := make([]string, 0, len(expr.Fields))
	for _, field := range expr.Fields {
		fields = append(fields, c.QuoteIdent(field))
	}
	return "match(" + strings.Join(fields, ", ") + ") against (?)", []any{expr.Query}, start + 1, nil
}

func compileMySQLJSON(c *sqldialect.Compiler, condition oro.Condition, start int) (string, []any, int, error) {
	jsonCondition, ok := condition.Value.(oro.JSONCondition)
	if !ok {
		return "", nil, start, &oro.Error{Op: "mysql.json", Kind: oro.ErrInvalidArgument}
	}
	expr := "json_extract(" + c.QuoteIdent(jsonCondition.Field) + ", ?)"
	path := queryutil.JSONPath(jsonCondition.Parts)
	switch strings.ToLower(jsonCondition.Op) {
	case "=":
		value, err := sqldialect.JSONConditionArgument("mysql.json", jsonCondition.Value)
		if err != nil {
			return "", nil, start, err
		}
		return expr + " = cast(? as json)", []any{path, value}, start + 2, nil
	case "!=":
		value, err := sqldialect.JSONConditionArgument("mysql.json", jsonCondition.Value)
		if err != nil {
			return "", nil, start, err
		}
		return expr + " != cast(? as json)", []any{path, value}, start + 2, nil
	case "is null":
		return expr + " is null", []any{path}, start + 1, nil
	case "is not null":
		return expr + " is not null", []any{path}, start + 1, nil
	case "exists":
		return "json_contains_path(" + c.QuoteIdent(jsonCondition.Field) + ", 'one', ?) = 1", []any{path}, start + 1, nil
	case "contains":
		value, err := sqldialect.JSONConditionArgument("mysql.json", jsonCondition.Value)
		if err != nil {
			return "", nil, start, err
		}
		return "json_contains(" + expr + ", cast(? as json)) = 1", []any{path, value}, start + 2, nil
	case "like":
		return "json_unquote(" + expr + ") like ?", []any{path, jsonCondition.Value}, start + 2, nil
	default:
		return "", nil, start, &oro.Error{Op: "mysql.json", Kind: oro.ErrInvalidArgument}
	}
}

func compileMySQLCreateIndex(c *sqldialect.Compiler, table string, index oro.IndexSpec) ([]oro.CompiledSQL, error) {
	columns := make([]string, 0, len(index.Fields))
	for _, field := range index.Fields {
		columns = append(columns, c.QuoteIdent(field))
	}
	if index.FullText {
		return []oro.CompiledSQL{{SQL: "create fulltext index " + c.QuoteIdent(index.Name) + " on " + c.QuoteIdent(table) + " (" + strings.Join(columns, ", ") + ")"}}, nil
	}
	unique := ""
	if index.Unique {
		unique = "unique "
	}
	return []oro.CompiledSQL{{SQL: "create " + unique + "index " + c.QuoteIdent(index.Name) + " on " + c.QuoteIdent(table) + " (" + strings.Join(columns, ", ") + ")"}}, nil
}
