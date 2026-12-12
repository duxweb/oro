package oro_test

import (
	"context"
	"errors"
	"math"
	"testing"

	oro "github.com/duxweb/oro"
)

func TestRegressionChunkLoadsRelations(t *testing.T) {
	db, ctx := openIterTestDB(t)
	q := db.Use[iterItem]().With("Category")
	for batch, err := range q.ChunkSeq(ctx, 2) {
		if err != nil {
			t.Fatal(err)
		}
		cat, err := batch[0].Category().One[iterCategory]()
		if err != nil || cat == nil || cat.Title != "books" {
			t.Fatalf("ChunkSeq control: category=%v err=%v", cat, err)
		}
		break
	}
	err := q.Chunk(ctx, 2, func(batch []*iterItem) error {
		cat, err := batch[0].Category().One[iterCategory]()
		if err != nil || cat == nil || cat.Title != "books" {
			t.Fatalf("Chunk: category=%v err=%v", cat, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = q.Each(ctx, func(item *iterItem) error {
		category, err := item.Category().One[iterCategory]()
		if err != nil || category == nil || category.Title != "books" {
			t.Fatalf("Each: category=%v err=%v", category, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRegressionPageOverflow(t *testing.T) {
	db, ctx := openIterTestDB(t)
	q := db.Use[iterItem]().OrderBy("ID")
	page := math.MaxInt/2 + 2
	p, err := q.Paginate(4).Page(ctx, page)
	if err == nil && len(p.Items) > 0 {
		t.Fatalf("page=%d returned %d records starting at ID=%d", page, len(p.Items), p.Items[0].ID)
	}
	if !errors.Is(err, oro.ErrInvalidArgument) {
		t.Fatalf("expected invalid argument, got %v", err)
	}
}

func TestRegressionLargeLimit(t *testing.T) {
	db, ctx := openIterTestDB(t)
	defer func() {
		if v := recover(); v != nil {
			t.Fatalf("large limit panic: %v", v)
		}
	}()
	items, err := db.Use[iterItem]().Limit(math.MaxInt).Get(ctx)
	if err != nil && !errors.Is(err, oro.ErrInvalidArgument) {
		t.Fatal(err)
	}
	if err == nil && len(items) != 6 {
		t.Fatalf("got %d rows, expected 6", len(items))
	}
}

func TestRegressionRetryAfterCommit(t *testing.T) {
	db, ctx := openIterTestDB(t)
	if _, err := db.Raw("create table log(id integer primary key)").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	n := 0
	db.On(oro.AfterCommit, func(context.Context, *oro.Event) error {
		n++
		if n == 1 {
			return oro.ErrSerializationFailure
		}
		return nil
	})
	err := db.Transaction(ctx, func(tx *oro.DB) error {
		_, err := tx.Raw("insert into log default values").Exec(ctx)
		return err
	}, oro.TxAttempts(2))
	count, e := db.Table("log").Count(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if !errors.Is(err, oro.ErrEvent) || count != 1 || n != 1 {
		t.Fatalf("transaction error=%v, commit events=%d, committed rows=%d, expected one", err, n, count)
	}
}

func TestRegressionNestedCancellation(t *testing.T) {
	db, ctx := openIterTestDB(t)
	if _, err := db.Raw("create table log(id integer primary key)").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	var childErr error
	err := db.Transaction(ctx, func(tx *oro.DB) error {
		child, cancel := context.WithCancel(ctx)
		defer cancel()
		childErr = tx.Transaction(child, func(nested *oro.DB) error {
			_, err := nested.Raw("insert into log default values").Exec(child)
			cancel()
			return err
		})
		return nil
	})
	count, e := db.Table("log").Count(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if childErr == nil || count != 0 || err != nil {
		t.Fatalf("outer error=%v, inner error=%v, committed rows=%d, expected zero", err, childErr, count)
	}
}

// Simulate a server losing a savepoint. A caller handling the child's error
// must still be unable to commit the uncertain transaction.
func TestLostSavepointAbortsParent(t *testing.T) {
	db, ctx := openIterTestDB(t)
	if _, err := db.Raw("create table log(id integer primary key)").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	err := db.Transaction(ctx, func(tx *oro.DB) error {
		childErr := tx.Transaction(ctx, func(nested *oro.DB) error {
			if _, err := nested.Raw("insert into log default values").Exec(ctx); err != nil {
				return err
			}
			_, err := nested.Raw("release savepoint oro_sp_1").Exec(ctx)
			return err
		})
		if childErr == nil {
			t.Fatal("expected missing savepoint error")
		}
		return nil
	})
	if err == nil {
		t.Fatal("parent committed after rollback failed")
	}
	n, err := db.Table("log").Count(ctx)
	if err != nil || n != 0 {
		t.Fatalf("committed=%d err=%v", n, err)
	}
}
