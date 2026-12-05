package oro_test

import (
	"context"
	"errors"
	"testing"

	"github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
	_ "modernc.org/sqlite"
)

func TestSQLHandleAndDialectExposeConfiguredPrimary(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{Connections: map[string]oro.ConnectionConfig{"default": {Driver: sqlite.Open(":memory:")}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(ctx) })

	sqlDB, err := db.SQLDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	dialect, err := db.Dialect()
	if err != nil || dialect.Name() != "sqlite" {
		t.Fatalf("dialect = %v, err = %v", dialect, err)
	}
	if err := db.Transaction(ctx, func(tx *oro.DB) error {
		if _, err := tx.SQLDB(); !errors.Is(err, oro.ErrUnsupported) {
			t.Fatalf("transaction SQL handle error = %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
