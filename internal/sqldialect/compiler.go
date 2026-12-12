package sqldialect

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/duxweb/oro"
	"github.com/duxweb/oro/internal/queryutil"
)

var sqlBuilderPool = sync.Pool{
	New: func() any {
		return &strings.Builder{}
	},
}

func acquireSQLBuilder(initialCap int) *strings.Builder {
	b := sqlBuilderPool.Get().(*strings.Builder)
	b.Reset()
	if initialCap > 0 && b.Cap() < initialCap {
		b.Grow(initialCap)
	}
	return b
}

func releaseSQLBuilder(b *strings.Builder) {
	if b == nil {
		return
	}
	if b.Cap() <= 16384 {
		b.Reset()
		sqlBuilderPool.Put(b)
	}
}

// Profile configures dialect-specific SQL syntax and hooks for Compiler.
type Profile struct {
	Name                 string
	QuoteChar            string
	NumberedPlaceholders bool
	SupportsILike        bool
	FoldLikeFunction     string
	EscapeLikeLiteral    string
	OffsetWithoutLimit   string
	AutoIncrementPK      string
	InlineColumnComment  bool
	PostColumnComments   bool
	DropIndexOnTable     bool
	ValidateColumnName   bool
	DataType             func(oro.ColumnSpec) (string, error)
	CompileLock          func(oro.LockSpec) (string, error)
	CompileUpsert        func(c *Compiler, stmt oro.InsertAST) (oro.CompiledSQL, error)
	CompileJSON          func(c *Compiler, condition oro.Condition, start int) (string, []any, int, error)
	CompileFullText      func(c *Compiler, condition oro.Condition, start int) (string, []any, int, error)
	CompileFullTextScore func(c *Compiler, item oro.SelectExpr, start int) (string, []any, int, error)
	CompileCreateIndex   func(c *Compiler, table string, index oro.IndexSpec) ([]oro.CompiledSQL, error)
}

// Compiler implements shared SQL AST and DDL compilation parameterized by Profile.
type Compiler struct {
	Profile Profile
}

func New(profile Profile) *Compiler {
	return &Compiler{Profile: profile}
}

func (c *Compiler) QuoteIdent(name string) string {
	q := c.Profile.QuoteChar
	if q == "" {
		q = `"`
	}
	if len(q) == 1 {
		qb := q[0]
		if strings.IndexByte(name, '.') < 0 && strings.IndexByte(name, qb) < 0 {
			return q + name + q
		}
	} else if !strings.Contains(name, ".") && !strings.Contains(name, q) {
		return q + name + q
	}
	qq := q + q
	parts := strings.Split(name, ".")
	for index, part := range parts {
		parts[index] = q + strings.ReplaceAll(part, q, qq) + q
	}
	return strings.Join(parts, ".")
}

func (c *Compiler) Placeholder(index int) string {
	if c.Profile.NumberedPlaceholders {
		return "$" + strconv.Itoa(index)
	}
	return "?"
}

func (c *Compiler) rebase(sql string, offset int, argCount int) string {
	if !c.Profile.NumberedPlaceholders {
		return sql
	}
	return RebasePlaceholders(sql, offset, argCount)
}

func (c *Compiler) op(suffix string) string {
	return c.Profile.Name + "." + suffix
}

func (c *Compiler) Compile(stmt oro.Statement) (oro.CompiledSQL, error) {
	switch statement := stmt.(type) {
	case oro.SelectAST:
		return c.CompileSelect(statement)
	case oro.InsertAST:
		return c.CompileInsert(statement)
	case oro.UpdateAST:
		return c.CompileUpdate(statement)
	case oro.DeleteAST:
		return c.CompileDelete(statement)
	default:
		return oro.CompiledSQL{}, &oro.Error{Op: c.op("compile"), Kind: oro.ErrUnsupported}
	}
}

func (c *Compiler) CompileSchema(change oro.SchemaChange) ([]oro.CompiledSQL, error) {
	switch change.Kind {
	case oro.SchemaCreateTable:
		return c.CompileCreateTable(change.Table)
	case oro.SchemaAddColumn:
		sql, err := c.CompileColumn(change.Column, false, false)
		if err != nil {
			return nil, err
		}
		statements := []oro.CompiledSQL{{SQL: "alter table " + c.QuoteIdent(change.Table.Name) + " add column " + sql}}
		if c.Profile.PostColumnComments {
			statements = append(statements, c.CompileColumnComment(change.Table.Name, change.Column)...)
		}
		return statements, nil
	case oro.SchemaCreateIndex:
		return c.Profile.CompileCreateIndex(c, change.Table.Name, change.Index)
	case oro.SchemaRenameColumn:
		if change.Current.ColumnName == "" || change.Column.ColumnName == "" {
			return nil, &oro.Error{Op: c.op("schema"), Kind: oro.ErrInvalidArgument}
		}
		return []oro.CompiledSQL{{
			SQL: "alter table " + c.QuoteIdent(change.Table.Name) + " rename column " + c.QuoteIdent(change.Current.ColumnName) + " to " + c.QuoteIdent(change.Column.ColumnName),
		}}, nil
	case oro.SchemaDropColumn:
		if change.Current.ColumnName == "" {
			return nil, &oro.Error{Op: c.op("schema"), Kind: oro.ErrInvalidArgument}
		}
		return []oro.CompiledSQL{{
			SQL: "alter table " + c.QuoteIdent(change.Table.Name) + " drop column " + c.QuoteIdent(change.Current.ColumnName),
		}}, nil
	case oro.SchemaDropIndex:
		if change.Index.Name == "" {
			return nil, &oro.Error{Op: c.op("schema"), Kind: oro.ErrInvalidArgument}
		}
		if c.Profile.DropIndexOnTable {
			return []oro.CompiledSQL{{SQL: "drop index " + c.QuoteIdent(change.Index.Name) + " on " + c.QuoteIdent(change.Table.Name)}}, nil
		}
		return []oro.CompiledSQL{{SQL: "drop index if exists " + c.QuoteIdent(change.Index.Name)}}, nil
	case oro.SchemaUnsafeChange:
		return nil, &oro.Error{Op: c.op("schema"), Kind: oro.ErrUnsafeSchemaChange}
	default:
		return nil, &oro.Error{Op: c.op("schema"), Kind: oro.ErrUnsupported}
	}
}

