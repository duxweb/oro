package oro_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	oro "github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/oro/extensions/softdelete"
	"github.com/duxweb/oro/extensions/tenant"
)

type cursorGroup struct {
	oro.Model
	TenantID uint64
	Label    string
}

func (cursorGroup) Define(s *oro.SchemaBuilder) {
	s.Table("cursor_groups")
	s.Field("TenantID").Column("tenant_id").UnsignedBigInt()
	s.Tenant("TenantID")
	s.Field("Label").String()
}

type cursorEntry struct {
	oro.Model
	softdelete.SoftDeleteFields
	TenantID uint64
	GroupID  uint64
	Category string
	Score    int
	Title    string
}

func (cursorEntry) Define(s *oro.SchemaBuilder) {
	s.Table("cursor_entries")
	s.Field("TenantID").Column("tenant_id").UnsignedBigInt()
	s.Tenant("TenantID")
	softdelete.Define(s)
	s.Field("GroupID").Column("group_id").UnsignedBigInt()
	s.Field("Category").String()
	s.Field("Score").Int()
	s.Field("Title").String()
}

func (entry cursorEntry) Group() oro.Relation {
	return oro.BelongsTo(entry, "Group", "cursorGroup").
		ForeignKey("GroupID").
		ReferenceKey("ID")
}

