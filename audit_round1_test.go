package oro_test

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	oro "github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
)

type r1Author struct {
	oro.Model
	Name string
}

func (r1Author) Define(s *oro.SchemaBuilder) {
	s.Table("r1_authors")
	s.Field("Name").String()
}

func (a r1Author) Profile() oro.Relation {
	return oro.HasOne(a, "Profile", "r1Profile").ForeignKey("AuthorID").ReferenceKey("ID")
}

func (a r1Author) Posts() oro.Relation {
	return oro.HasMany(a, "Posts", "r1Post").ForeignKey("AuthorID").ReferenceKey("ID")
}

func (a r1Author) Tags() oro.Relation {
	return oro.ManyToMany(a, "Tags", "r1Tag").
		Through("r1_author_tags").
		SourceForeignKey("AuthorID").
		TargetForeignKey("TagID")
}

type r1Profile struct {
	oro.Model
	AuthorID oro.Null[uint64]
	Bio      string
}

func (r1Profile) Define(s *oro.SchemaBuilder) {
	s.Table("r1_profiles")
	s.Field("AuthorID").Column("author_id").UnsignedBigInt().Nullable()
	s.Field("Bio").String()
}

type r1Post struct {
	oro.Model
	AuthorID oro.Null[uint64]
	Title    string
	Score    sql.NullInt64
	Label    sql.NullString
}

func (r1Post) Define(s *oro.SchemaBuilder) {
	s.Table("r1_posts")
	s.Field("AuthorID").Column("author_id").UnsignedBigInt().Nullable()
	s.Field("Title").String()
	s.Field("Score").Int().Nullable()
	s.Field("Label").String().Nullable()
}

type r1Tag struct {
	oro.Model
	Name string
}

func (r1Tag) Define(s *oro.SchemaBuilder) {
	s.Table("r1_tags")
	s.Field("Name").String()
}

type r1AuthorTag struct {
	oro.Model
	AuthorID uint64
	TagID    uint64
}

func (r1AuthorTag) Define(s *oro.SchemaBuilder) {
	s.Table("r1_author_tags")
	s.Field("AuthorID").Column("author_id").UnsignedBigInt()
	s.Field("TagID").Column("tag_id").UnsignedBigInt()
}

type r1PostDTO struct {
	ID    uint64
	Title string
}

