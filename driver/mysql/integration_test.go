package mysql_test

import (
	"os"
	"testing"

	"github.com/duxweb/oro/driver/internal/integrationtest"
	"github.com/duxweb/oro/driver/mysql"
	_ "github.com/go-sql-driver/mysql"
)

func TestMySQLIntegrationEntry(t *testing.T) {
	dsn := os.Getenv("ORO_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set ORO_MYSQL_DSN to a disposable integration database")
	}

	integrationtest.RunSmoke(t, integrationtest.DriverCase{
		Name:   "mysql",
		Driver: mysql.Open(dsn),
	})
}
