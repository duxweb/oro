package tenant_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/oro/extensions/tenant"
	_ "modernc.org/sqlite"
)

type tenantOrder struct {
	oro.Model
	TenantID  uint64
	Code      string
	Status    string
	DeletedAt oro.Null[time.Time]
}

func (tenantOrder) Define(s *oro.SchemaBuilder) {
	s.Table("p0_tenant_orders")
	s.Field("TenantID").UnsignedBigInt()
	s.Field("Code").String()
	s.Field("Status").String()
	s.Field("DeletedAt").SoftDelete()
}

type tenantOrderItem struct {
	oro.Model
	TenantID uint64
	OrderID  uint64
	SKU      string
}

func (tenantOrderItem) Define(s *oro.SchemaBuilder) {
	s.Table("p0_tenant_order_items")
	s.Field("TenantID").UnsignedBigInt()
	s.Field("OrderID").UnsignedBigInt()
	s.Field("SKU").String()
}

type tenantUser struct {
	oro.Model
	TenantID uint64
	Name     string
}

func (tenantUser) Define(s *oro.SchemaBuilder) {
	s.Table("p0_tenant_users")
	s.Field("TenantID").UnsignedBigInt()
	s.Field("Name").String()
}

func (u *tenantUser) Roles() oro.Relation {
	return oro.ManyToMany(u, "Roles", "tenantRole").
		Through("p0_tenant_user_roles").
		SourceForeignKey("UserID").
		TargetForeignKey("RoleID")
}

type tenantRole struct {
	oro.Model
	TenantID uint64
	Title    string
}

func (tenantRole) Define(s *oro.SchemaBuilder) {
	s.Table("p0_tenant_roles")
	s.Field("TenantID").UnsignedBigInt()
	s.Field("Title").String()
}

func openTenantTestDB(t *testing.T, opts ...tenant.Option) (*oro.DB, context.Context) {
	t.Helper()
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
		Cache:      oro.NewMemoryCacheStore(),
		Extensions: []oro.Extension{tenant.Extension(opts...)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(ctx) })
	if err := db.Register(tenantOrder{}, tenantOrderItem{}, tenantUser{}, tenantRole{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = db.Raw(`create table p0_tenant_user_roles (user_id integer not null, role_id integer not null)`).Exec(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return db, ctx
}

func TestTenantOrPrecedenceIsolation(t *testing.T) {
	db, ctx := openTenantTestDB(t, tenant.Fields("TenantID"))
	t1 := tenant.Use(db, oro.Map{"TenantID": uint64(1)})
	t2 := tenant.Use(db, oro.Map{"TenantID": uint64(2)})

	if _, err := t1.Use[tenantOrder]().Create(ctx, &tenantOrder{Code: "A1", Status: "paid"}); err != nil {
		t.Fatal(err)
	}
	if _, err := t2.Use[tenantOrder]().Create(ctx, &tenantOrder{Code: "B2", Status: "open"}); err != nil {
		t.Fatal(err)
	}

	// .Where(...).OrWhere(...) must NEVER leak tenant 2's row to tenant 1.
	rows, err := t1.Use[tenantOrder]().Where("Code", "A1").OrWhere("Code", "B2").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].TenantID != 1 || rows[0].Code != "A1" {
		t.Fatalf("OR precedence leaked cross-tenant rows: %+v", rows)
	}

	// WhereRaw with OR must also be wrapped.
	rawRows, err := t1.Use[tenantOrder]().WhereRaw("code = ? or code = ?", "A1", "B2").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rawRows) != 1 || rawRows[0].TenantID != 1 {
		t.Fatalf("WhereRaw OR leaked cross-tenant rows: %+v", rawRows)
	}
}

