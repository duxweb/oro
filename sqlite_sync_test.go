package oro_test

import (
	"context"
	"testing"

	oro "github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/oro/extensions/softdelete"
	_ "modernc.org/sqlite"
)

type syncProduct struct {
	oro.Model
	softdelete.SoftDeleteFields
	Code  string
	Price uint
}

func (syncProduct) Define(s *oro.SchemaBuilder) {
	s.Table("sync_products")
	s.Field("Code").String().Unique()
	s.Field("Price").Uint()
}

type syncProductWithStock struct {
	oro.Model
	softdelete.SoftDeleteFields
	Code  string
	Price uint
	Stock uint
}

type syncUnsafeProduct struct {
	oro.Model
	Code uint
}

func (syncUnsafeProduct) Define(s *oro.SchemaBuilder) {
	s.Table("sync_unsafe_products")
	s.Field("Code").Uint()
}

func (syncProductWithStock) Define(s *oro.SchemaBuilder) {
	s.Table("sync_products")
	s.Field("Code").String()
	s.Field("Price").Uint()
	s.Field("Stock").Uint()
}

type syncRenameProduct struct {
	oro.Model
	Code string
}

type syncConnectionProduct struct {
	oro.Model
	Code string
}

func (syncConnectionProduct) Define(s *oro.SchemaBuilder) {
	s.Connection("model")
	s.Table("sync_connection_products")
	s.Field("Code").String()
}

var syncRenameProductCodeColumn = "old_code"

func (syncRenameProduct) Define(s *oro.SchemaBuilder) {
	s.Table("sync_rename_products")
	s.Field("Code").Column(syncRenameProductCodeColumn).String()
}

func TestSQLiteSyncCreatesTable(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(ctx); err != nil {
			t.Fatal(err)
		}
	})

	if err := db.Register(syncProduct{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	created, err := db.Use[syncProduct]().Create(ctx, &syncProduct{
		Code:  "S001",
		Price: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == 0 || created.Code != "S001" || created.Price != 100 {
		t.Fatalf("unexpected synced create result %#v", created)
	}
}

func TestSQLiteSyncPlanDoesNotModifyDatabase(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(ctx); err != nil {
			t.Fatal(err)
		}
	})
	if err := db.Register(syncProduct{}); err != nil {
		t.Fatal(err)
	}

	changes, err := db.SyncPlan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) == 0 || changes[0].Kind != oro.SchemaCreateTable {
		t.Fatalf("plan changes = %#v", changes)
	}
	tables, err := db.Raw("select name from sqlite_master where type = 'table' and name = ?", "oro_schema").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 0 {
		t.Fatalf("SyncPlan created snapshot table: %#v", tables)
	}
}

func TestSQLiteSyncPlanReturnsUnsafeChanges(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(ctx); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := db.Raw("create table sync_unsafe_products (id integer primary key, code text)").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Register(syncUnsafeProduct{}); err != nil {
		t.Fatal(err)
	}

	changes, err := db.SyncPlan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var unsafe *oro.SchemaChange
	for index := range changes {
		if changes[index].Kind == oro.SchemaUnsafeChange {
			unsafe = &changes[index]
			break
		}
	}
	if unsafe == nil {
		t.Fatalf("plan is missing unsafe change: %#v", changes)
	}
	if unsafe.Table.Name != "sync_unsafe_products" || unsafe.Column.ColumnName != "code" {
		t.Fatalf("unsafe change details = %#v", *unsafe)
	}
	tables, err := db.Raw("select name from sqlite_master where type = 'table' and name = ?", "oro_schema").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 0 {
		t.Fatalf("SyncPlan created snapshot table: %#v", tables)
	}
}

