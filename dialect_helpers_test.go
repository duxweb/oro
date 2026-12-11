package oro

import "testing"

func TestDialectHelpers(t *testing.T) {
	cases := []struct {
		in       string
		want     string
		sqlite   bool
		mysql    bool
		postgres bool
	}{
		{"sqlite", DialectSQLite, true, false, false},
		{"sqlite3", DialectSQLite, true, false, false},
		{" SQLite3 ", DialectSQLite, true, false, false},
		{"mysql", DialectMySQL, false, true, false},
		{"mariadb", DialectMySQL, false, true, false},
		{"pgsql", DialectPgSQL, false, false, true},
		{"postgres", DialectPgSQL, false, false, true},
		{"postgresql", DialectPgSQL, false, false, true},
		{"PostgreSQL", DialectPgSQL, false, false, true},
		{"oracle", "oracle", false, false, false},
	}
	for _, tc := range cases {
		if got := NormalizeDialectName(tc.in); got != tc.want {
			t.Fatalf("NormalizeDialectName(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if IsSQLite(tc.in) != tc.sqlite || IsMySQL(tc.in) != tc.mysql || IsPostgres(tc.in) != tc.postgres {
			t.Fatalf("flags mismatch for %q: sqlite=%v mysql=%v postgres=%v", tc.in, IsSQLite(tc.in), IsMySQL(tc.in), IsPostgres(tc.in))
		}
	}
}