func (c *Compiler) CompileSelect(stmt oro.SelectAST) (oro.CompiledSQL, error) {
	b := acquireSQLBuilder(128)
	defer releaseSQLBuilder(b)

	args := []any{}
	placeholderIndex := 1

	b.WriteString("select ")
	if len(stmt.Select) == 0 {
		b.WriteByte('*')
	} else {
		for index, item := range stmt.Select {
			expr, itemArgs, nextIndex, err := c.compileSelectExpr(item, placeholderIndex)
			if err != nil {
				return oro.CompiledSQL{}, err
			}
			if index > 0 {
				b.WriteString(", ")
			}
			b.WriteString(expr)
			if len(itemArgs) > 0 {
				args = append(args, itemArgs...)
			}
			placeholderIndex = nextIndex
		}
	}

	sourceSQL, sourceArgs, placeholderIndex, err := c.compileSelectSource(stmt, placeholderIndex)
	if err != nil {
		return oro.CompiledSQL{}, err
	}
	b.WriteString(" from ")
	b.WriteString(sourceSQL)
	if len(sourceArgs) > 0 {
		args = append(args, sourceArgs...)
	}

	if len(stmt.Joins) > 0 {
		joins, joinArgs, nextIndex, err := c.compileJoins(stmt.Joins, placeholderIndex)
		if err != nil {
			return oro.CompiledSQL{}, err
		}
		b.WriteString(joins)
		if len(joinArgs) > 0 {
			args = append(args, joinArgs...)
		}
		placeholderIndex = nextIndex
	}

	if len(stmt.Where) > 0 || len(stmt.SystemWhere) > 0 {
		where, whereArgs, err := c.compileScopedWhere(stmt.Where, stmt.SystemWhere, placeholderIndex)
		if err != nil {
			return oro.CompiledSQL{}, err
		}
		if where != "" {
			b.WriteString(" where ")
			b.WriteString(where)
			if len(whereArgs) > 0 {
				args = append(args, whereArgs...)
			}
		}
	}
	if len(stmt.Group) > 0 {
		group := c.compileGroup(stmt.Group)
		if group != "" {
			b.WriteString(" group by ")
			b.WriteString(group)
		}
	}
	if len(stmt.Having) > 0 {
		having, havingArgs, err := c.compileWhere(stmt.Having, len(args)+1)
		if err != nil {
			return oro.CompiledSQL{}, err
		}
		if having != "" {
			b.WriteString(" having ")
			b.WriteString(having)
			if len(havingArgs) > 0 {
				args = append(args, havingArgs...)
			}
		}
	}
	if len(stmt.Order) > 0 {
		order, orderArgs := c.compileOrder(stmt.Order, len(args)+1)
		if order != "" {
			b.WriteString(" order by ")
			b.WriteString(order)
			if len(orderArgs) > 0 {
				args = append(args, orderArgs...)
			}
		}
	}
	var numBuf [24]byte
	if stmt.Limit != nil {
		if *stmt.Limit < 0 {
			return oro.CompiledSQL{}, &oro.Error{Op: c.op("select"), Kind: oro.ErrInvalidArgument, Field: "Limit"}
		}
		b.WriteString(" limit ")
		b.Write(strconv.AppendInt(numBuf[:0], int64(*stmt.Limit), 10))
	}
	if stmt.Offset != nil {
		if *stmt.Offset < 0 {
			return oro.CompiledSQL{}, &oro.Error{Op: c.op("select"), Kind: oro.ErrInvalidArgument, Field: "Offset"}
		}
		if stmt.Limit == nil && c.Profile.OffsetWithoutLimit != "" {
			b.WriteString(c.Profile.OffsetWithoutLimit)
		}
		b.WriteString(" offset ")
		b.Write(strconv.AppendInt(numBuf[:0], int64(*stmt.Offset), 10))
	}
	if c.Profile.CompileLock != nil {
		lockSQL, err := c.Profile.CompileLock(stmt.Lock)
		if err != nil {
			return oro.CompiledSQL{}, err
		}
		if lockSQL != "" {
			b.WriteString(lockSQL)
		}
	}
	return oro.CompiledSQL{SQL: b.String(), Args: args}, nil
}

func (c *Compiler) compileSelectExpr(item oro.SelectExpr, start int) (string, []any, int, error) {
	if item.Source != nil {
		expr, args, nextIndex, err := c.compileScalarSource(*item.Source, start, c.op("select"))
		if err != nil {
			return "", nil, start, err
		}
		if item.Alias == "" {
			return "", nil, start, &oro.Error{Op: c.op("select"), Kind: oro.ErrInvalidArgument}
		}
		return expr + " as " + c.QuoteIdent(item.Alias), args, nextIndex, nil
	}
	if item.Expr == "__oro_relation_exists__" {
		if len(item.Args) != 1 {
			return "", nil, start, &oro.Error{Op: c.op("select"), Kind: oro.ErrInvalidArgument}
		}
		source, ok := item.Args[0].(oro.SourceAST)
		if !ok {
			return "", nil, start, &oro.Error{Op: c.op("select"), Kind: oro.ErrInvalidArgument}
		}
		expr, args, nextIndex, err := c.compileScalarSource(source, start, c.op("select"))
		if err != nil {
			return "", nil, start, err
		}
		if item.Alias == "" {
			return "", nil, start, &oro.Error{Op: c.op("select"), Kind: oro.ErrInvalidArgument}
		}
		return "exists " + expr + " as " + c.QuoteIdent(item.Alias), args, nextIndex, nil
	}
	expr := item.Expr
	args := []any{}
	placeholderIndex := start
	if item.Expr == "__oro_fulltext_score__" {
		if c.Profile.CompileFullTextScore == nil {
			return "", nil, start, &oro.Error{Op: c.op("fulltext"), Kind: oro.ErrUnsupported}
		}
		scoreSQL, scoreArgs, nextIndex, err := c.Profile.CompileFullTextScore(c, item, placeholderIndex)
		if err != nil {
			return "", nil, start, err
		}
		expr = scoreSQL
		args = append(args, scoreArgs...)
		placeholderIndex = nextIndex
	} else if item.Expr == "__oro_aggregate__" {
		aggregateSQL, err := c.compileAggregateSelect(item)
		if err != nil {
			return "", nil, start, err
		}
		expr = aggregateSQL
	} else if !item.Raw {
		expr = c.QuoteIdent(item.Expr)
	} else {
		expr = c.rebase(expr, placeholderIndex-1, len(item.Args))
		args = append(args, item.Args...)
		placeholderIndex += len(item.Args)
	}
	if item.Alias != "" {
		expr += " as " + c.QuoteIdent(item.Alias)
	}
	return expr, args, placeholderIndex, nil
}

