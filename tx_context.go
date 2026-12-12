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

func txNodeFromContext(ctx context.Context, db *DB) *txContextNode {
	if ctx == nil || db == nil || db.runtime == nil {
		return nil
	}
	node, _ := ctx.Value(txContextKey{}).(*txContextNode)
	var closedTop *txContextNode
	for node != nil {
		if node.runtime == db.runtime && node.tx != nil && node.tx.session.tx != nil {
			if !node.tx.session.tx.closed.Load() {
				return node
			}
			if node.tx.session.tx.depth > 0 {
				node = node.prev
				continue
			}
			closedTop = node
			break
		}
		node = node.prev
	}
	return closedTop
}

// TxFromContext returns the active transaction-bound *DB carried by ctx for
// db's runtime, or nil when none is present or active.
//
// Matching uses db.runtime pointer identity so unrelated *DB instances never
// cross-contaminate transactions.
func TxFromContext(ctx context.Context, db *DB) *DB {
	node := txNodeFromContext(ctx, db)
	if node == nil || node.tx == nil || node.tx.session.tx == nil || node.tx.session.tx.closed.Load() {
		return nil
	}
	return node.tx
}

// resolveContextDB returns a *DB bound to any active transaction carried by ctx
// for db's runtime. If db is already explicitly bound to a transaction, db is
// returned unchanged. If ctx carries a closed top-level transaction for db's
// runtime (with no active ancestor), the returned *DB retains the closed
// txState so subsequent operations fail closed with ErrClosed.
func resolveContextDB(ctx context.Context, db *DB) *DB {
	if ctx == nil || db == nil || db.runtime == nil {
		return db
	}
	if db.session.tx != nil {
		return db
	}
	node := txNodeFromContext(ctx, db)
	if node == nil || node.tx == nil {
		return db
	}
	clone := *db
	clone.session.tx = node.tx.session.tx
	if !db.session.manualConnection {
		clone.session.connection = node.tx.session.connection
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

// OnCommitContext runs fn after the outer transaction commits. Like OnCommit, it
// requires a transaction. The callback retains request values and unrelated
// transactions. A stale transaction context fails closed.
func (db *DB) OnCommitContext(ctx context.Context, fn func(context.Context)) error {
	if ctx == nil || fn == nil || db == nil {
		return &Error{Op: "transaction.on_commit", Kind: ErrInvalidArgument}
	}
	tx := resolveContextDB(ctx, db)
	return tx.OnCommit(func() {
		node, _ := ctx.Value(txContextKey{}).(*txContextNode)
		var others []*txContextNode
		for ; node != nil; node = node.prev {
			if node.runtime != db.runtime {
				others = append(others, node)
			}
		}
		var head *txContextNode
		for i := len(others) - 1; i >= 0; i-- {
			head = &txContextNode{runtime: others[i].runtime, tx: others[i].tx, prev: head}
		}
		fn(context.WithValue(ctx, txContextKey{}, head))
	})
}
