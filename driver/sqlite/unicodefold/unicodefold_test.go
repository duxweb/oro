package unicodefold_test

import (
	"testing"

	"github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
	_ "github.com/duxweb/oro/driver/sqlite/unicodefold"
)

func TestUnicodeLike(t *testing.T) {
	ctx := t.Context()
	db, err := oro.Open(oro.Config{Connections: map[string]oro.ConnectionConfig{"default": {Driver: sqlite.Open(":memory:")}}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	for _, sql := range []string{"create table sample(name text)", "insert into sample values ('École_50%'), ('ÉcoleX50Z'), (null)"} {
		if _, err = db.Raw(sql).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		cond  oro.Condition
		count int64
	}{
		{oro.Field("name").ContainsFold("école_50%"), 1},
		{oro.Field("name").ILike("éco%"), 2},
		{oro.Field("name").NotILike("éco%"), 0},
	} {
		count, err := db.Table("sample").Where(tc.cond).Count(ctx)
		if err != nil || count != tc.count {
			t.Fatalf("%+v: got %d, want %d, err=%v", tc.cond, count, tc.count, err)
		}
	}
}
