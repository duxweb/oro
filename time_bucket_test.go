package oro

import (
	"strings"
	"testing"
)

func TestTimeBucketSQL(t *testing.T) {
	for _, item := range []struct{ driver, unit, want string }{
		{"sqlite3", "week", "'-6 days', 'weekday 1'"},
		{"mysql", "hour", "%Y-%m-%d %H:00"},
		{"postgres", "month", "date_trunc('month'"},
		{"sqlite", "month", "%Y-%m-01"},
		{"pgsql", "hour", "HH24:MI"},
	} {
		got, err := Time("created_at").BucketSQL(item.driver, item.unit, TimeBucketOptions{})
		if err != nil || !strings.Contains(got, item.want) {
			t.Fatalf("%+v: %q, %v", item, got, err)
		}
	}
	for _, item := range []struct{ driver, want string }{{"mariadb", "CONVERT_TZ("}, {"pgsql", "AT TIME ZONE 'UTC'"}, {"sqlite", "COALESCE("}} {
		got, err := Time("created_at").BucketSQL(item.driver, "hour", TimeBucketOptions{UTC: true, Compact: true})
		if err != nil || !strings.Contains(got, item.want) || strings.Contains(got, "%H:00") || strings.Contains(got, "HH24:MI") {
			t.Fatalf("%+v: %q, %v", item, got, err)
		}
	}
	for _, item := range [][3]string{{"created_at, id", "pgsql", "day"}, {"created_at", "unknown", "hour"}, {"created_at", "mysql", "invalid"}} {
		if _, err := Time(item[0]).BucketSQL(item[1], item[2], TimeBucketOptions{}); err == nil {
			t.Fatalf("accepted %v", item)
		}
	}
}
