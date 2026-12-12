package oro

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

type TxOption interface {
	applyTxOption(*txOptions)
}

type txOptions struct {
	sqlOptions sql.TxOptions
	attempts   int
	timeout    time.Duration
}

type txOptionFunc func(*txOptions)

func (fn txOptionFunc) applyTxOption(options *txOptions) {
	fn(options)
}

type IsolationLevel = sql.IsolationLevel

const (
	// LevelDefault uses the database driver's default isolation level.
	LevelDefault = sql.LevelDefault
	// LevelReadUncommitted maps to sql.LevelReadUncommitted.
	LevelReadUncommitted = sql.LevelReadUncommitted
	// LevelReadCommitted maps to sql.LevelReadCommitted.
	LevelReadCommitted = sql.LevelReadCommitted
	// LevelWriteCommitted maps to sql.LevelWriteCommitted.
	LevelWriteCommitted = sql.LevelWriteCommitted
	// LevelRepeatableRead maps to sql.LevelRepeatableRead.
	LevelRepeatableRead = sql.LevelRepeatableRead
	// LevelSnapshot maps to sql.LevelSnapshot.
	LevelSnapshot = sql.LevelSnapshot
	// LevelSerializable maps to sql.LevelSerializable.
	LevelSerializable = sql.LevelSerializable
	// LevelLinearizable maps to sql.LevelLinearizable.
	LevelLinearizable = sql.LevelLinearizable
)

// TxIsolation sets the transaction isolation level.
func TxIsolation(level IsolationLevel) TxOption {
	return txOptionFunc(func(options *txOptions) {
		options.sqlOptions.Isolation = level
	})
}

// TxReadOnly marks a transaction as read-only.
func TxReadOnly() TxOption {
	return txOptionFunc(func(options *txOptions) {
		options.sqlOptions.ReadOnly = true
	})
}

// TxAttempts sets the number of retry attempts for retryable transaction errors.
func TxAttempts(attempts int) TxOption {
	return txOptionFunc(func(options *txOptions) {
		options.attempts = attempts
	})
}

// TxTimeout sets a timeout for the whole transaction.
func TxTimeout(timeout time.Duration) TxOption {
	return txOptionFunc(func(options *txOptions) {
		options.timeout = timeout
	})
}

// Transaction runs fn inside a transaction and commits when fn returns nil.
//
// If fn returns an error or panics, the transaction is rolled back.
func (db *DB) Transaction(ctx context.Context, fn func(tx *DB) error, opts ...TxOption) error {
	if fn == nil {
		return &Error{Op: "transaction", Kind: ErrInvalidArgument}
	}
	return db.runTransaction(ctx, func(_ context.Context, tx *DB) error {
		return fn(tx)
	}, opts...)
}

func (db *DB) runTransaction(ctx context.Context, fn func(txCtx context.Context, tx *DB) error, opts ...TxOption) error {
	options := applyTxOptions(opts)
	attempts := options.attempts
	if attempts <= 0 {
		if db != nil && db.runtime != nil {
			attempts = db.runtime.Config.Retry.TxDeadlockAttempts
		}
	}
	if attempts <= 0 || (db != nil && db.session.tx != nil) {
		attempts = 1
	}
	timeout := options.timeout
	if timeout <= 0 {
		timeout = transactionTimeout(db)
	}
	txCtx, cancel := withOperationTimeout(ctx, timeout)
	defer cancel()

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		committed, err := db.transactionOnce(txCtx, fn, options.sqlOptions)
		if committed || err == nil {
			return err
		}
		lastErr = err
		if !isRetryableTransactionError(err) {
			return err
		}
		if attempt < attempts-1 {
			if err := waitRetryBackoff(txCtx, db, attempt+1); err != nil {
				return err
			}
		}
	}
	return lastErr
}

func (db *DB) transactionOnce(ctx context.Context, fn func(txCtx context.Context, tx *DB) error, sqlOptions sql.TxOptions) (committed bool, err error) {
	txDB, err := db.Begin(ctx, txOptionsAsOption(sqlOptions))
	if err != nil {
		return false, err
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			_ = txDB.Rollback(ctx)
			panic(recovered)
		}
		if err != nil {
			_ = txDB.Rollback(ctx)
			return
		}
		err = txDB.Commit(ctx)
		// A listener can report a retryable error after SQL has committed.
		committed = txDB.session.tx.closed.Load()
	}()

	err = fn(ctx, txDB)
	return false, err
}

