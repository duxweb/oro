package oro

import (
	"database/sql"
	"errors"
)

// SQLDB returns the primary database/sql pool for this query session.
// The returned pool is owned and closed by Oro.
func (db *DB) SQLDB() (*sql.DB, error) {
	connection, err := db.connection()
	if err != nil {
		return nil, err
	}
	if db.txState() != nil {
		return nil, &Error{Op: "sql.handle", Kind: ErrUnsupported, Field: "transaction"}
	}
	if connection.Primary == nil {
		return nil, errors.New("oro: primary SQL pool is unavailable")
	}
	return connection.Primary, nil
}

// Dialect returns the SQL dialect selected by this query session.
func (db *DB) Dialect() (Dialect, error) {
	connection, err := db.connection()
	if err != nil {
		return nil, err
	}
	if connection.Dialect == nil {
		return nil, errors.New("oro: SQL dialect is unavailable")
	}
	return connection.Dialect, nil
}

func (db *DB) connection() (*Connection, error) {
	if db == nil || db.runtime == nil || db.runtime.Conns == nil {
		return nil, &Error{Op: "sql.handle", Kind: ErrInvalidArgument}
	}
	name := db.session.connection
	if name == "" {
		name = db.runtime.Config.defaultConnectionName()
	}
	return db.runtime.Conns.Get(name)
}
