package oro

import (
	"context"
	"database/sql"
)

type sqlRunner struct {
	conn *Connection
	db   *sql.DB
	tx   *sql.Tx
}

func (runner sqlRunner) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return runner.queryContext(ctx, query, normalizeTimeArgsUTC(args))
}

func (runner sqlRunner) queryContext(ctx context.Context, query string, args []any) (*sql.Rows, error) {
	if runner.tx != nil {
		return runner.tx.QueryContext(ctx, query, args...)
	}
	if runner.db == nil && runner.conn != nil {
		return nil, &Error{Op: "query", Kind: ErrClosed}
	}
	if runner.db == nil {
		return nil, &Error{Op: "query", Kind: ErrInvalidArgument}
	}
	if len(args) == 0 {
		return runner.db.QueryContext(ctx, query, args...)
	}
	cache, entry, err := runner.conn.acquireStatement(ctx, runner.db, query)
	if err != nil {
		return nil, err
	}
	if entry != nil {
		defer cache.release(entry)
		return entry.stmt.QueryContext(ctx, args...)
	}
	return runner.db.QueryContext(ctx, query, args...)
}

func (runner sqlRunner) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return runner.execContext(ctx, query, normalizeTimeArgsUTC(args))
}

func (runner sqlRunner) execContext(ctx context.Context, query string, args []any) (sql.Result, error) {
	if runner.tx != nil {
		return runner.tx.ExecContext(ctx, query, args...)
	}
	if runner.db == nil && runner.conn != nil {
		return nil, &Error{Op: "exec", Kind: ErrClosed}
	}
	if runner.db == nil {
		return nil, &Error{Op: "exec", Kind: ErrInvalidArgument}
	}
	if len(args) == 0 {
		return runner.db.ExecContext(ctx, query, args...)
	}
	cache, entry, err := runner.conn.acquireStatement(ctx, runner.db, query)
	if err != nil {
		return nil, err
	}
	if entry != nil {
		defer cache.release(entry)
		return entry.stmt.ExecContext(ctx, args...)
	}
	return runner.db.ExecContext(ctx, query, args...)
}