// Begin starts a transaction and returns a DB clone bound to it.
func (db *DB) Begin(ctx context.Context, opts ...TxOption) (*DB, error) {
	options := applyTxOptions(opts)
	if db == nil || db.runtime == nil {
		return nil, &Error{Op: "begin", Kind: ErrInvalidArgument}
	}
	if db.session.tx != nil {
		return db.beginNested(ctx)
	}

	spec := QuerySpec{Connection: db.session.connection}
	if err := applyConnectionExtensions(ctx, db, &spec); err != nil {
		return nil, err
	}

	conn, err := connectionForQuery(db, spec.Connection)
	if err != nil {
		return nil, err
	}
	tx, err := conn.Primary.BeginTx(ctx, &options.sqlOptions)
	if err != nil {
		return nil, conn.Driver.TranslateError(err)
	}

	clone := *db
	clone.session.tx = &txState{
		connection: conn.Name,
		tx:         tx,
		depth:      0,
		spSeq:      &atomic.Uint64{},
	}
	clone.session.connection = conn.Name
	return &clone, nil
}

func (db *DB) beginNested(ctx context.Context) (*DB, error) {
	state := db.session.tx
	if state == nil || state.tx == nil || state.closed.Load() {
		return nil, &Error{Op: "begin", Kind: ErrTransactionRequired}
	}
	if state.spSeq == nil {
		state.spSeq = &atomic.Uint64{}
	}
	nextDepth := state.depth + 1
	name := savepointName(state.spSeq.Add(1))
	if _, err := state.tx.ExecContext(ctx, "savepoint "+name); err != nil {
		return nil, translateTxError(db, err)
	}

	clone := *db
	clone.session.tx = &txState{
		connection: state.connection,
		tx:         state.tx,
		depth:      nextDepth,
		savepoint:  name,
		spSeq:      state.spSeq,
		parent:     state,
	}
	return &clone, nil
}

