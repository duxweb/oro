// Package unicodefold registers modernc SQLite and enables Unicode simple
// case folding for Oro ILike predicates on the default sqlite.Open driver.
// Import it for its side effects in place of a blank modernc.org/sqlite import.
package unicodefold

import (
	"database/sql/driver"
	"strings"
	"unicode"

	"github.com/duxweb/oro/driver/sqlite/internal/fold"
	"modernc.org/sqlite"
)

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("oro_unicode_fold", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		switch value := args[0].(type) {
		case string:
			return strings.Map(canonical, value), nil
		case []byte:
			return strings.Map(canonical, string(value)), nil
		default:
			return value, nil
		}
	})
	fold.Registered = true
}

// Pick the smallest rune in each case-equivalence class. LIKE metacharacters
// and the escape character are unchanged.
func canonical(r rune) rune {
	for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
		if next < r {
			return next
		}
	}
	return r
}
