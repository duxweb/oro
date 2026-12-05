package oro

import (
	"context"
	"testing"
)

type recordingNonReturningExecutor struct {
	queries []CompiledSQL
	rows    []Map
}

func (exec *recordingNonReturningExecutor) Query(_ context.Context, _ ExecContext, sql CompiledSQL) (*RowsResult, error) {
	exec.queries = append(exec.queries, sql)
	return &RowsResult{Rows: exec.rows}, nil
}

func (exec *recordingNonReturningExecutor) Exec(_ context.Context, _ ExecContext, _ CompiledSQL) (ExecResult, error) {
	return ExecResult{
		RowsAffected:    1,
		LastInsertID:    0,
		HasLastInsertID: true,
	}, nil
}

func TestUpsertLookupConditionsExplicitPrimaryAndLastInsertID(t *testing.T) {
	t.Run("explicit string primary key wins over zero LastInsertID", func(t *testing.T) {
		conditions, err := upsertLookupConditions(
			WriteSpec{
				Table:  "system_sessions",
				Values: []Map{{"token_hash": "8f3cabc", "admin_id": uint64(1)}},
			},
			[]string{"token_hash"},
			ExecResult{RowsAffected: 1, LastInsertID: 0, HasLastInsertID: true},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(conditions) != 1 || conditions[0].Field != "token_hash" || conditions[0].Value != "8f3cabc" {
			t.Fatalf("conditions = %#v, want token_hash = 8f3cabc", conditions)
		}
	})

	t.Run("conflict column lookup wins when LastInsertID is zero", func(t *testing.T) {
		conditions, err := upsertLookupConditions(
			WriteSpec{
				Table:    "users",
				Values:   []Map{{"email": "a@example.com"}},
				Conflict: ConflictSpec{Columns: []string{"email"}},
			},
			[]string{"id"},
			ExecResult{RowsAffected: 1, LastInsertID: 0, HasLastInsertID: true},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(conditions) != 1 || conditions[0].Field != "email" || conditions[0].Value != "a@example.com" {
			t.Fatalf("conditions = %#v, want email = a@example.com", conditions)
		}
	})

	t.Run("auto-increment lookup uses positive LastInsertID when primary omitted", func(t *testing.T) {
		conditions, err := upsertLookupConditions(
			WriteSpec{
				Table:    "users",
				Values:   []Map{{"name": "alice"}},
				Conflict: ConflictSpec{Columns: []string{"email"}},
			},
			[]string{"id"},
			ExecResult{RowsAffected: 1, LastInsertID: 42, HasLastInsertID: true},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(conditions) != 1 || conditions[0].Field != "id" || conditions[0].Value != int64(42) {
			t.Fatalf("conditions = %#v, want id = 42", conditions)
		}
	})
}

func TestCreateRowsWithoutReturningPreservesExplicitPrimaryKey(t *testing.T) {
	ctx := context.Background()
	db, err := Open(Config{
		Connections: map[string]ConnectionConfig{
			"default": {Driver: fakeDriver{}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	exec := &recordingNonReturningExecutor{
		rows: []Map{{"token_hash": "8f3cabc123", "admin_id": uint64(1)}},
	}
	db.runtime.Executor = exec

	conn, err := connectionForQuery(db, "")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := createRowsWithoutReturning(ctx, db, conn, WriteSpec{
		Table:   "system_sessions",
		Primary: []string{"token_hash"},
		Values:  []Map{{"token_hash": "8f3cabc123", "admin_id": uint64(1)}},
	}, CompiledSQL{SQL: "insert into system_sessions (token_hash, admin_id) values (?, ?)"})
	if err != nil {
		t.Fatalf("createRowsWithoutReturning error: %v", err)
	}
	if len(rows) != 1 || rows[0]["token_hash"] != "8f3cabc123" {
		t.Fatalf("rows = %#v, want token_hash 8f3cabc123", rows)
	}
	if len(exec.queries) != 1 || len(exec.queries[0].Args) != 1 || exec.queries[0].Args[0] != "8f3cabc123" {
		t.Fatalf("follow-up query = %#v, want args [8f3cabc123]", exec.queries)
	}
}

func TestCreatedPrimaryValuesIgnoresZeroLastInsertID(t *testing.T) {
	conn := &Connection{Dialect: fakeDialect{}}
	if _, err := createdPrimaryValues(conn, []Map{{"name": "a"}}, "id", ExecResult{RowsAffected: 1, LastInsertID: 0, HasLastInsertID: true}); err == nil {
		t.Fatal("expected error when primary omitted and LastInsertID is zero")
	}
	ids, err := createdPrimaryValues(conn, []Map{{"name": "a"}}, "id", ExecResult{RowsAffected: 1, LastInsertID: 42, HasLastInsertID: true})
	if err != nil || len(ids) != 1 || ids[0] != int64(42) {
		t.Fatalf("ids = %#v, err = %v, want [42]", ids, err)
	}
}