func TestSQLiteSyncAddsColumn(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(ctx); err != nil {
			t.Fatal(err)
		}
	})

	_, err = db.Raw(`
		create table sync_products (
			id integer primary key autoincrement,
			code text,
			price integer,
			created_at datetime,
			updated_at datetime,
			deleted_at datetime
		)
	`).Exec(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if err := db.Register(syncProductWithStock{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	row, err := db.Table("sync_products").Create(ctx, oro.Map{
		"code":  "S002",
		"price": 200,
		"stock": 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if row["stock"] != int64(10) {
		t.Fatalf("expected synced stock column, got %#v", row)
	}
}

func TestSQLiteSyncCreatesIndexes(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(ctx); err != nil {
			t.Fatal(err)
		}
	})

	if err := db.Register(syncProduct{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	_, err = db.Table("sync_products").Create(ctx, oro.Map{
		"code":  "S003",
		"price": 300,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Table("sync_products").Create(ctx, oro.Map{
		"code":  "S003",
		"price": 301,
	})
	if err == nil {
		t.Fatal("expected unique index violation")
	}
}

func TestSQLiteSyncUsesModelConnectionAndAllowsManualOverride(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
			"model":   {Driver: sqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(ctx); err != nil {
			t.Fatal(err)
		}
	})

	if err := db.Register(syncConnectionProduct{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Use[syncConnectionProduct]().Create(ctx, &syncConnectionProduct{Code: "model"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Connection("default").Table("sync_connection_products").First(ctx); err == nil {
		t.Fatal("expected default connection to remain unsynced")
	}

	if err := db.Connection("default").Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Connection("default").Use[syncConnectionProduct]().Create(ctx, &syncConnectionProduct{Code: "manual"}); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteSyncStoresSnapshotAndRenamesColumn(t *testing.T) {
	ctx := context.Background()
	syncRenameProductCodeColumn = "old_code"
	t.Cleanup(func() {
		syncRenameProductCodeColumn = "old_code"
	})

	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(ctx); err != nil {
			t.Fatal(err)
		}
	})

	if err := db.Register(syncRenameProduct{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = db.Table("sync_rename_products").Create(ctx, oro.Map{
		"old_code": "R001",
	})
	if err != nil {
		t.Fatal(err)
	}

	snapshotRows, err := db.Table("oro_schema").
		Where("model", "syncRenameProduct").
		Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshotRows) == 0 {
		t.Fatal("expected schema snapshot rows")
	}

	syncRenameProductCodeColumn = "code"
	if err := db.Register(syncRenameProduct{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	row, err := db.Table("sync_rename_products").Where("code", "R001").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if row == nil || row["code"] != "R001" {
		t.Fatalf("expected renamed column data, got %#v", row)
	}
}

type syncDropProduct struct {
	ID   uint64
	Name string
}

func (syncDropProduct) Define(schema *oro.SchemaBuilder) {
	schema.Table("sync_drop_products")
	schema.NoTenant()
	schema.Field("ID").UnsignedBigInt().Primary()
	schema.Field("Name").String().Size(64)
}

func TestSQLiteSyncDropsRemovedColumn(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(ctx); err != nil {
			t.Fatal(err)
		}
	})

	if _, err := db.Raw(`create table sync_drop_products (id integer primary key autoincrement, name text, legacy_code text)`).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw(`create index idx_sync_drop_legacy_code on sync_drop_products (legacy_code)`).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw(`insert into sync_drop_products (name, legacy_code) values (?, ?)`, "Widget", "OLD-1").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Register(syncDropProduct{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatalf("sync with removed column failed: %v", err)
	}

	plan, err := db.SyncPlan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 0 {
		t.Fatalf("expected empty sync plan after drop, got %#v", plan)
	}
	row, err := db.Table("sync_drop_products").Where("name", "Widget").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if row == nil || row["name"] != "Widget" {
		t.Fatalf("unexpected row after drop: %#v", row)
	}
	if _, exists := row["legacy_code"]; exists {
		t.Fatalf("legacy_code column survived sync drop: %#v", row)
	}
}