func (c *Compiler) compileAggregateSelect(item oro.SelectExpr) (string, error) {
	if len(item.Args) == 0 {
		return "", &oro.Error{Op: c.op("select"), Kind: oro.ErrInvalidArgument}
	}
	expr, ok := item.Args[0].(oro.AggregateExpr)
	if !ok {
		return "", &oro.Error{Op: c.op("select"), Kind: oro.ErrInvalidArgument}
	}
	sql, err := queryutil.AggregateSelectSQL(expr.Func, expr.Field, c.QuoteIdent)
	if err != nil {
		return "", &oro.Error{Op: c.op("select"), Kind: oro.ErrInvalidArgument}
	}
	return sql, nil
}

func (c *Compiler) compileSelectSource(stmt oro.SelectAST, start int) (string, []any, int, error) {
	if stmt.From.Table != "" || stmt.From.Query != nil || stmt.From.Raw != nil {
		source := stmt.From
		if source.Alias == "" {
			source.Alias = stmt.Alias
		}
		return c.compileSource(source, start)
	}
	return c.compileSource(oro.SourceAST{Table: stmt.Table, Alias: stmt.Alias}, start)
}

func (c *Compiler) compileSource(source oro.SourceAST, start int) (string, []any, int, error) {
	switch {
	case source.Table != "":
		sql := c.QuoteIdent(source.Table)
		if source.Alias != "" {
			sql += " as " + c.QuoteIdent(source.Alias)
		}
		return sql, nil, start, nil
	case source.Query != nil:
		if source.Alias == "" {
			return "", nil, start, &oro.Error{Op: c.op("source"), Kind: oro.ErrInvalidArgument}
		}
		compiled, err := c.CompileSelect(*source.Query)
		if err != nil {
			return "", nil, start, err
		}
		sql := c.rebase(compiled.SQL, start-1, len(compiled.Args))
		return "(" + sql + ") as " + c.QuoteIdent(source.Alias), compiled.Args, start + len(compiled.Args), nil
	case source.Raw != nil:
		if source.Alias == "" {
			return "", nil, start, &oro.Error{Op: c.op("source"), Kind: oro.ErrInvalidArgument}
		}
		sql := c.rebase(source.Raw.SQL, start-1, len(source.Raw.Args))
		return "(" + sql + ") as " + c.QuoteIdent(source.Alias), source.Raw.Args, start + len(source.Raw.Args), nil
	default:
		return "", nil, start, &oro.Error{Op: c.op("source"), Kind: oro.ErrInvalidArgument}
	}
}

func (c *Compiler) compileJoins(joins []oro.JoinAST, start int) (string, []any, int, error) {
	if len(joins) == 0 {
		return "", nil, start, nil
	}
	parts := make([]string, 0, len(joins))
	args := []any{}
	placeholderIndex := start
	for _, join := range joins {
		joinSQL, conditionArgs, nextIndex, err := c.compileJoin(join, placeholderIndex)
		if err != nil {
			return "", nil, start, err
		}
		parts = append(parts, joinSQL)
		args = append(args, conditionArgs...)
		placeholderIndex = nextIndex
	}
	return " " + strings.Join(parts, " "), args, placeholderIndex, nil
}

func (c *Compiler) compileJoin(join oro.JoinAST, start int) (string, []any, int, error) {
	if join.Raw != nil {
		return c.rebase(join.Raw.SQL, start-1, len(join.Raw.Args)), join.Raw.Args, start + len(join.Raw.Args), nil
	}
	joinType := ""
	switch join.Type {
	case oro.JoinInner:
		joinType = "join"
	case oro.JoinLeft:
		joinType = "left join"
	case oro.JoinRight:
		joinType = "right join"
	case oro.JoinFull:
		joinType = "full join"
	case oro.JoinCross:
		source, sourceArgs, nextIndex, err := c.compileJoinSource(join, start)
		if err != nil {
			return "", nil, start, err
		}
		return "cross join " + source, sourceArgs, nextIndex, nil
	default:
		return "", nil, start, &oro.Error{Op: c.op("join"), Kind: oro.ErrInvalidArgument}
	}
	if len(join.Conditions) == 0 {
		return "", nil, start, &oro.Error{Op: c.op("join"), Kind: oro.ErrInvalidArgument}
	}
	source, sourceArgs, nextIndex, err := c.compileJoinSource(join, start)
	if err != nil {
		return "", nil, start, err
	}
	conditions, args, nextIndex, err := c.compileJoinConditions(join.Conditions, nextIndex)
	if err != nil {
		return "", nil, start, err
	}
	args = append(sourceArgs, args...)
	return joinType + " " + source + " on " + conditions, args, nextIndex, nil
}

func (c *Compiler) compileJoinSource(join oro.JoinAST, start int) (string, []any, int, error) {
	source := join.Source
	if source.Table == "" && source.Query == nil && source.Raw == nil {
		source.Table = join.Table
	}
	if join.Alias != "" {
		source.Alias = join.Alias
	}
	return c.compileSource(source, start)
}

