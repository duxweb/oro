package sqldialect

import (
	"fmt"
	"strings"

	"github.com/duxweb/oro"
)

// TypeMap defines the dialect-specific SQL type names used by StandardDataType.
type TypeMap struct {
	StringDefault string // default for unsized string/enum/etc., e.g. "varchar(255)" or "text"
	Text          string // e.g. "longtext" or "text"
	Bool          string // e.g. "boolean" or "integer"
	Int           string // e.g. "int" or "integer"
	Uint          string // e.g. "int unsigned" or "integer"
	Int64         string // e.g. "bigint" or "integer"
	Uint64        string // e.g. "bigint unsigned" or "integer"
	Decimal       string // e.g. "decimal" or "numeric"
	Float         string // e.g. "float" or "real"
	Double        string // e.g. "double", "double precision", or "real"
	Binary        string // e.g. "longblob", "bytea", or "blob"
	JSON          string // e.g. "json", "jsonb", or "text"
	UUID          string // e.g. "char(36)", "uuid", or "text"
	DateTime      string // e.g. "datetime" or "timestamp"
	Point         string // e.g. "point"; if empty, treated as a sized string
}

// StandardDataType maps an oro.ColumnSpec to a SQL type string using m.
func StandardDataType(column oro.ColumnSpec, m TypeMap) (string, error) {
	varcharOrDefault := func() string {
		if column.Size > 0 {
			return fmt.Sprintf("varchar(%d)", column.Size)
		}
		return m.StringDefault
	}
	decimalType := func() string {
		if column.Precision <= 0 {
			return m.Decimal
		}
		return fmt.Sprintf("%s(%d,%d)", m.Decimal, column.Precision, column.Scale)
	}

	switch column.Type {
	case "string", "enum", "email", "url", "ip", "mac", "phone", "slug", "color":
		return varcharOrDefault(), nil
	case "text":
		return m.Text, nil
	case "bool":
		return m.Bool, nil
	case "int", "int32":
		return m.Int, nil
	case "uint", "uint32":
		return m.Uint, nil
	case "int64":
		return m.Int64, nil
	case "uint64":
		return m.Uint64, nil
	case "decimal":
		return decimalType(), nil
	case "float":
		return m.Float, nil
	case "double":
		return m.Double, nil
	case "binary":
		return m.Binary, nil
	case "json", "string_array", "int_array":
		return m.JSON, nil
	case "uuid":
		return m.UUID, nil
	case "time.Time":
		return m.DateTime, nil
	case "date":
		return "date", nil
	case "time":
		return "time", nil
	case "point":
		if m.Point != "" {
			return m.Point, nil
		}
		return varcharOrDefault(), nil
	default:
		if strings.Contains(column.Type, "time.Time") {
			return m.DateTime, nil
		}
		if strings.Contains(column.Type, "Decimal") {
			return decimalType(), nil
		}
		if strings.Contains(column.Type, "JSON") {
			return m.JSON, nil
		}
		return m.Text, nil
	}
}

// QuoteIdents quotes each identifier using c.QuoteIdent and joins them with ", ".
func (c *Compiler) QuoteIdents(fields []string) string {
	columns := make([]string, 0, len(fields))
	for _, field := range fields {
		columns = append(columns, c.QuoteIdent(field))
	}
	return strings.Join(columns, ", ")
}

// CompileStandardCreateIndex compiles a standard (non-fulltext) CREATE [UNIQUE] INDEX statement.
func (c *Compiler) CompileStandardCreateIndex(table string, index oro.IndexSpec, ifNotExists bool) []oro.CompiledSQL {
	unique := ""
	if index.Unique {
		unique = "unique "
	}
	clause := "index "
	if ifNotExists {
		clause = "index if not exists "
	}
	return []oro.CompiledSQL{{
		SQL: "create " + unique + clause + c.QuoteIdent(index.Name) + " on " + c.QuoteIdent(table) + " (" + c.QuoteIdents(index.Fields) + ")",
	}}
}