func openR1DB(t *testing.T, exts ...oro.Extension) (*oro.DB, context.Context) {
	t.Helper()
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
		Extensions: exts,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(ctx) })
	if err := db.Register(r1Author{}, r1Profile{}, r1Post{}, r1Tag{}, r1AuthorTag{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	return db, ctx
}

// P0-1: TransactionContext coverage for Raw, TypedTableQuery, TypedRawQuery, and RelationOperator.
func TestR1TxContextRawTypedAndRelationCoverage(t *testing.T) {
	db, ctx := openR1DB(t)

	author, err := db.Use[r1Author]().Create(ctx, &r1Author{Name: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	p1, err := db.Use[r1Profile]().Create(ctx, &r1Profile{AuthorID: oro.NullOf(author.ID), Bio: "old"})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := db.Use[r1Profile]().Create(ctx, &r1Profile{Bio: "new"})
	if err != nil {
		t.Fatal(err)
	}
	post1, err := db.Use[r1Post]().Create(ctx, &r1Post{Title: "p1"})
	if err != nil {
		t.Fatal(err)
	}
	tag1, err := db.Use[r1Tag]().Create(ctx, &r1Tag{Name: "go"})
	if err != nil {
		t.Fatal(err)
	}
	tag2, err := db.Use[r1Tag]().Create(ctx, &r1Tag{Name: "orm"})
	if err != nil {
		t.Fatal(err)
	}

	rollbackErr := errors.New("rollback everything")
	err = db.TransactionContext(ctx, func(txCtx context.Context) error {
		// Raw Exec inside txCtx
		if _, err := db.Raw("insert into r1_posts (title) values (?)", "raw-tx-post").Exec(txCtx); err != nil {
			return err
		}
		// Raw Get & First inside txCtx
		rows, err := db.Raw("select id, title from r1_posts where title = ?", "raw-tx-post").Get(txCtx)
		if err != nil || len(rows) != 1 {
			t.Fatalf("Raw.Get did not see tx row: rows=%#v err=%v", rows, err)
		}
		// Raw Stream inside txCtx
		rawStream, err := db.Raw("select id, title from r1_posts where title = ?", "raw-tx-post").Stream(txCtx)
		if err != nil {
			return err
		}
		var rawStreamCount int
		for rawStream.Next() {
			rawStreamCount++
		}
		_ = rawStream.Close()
		if rawStreamCount != 1 {
			t.Fatalf("Raw.Stream expected 1 row, got %d", rawStreamCount)
		}

		// TypedTableQuery First / Get / Stream inside txCtx
		dtoFirst, err := db.Table("r1_posts").Where("title", "raw-tx-post").MapTo[r1PostDTO]().First(txCtx)
		if err != nil || dtoFirst == nil || dtoFirst.Title != "raw-tx-post" {
			t.Fatalf("TypedTableQuery.First missed tx row: %#v err=%v", dtoFirst, err)
		}
		dtoAll, err := db.Table("r1_posts").Where("title", "raw-tx-post").MapTo[r1PostDTO]().Get(txCtx)
		if err != nil || len(dtoAll) != 1 {
			t.Fatalf("TypedTableQuery.Get missed tx row: %#v err=%v", dtoAll, err)
		}
		dtoStream, err := db.Table("r1_posts").Where("title", "raw-tx-post").MapTo[r1PostDTO]().Stream(txCtx)
		if err != nil {
			return err
		}
		var dtoStreamCount int
		for dtoStream.Next() {
			dtoStreamCount++
		}
		_ = dtoStream.Close()
		if dtoStreamCount != 1 {
			t.Fatalf("TypedTableQuery.Stream expected 1 row, got %d", dtoStreamCount)
		}

		// TypedRawQuery First / Get / Stream inside txCtx
		rawDTOFirst, err := db.Raw("select id, title from r1_posts where title = ?", "raw-tx-post").MapTo[r1PostDTO]().First(txCtx)
		if err != nil || rawDTOFirst == nil || rawDTOFirst.Title != "raw-tx-post" {
			t.Fatalf("TypedRawQuery.First missed tx row: %#v err=%v", rawDTOFirst, err)
		}
		rawDTOAll, err := db.Raw("select id, title from r1_posts where title = ?", "raw-tx-post").MapTo[r1PostDTO]().Get(txCtx)
		if err != nil || len(rawDTOAll) != 1 {
			t.Fatalf("TypedRawQuery.Get missed tx row: %#v err=%v", rawDTOAll, err)
		}
		rawDTOStream, err := db.Raw("select id, title from r1_posts where title = ?", "raw-tx-post").MapTo[r1PostDTO]().Stream(txCtx)
		if err != nil {
			return err
		}
		var rawDTOStreamCount int
		for rawDTOStream.Next() {
			rawDTOStreamCount++
		}
		_ = rawDTOStream.Close()
		if rawDTOStreamCount != 1 {
			t.Fatalf("TypedRawQuery.Stream expected 1 row, got %d", rawDTOStreamCount)
		}

		// RelationOperator Replace / AddMany / RemoveMany / AttachMany / DetachMany / Sync inside txCtx
		if err := db.Relation(author.Profile()).Replace(txCtx, p2); err != nil {
			return err
		}
		if err := db.Relation(author.Posts()).AddMany(txCtx, []*r1Post{post1}); err != nil {
			return err
		}
		if err := db.Relation(author.Posts()).RemoveMany(txCtx, []*r1Post{post1}); err != nil {
			return err
		}
		if err := db.Relation(author.Posts()).AddMany(txCtx, []*r1Post{post1}); err != nil {
			return err
		}
		if err := db.Relation(author.Tags()).AttachMany(txCtx, []*r1Tag{tag1, tag2}); err != nil {
			return err
		}
		if err := db.Relation(author.Tags()).DetachMany(txCtx, []*r1Tag{tag2}); err != nil {
			return err
		}
		if err := db.Relation(author.Tags()).Sync(txCtx, []*r1Tag{tag1, tag2}); err != nil {
			return err
		}

		return rollbackErr
	})
	if !errors.Is(err, rollbackErr) {
		t.Fatalf("expected rollbackErr, got %v", err)
	}

	// Verify EVERYTHING rolled back!
	cnt, err := db.Use[r1Post]().Where("Title", "raw-tx-post").Count(ctx)
	if err != nil || cnt != 0 {
		t.Fatalf("raw tx post leaked after rollback: count=%d err=%v", cnt, err)
	}
	gotP1, _ := db.Use[r1Profile]().Find(ctx, p1.ID)
	gotP2, _ := db.Use[r1Profile]().Find(ctx, p2.ID)
	if !gotP1.AuthorID.Valid || gotP1.AuthorID.Value != author.ID || gotP2.AuthorID.Valid {
		t.Fatalf("Relation.Replace leaked after rollback: p1=%#v p2=%#v", gotP1, gotP2)
	}
	gotPost1, _ := db.Use[r1Post]().Find(ctx, post1.ID)
	if gotPost1.AuthorID.Valid {
		t.Fatalf("Relation.AddMany leaked after rollback: %#v", gotPost1)
	}
	tagLinks, _ := db.Table("r1_author_tags").Count(ctx)
	if tagLinks != 0 {
		t.Fatalf("Relation.Sync/AttachMany leaked after rollback: %d", tagLinks)
	}
}

// P1-5 & P2-5: closed savepoint walks node.prev, closed top-level fails closed,
// OnCommit concurrency safety, and nested savepoint attempts clamped to 1.
func TestR1TxStateSafetyAndNestedRetryClamp(t *testing.T) {
	db, ctx := openR1DB(t)

	var closedTopCtx context.Context
	var closedInnerCtx context.Context
	var onCommitRan atomic.Int32

	err := db.TransactionContext(ctx, func(outerCtx context.Context) error {
		closedTopCtx = outerCtx
		outerTx := oro.TxFromContext(outerCtx, db)
		if outerTx == nil {
			t.Fatal("expected outer tx")
		}

		// Concurrent OnCommit registrations under -race
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = outerTx.OnCommit(func() { onCommitRan.Add(1) })
			}()
		}
		wg.Wait()

		// Nested savepoint that commits, capturing its innerCtx
		if err := db.TransactionContext(outerCtx, func(innerCtx context.Context) error {
			closedInnerCtx = innerCtx
			return nil
		}); err != nil {
			return err
		}

		// Closed innerCtx MUST walk node.prev to still-active outerTx
		if got := oro.TxFromContext(closedInnerCtx, db); got == nil {
			t.Fatal("expected closed savepoint ctx to walk node.prev to active outer tx")
		}
		if _, err := db.Use[r1Tag]().Create(closedInnerCtx, &r1Tag{Name: "via-outer-fallback"}); err != nil {
			return err
		}

		// Nested savepoint MUST clamp attempts to 1 even on ErrDeadlock + WithTxAttempts(3)
		var nestedAttempts int
		nestedErr := db.TransactionContext(outerCtx, func(_ context.Context) error {
			nestedAttempts++
			return oro.ErrDeadlock
		}, oro.TxAttempts(3))
		if !errors.Is(nestedErr, oro.ErrDeadlock) {
			t.Fatalf("expected ErrDeadlock, got %v", nestedErr)
		}
		if nestedAttempts != 1 {
			t.Fatalf("expected nested savepoint attempts clamped to 1, got %d", nestedAttempts)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if onCommitRan.Load() != 8 {
		t.Fatalf("expected 8 onCommit callbacks, got %d", onCommitRan.Load())
	}

	// Closed top-level txCtx MUST fail closed (ErrClosed) instead of silently running outside tx
	if oro.TxFromContext(closedTopCtx, db) != nil {
		t.Fatal("expected nil TxFromContext for closed top-level txCtx")
	}
	if _, err := db.Use[r1Tag]().Get(closedTopCtx); !errors.Is(err, oro.ErrClosed) {
		t.Fatalf("expected ErrClosed when reusing closed top-level txCtx, got %v", err)
	}
	// Closed innerCtx whose outer tx is now ALSO closed must also fail closed
	if _, err := db.Use[r1Tag]().Get(closedInnerCtx); !errors.Is(err, oro.ErrClosed) {
		t.Fatalf("expected ErrClosed when reusing closed innerCtx after outer tx closed, got %v", err)
	}
}

// P0-2 & P2-2: CursorPaginate with NULL values in ORDER BY (ASC & DESC, forward & backward) + sql.Null*.
func TestR1CursorPaginateNullableOrderByAndSqlNull(t *testing.T) {
	db, ctx := openR1DB(t)

	seed := []*r1Post{
		{Title: "n1", Score: sql.NullInt64{Valid: false}, Label: sql.NullString{Valid: false}},
		{Title: "n2", Score: sql.NullInt64{Valid: false}, Label: sql.NullString{Valid: false}},
		{Title: "s10a", Score: sql.NullInt64{Int64: 10, Valid: true}, Label: sql.NullString{String: "b", Valid: true}},
		{Title: "s10b", Score: sql.NullInt64{Int64: 10, Valid: true}, Label: sql.NullString{String: "a", Valid: true}},
		{Title: "s20", Score: sql.NullInt64{Int64: 20, Valid: true}, Label: sql.NullString{String: "c", Valid: true}},
		{Title: "n3", Score: sql.NullInt64{Valid: false}, Label: sql.NullString{Valid: false}},
	}
	if _, err := db.Use[r1Post]().CreateMany(ctx, seed); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name  string
		query func() *oro.ModelQuery[r1Post]
	}{
		{"Score ASC", func() *oro.ModelQuery[r1Post] { return db.Use[r1Post]().OrderBy("Score") }},
		{"Score DESC", func() *oro.ModelQuery[r1Post] { return db.Use[r1Post]().OrderByDesc("Score") }},
		{"Label ASC", func() *oro.ModelQuery[r1Post] { return db.Use[r1Post]().OrderBy("Label") }},
		{"Label DESC", func() *oro.ModelQuery[r1Post] { return db.Use[r1Post]().OrderByDesc("Label") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var expectedQuery *oro.ModelQuery[r1Post]
			if strings.HasSuffix(tc.name, "DESC") {
				expectedQuery = tc.query().OrderByDesc("ID")
			} else {
				expectedQuery = tc.query().OrderBy("ID")
			}
			expectedRows, err := expectedQuery.Get(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			for _, r := range expectedRows {
				want = append(want, r.Title)
			}

			// Walk forward with page size 2
			var got []string
			var lastPage *oro.CursorPage[*r1Post]
			cursor := ""
			for steps := 0; steps < 20; steps++ {
				page, err := tc.query().CursorPaginate(ctx, cursor, 2)
				if err != nil {
					t.Fatalf("forward step %d failed: %v", steps, err)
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
				t.Fatalf("forward mismatch:\ngot  %v\nwant %v", got, want)
			}

			// Walk backward from lastPage to start
			var revPages [][]*r1Post
			revPages = append(revPages, lastPage.Items)
			prevCursor := lastPage.PrevCursor
			for steps := 0; steps < 20 && prevCursor != ""; steps++ {
				page, err := tc.query().CursorPaginate(ctx, prevCursor, 2)
				if err != nil {
					t.Fatalf("backward step %d failed: %v", steps, err)
				}
				revPages = append(revPages, page.Items)
				if !page.HasPrev {
					break
				}
				prevCursor = page.PrevCursor
			}
			var back []string
			for i := len(revPages) - 1; i >= 0; i-- {
				for _, item := range revPages[i] {
					back = append(back, item.Title)
				}
			}
			if strings.Join(back, ",") != strings.Join(want, ",") {
				t.Fatalf("backward mismatch:\ngot  %v\nwant %v", back, want)
			}
		})
	}
}

// P0-3, P1-3, P2-1: Select guard, Join/Order/GroupBy guards, integer overflow guards.
func TestR1SelectJoinOrderGroupAndOverflowGuards(t *testing.T) {
	db, ctx := openR1DB(t)

	author, err := db.Use[r1Author]().Create(ctx, &r1Author{Name: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"p1", "p2", "p3"} {
		if _, err := db.Use[r1Post]().Create(ctx, &r1Post{
			AuthorID: oro.NullOf(author.ID),
			Title:    title,
			Score:    sql.NullInt64{Int64: 10, Valid: true},
		}); err != nil {
			t.Fatal(err)
		}
	}

	// P0-3: Select missing PK / cursor order columns rejected with ErrInvalidQuery
	if _, err := db.Use[r1Post]().Select("Title").CursorPaginate(ctx, "", 2); !errors.Is(err, oro.ErrInvalidQuery) {
		t.Fatalf("expected ErrInvalidQuery for CursorPaginate missing PK, got %v", err)
	}
	if _, err := db.Use[r1Post]().Select("ID", "Title").OrderBy("Score").CursorPaginate(ctx, "", 2); !errors.Is(err, oro.ErrInvalidQuery) {
		t.Fatalf("expected ErrInvalidQuery for CursorPaginate missing order column, got %v", err)
	}
	if _, err := db.Use[r1Post]().Select("ID", "Score", "Title").OrderBy("Score").CursorPaginate(ctx, "", 2); err != nil {
		t.Fatalf("expected CursorPaginate with PK+order in Select to succeed, got %v", err)
	}
	for _, err := range db.Use[r1Post]().Select("Title").ChunkByIDSeq(ctx, 2) {
		if !errors.Is(err, oro.ErrInvalidQuery) {
			t.Fatalf("expected ErrInvalidQuery for ChunkByIDSeq missing PK, got %v", err)
		}
	}

	// P1-3: GroupBy / Having rejected in CursorPaginate & ChunkByIDSeq
	if _, err := db.Use[r1Post]().GroupBy("Title").CursorPaginate(ctx, "", 2); !errors.Is(err, oro.ErrInvalidQuery) {
		t.Fatalf("expected ErrInvalidQuery for CursorPaginate GroupBy, got %v", err)
	}
	for _, err := range db.Use[r1Post]().GroupBy("Title").ChunkByIDSeq(ctx, 2) {
		if !errors.Is(err, oro.ErrInvalidQuery) {
			t.Fatalf("expected ErrInvalidQuery for ChunkByIDSeq GroupBy, got %v", err)
		}
	}

	// P1-3: Conflicting Order rejected in ChunkByIDSeq
	for _, err := range db.Use[r1Post]().OrderByDesc("ID").ChunkByIDSeq(ctx, 2) {
		if !errors.Is(err, oro.ErrInvalidQuery) {
			t.Fatalf("expected ErrInvalidQuery for ChunkByIDSeq OrderByDesc(ID), got %v", err)
		}
	}
	for _, err := range db.Use[r1Post]().OrderBy("Title").ChunkByIDSeq(ctx, 2) {
		if !errors.Is(err, oro.ErrInvalidQuery) {
			t.Fatalf("expected ErrInvalidQuery for ChunkByIDSeq OrderBy(Title), got %v", err)
		}
	}

	// P1-3: Joins qualify PK/order columns cleanly without ambiguous column errors
	joinQuery := func() *oro.ModelQuery[r1Post] {
		return db.Use[r1Post]().
			Select("r1_posts.id", "r1_posts.title", "r1_posts.score").
			Join("r1_authors", func(j *oro.Join) {
				j.OnColumn("r1_authors.id", "=", "r1_posts.author_id")
			})
	}
	var chunkCount int
	for chunk, err := range joinQuery().ChunkSeq(ctx, 2) {
		if err != nil {
			t.Fatalf("ChunkSeq with Join failed: %v", err)
		}
		chunkCount += len(chunk)
	}
	if chunkCount != 3 {
		t.Fatalf("expected 3 rows from ChunkSeq with Join, got %d", chunkCount)
	}
	var byIDCount int
	for chunk, err := range joinQuery().ChunkByIDSeq(ctx, 2) {
		if err != nil {
			t.Fatalf("ChunkByIDSeq with Join failed: %v", err)
		}
		byIDCount += len(chunk)
	}
	if byIDCount != 3 {
		t.Fatalf("expected 3 rows from ChunkByIDSeq with Join, got %d", byIDCount)
	}
	page1, err := joinQuery().OrderBy("r1_posts.score").CursorPaginate(ctx, "", 2)
	if err != nil || len(page1.Items) != 2 || !page1.HasNext {
		t.Fatalf("CursorPaginate with Join page1 failed: %#v err=%v", page1, err)
	}
	page2, err := joinQuery().OrderBy("r1_posts.score").CursorPaginate(ctx, page1.NextCursor, 2)
	if err != nil || len(page2.Items) != 1 || page2.HasNext {
		t.Fatalf("CursorPaginate with Join page2 failed: %#v err=%v", page2, err)
	}

	// P2-1: Integer overflow guards
	if _, err := db.Use[r1Post]().SimplePaginate(ctx, 1, math.MaxInt); !errors.Is(err, oro.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for SimplePaginate size=MaxInt, got %v", err)
	}
	if _, err := db.Use[r1Post]().SimplePaginate(ctx, math.MaxInt, 2); !errors.Is(err, oro.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for SimplePaginate page*size overflow, got %v", err)
	}
	if _, err := db.Use[r1Post]().CursorPaginate(ctx, "", math.MaxInt); !errors.Is(err, oro.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for CursorPaginate size=MaxInt, got %v", err)
	}
}

type r1MutatingWriteExt struct{}

func (r1MutatingWriteExt) Name() string          { return "r1_mutating_write" }
func (r1MutatingWriteExt) Install(*oro.DB) error { return nil }
func (r1MutatingWriteExt) ApplyWrite(_ context.Context, _ *oro.DB, spec *oro.WriteSpec) error {
	for _, row := range spec.Values {
		row["name"] = "mutated-in-extension"
	}
	return nil
}

// P1-4: TableQuery.FirstOrCreate must copy caller's values map before passing to WriteSpec.
func TestR1TableFirstOrCreateDoesNotMutateCallerMap(t *testing.T) {
	db, ctx := openR1DB(t, r1MutatingWriteExt{})

	callerValues := oro.Map{"name": "original"}
	_, _, err := db.Table("r1_tags").FirstOrCreate(ctx, callerValues, "name")
	// Note: lookup after insert may fail with ErrScan because extension mutated "name",
	// which is fine; what matters is callerValues was NOT mutated.
	_ = err
	if callerValues["name"] != "original" {
		t.Fatalf("FirstOrCreate mutated caller map: %#v", callerValues)
	}
}