func (c *Compiler) compileJoinConditions(conditions []oro.JoinCondition, start int) (string, []any, int, error) {
	parts := make([]string, 0, len(conditions))
	args := []any{}
	placeholderIndex := start
	for index, condition := range conditions {
		prefix := ""
		if index > 0 {
			boolOp := strings.ToLower(strings.TrimSpace(condition.Bool))
			if boolOp == "" {
				boolOp = "and"
			}
			if boolOp != "and" && boolOp != "or" {
				return "", nil, start, &oro.Error{Op: c.op("join"), Kind: oro.ErrInvalidArgument, Field: condition.Left}
			}
			prefix = boolOp + " "
		}
		if len(condition.Group) > 0 {
			groupSQL, groupArgs, nextIndex, err := c.compileJoinConditions(condition.Group, placeholderIndex)
			if err != nil {
				return "", nil, start, err
			}
			parts = append(parts, prefix+"("+groupSQL+")")
			args = append(args, groupArgs...)
			placeholderIndex = nextIndex
			continue
		}
		if !oro.IsSafeConditionOperator(condition.Op) {
			return "", nil, start, &oro.Error{Op: c.op("join"), Kind: oro.ErrInvalidArgument, Field: condition.Left}
		}
		normalizedOp := oro.NormalizeConditionOperator(condition.Op)
		if condition.Column {
			parts = append(parts, prefix+c.QuoteIdent(condition.Left)+" "+normalizedOp+" "+c.QuoteIdent(condition.Right))
			continue
		}
		parts = append(parts, prefix+c.QuoteIdent(condition.Left)+" "+normalizedOp+" "+c.Placeholder(placeholderIndex))
		args = append(args, condition.Value)
		placeholderIndex++
	}
	return strings.Join(parts, " "), args, placeholderIndex, nil
}

func (c *Compiler) CompileInsert(stmt oro.InsertAST) (oro.CompiledSQL, error) {
	if len(stmt.Values) == 0 {
		return oro.CompiledSQL{}, &oro.Error{Op: c.op("insert"), Kind: oro.ErrInvalidArgument}
	}
	if len(stmt.Conflict.Columns) > 0 {
		return c.Profile.CompileUpsert(c, stmt)
	}
	row := stmt.Values[0]
	columnNames := SortedKeys(row)
	columns := make([]string, 0, len(row))
	for _, column := range columnNames {
		columns = append(columns, c.QuoteIdent(column))
	}
	args := make([]any, 0, len(columnNames)*len(stmt.Values))
	rows := make([]string, 0, len(stmt.Values))
	if !c.Profile.NumberedPlaceholders {
		rowPlaceholder := "(" + strings.TrimRight(strings.Repeat("?, ", len(columnNames)), ", ") + ")"
		for _, value := range stmt.Values {
			if len(value) != len(columnNames) {
				return oro.CompiledSQL{}, &oro.Error{Op: c.op("insert"), Kind: oro.ErrInvalidArgument}
			}
			rows = append(rows, rowPlaceholder)
			for _, column := range columnNames {
				item, ok := value[column]
				if !ok {
					return oro.CompiledSQL{}, &oro.Error{Op: c.op("insert"), Kind: oro.ErrInvalidArgument}
				}
				args = append(args, item)
			}
		}
	} else {
		placeholderIndex := 1
		for _, value := range stmt.Values {
			if len(value) != len(columnNames) {
				return oro.CompiledSQL{}, &oro.Error{Op: c.op("insert"), Kind: oro.ErrInvalidArgument}
			}
			placeholders := make([]string, 0, len(columnNames))
			for _, column := range columnNames {
				item, ok := value[column]
				if !ok {
					return oro.CompiledSQL{}, &oro.Error{Op: c.op("insert"), Kind: oro.ErrInvalidArgument}
				}
				args = append(args, item)
				placeholders = append(placeholders, c.Placeholder(placeholderIndex))
				placeholderIndex++
			}
			rows = append(rows, "("+strings.Join(placeholders, ", ")+")")
		}
	}
	sql := fmt.Sprintf("insert into %s (%s) values %s", c.QuoteIdent(stmt.Table), strings.Join(columns, ", "), strings.Join(rows, ", "))
	if stmt.Returning {
		sql += " returning *"
	}
	return oro.CompiledSQL{SQL: sql, Args: args}, nil
}

func (c *Compiler) CompileUpdate(stmt oro.UpdateAST) (oro.CompiledSQL, error) {
	if len(stmt.Values) == 0 {
		return oro.CompiledSQL{}, &oro.Error{Op: c.op("update"), Kind: oro.ErrInvalidArgument}
	}
	columnNames := SortedKeys(stmt.Values)
	sets := make([]string, 0, len(stmt.Values))
	args := make([]any, 0, len(stmt.Values))
	placeholderIndex := 1
	for _, column := range columnNames {
		setSQL, setArgs, nextIndex := c.CompileSet(column, stmt.Values[column], placeholderIndex)
		sets = append(sets, setSQL)
		args = append(args, setArgs...)
		placeholderIndex = nextIndex
	}
	where, whereArgs, err := c.compileScopedWhere(stmt.Where, stmt.SystemWhere, placeholderIndex)
	if err != nil {
		return oro.CompiledSQL{}, err
	}
	args = append(args, whereArgs...)
	sql := "update " + c.QuoteIdent(stmt.Table) + " set " + strings.Join(sets, ", ")
	if where != "" {
		sql += " where " + where
	}
	return oro.CompiledSQL{SQL: sql, Args: args}, nil
}

func (c *Compiler) CompileSet(column string, value any, placeholderIndex int) (string, []any, int) {
	switch expr := value.(type) {
	case oro.IncrementExpr:
		return c.QuoteIdent(column) + " = " + c.QuoteIdent(column) + " + " + c.Placeholder(placeholderIndex), []any{expr.Value}, placeholderIndex + 1
	case oro.DecrementExpr:
		return c.QuoteIdent(column) + " = " + c.QuoteIdent(column) + " - " + c.Placeholder(placeholderIndex), []any{expr.Value}, placeholderIndex + 1
	case oro.RawExpr:
		sql := c.rebase(expr.SQL, placeholderIndex-1, len(expr.Args))
		return c.QuoteIdent(column) + " = " + sql, expr.Args, placeholderIndex + len(expr.Args)
	default:
		return c.QuoteIdent(column) + " = " + c.Placeholder(placeholderIndex), []any{value}, placeholderIndex + 1
	}
}

