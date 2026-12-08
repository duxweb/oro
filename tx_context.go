package oro

import "context"

type txContextKey struct{}

type txContextNode struct {
	runtime *Runtime
	tx      *DB
	prev    *txContextNode
}

// WithTx returns a derived context carrying tx for subsequent queries against
// the same DB runtime.
func WithTx(ctx context.Context, tx *DB) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if tx == nil || tx.runtime == nil {
		return ctx
	}
	prev, _ := ctx.Value(txContextKey{}).(*txContextNode)
	return context.WithValue(ctx, txContextKey{}, &txContextNode{
		runtime: tx.runtime,
		tx:      tx,
		prev:    prev,
	})
}

// TxFromContext returns the active transaction-bound *DB carried by ctx for
// db's runtime, or nil when none is present or active.
//
// Matching uses db.runtime pointer identity so unrelated *DB instances never
// cross-contaminate transactions.
func TxFromContext(ctx context.Context, db *DB) *DB {
	if ctx == nil || db == nil || db.runtime == nil {
		return nil
	}
	node, _ := ctx.Value(txContextKey{}).(*txContextNode)
	for node != nil {
		if node.runtime == db.runtime {
			if node.tx != nil && node.tx.session.tx != nil && !node.tx.session.tx.closed {
				return node.tx
			}
			return nil
		}
		node = node.prev
	}
	return nil
}

// resolveContextDB returns a *DB bound to any active transaction carried by ctx
// for db's runtime. If db is already explicitly bound to a transaction, db is
// returned unchanged.
func resolveContextDB(ctx context.Context, db *DB) *DB {
	if ctx == nil || db == nil || db.runtime == nil {
		return db
	}
	if db.session.tx != nil {
		return db
	}
	tx := TxFromContext(ctx, db)
	if tx == nil {
		return db
	}
	clone := *db
	clone.session.tx = tx.session.tx
	if !db.session.manualConnection {
		clone.session.connection = tx.session.connection
	}
	return &clone
}

// TransactionContext starts a transaction (or a nested savepoint if ctx already
// carries an active transaction for the same DB runtime), binds the
// transaction-bound *DB into ctx via WithTx, and executes fn(txCtx).
//
// If fn returns an error or panics, the transaction (or savepoint) is rolled
// back. Retryable transaction errors are retried according to opts or runtime
// retry configuration.
func (db *DB) TransactionContext(ctx context.Context, fn func(ctx context.Context) error, opts ...TxOption) error {
	if fn == nil {
		return &Error{Op: "transaction", Kind: ErrInvalidArgument}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	baseDB := resolveContextDB(ctx, db)
	return baseDB.runTransaction(ctx, func(txCtx context.Context, tx *DB) error {
		return fn(WithTx(txCtx, tx))
	}, opts...)
}

func (query *ModelQuery[T]) withContextDB(ctx context.Context) *ModelQuery[T] {
	db := resolveContextDB(ctx, query.db)
	if db == query.db {
		return query
	}
	clone := *query
	clone.db = db
	return &clone
}

func (query *TableQuery) withContextDB(ctx context.Context) *TableQuery {
	db := resolveContextDB(ctx, query.db)
	if db == query.db {
		return query
	}
	clone := *query
	clone.db = db
	return &clone
}