func TestTenantJoinQualifiesTenantColumn(t *testing.T) {
	db, ctx := openTenantTestDB(t, tenant.Fields("TenantID"))
	t1 := tenant.Use(db, oro.Map{"TenantID": uint64(1)})
	t2 := tenant.Use(db, oro.Map{"TenantID": uint64(2)})

	o1, err := t1.Use[tenantOrder]().Create(ctx, &tenantOrder{Code: "J1", Status: "paid"})
	if err != nil {
		t.Fatal(err)
	}
	o2, err := t2.Use[tenantOrder]().Create(ctx, &tenantOrder{Code: "J2", Status: "paid"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := t1.Use[tenantOrderItem]().Create(ctx, &tenantOrderItem{OrderID: o1.ID, SKU: "SKU-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := t2.Use[tenantOrderItem]().Create(ctx, &tenantOrderItem{OrderID: o2.ID, SKU: "SKU-2"}); err != nil {
		t.Fatal(err)
	}

	// Both tables have tenant_id; join must qualify p0_tenant_orders.tenant_id.
	rows, err := t1.Table("p0_tenant_orders").
		Select("p0_tenant_orders.code", "p0_tenant_order_items.sku").
		Join("p0_tenant_order_items", func(j *oro.Join) {
			j.OnColumn("p0_tenant_order_items.order_id", "=", "p0_tenant_orders.id")
		}).
		Get(ctx)
	if err != nil {
		t.Fatalf("joined tenant query failed: %v", err)
	}
	if len(rows) != 1 || rows[0]["code"] != "J1" || rows[0]["sku"] != "SKU-1" {
		t.Fatalf("unexpected joined rows: %+v", rows)
	}
}

func TestTenantTableSubqueryScope(t *testing.T) {
	db, ctx := openTenantTestDB(t, tenant.Fields("TenantID"))
	t1 := tenant.Use(db, oro.Map{"TenantID": uint64(1)})
	t2 := tenant.Use(db, oro.Map{"TenantID": uint64(2)})

	o1, err := t1.Use[tenantOrder]().Create(ctx, &tenantOrder{Code: "S1", Status: "paid"})
	if err != nil {
		t.Fatal(err)
	}
	o1Deleted, err := t1.Use[tenantOrder]().Create(ctx, &tenantOrder{Code: "S1-DEL", Status: "paid"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := t1.Use[tenantOrder]().Where("ID", o1Deleted.ID).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	o2, err := t2.Use[tenantOrder]().Create(ctx, &tenantOrder{Code: "S2", Status: "paid"})
	if err != nil {
		t.Fatal(err)
	}

	// Subquery over TableQuery must enforce tenant + soft-delete scopes.
	sub := t1.Table("p0_tenant_orders").Select("id")
	rows, err := tenant.Without(db).Table("p0_tenant_orders").WhereIn("id", oro.Query(sub)).Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || fmt.Sprint(rows[0]["id"]) != fmt.Sprint(o1.ID) {
		t.Fatalf("expected only active tenant 1 order %d (not deleted %d or tenant 2 %d), got %+v", o1.ID, o1Deleted.ID, o2.ID, rows)
	}
}

func TestTenantExplicitCacheKeyIsolation(t *testing.T) {
	db, ctx := openTenantTestDB(t, tenant.Fields("TenantID"))
	t1 := tenant.Use(db, oro.Map{"TenantID": uint64(1)})
	t2 := tenant.Use(db, oro.Map{"TenantID": uint64(2)})

	if _, err := t1.Use[tenantOrder]().Create(ctx, &tenantOrder{Code: "C1", Status: "paid"}); err != nil {
		t.Fatal(err)
	}
	if _, err := t2.Use[tenantOrder]().Create(ctx, &tenantOrder{Code: "C2", Status: "paid"}); err != nil {
		t.Fatal(err)
	}

	r1, err := t1.Use[tenantOrder]().Cache(time.Minute).CacheKey("orders:dashboard").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := t2.Use[tenantOrder]().Cache(time.Minute).CacheKey("orders:dashboard").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(r1) != 1 || r1[0].Code != "C1" {
		t.Fatalf("unexpected tenant 1 cached rows: %+v", r1)
	}
	if len(r2) != 1 || r2[0].Code != "C2" {
		t.Fatalf("cross-tenant cache poisoning detected: %+v", r2)
	}
}

func TestTenantBeginTransactionHonorsRouter(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default":  {Driver: sqlite.Open(":memory:")},
			"tenant_b": {Driver: sqlite.Open(":memory:")},
		},
		Extensions: []oro.Extension{
			tenant.Extension(
				tenant.Fields("TenantID"),
				tenant.WithRouter(tenant.RouterFunc(func(ctx context.Context, values oro.Map) (string, error) {
					if values["TenantID"] == uint64(2) {
						return "tenant_b", nil
					}
					return "default", nil
				})),
			),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(ctx) })

	for _, conn := range []string{"default", "tenant_b"} {
		_, err := db.Connection(conn).Raw(`create table p0_tenant_orders (id integer primary key autoincrement, tenant_id integer not null, code text not null, status text not null, created_at datetime, updated_at datetime, deleted_at datetime)`).Exec(ctx)
		if err != nil {
			t.Fatal(err)
		}
	}

	t2Ctx := tenant.With(ctx, oro.Map{"TenantID": uint64(2)})
	err = db.Transaction(t2Ctx, func(tx *oro.DB) error {
		_, err := tx.Use[tenantOrder]().Create(t2Ctx, &tenantOrder{Code: "TX-B", Status: "ok"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	// Row must be in tenant_b, NOT default.
	defaultCount, err := tenant.Without(db).Connection("default").Table("p0_tenant_orders").Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tenantBCount, err := tenant.Without(db).Connection("tenant_b").Table("p0_tenant_orders").Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if defaultCount != 0 || tenantBCount != 1 {
		t.Fatalf("expected default=0 tenant_b=1, got default=%d tenant_b=%d", defaultCount, tenantBCount)
	}
}

func TestTenantManyToManyPivotWithoutTenantColumn(t *testing.T) {
	db, ctx := openTenantTestDB(t, tenant.Fields("TenantID"))
	t1 := tenant.Use(db, oro.Map{"TenantID": uint64(1)})

	u, err := t1.Use[tenantUser]().Create(ctx, &tenantUser{Name: "Alice"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := t1.Use[tenantRole]().Create(ctx, &tenantRole{Title: "Admin"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw(`insert into p0_tenant_user_roles (user_id, role_id) values (?, ?)`, u.ID, r.ID).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	users, err := t1.Use[tenantUser]().With("Roles").Get(ctx)
	if err != nil {
		t.Fatalf("M2M load failed when pivot table lacks tenant_id: %v", err)
	}
	if len(users) != 1 {
		t.Fatalf("expected 1 user, got %d", len(users))
	}
	roles, err := users[0].Roles().Many[tenantRole]()
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 1 || roles[0].Title != "Admin" {
		t.Fatalf("unexpected loaded roles: %+v", roles)
	}
}
