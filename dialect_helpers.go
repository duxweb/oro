package oro

import "strings"

const (
	// DialectSQLite is the canonical Dialect.Name() returned by the SQLite driver.
	DialectSQLite = "sqlite"
	// DialectMySQL is the canonical Dialect.Name() returned by the MySQL driver.
	DialectMySQL = "mysql"
	// DialectPgSQL is the canonical Dialect.Name() returned by the PostgreSQL driver.
	DialectPgSQL = "pgsql"
)

// NormalizeDialectName maps common database driver/dialect aliases to Oro's
// canonical dialect names (DialectSQLite, DialectMySQL, DialectPgSQL).
func NormalizeDialectName(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "sqlite", "sqlite3":
		return DialectSQLite
	case "mysql", "mariadb":
		return DialectMySQL
	case "pgsql", "postgres", "postgresql":
		return DialectPgSQL
	default:
		return strings.ToLower(strings.TrimSpace(name))
	}
}

// IsSQLite reports whether name refers to the SQLite dialect family.
func IsSQLite(name string) bool {
	return NormalizeDialectName(name) == DialectSQLite
}

// IsMySQL reports whether name refers to the MySQL/MariaDB dialect family.
func IsMySQL(name string) bool {
	return NormalizeDialectName(name) == DialectMySQL
}

// IsPostgres reports whether name refers to the PostgreSQL dialect family.
func IsPostgres(name string) bool {
	return NormalizeDialectName(name) == DialectPgSQL
}