// OnCommit registers a callback that runs after this transaction commits.
// Callbacks from nested transactions run only if every enclosing transaction commits.
func (db *DB) OnCommit(fn func()) error {
	state := db.txState()
	if state == nil {
		return &Error{Op: "transaction.on_commit", Kind: ErrTransactionRequired}
	}
	if fn == nil {
		return &Error{Op: "transaction.on_commit", Kind: ErrInvalidArgument}
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.closed.Load() {
		return &Error{Op: "transaction.on_commit", Kind: ErrClosed}
	}
	state.onCommit = append(state.onCommit, fn)
	return nil
}

// Commit commits the current transaction or releases a nested savepoint.
func (db *DB) Commit(ctx context.Context) error {
	state := db.txState()
	if state == nil {
		return &Error{Op: "commit", Kind: ErrTransactionRequired}
	}
	if state.closed.Load() {
		return &Error{Op: "commit", Kind: ErrClosed}
	}

	if state.depth > 0 {
		spName := state.savepoint
		if spName == "" {
			spName = savepointName(uint64(state.depth))
		}
		if _, err := state.tx.ExecContext(ctx, "release savepoint "+spName); err != nil {
			releaseErr := translateTxError(db, err)
			// A failed release leaves writes visible to the outer transaction.
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
			defer cancel()
			return errors.Join(releaseErr, db.Rollback(cleanup))
		}
		state.mu.Lock()
		state.closed.Store(true)
		callbacks := state.onCommit
		state.onCommit = nil
		state.mu.Unlock()
		if state.parent != nil && len(callbacks) > 0 {
			state.parent.mu.Lock()
			state.parent.onCommit = append(state.parent.onCommit, callbacks...)
			state.parent.mu.Unlock()
		}
		if err := emitEvent(ctx, db, &Event{Name: AfterCommit, Operation: "commit"}); err != nil {
			return err
		}
		return nil
	}
	if err := state.tx.Commit(); err != nil {
		return translateTxError(db, err)
	}
	state.mu.Lock()
	state.closed.Store(true)
	callbacks := state.onCommit
	state.onCommit = nil
	state.mu.Unlock()
	eventErr := emitEvent(ctx, db, &Event{Name: AfterCommit, Operation: "commit"})
	for _, callback := range callbacks {
		callback()
	}
	return eventErr
}

// Rollback rolls back the current transaction or nested savepoint.
func (db *DB) Rollback(ctx context.Context) error {
	state := db.txState()
	if state == nil {
		return nil
	}
	if state.closed.Load() {
		return nil
	}

	if state.depth > 0 {
		spName := state.savepoint
		if spName == "" {
			spName = savepointName(uint64(state.depth))
		}
		rbCtx, cancel := rollbackContext(ctx)
		defer cancel()
		if _, err := state.tx.ExecContext(rbCtx, "rollback to savepoint "+spName); err != nil {
			// Fail closed if the server cannot confirm the savepoint rollback.
			// All levels share one sql.Tx, so no ancestor can commit this work.
			return errors.Join(translateTxError(db, err), state.tx.Rollback())
		}
		state.mu.Lock()
		state.closed.Store(true)
		state.onCommit = nil
		state.mu.Unlock()
		return emitEvent(rbCtx, db, &Event{Name: AfterRollback, Operation: "rollback"})
	}
	if err := state.tx.Rollback(); err != nil {
		return translateTxError(db, err)
	}
	state.mu.Lock()
	state.closed.Store(true)
	state.onCommit = nil
	state.mu.Unlock()
	rbCtx, cancel := rollbackContext(ctx)
	defer cancel()
	return emitEvent(rbCtx, db, &Event{Name: AfterRollback, Operation: "rollback"})
}

// Savepoint represents a manually controlled transaction savepoint.
type Savepoint struct {
	db        *DB
	name      string
	closed    bool
	callbacks int
}

// Savepoint creates a savepoint on the current transaction.
func (db *DB) Savepoint(ctx context.Context) (*Savepoint, error) {
	state := db.txState()
	if state == nil || state.tx == nil || state.closed.Load() {
		return nil, &Error{Op: "savepoint", Kind: ErrTransactionRequired}
	}
	if state.spSeq == nil {
		state.spSeq = &atomic.Uint64{}
	}
	name := savepointName(state.spSeq.Add(1))
	if _, err := state.tx.ExecContext(ctx, "savepoint "+name); err != nil {
		return nil, translateTxError(db, err)
	}
	state.mu.Lock()
	cbCount := len(state.onCommit)
	state.mu.Unlock()
	return &Savepoint{db: db, name: name, callbacks: cbCount}, nil
}

// Rollback rolls back to the savepoint.
func (savepoint *Savepoint) Rollback(ctx context.Context) error {
	if savepoint == nil || savepoint.db == nil || savepoint.closed {
		return nil
	}
	state := savepoint.db.txState()
	if state == nil || state.tx == nil || state.closed.Load() {
		return &Error{Op: "savepoint.rollback", Kind: ErrTransactionRequired}
	}
	rbCtx, cancel := rollbackContext(ctx)
	defer cancel()
	_, err := state.tx.ExecContext(rbCtx, "rollback to savepoint "+savepoint.name)
	if err != nil {
		return translateTxError(savepoint.db, err)
	}
	state.mu.Lock()
	state.onCommit = state.onCommit[:min(savepoint.callbacks, len(state.onCommit))]
	state.mu.Unlock()
	savepoint.closed = true
	return nil
}

// Release releases the savepoint.
func (savepoint *Savepoint) Release(ctx context.Context) error {
	if savepoint == nil || savepoint.db == nil || savepoint.closed {
		return nil
	}
	state := savepoint.db.txState()
	if state == nil || state.tx == nil || state.closed.Load() {
		return &Error{Op: "savepoint.release", Kind: ErrTransactionRequired}
	}
	_, err := state.tx.ExecContext(ctx, "release savepoint "+savepoint.name)
	if err != nil {
		return translateTxError(savepoint.db, err)
	}
	savepoint.closed = true
	return nil
}

func (db *DB) txState() *txState {
	if db == nil {
		return nil
	}
	return db.session.tx
}

func applyTxOptions(options []TxOption) txOptions {
	resolved := txOptions{}
	for _, option := range options {
		if option != nil {
			option.applyTxOption(&resolved)
		}
	}
	return resolved
}

func txOptionsAsOption(sqlOptions sql.TxOptions) TxOption {
	return txOptionFunc(func(options *txOptions) {
		options.sqlOptions = sqlOptions
	})
}

func savepointName(seq uint64) string {
	return fmt.Sprintf("oro_sp_%d", seq)
}

const rollbackTimeout = 5 * time.Second

func rollbackContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		return context.WithTimeout(context.Background(), rollbackTimeout)
	}
	if ctx.Err() == nil {
		return ctx, func() {}
	}
	return context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
}

func isRetryableTransactionError(err error) bool {
	return errors.Is(err, ErrDeadlock) || errors.Is(err, ErrSerializationFailure)
}

func waitRetryBackoff(ctx context.Context, db *DB, attempt int) error {
	if db == nil || db.runtime == nil || db.runtime.Config.Retry.Backoff == nil {
		return nil
	}
	duration := db.runtime.Config.Retry.Backoff(attempt)
	if duration <= 0 {
		return nil
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func translateTxError(db *DB, err error) error {
	if err == nil {
		return nil
	}
	state := db.txState()
	if state == nil || state.connection == "" {
		return err
	}
	conn, connErr := connectionForQuery(db, state.connection)
	if connErr != nil {
		return err
	}
	return conn.Driver.TranslateError(err)
}
