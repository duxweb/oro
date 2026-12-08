package oro

import "testing"

func TestBuildCursorTupleConditionDialectNullOrdering(t *testing.T) {
	// PostgreSQL: ASC is NULLS LAST -> after non-null v, both (col > v OR col IS NULL) follow;
	// after NULL in ASC, nothing strictly follows NULL on col0 so branch 0 is omitted and only (col0 IS NULL AND id > lastID) remains.
	pgNonNullAsc := buildCursorTupleCondition([]string{"score", "id"}, []bool{false, false}, []any{10, 5}, "pgsql")
	if pgNonNullAsc.Op != "group" || len(pgNonNullAsc.Conditions) != 2 {
		t.Fatalf("expected 2 branches for pgsql non-null ASC, got %#v", pgNonNullAsc)
	}
	if pgNonNullAsc.Conditions[0].Op != "group" || len(pgNonNullAsc.Conditions[0].Conditions) != 2 || pgNonNullAsc.Conditions[0].Conditions[1].Op != "is null" {
		t.Fatalf("expected (score > 10 OR score IS NULL) for pgsql ASC, got %#v", pgNonNullAsc.Conditions[0])
	}

	pgNullAsc := buildCursorTupleCondition([]string{"score", "id"}, []bool{false, false}, []any{nil, 5}, "pgsql")
	if pgNullAsc.Op != "group" || len(pgNullAsc.Conditions) != 2 || pgNullAsc.Conditions[0].Op != "is null" || pgNullAsc.Conditions[1].Op != "group" || pgNullAsc.Conditions[1].Conditions[0].Field != "id" {
		t.Fatalf("expected single (score IS NULL AND (id > 5 OR id IS NULL)) branch for pgsql NULL ASC, got %#v", pgNullAsc)
	}

	// PostgreSQL DESC is NULLS FIRST -> after NULL, all non-null values (score IS NOT NULL) follow.
	pgNullDesc := buildCursorTupleCondition([]string{"score", "id"}, []bool{true, true}, []any{nil, 5}, "pgsql")
	if pgNullDesc.Op != "group" || len(pgNullDesc.Conditions) != 2 || pgNullDesc.Conditions[0].Op != "is not null" {
		t.Fatalf("expected score IS NOT NULL branch for pgsql NULL DESC, got %#v", pgNullDesc)
	}

	// SQLite ASC is NULLS FIRST -> after NULL, score IS NOT NULL follows.
	sqliteNullAsc := buildCursorTupleCondition([]string{"score", "id"}, []bool{false, false}, []any{nil, 5}, "sqlite")
	if sqliteNullAsc.Op != "group" || len(sqliteNullAsc.Conditions) != 2 || sqliteNullAsc.Conditions[0].Op != "is not null" {
		t.Fatalf("expected score IS NOT NULL branch for sqlite NULL ASC, got %#v", sqliteNullAsc)
	}
}