func (c *Compiler) CompileDelete(stmt oro.DeleteAST) (oro.CompiledSQL, error) {
	sql := "delete from " + c.QuoteIdent(stmt.Table)
	where, args, err := c.compileScopedWhere(stmt.Where, stmt.SystemWhere, 1)
	if err != nil {
		return oro.CompiledSQL{}, err
	}
	if where != "" {
		sql += " where " + where
	}
	return oro.CompiledSQL{SQL: sql, Args: args}, nil
}

// compileScopedWhere compiles user predicates (Where) and system-enforced
// predicates (SystemWhere). Whenever both layers are non-empty, it structurally
// emits "(<Where>) and (<SystemWhere>)" so OR/raw precedence leaks across
// tenant, soft-delete, optimistic-lock, or relation scopes are impossible.
func (c *Compiler) compileScopedWhere(userWhere []oro.Condition, systemWhere []oro.Condition, start int) (string, []any, error) {
	if len(userWhere) == 0 && len(systemWhere) == 0 {
		return "", nil, nil
	}
	if len(systemWhere) == 0 {
		return c.compileWhere(userWhere, start)
	}
	if len(userWhere) == 0 {
		return c.compileWhere(systemWhere, start)
	}
	userSQL, userArgs, err := c.compileWhere(userWhere, start)
	if err != nil {
		return "", nil, err
	}
	sysSQL, sysArgs, err := c.compileWhere(systemWhere, start+len(userArgs))
	if err != nil {
		return "", nil, err
	}
	switch {
	case userSQL != "" && sysSQL != "":
		args := make([]any, 0, len(userArgs)+len(sysArgs))
		args = append(args, userArgs...)
		args = append(args, sysArgs...)
		return "(" + userSQL + ") and (" + sysSQL + ")", args, nil
	case userSQL != "":
		return userSQL, userArgs, nil
	case sysSQL != "":
		return sysSQL, sysArgs, nil
	default:
		return "", nil, nil
	}
}

func (c *Compiler) compileWhere(conditions []oro.Condition, start int) (string, []any, error) {
	parts := make([]string, 0, len(conditions))
	args := make([]any, 0, len(conditions))
	placeholderIndex := start
	for _, condition := range conditions {
		prefix := ""
		if len(parts) > 0 {
			prefix = " and "
			if strings.ToLower(strings.TrimSpace(condition.Bool)) == "or" {
				prefix = " or "
			}
		}
		op := strings.ToLower(strings.TrimSpace(condition.Op))
		switch op {
		case "invalid":
			if err, ok := condition.Value.(error); ok {
				return "", nil, err
			}
			return "", nil, &oro.Error{Op: c.op("where"), Kind: oro.ErrInvalidArgument, Field: condition.Field}
		case "group":
			sql, groupArgs, err := c.compileWhere(condition.Conditions, placeholderIndex)
			if err != nil {
				return "", nil, err
			}
			if sql == "" {
				continue
			}
			parts = append(parts, prefix+"("+sql+")")
			args = append(args, groupArgs...)
			placeholderIndex += len(groupArgs)
		case "not":
			sql, groupArgs, err := c.compileWhere(condition.Conditions, placeholderIndex)
			if err != nil {
				return "", nil, err
			}
			if sql == "" {
				continue
			}
			parts = append(parts, prefix+"not ("+sql+")")
			args = append(args, groupArgs...)
			placeholderIndex += len(groupArgs)
		case "raw":
			var values []any
			if v, ok := condition.Value.([]any); ok {
				values = v
			}
			parts = append(parts, prefix+c.rebase(condition.Field, placeholderIndex-1, len(values)))
			if len(values) > 0 {
				args = append(args, values...)
				placeholderIndex += len(values)
			}
		case "json":
			if c.Profile.CompileJSON == nil {
				return "", nil, &oro.Error{Op: c.op("json"), Kind: oro.ErrUnsupported}
			}
			sql, jsonArgs, nextIndex, err := c.Profile.CompileJSON(c, condition, placeholderIndex)
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, prefix+sql)
			args = append(args, jsonArgs...)
			placeholderIndex = nextIndex
		case "fulltext":
			if c.Profile.CompileFullText == nil {
				return "", nil, &oro.Error{Op: c.op("fulltext"), Kind: oro.ErrUnsupported}
			}
			sql, fullTextArgs, nextIndex, err := c.Profile.CompileFullText(c, condition, placeholderIndex)
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, prefix+sql)
			args = append(args, fullTextArgs...)
			placeholderIndex = nextIndex
		case "column":
			sql, err := c.compileColumnCondition(condition)
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, prefix+sql)
		case "in":
			sql, inArgs, nextIndex, err := c.compileInCondition(condition, placeholderIndex)
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, prefix+sql)
			args = append(args, inArgs...)
			placeholderIndex = nextIndex
		case "in_values", "not_in_values":
			sql, inArgs, nextIndex, err := c.compileInValuesCondition(condition, placeholderIndex, op == "not_in_values")
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, prefix+sql)
			args = append(args, inArgs...)
			placeholderIndex = nextIndex
		case "between":
			sql, inArgs, nextIndex, err := c.compileBetweenCondition(condition, placeholderIndex)
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, prefix+sql)
			args = append(args, inArgs...)
			placeholderIndex = nextIndex
		case "exists":
			sql, existsArgs, nextIndex, err := c.compileExistsCondition(condition, placeholderIndex)
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, prefix+sql)
			args = append(args, existsArgs...)
			placeholderIndex = nextIndex
		case "count":
			sql, countArgs, nextIndex, err := c.compileCountCondition(condition, placeholderIndex)
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, prefix+sql)
			args = append(args, countArgs...)
			placeholderIndex = nextIndex
		case "is null", "is not null":
			parts = append(parts, prefix+c.QuoteIdent(condition.Field)+" "+op)
		default:
			if !oro.IsSafeConditionOperator(condition.Op) {
				return "", nil, &oro.Error{Op: c.op("where"), Kind: oro.ErrInvalidArgument, Field: condition.Field}
			}
			normalizedOp := oro.NormalizeConditionOperator(condition.Op)
			fold := func(expr string) string { return expr }
			if fn := c.Profile.FoldLikeFunction; fn != "" && (normalizedOp == "ilike" || normalizedOp == "not ilike") {
				fold = func(expr string) string { return fn + "(" + expr + ")" }
			}
			if !c.Profile.SupportsILike {
				switch normalizedOp {
				case "ilike":
					normalizedOp = "like"
				case "not ilike":
					normalizedOp = "not like"
				}
			}
			if source, ok := condition.Value.(*oro.SourceAST); ok {
				sql, sourceArgs, nextIndex, err := c.compileScalarSource(*source, placeholderIndex, c.op("where"))
				if err != nil {
					return "", nil, err
				}
				parts = append(parts, prefix+fold(c.QuoteIdent(condition.Field))+" "+normalizedOp+" "+fold(sql))
				args = append(args, sourceArgs...)
				placeholderIndex = nextIndex
			} else {
				sql := prefix + fold(c.QuoteIdent(condition.Field)) + " " + normalizedOp + " " + fold(c.Placeholder(placeholderIndex))
				if condition.Escape != "" {
					if condition.Escape != `\` {
						return "", nil, &oro.Error{Op: c.op("where"), Kind: oro.ErrInvalidArgument, Field: condition.Field}
					}
					escapeLiteral := c.Profile.EscapeLikeLiteral
					if escapeLiteral == "" {
						escapeLiteral = `'\'`
					}
					sql += " escape " + escapeLiteral
				}
				parts = append(parts, sql)
				args = append(args, condition.Value)
				placeholderIndex++
			}
		}
	}
	return strings.Join(parts, ""), args, nil
}

