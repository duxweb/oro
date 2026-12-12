package oro

import (
	"fmt"
	"regexp"
)

// TimeBucketOptions controls the timezone and text format of a SQL bucket.
type TimeBucketOptions struct {
	// UTC normalizes timestamp values before grouping. The default uses the
	// database session timezone (the stored wall time for SQLite).
	UTC bool
	// Compact omits the fixed :00 on hours and -01 on months.
	Compact bool
}

var bucketColumn = regexp.MustCompile("^(?:[A-Za-z_][A-Za-z0-9_]*|\"[A-Za-z_][A-Za-z0-9_]*\"|`[A-Za-z_][A-Za-z0-9_]*`)$")

// BucketSQL returns a SQL expression for the start of an hour, day, ISO week
// or month. The field must be a single physical column, optionally quoted.
// Use the expression for projections, not for filtering a range of timestamps.
func (expr TimeExpr) BucketSQL(driver, unit string, opts TimeBucketOptions) (string, error) {
	col := expr.field
	if !bucketColumn.MatchString(col) {
		return "", fmt.Errorf("oro: invalid time bucket column %q", col)
	}
	format, pgFormat := "%Y-%m-%d", "YYYY-MM-DD"
	switch unit {
	case "hour":
		format, pgFormat = "%Y-%m-%d %H", "YYYY-MM-DD HH24"
		if !opts.Compact {
			format += ":00"
			pgFormat += ":MI"
		}
	case "month":
		if opts.Compact {
			format, pgFormat = "%Y-%m", "YYYY-MM"
		} else {
			format = "%Y-%m-01"
		}
	case "day", "week":
	default:
		return "", fmt.Errorf("oro: unsupported time bucket %q", unit)
	}
	switch NormalizeDialectName(driver) {
	case DialectSQLite:
		// Modernc timestamps may include a Go timezone suffix.
		value := "substr(" + col + ", 1, 19)"
		if opts.UTC {
			value = "COALESCE(datetime(" + col + "), datetime(" + value + "))"
		}
		if unit == "week" {
			return "date(" + value + ", '-6 days', 'weekday 1')", nil
		}
		return "strftime('" + format + "', " + value + ")", nil
	case DialectPgSQL:
		if opts.UTC {
			col += " AT TIME ZONE 'UTC'"
		}
		return "to_char(date_trunc('" + unit + "', " + col + "), '" + pgFormat + "')", nil
	case DialectMySQL:
		if opts.UTC {
			col = "IFNULL(CONVERT_TZ(" + col + ", @@session.time_zone, '+00:00'), " + col + ")"
		}
		if unit == "week" {
			col = "DATE_SUB(DATE(" + col + "), INTERVAL WEEKDAY(" + col + ") DAY)"
		}
		return "DATE_FORMAT(" + col + ", '" + format + "')", nil
	default:
		return "", fmt.Errorf("oro: unsupported time bucket dialect %q", driver)
	}
}