func openCursorTestDB(t *testing.T) (*oro.DB, context.Context) {
	t.Helper()
	ctx := tenant.With(context.Background(), oro.Map{"TenantID": uint64(1)})
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
		Extensions: []oro.Extension{
			tenant.Extension(),
			softdelete.Extension(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(ctx) })
	if err := db.Register(cursorGroup{}, cursorEntry{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	grp, err := db.Use[cursorGroup]().Create(ctx, &cursorGroup{Label: "primary"})
	if err != nil {
		t.Fatal(err)
	}
	seed := []cursorEntry{
		{GroupID: grp.ID, Category: "a", Score: 100, Title: "e1"},
		{GroupID: grp.ID, Category: "a", Score: 200, Title: "e2"},
		{GroupID: grp.ID, Category: "b", Score: 200, Title: "e3"},
		{GroupID: grp.ID, Category: "b", Score: 150, Title: "e4-deleted"},
		{GroupID: grp.ID, Category: "b", Score: 100, Title: "e5"},
		{GroupID: grp.ID, Category: "c", Score: 200, Title: "e6"},
		{GroupID: grp.ID, Category: "c", Score: 50, Title: "e7"},
	}
	for i := range seed {
		created, err := db.Use[cursorEntry]().Create(ctx, &seed[i])
		if err != nil {
			t.Fatal(err)
		}
		if seed[i].Title == "e4-deleted" {
			if _, err := db.Use[cursorEntry]().Where("ID", created.ID).Delete(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Another tenant row to verify tenant isolation.
	ctx2 := tenant.With(context.Background(), oro.Map{"TenantID": uint64(2)})
	grp2, err := db.Use[cursorGroup]().Create(ctx2, &cursorGroup{Label: "other"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[cursorEntry]().Create(ctx2, &cursorEntry{
		GroupID: grp2.ID, Category: "a", Score: 999, Title: "other-tenant",
	}); err != nil {
		t.Fatal(err)
	}

	return db, ctx
}

func TestSimplePaginateNoCount(t *testing.T) {
	db, ctx := openCursorTestDB(t)

	var countSQLSeen bool
	unsub := db.On(oro.BeforeSQL, func(_ context.Context, event *oro.Event) error {
		if strings.Contains(strings.ToLower(event.SQL), "count(") {
			countSQLSeen = true
		}
		return nil
	})
	defer unsub()

	p1, err := db.Use[cursorEntry]().OrderBy("ID").SimplePaginate(ctx, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(p1.Items) != 2 || !p1.HasMore || p1.Page != 1 || p1.Size != 2 {
		t.Fatalf("unexpected page 1: %#v", p1)
	}

	p3, err := db.Use[cursorEntry]().OrderBy("ID").SimplePaginate(ctx, 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(p3.Items) != 2 || p3.HasMore {
		t.Fatalf("unexpected page 3 (exact boundary): len=%d hasMore=%v", len(p3.Items), p3.HasMore)
	}

	if countSQLSeen {
		t.Fatal("SimplePaginate must not execute COUNT(*)")
	}

	if _, err := db.Use[cursorEntry]().SimplePaginate(ctx, 0, 2); !errors.Is(err, oro.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for page=0, got %v", err)
	}
	if _, err := db.Use[cursorEntry]().SimplePaginate(ctx, 1, 0); !errors.Is(err, oro.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for size=0, got %v", err)
	}
}

func TestCursorPaginateDefaultPKForwardAndBackward(t *testing.T) {
	db, ctx := openCursorTestDB(t)

	// Walk forward
	var forwardTitles []string
	var pages []*oro.CursorPage[*cursorEntry]
	cursor := ""
	for {
		page, err := db.Use[cursorEntry]().With("Group").CursorPaginate(ctx, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, page)
		for _, item := range page.Items {
			grp, err := item.Group().One[cursorGroup]()
			if err != nil || grp == nil || grp.Label != "primary" {
				t.Fatalf("expected preloaded Group on %s: %v", item.Title, err)
			}
			forwardTitles = append(forwardTitles, item.Title)
		}
		if !page.HasNext {
			break
		}
		cursor = page.NextCursor
	}
	want := []string{"e1", "e2", "e3", "e5", "e6", "e7"}
	if strings.Join(forwardTitles, ",") != strings.Join(want, ",") {
		t.Fatalf("forward mismatch: got %v want %v", forwardTitles, want)
	}
	if len(pages) != 3 || pages[0].HasPrev || !pages[0].HasNext || !pages[2].HasPrev || pages[2].HasNext {
		t.Fatalf("unexpected page flags: p0=(%v,%v) p2=(%v,%v)", pages[0].HasPrev, pages[0].HasNext, pages[2].HasPrev, pages[2].HasNext)
	}

	// Walk backward from last page to first page
	backPage2, err := db.Use[cursorEntry]().CursorPaginate(ctx, pages[2].PrevCursor, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(backPage2.Items) != 2 || backPage2.Items[0].Title != "e3" || backPage2.Items[1].Title != "e5" || !backPage2.HasPrev || !backPage2.HasNext {
		t.Fatalf("unexpected backPage2: %#v", backPage2)
	}

	backPage1, err := db.Use[cursorEntry]().CursorPaginate(ctx, backPage2.PrevCursor, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(backPage1.Items) != 2 || backPage1.Items[0].Title != "e1" || backPage1.Items[1].Title != "e2" || backPage1.HasPrev || !backPage1.HasNext {
		t.Fatalf("unexpected backPage1: %#v", backPage1)
	}
}

func TestCursorPaginateMultiColumnWithTieBreakerAndSystemWhere(t *testing.T) {
	db, ctx := openCursorTestDB(t)

	// Score DESC (has ties at 200 and 100); PK tie-breaker is appended as ID DESC.
	// Also test with user OR condition to ensure tuple predicate + SystemWhere isolation.
	baseQuery := db.Use[cursorEntry]().
		Where("Category", "a").
		OrWhere("Category", "b").
		OrWhere("Category", "c").
		OrderByDesc("Score")

	expectedAll, err := baseQuery.OrderByDesc("ID").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, item := range expectedAll {
		want = append(want, item.Title)
	}

	// Forward walk
	var got []string
	var lastPage *oro.CursorPage[*cursorEntry]
	cursor := ""
	for {
		page, err := baseQuery.CursorPaginate(ctx, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		lastPage = page
		for _, item := range page.Items {
			got = append(got, item.Title)
		}
		if !page.HasNext {
			break
		}
		cursor = page.NextCursor
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("multi-col forward mismatch:\ngot  %v\nwant %v", got, want)
	}

	// Backward walk from lastPage back to start
	var revPages [][]*cursorEntry
	revPages = append(revPages, lastPage.Items)
	prevCursor := lastPage.PrevCursor
	for prevCursor != "" {
		page, err := baseQuery.CursorPaginate(ctx, prevCursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		revPages = append(revPages, page.Items)
		if !page.HasPrev {
			break
		}
		prevCursor = page.PrevCursor
	}
	var backAll []string
	for i := len(revPages) - 1; i >= 0; i-- {
		for _, item := range revPages[i] {
			backAll = append(backAll, item.Title)
		}
	}
	if strings.Join(backAll, ",") != strings.Join(want, ",") {
		t.Fatalf("multi-col backward mismatch:\ngot  %v\nwant %v", backAll, want)
	}
}

func TestCursorPaginateErrorsAndTxContext(t *testing.T) {
	db, ctx := openCursorTestDB(t)

	// Invalid size
	if _, err := db.Use[cursorEntry]().CursorPaginate(ctx, "", 0); !errors.Is(err, oro.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for size=0, got %v", err)
	}
	// Malformed base64
	if _, err := db.Use[cursorEntry]().CursorPaginate(ctx, "!!!not-base64!!!", 2); !errors.Is(err, oro.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for bad base64, got %v", err)
	}
	// Invalid JSON
	badJSON := base64.RawURLEncoding.EncodeToString([]byte("{bad"))
	if _, err := db.Use[cursorEntry]().CursorPaginate(ctx, badJSON, 2); !errors.Is(err, oro.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for bad json, got %v", err)
	}
	// Wrong direction
	badDir := base64.RawURLEncoding.EncodeToString([]byte(`{"d":"sideways","v":[1]}`))
	if _, err := db.Use[cursorEntry]().CursorPaginate(ctx, badDir, 2); !errors.Is(err, oro.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for bad dir, got %v", err)
	}
	// Wrong arity
	badArity := base64.RawURLEncoding.EncodeToString([]byte(`{"d":"next","v":[1,2]}`))
	if _, err := db.Use[cursorEntry]().CursorPaginate(ctx, badArity, 2); !errors.Is(err, oro.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for wrong arity, got %v", err)
	}

	// Verify SimplePaginate & CursorPaginate join TransactionContext
	err := db.TransactionContext(ctx, func(txCtx context.Context) error {
		if _, err := db.Use[cursorEntry]().Create(txCtx, &cursorEntry{
			GroupID: 1, Category: "z", Score: 1, Title: "tx-only",
		}); err != nil {
			return err
		}
		sp, err := db.Use[cursorEntry]().Where("Title", "tx-only").SimplePaginate(txCtx, 1, 5)
		if err != nil || len(sp.Items) != 1 {
			t.Fatalf("SimplePaginate did not see tx row: %#v err=%v", sp, err)
		}
		cp, err := db.Use[cursorEntry]().Where("Title", "tx-only").CursorPaginate(txCtx, "", 5)
		if err != nil || len(cp.Items) != 1 {
			t.Fatalf("CursorPaginate did not see tx row: %#v err=%v", cp, err)
		}
		return errors.New("rollback")
	})
	if err == nil {
		t.Fatal("expected rollback error")
	}
}