func (c *Compiler) compileColumnCondition(condition oro.Condition) (string, error) {
	columnCondition, ok := condition.Value.(oro.ColumnCondition)
	if !ok || columnCondition.Right == "" {
		return "", &oro.Error{Op: c.op("where"), Kind: oro.ErrInvalidArgument, Field: condition.Field}
	}
	if !oro.IsSafeColumnOperator(columnCondition.Op) {
		return "", &oro.Error{Op: c.op("where"), Kind: oro.ErrInvalidArgument, Field: condition.Field}
	}
	return c.QuoteIdent(condition.Field) + " " + oro.NormalizeConditionOperator(columnCondition.Op) + " " + c.QuoteIdent(columnCondition.Right), nil
}

func (c *Compiler) compileInCondition(condition oro.Condition, start int) (string, []any, int, error) {
	if source, ok := condition.Value.(*oro.SourceAST); ok {
		sql, args, nextIndex, err := c.compileScalarSource(*source, start, c.op("where"))
		if err != nil {
			return "", nil, start, err
		}
		return c.QuoteIdent(condition.Field) + " in " + sql, args, nextIndex, nil
	}
	return "", nil, start, &oro.Error{Op: c.op("where"), Kind: oro.ErrInvalidArgument, Field: condition.Field}
}

func (c *Compiler) compileInValuesCondition(condition oro.Condition, start int, not bool) (string, []any, int, error) {
	values, ok := condition.Value.([]any)
	if !ok {
		return "", nil, start, &oro.Error{Op: c.op("where"), Kind: oro.ErrInvalidArgument, Field: condition.Field}
	}
	if len(values) == 0 {
		if not {
			return "1 = 1", nil, start, nil
		}
		return "1 = 0", nil, start, nil
	}
	placeholders := make([]string, len(values))
	for index := range placeholders {
		placeholders[index] = c.Placeholder(start + index)
	}
	op := " in "
	if not {
		op = " not in "
	}
	return c.QuoteIdent(condition.Field) + op + "(" + strings.Join(placeholders, ", ") + ")", values, start + len(values), nil
}

func (c *Compiler) compileBetweenCondition(condition oro.Condition, start int) (string, []any, int, error) {
	values, ok := condition.Value.([]any)
	if !ok || len(values) != 2 {
		return "", nil, start, &oro.Error{Op: c.op("where"), Kind: oro.ErrInvalidArgument, Field: condition.Field}
	}
	return c.QuoteIdent(condition.Field) + " between " + c.Placeholder(start) + " and " + c.Placeholder(start+1), values, start + 2, nil
}

func (c *Compiler) compileExistsCondition(condition oro.Condition, start int) (string, []any, int, error) {
	source, ok := condition.Value.(*oro.SourceAST)
	if !ok {
		return "", nil, start, &oro.Error{Op: c.op("where"), Kind: oro.ErrInvalidArgument}
	}
	sql, args, nextIndex, err := c.compileScalarSource(*source, start, c.op("where"))
	if err != nil {
		return "", nil, start, err
	}
	return "exists " + sql, args, nextIndex, nil
}

func (c *Compiler) compileCountCondition(condition oro.Condition, start int) (string, []any, int, error) {
	countCondition, ok := condition.Value.(oro.CountCondition)
	if !ok || countCondition.Source == nil || !oro.IsSafeConditionOperator(countCondition.Op) {
		return "", nil, start, &oro.Error{Op: c.op("where"), Kind: oro.ErrInvalidArgument}
	}
	sql, args, nextIndex, err := c.compileScalarSource(*countCondition.Source, start, c.op("where"))
	if err != nil {
		return "", nil, start, err
	}
	op := oro.NormalizeConditionOperator(countCondition.Op)
	return sql + " " + op + " " + c.Placeholder(nextIndex), append(args, countCondition.Value), nextIndex + 1, nil
}

func (c *Compiler) compileScalarSource(source oro.SourceAST, start int, op string) (string, []any, int, error) {
	switch {
	case source.Query != nil:
		compiled, err := c.CompileSelect(*source.Query)
		if err != nil {
			return "", nil, start, err
		}
		sql := c.rebase(compiled.SQL, start-1, len(compiled.Args))
		return "(" + sql + ")", compiled.Args, start + len(compiled.Args), nil
	case source.Raw != nil:
		sql := c.rebase(source.Raw.SQL, start-1, len(source.Raw.Args))
		return "(" + sql + ")", source.Raw.Args, start + len(source.Raw.Args), nil
	default:
		return "", nil, start, &oro.Error{Op: op, Kind: oro.ErrInvalidArgument}
	}
}

