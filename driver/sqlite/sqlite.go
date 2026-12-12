package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite/internal/fold"
)

type driver struct {
	config driverConfig
}

func Open(dsn string, options ...Option) oro.Driver {
	config := driverConfig{driverName: "sqlite", dsn: dsn, owned: true}
	for _, option := range options {
		option(&config)
	}
	return driver{config: config}
}

func Wrap(db *sql.DB, options ...Option) oro.Driver {
	config := driverConfig{db: db, owned: false}
	for _, option := range options {
		option(&config)
	}
	return driver{config: config}
}

func (driver driver) Name() string {
	return "sqlite"
}

func (driver driver) Open(ctx context.Context) (*sql.DB, error) {
	if driver.config.db != nil {
		return driver.config.db, nil
	}
	return sql.Open(driver.config.driverName, driver.config.dsn)
}

func (driver driver) Dialect() oro.Dialect {
	return dialect{disableReturning: driver.config.disableReturning, unicodeFold: driver.config.driverName == "sqlite" && fold.Registered}
}

func (driver driver) Inspector(db *sql.DB) oro.Inspector {
	return inspector{db: db}
}

func (driver driver) TranslateError(err error) error {
	if err == nil {
		return nil
	}
	kind := classifySQLiteError(err)
	if ormErr := new(oro.Error); errors.As(err, &ormErr) {
		if kind == nil {
			return err
		}
		translated := *ormErr
		translated.Kind = kind
		return &translated
	}
	if kind == nil {
		kind = err
	}
	return &oro.Error{Op: "sqlite", Kind: kind, Cause: err}
}

func classifySQLiteError(err error) error {
	type sqliteCoder interface {
		Code() int
	}
	var coder sqliteCoder
	if errors.As(err, &coder) {
		code := coder.Code()
		switch code {
		case 2067, 1555: // SQLITE_CONSTRAINT_UNIQUE, SQLITE_CONSTRAINT_PRIMARYKEY
			return oro.ErrConflict
		case 5, 6: // SQLITE_BUSY, SQLITE_LOCKED
			return oro.ErrDeadlock
		default:
			switch code & 0xff {
			case 5, 6: // extended SQLITE_BUSY_* / SQLITE_LOCKED_*
				return oro.ErrDeadlock
			case 19: // SQLITE_CONSTRAINT_*
				return oro.ErrConstraint
			}
		}
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "unique constraint failed"),
		strings.Contains(msg, "primary key constraint failed"):
		return oro.ErrConflict
	case strings.Contains(msg, "constraint failed"),
		strings.Contains(msg, "foreign key constraint"),
		strings.Contains(msg, "not null constraint"),
		strings.Contains(msg, "check constraint"):
		return oro.ErrConstraint
	case strings.Contains(msg, "database is locked"),
		strings.Contains(msg, "database table is locked"),
		strings.Contains(msg, "sqlite_busy"),
		strings.Contains(msg, "sqlite_locked"):
		return oro.ErrDeadlock
	default:
		return nil
	}
}

func (driver driver) Owned() bool {
	return driver.config.owned
}
