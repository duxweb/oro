package oro_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	oro "github.com/duxweb/oro"
)

func TestLoadByKeysScopeProjectionAndBatches(t *testing.T) {
	db, ctx := openIterTestDB(t)
	q := db.Use[iterItem]().Where("Status", "active").OrWhere("Status", "featured").
		Select("ID", "Name")
	keys := []string{"item-1", "item-1", "item-4", "tenant2-item"}
	for i := 0; i < 31000; i++ {
		keys = append(keys, "missing-"+strconv.Itoa(i))
	}
	keys = append(keys, "item-7")
	calls := 0
	got, err := q.LoadByKeys(ctx, "Name", keys, func(r *iterItem) string { calls++; return r.Name })
	if err != nil || len(got) != 2 || calls != 2 || !got["item-7"].Hooked || got["item-1"].ID == 0 || got["item-1"].Status != "" {
		t.Fatalf("results=%+v calls=%d err=%v", got, calls, err)
	}
	rows, err := q.Get(ctx)
	if err != nil || len(rows) != 6 {
		t.Fatalf("query mutated: rows=%d err=%v", len(rows), err)
	}
	byID, err := q.LoadByKeys(ctx, "ID", []uint64{got["item-7"].ID}, func(r *iterItem) uint64 { return r.ID })
	if err != nil || len(byID) != 1 || byID[got["item-7"].ID].Name != "item-7" {
		t.Fatalf("id lookup: %v, %v", byID, err)
	}
}

func TestLoadByKeysEmptyAndInvalid(t *testing.T) {
	db, ctx := openIterTestDB(t)
	q := db.Use[iterItem]()
	id := func(r *iterItem) uint64 { return r.ID }
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	empty, err := q.LoadByKeys(canceled, "ID", nil, id)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty result: %v, %v", empty, err)
	}
	if _, err := q.LoadByKeys(canceled, "ID", []uint64{1}, id); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, test := range []*oro.ModelQuery[iterItem]{q.Limit(1), q.Offset(5), q.Select("Name"), q.GroupBy("ID"), q.CacheKey("all")} {
		if _, err := test.LoadByKeys(ctx, "ID", []uint64{1}, id); !errors.Is(err, oro.ErrInvalidQuery) {
			t.Fatalf("invalid query: %v", err)
		}
	}
	if _, err := q.LoadByKeys(ctx, "Unknown", []uint64{1}, id); !errors.Is(err, oro.ErrUnknownField) {
		t.Fatal(err)
	}
}