func (c *Compiler) compileGroup(fields []string) string {
	parts := make([]string, 0, len(fields))
	for _, field := range fields {
		parts = append(parts, c.QuoteIdent(field))
	}
	return strings.Join(parts, ", ")
}

func (c *Compiler) compileOrder(items []oro.OrderExpr, start int) (string, []any) {
	parts := make([]string, 0, len(items))
	args := []any{}
	placeholderIndex := start
	for _, item := range items {
		expr := item.Expr
		if !item.Raw {
			expr = c.QuoteIdent(item.Expr)
		} else {
			expr = c.rebase(expr, placeholderIndex-1, len(item.Args))
			placeholderIndex += len(item.Args)
		}
		if item.Desc {
			expr += " desc"
		} else if !item.Raw {
			expr += " asc"
		}
		parts = append(parts, expr)
		args = append(args, item.Args...)
	}
	return strings.Join(parts, ", "), args
}

func (c *Compiler) CompileCreateTable(table oro.TableSpec) ([]oro.CompiledSQL, error) {
	if table.Name == "" || len(table.Columns) == 0 {
		return nil, &oro.Error{Op: c.op("schema"), Kind: oro.ErrInvalidArgument}
	}
	var primaryCols []string
	for _, column := range table.Columns {
		if column.Primary {
			primaryCols = append(primaryCols, c.QuoteIdent(column.ColumnName))
		}
	}
	compositePK := len(primaryCols) > 1
	columns := make([]string, 0, len(table.Columns)+1)
	for _, column := range table.Columns {
		sql, err := c.CompileColumn(column, !compositePK, compositePK)
		if err != nil {
			return nil, err
		}
		columns = append(columns, sql)
	}
	if compositePK {
		columns = append(columns, "primary key ("+strings.Join(primaryCols, ", ")+")")
	}
	statements := []oro.CompiledSQL{{SQL: "create table if not exists " + c.QuoteIdent(table.Name) + " (" + strings.Join(columns, ", ") + ")"}}
	if c.Profile.PostColumnComments {
		for _, column := range table.Columns {
			statements = append(statements, c.CompileColumnComment(table.Name, column)...)
		}
	}
	return statements, nil
}

func (c *Compiler) CompileColumn(column oro.ColumnSpec, allowPrimary bool, compositePK bool) (string, error) {
	if c.Profile.ValidateColumnName && column.ColumnName == "" {
		return "", &oro.Error{Op: c.op("schema"), Kind: oro.ErrInvalidArgument}
	}
	dataType, err := c.Profile.DataType(column)
	if err != nil {
		return "", err
	}
	parts := []string{c.QuoteIdent(column.ColumnName), dataType}
	if allowPrimary && column.Primary {
		if IsIntegerType(column.Type) && c.Profile.AutoIncrementPK != "" {
			parts = append(parts, c.Profile.AutoIncrementPK)
		} else {
			parts = append(parts, "primary key")
		}
	}
	if (!column.Nullable && !column.Primary) || (compositePK && column.Primary) {
		parts = append(parts, "not null")
	}
	if column.Default != nil {
		parts = append(parts, "default "+CompileDefault(column.Default))
	}
	if c.Profile.InlineColumnComment && column.Comment != "" {
		parts = append(parts, "comment "+SchemaString(column.Comment))
	}
	return strings.Join(parts, " "), nil
}

func (c *Compiler) CompileColumnComment(table string, column oro.ColumnSpec) []oro.CompiledSQL {
	if column.Comment == "" {
		return nil
	}
	return []oro.CompiledSQL{{
		SQL: "comment on column " + c.QuoteIdent(table+"."+column.ColumnName) + " is " + SchemaString(column.Comment),
	}}
}

// CompileStandardLock compiles FOR UPDATE / FOR SHARE locks with NOWAIT / SKIP LOCKED.
func CompileStandardLock(op string, lock oro.LockSpec) (string, error) {
	var sql string
	switch lock.Mode {
	case oro.LockNone:
		return "", nil
	case oro.LockUpdate:
		sql = " for update"
	case oro.LockShare:
		sql = " for share"
	default:
		return "", &oro.Error{Op: op, Kind: oro.ErrInvalidArgument}
	}
	if lock.NoWait {
		sql += " nowait"
	}
	if lock.SkipLocked {
		sql += " skip locked"
	}
	return sql, nil
}

// CompileOnConflictUpsert compiles PostgreSQL / SQLite ON CONFLICT upserts.
func CompileOnConflictUpsert(c *Compiler, stmt oro.InsertAST) (oro.CompiledSQL, error) {
	compiled, err := c.CompileInsert(oro.InsertAST{
		Table:  stmt.Table,
		Values: stmt.Values,
	})
	if err != nil {
		return oro.CompiledSQL{}, err
	}
	sql := compiled.SQL
	args := compiled.Args

	target := make([]string, 0, len(stmt.Conflict.Columns))
	for _, column := range stmt.Conflict.Columns {
		target = append(target, c.QuoteIdent(column))
	}
	sql += " on conflict (" + strings.Join(target, ", ") + ")"
	updateSQL, updateArgs, err := compileOnConflictUpdate(c, stmt.Conflict, stmt.Values[0], len(args)+1)
	if err != nil {
		return oro.CompiledSQL{}, err
	}
	sql += updateSQL
	args = append(args, updateArgs...)
	if stmt.Returning {
		sql += " returning *"
	}
	return oro.CompiledSQL{SQL: sql, Args: args}, nil
}

