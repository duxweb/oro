package oro

import (
	"database/sql"
	"reflect"
	"testing"
)

func TestSQLCacheEscapeAndPgJSONPath(t *testing.T) {
	// condition.Escape must produce a distinct SQL cache shape.
	_, shapeNoEsc, ok1 := simpleConditionArgs("sqlite", Condition{Field: "name", Op: "like", Value: "%a%"})
	_, shapeWithEsc, ok2 := simpleConditionArgs("sqlite", Condition{Field: "name", Op: "like", Value: "%a%", Escape: `\`})
	if !ok1 || !ok2 {
		t.Fatalf("expected both conditions cacheable, got ok1=%v ok2=%v", ok1, ok2)
	}
	if shapeNoEsc == shapeWithEsc {
		t.Fatalf("expected distinct cache shapes for Escape, both were %q", shapeNoEsc)
	}

	// PG JSON path escaping in sql_cache must match pgsql dialect escaping.
	got := simpleJSONPath("pgsql", []string{"normal", `a,b`, `quote"x`, `back\slash`, "null", "has space", ""})
	want := `{normal,"a,b","quote\"x","back\\slash","null","has space",""}`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAssignValueNilResetsScannerAndNull(t *testing.T) {
	s := sql.NullString{String: "old", Valid: true}
	if err := assignValueInLocation(reflect.ValueOf(&s).Elem(), nil, nil); err != nil {
		t.Fatal(err)
	}
	if s.Valid || s.String != "" {
		t.Fatalf("expected sql.NullString reset on nil in mapper, got %+v", s)
	}

	s2 := sql.NullString{String: "old", Valid: true}
	if err := assignScannedModelValue(reflect.ValueOf(&s2).Elem(), nil, modelColumnMapper{}, nil); err != nil {
		t.Fatal(err)
	}
	if s2.Valid || s2.String != "" {
		t.Fatalf("expected sql.NullString reset on nil in model_scan, got %+v", s2)
	}

	n := Null[string]{Value: "stale", Valid: true}
	if err := assignScannedModelValue(reflect.ValueOf(&n).Elem(), nil, modelColumnMapper{}, nil); err != nil {
		t.Fatal(err)
	}
	if n.Valid || n.Value != "" {
		t.Fatalf("expected Null[string] reset on nil in model_scan, got %+v", n)
	}
}
