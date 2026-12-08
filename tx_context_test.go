package oro_test

import (
	"context"
	"errors"
	"testing"

	oro "github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
)

type txCtxItem struct {
	oro.Model
	Name  string
	Value int
}

func (txCtxItem) Define(s *oro.SchemaBuilder) {
	s.Table("tx_ctx_items")
	s.Field("Name").String()
	s.Field("Value").Int()
}

func openTxContextTestDB(t *testing.T) (*oro.DB, context.Context) {
	t.Helper()
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(ctx) })
	if err := db.Register(txCtxItem{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	return db, ctx
}

func TestTxContextCommitAndRollback(t *testing.T) {
	db, ctx := openTxContextTestDB(t)

	// Commit path: ModelQuery Create, CreateMany, Update, Find, First, Get, Count, Delete
	err := db.TransactionContext(ctx, func(txCtx context.Context) error {
		if oro.TxFromContext(txCtx, db) == nil {
			t.Fatal("expected active tx in context")
		}
		created, err := db.Use[txCtxItem]().Create(txCtx, &txCtxItem{Name: "alpha", Value: 10})
		if err != nil {
			return err
		}
		if _, err := db.Use[txCtxItem]().CreateMany(txCtx, []*txCtxItem{
			{Name: "beta", Value: 20},
			{Name: "gamma", Value: 30},
		}); err != nil {
			return err
		}
		if _, err := db.Use[txCtxItem]().Where("ID", created.ID).Update(txCtx, oro.Map{"Value": 15}); err != nil {
			return err
		}
		found, err := db.Use[txCtxItem]().Find(txCtx, created.ID)
		if err != nil || found == nil || found.Value != 15 {
			t.Fatalf("unexpected found inside tx: %#v err=%v", found, err)
		}
		first, err := db.Use[txCtxItem]().OrderBy("ID").First(txCtx)
		if err != nil || first == nil || first.Name != "alpha" {
			t.Fatalf("unexpected first inside tx: %#v err=%v", first, err)
		}
		all, err := db.Use[txCtxItem]().Get(txCtx)
		if err != nil || len(all) != 3 {
			t.Fatalf("unexpected get inside tx: len=%d err=%v", len(all), err)
		}
		cnt, err := db.Use[txCtxItem]().Count(txCtx)
		if err != nil || cnt != 3 {
			t.Fatalf("unexpected count inside tx: %d err=%v", cnt, err)
		}
		if _, err := db.Use[txCtxItem]().Where("Name", "gamma").Delete(txCtx); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("TransactionContext commit failed: %v", err)
	}
	cnt, err := db.Use[txCtxItem]().Count(ctx)
	if err != nil || cnt != 2 {
		t.Fatalf("expected 2 committed rows, got %d err=%v", cnt, err)
	}

	// Rollback path on error
	sentinel := errors.New("abort tx")
	err = db.TransactionContext(ctx, func(txCtx context.Context) error {
		if _, err := db.Use[txCtxItem]().Create(txCtx, &txCtxItem{Name: "rolled-back", Value: 99}); err != nil {
			return err
		}
		if _, err := db.Table("tx_ctx_items").Create(txCtx, oro.Map{"name": "table-rolled-back", "value": 88}); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}
	cnt, err = db.Use[txCtxItem]().Count(ctx)
	if err != nil || cnt != 2 {
		t.Fatalf("expected rollback to keep 2 rows, got %d err=%v", cnt, err)
	}
}

func TestTxContextTableQueryOperations(t *testing.T) {
	db, ctx := openTxContextTestDB(t)

	err := db.TransactionContext(ctx, func(txCtx context.Context) error {
		if _, err := db.Table("tx_ctx_items").Create(txCtx, oro.Map{"name": "t1", "value": 1}); err != nil {
			return err
		}
		if _, err := db.Table("tx_ctx_items").Create(txCtx, oro.Map{"name": "t2", "value": 2}); err != nil {
			return err
		}
		if _, err := db.Table("tx_ctx_items").Where("name", "t1").Update(txCtx, oro.Map{"value": 11}); err != nil {
			return err
		}
		rows, err := db.Table("tx_ctx_items").OrderBy("id").Get(txCtx)
		if err != nil || len(rows) != 2 {
			t.Fatalf("unexpected table rows: %#v err=%v", rows, err)
		}
		if _, err := db.Table("tx_ctx_items").Where("name", "t2").Delete(txCtx); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Table("tx_ctx_items").Get(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("expected 1 committed table row, got %d err=%v", len(rows), err)
	}
}

func TestTxContextNestedSavepoint(t *testing.T) {
	db, ctx := openTxContextTestDB(t)

	err := db.TransactionContext(ctx, func(outerCtx context.Context) error {
		if _, err := db.Use[txCtxItem]().Create(outerCtx, &txCtxItem{Name: "outer", Value: 1}); err != nil {
			return err
		}
		// Inner savepoint rolls back
		innerErr := db.TransactionContext(outerCtx, func(innerCtx context.Context) error {
			if _, err := db.Use[txCtxItem]().Create(innerCtx, &txCtxItem{Name: "inner-rollback", Value: 2}); err != nil {
				return err
			}
			return errors.New("rollback inner savepoint")
		})
		if innerErr == nil {
			t.Fatal("expected inner savepoint error")
		}
		// Second inner savepoint commits
		if err := db.TransactionContext(outerCtx, func(innerCtx context.Context) error {
			_, err := db.Use[txCtxItem]().Create(innerCtx, &txCtxItem{Name: "inner-commit", Value: 3})
			return err
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("outer tx failed: %v", err)
	}
	items, err := db.Use[txCtxItem]().OrderBy("ID").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Name != "outer" || items[1].Name != "inner-commit" {
		t.Fatalf("unexpected items after nested savepoint: %#v", items)
	}
}

func TestTxContextPanicRecovery(t *testing.T) {
	db, ctx := openTxContextTestDB(t)

	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected panic to be re-raised")
			}
		}()
		_ = db.TransactionContext(ctx, func(txCtx context.Context) error {
			if _, err := db.Use[txCtxItem]().Create(txCtx, &txCtxItem{Name: "panicked", Value: 1}); err != nil {
				return err
			}
			panic("boom")
		})
	}()

	cnt, err := db.Use[txCtxItem]().Count(ctx)
	if err != nil || cnt != 0 {
		t.Fatalf("expected panic rollback to leave 0 rows, got %d err=%v", cnt, err)
	}
}

func TestTxContextRuntimeIsolation(t *testing.T) {
	dbA, ctx := openTxContextTestDB(t)
	dbB, _ := openTxContextTestDB(t)

	err := dbA.TransactionContext(ctx, func(txCtxA context.Context) error {
		if oro.TxFromContext(txCtxA, dbA) == nil {
			t.Fatal("expected tx for dbA")
		}
		if oro.TxFromContext(txCtxA, dbB) != nil {
			t.Fatal("dbB must NOT see dbA's transaction")
		}
		// Write to dbA (will roll back) and dbB (commits immediately outside dbA's tx)
		if _, err := dbA.Use[txCtxItem]().Create(txCtxA, &txCtxItem{Name: "in-a", Value: 1}); err != nil {
			return err
		}
		if _, err := dbB.Use[txCtxItem]().Create(txCtxA, &txCtxItem{Name: "in-b", Value: 2}); err != nil {
			return err
		}
		return errors.New("rollback A only")
	})
	if err == nil {
		t.Fatal("expected error rolling back A")
	}

	cntA, err := dbA.Use[txCtxItem]().Count(ctx)
	if err != nil || cntA != 0 {
		t.Fatalf("expected dbA rolled back to 0 rows, got %d err=%v", cntA, err)
	}
	cntB, err := dbB.Use[txCtxItem]().Count(ctx)
	if err != nil || cntB != 1 {
		t.Fatalf("expected dbB unaffected with 1 row, got %d err=%v", cntB, err)
	}
}

func TestTxContextBackwardsCompatibleWithExplicitTransaction(t *testing.T) {
	db, ctx := openTxContextTestDB(t)

	err := db.Transaction(ctx, func(tx *oro.DB) error {
		_, err := tx.Use[txCtxItem]().Create(ctx, &txCtxItem{Name: "explicit", Value: 42})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	cnt, err := db.Use[txCtxItem]().Count(ctx)
	if err != nil || cnt != 1 {
		t.Fatalf("expected 1 row from explicit Transaction, got %d err=%v", cnt, err)
	}
}