func compileOnConflictUpdate(c *Compiler, conflict oro.ConflictSpec, row oro.Map, start int) (string, []any, error) {
	if conflict.DoNothing {
		return " do nothing", nil, nil
	}
	if len(conflict.UpdateMap) > 0 {
		columnNames := SortedKeys(conflict.UpdateMap)
		sets := make([]string, 0, len(columnNames))
		args := make([]any, 0, len(columnNames))
		placeholderIndex := start
		for _, column := range columnNames {
			setSQL, setArgs, nextIndex := c.CompileSet(column, conflict.UpdateMap[column], placeholderIndex)
			sets = append(sets, setSQL)
			args = append(args, setArgs...)
			placeholderIndex = nextIndex
		}
		return " do update set " + strings.Join(sets, ", "), args, nil
	}
	fields := ConflictUpdateColumns(conflict.Update, row)
	if conflict.UpdateAll {
		fields = ConflictUpdateAllColumns(row, conflict.Columns, conflict.UpdateExcept)
	}
	if len(fields) == 0 {
		if len(conflict.Columns) == 0 {
			return "", nil, &oro.Error{Op: c.op("upsert"), Kind: oro.ErrInvalidArgument}
		}
		column := conflict.Columns[0]
		return " do update set " + c.QuoteIdent(column) + " = " + c.QuoteIdent(column), nil, nil
	}
	columnNames := append([]string(nil), fields...)
	sort.Strings(columnNames)
	sets := make([]string, 0, len(columnNames))
	for _, column := range columnNames {
		sets = append(sets, c.QuoteIdent(column)+" = excluded."+c.QuoteIdent(column))
	}
	return " do update set " + strings.Join(sets, ", "), nil, nil
}

// RebasePlaceholders shifts $N placeholders by offset or converts ? placeholders
// to $N (when no $N placeholders are present and argCount > 0), skipping single-
// and double-quoted literals/identifiers and PostgreSQL JSONB ?| / ?& operators.
func RebasePlaceholders(sql string, offset int, argCount int) string {
	hasDollar := hasUnquotedDollarPlaceholder(sql)
	if !hasDollar && (argCount <= 0 || !strings.Contains(sql, "?")) {
		return sql
	}
	if hasDollar && offset == 0 {
		return sql
	}

	var builder strings.Builder
	builder.Grow(len(sql) + 8)
	next := offset + 1
	inSingle := false
	inDouble := false

	for i := 0; i < len(sql); i++ {
		ch := sql[i]
		if inSingle {
			builder.WriteByte(ch)
			if ch == '\'' {
				if i+1 < len(sql) && sql[i+1] == '\'' {
					i++
					builder.WriteByte(sql[i])
				} else {
					inSingle = false
				}
			}
			continue
		}
		if inDouble {
			builder.WriteByte(ch)
			if ch == '"' {
				if i+1 < len(sql) && sql[i+1] == '"' {
					i++
					builder.WriteByte(sql[i])
				} else {
					inDouble = false
				}
			}
			continue
		}
		if ch == '\'' {
			inSingle = true
			builder.WriteByte(ch)
			continue
		}
		if ch == '"' {
			inDouble = true
			builder.WriteByte(ch)
			continue
		}
		if hasDollar {
			if ch == '$' && i+1 < len(sql) && sql[i+1] >= '0' && sql[i+1] <= '9' {
				j := i + 1
				for j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
					j++
				}
				if val, err := strconv.Atoi(sql[i+1 : j]); err == nil {
					builder.WriteByte('$')
					builder.WriteString(strconv.Itoa(val + offset))
					i = j - 1
					continue
				}
			}
			builder.WriteByte(ch)
			continue
		}
		// Question-mark placeholder mode (only reached when !hasDollar && argCount > 0).
		if ch == '?' {
			if i+1 < len(sql) && (sql[i+1] == '|' || sql[i+1] == '&') {
				builder.WriteByte(ch)
				continue
			}
			builder.WriteByte('$')
			builder.WriteString(strconv.Itoa(next))
			next++
			continue
		}
		builder.WriteByte(ch)
	}
	return builder.String()
}

func hasUnquotedDollarPlaceholder(sql string) bool {
	inSingle := false
	inDouble := false
	for i := 0; i < len(sql); i++ {
		ch := sql[i]
		if inSingle {
			if ch == '\'' {
				if i+1 < len(sql) && sql[i+1] == '\'' {
					i++
				} else {
					inSingle = false
				}
			}
			continue
		}
		if inDouble {
			if ch == '"' {
				if i+1 < len(sql) && sql[i+1] == '"' {
					i++
				} else {
					inDouble = false
				}
			}
			continue
		}
		if ch == '\'' {
			inSingle = true
		} else if ch == '"' {
			inDouble = true
		} else if ch == '$' && i+1 < len(sql) && sql[i+1] >= '0' && sql[i+1] <= '9' {
			return true
		}
	}
	return false
}

func SortedKeys(row oro.Map) []string {
	keys := make([]string, 0, len(row))
	for key := range row {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func ConflictUpdateAllColumns(row oro.Map, conflictColumns []string, exceptColumns []string) []string {
	if len(row) == 0 {
		return nil
	}
	conflictSet := make(map[string]bool, len(conflictColumns)+len(exceptColumns))
	for _, column := range conflictColumns {
		conflictSet[column] = true
	}
	for _, column := range exceptColumns {
		conflictSet[column] = true
	}
	columns := make([]string, 0, len(row))
	for _, column := range SortedKeys(row) {
		if !conflictSet[column] {
			columns = append(columns, column)
		}
	}
	return columns
}

func ConflictUpdateColumns(columns []string, row oro.Map) []string {
	if len(columns) == 0 {
		return nil
	}
	out := make([]string, 0, len(columns))
	for _, column := range columns {
		if _, ok := row[column]; ok {
			out = append(out, column)
		}
	}
	return out
}

func CompileDefault(defaultValue *oro.DefaultSpec) string {
	if defaultValue.Expr != "" {
		return defaultValue.Expr
	}
	return oro.FormatDefaultValue(defaultValue.Value)
}

func SchemaString(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func IsIntegerType(typ string) bool {
	return strings.Contains(typ, "int")
}

func JSONConditionArgument(op string, value any) (string, error) {
	bytesValue, err := json.Marshal(value)
	if err != nil {
		return "", &oro.Error{Op: op, Kind: oro.ErrInvalidArgument, Cause: err}
	}
	return string(bytesValue), nil
}
