package schema

import (
	"strings"
	"testing"

	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	frameworkschema "github.com/gradii/framework/database/schema"
	frameworkerrors "github.com/gradii/framework/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSQLiteCreateTableOptions(t *testing.T) {
	g := sqliteGrammar(t)

	t.Run("basic create with auto-increment primary key", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "users", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Increments("id")
			bp.String("email")
			bp.String("code").Collation("nocase").Default("std")
		})
		assert.Equal(t, []string{
			`create table "users" ("id" integer not null primary key autoincrement, "email" varchar not null, "code" varchar not null default 'std' collate "nocase")`,
		}, sqls)
	})

	t.Run("temporary prefixed and schema-qualified create", func(t *testing.T) {
		pg := sqliteGrammar(t, withPrefix("app_"))
		assert.Equal(t, []string{
			`create temporary table "app_sessions" ("id" integer not null primary key autoincrement, "payload" text not null)`,
		}, mustCompileBlueprint(t, pg, "app_", "sessions", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Temporary()
			bp.ID()
			bp.Text("payload")
		}))

		assert.Equal(t, []string{
			`create table "attached"."app_logs" ("id" integer not null primary key autoincrement)`,
		}, mustCompileBlueprint(t, pg, "app_", "attached.logs", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.BigIncrements("id")
		}))
	})

	t.Run("composite primary key and inline foreign keys with referential actions", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "role_user", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.UnsignedBigInteger("user_id")
			bp.UnsignedBigInteger("role_id")
			bp.UnsignedBigInteger("assigned_by").Nullable()
			bp.Primary("user_id", "role_id")
			bp.Foreign("user_id").References("id").On("users").CascadeOnDelete().CascadeOnUpdate()
			bp.Foreign("role_id").References("id").On("roles").RestrictOnDelete().NoActionOnUpdate()
			bp.Foreign("assigned_by").References("id").On("users").NullOnDelete()
		})
		assert.Equal(t, []string{
			`create table "role_user" ("user_id" integer not null, "role_id" integer not null, "assigned_by" integer, primary key ("user_id", "role_id"), foreign key("user_id") references "users"("id") on delete cascade on update cascade, foreign key("role_id") references "roles"("id") on delete restrict on update no action, foreign key("assigned_by") references "users"("id") on delete set null)`,
		}, sqls)
	})

	t.Run("enum check constraint and virtual/stored generated columns", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "products", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Integer("price")
			bp.Enum("status", []any{"draft", "live", "archived"}).Default("draft")
			bp.Integer("virtual_disc").VirtualAs(`"price" - 5`)
			bp.Integer("virtual_nn").VirtualAs(frameworkschema.Expression(`"price" - 5`)).Nullable(false)
			bp.Integer("stored_total").StoredAs(`"price" * 2`)
			bp.Integer("stored_nn").StoredAs(frameworkschema.Expression(`"price" * 2`)).Nullable(false)
		})
		assert.Equal(t, []string{
			`create table "products" ("price" integer not null, "status" varchar check ("status" in ('draft', 'live', 'archived')) not null default 'draft', "virtual_disc" integer as ("price" - 5), "virtual_nn" integer not null as ("price" - 5), "stored_total" integer as ("price" * 2) stored, "stored_nn" integer not null as ("price" * 2) stored)`,
		}, sqls)

		// BUG(goravel-sqlite/grammar.go:497-499): TypeEnum formats allowed values via Wrap.Quotes(...)
		// instead of schema.ColumnDefaultValue(...), so single quotes inside enum literals are not escaped
		// (`'archived's'`) and empty-string enum values render as `` rather than `''` (`in (, 'live')`).
		unescaped := mustCompileBlueprint(t, g, "", "products", func(bp *frameworkschema.Blueprint) {
			bp.Enum("status", []any{"", "archived's"})
		})
		assert.Equal(t, []string{
			`alter table "products" add column "status" varchar check ("status" in (, 'archived's')) not null`,
		}, unescaped)
	})
}

func TestSQLiteAllColumnTypes(t *testing.T) {
	g := sqliteGrammar(t)

	sqls := mustCompileBlueprint(t, g, "", "all_types", func(bp *frameworkschema.Blueprint) {
		bp.Create()
		bp.ID()
		bp.BigIncrements("big_inc")
		bp.Increments("inc")
		bp.MediumIncrements("med_inc")
		bp.SmallIncrements("small_inc")
		bp.TinyIncrements("tiny_inc")
		bp.BigInteger("big_int")
		bp.Integer("int_col")
		bp.MediumInteger("med_int")
		bp.SmallInteger("small_int")
		bp.TinyInteger("tiny_int")
		bp.Float("flt")
		bp.Double("dbl")
		bp.Decimal("dec").Total(10).Places(2)
		bp.Boolean("flag").Default(false)
		bp.Char("ch", 10)
		bp.String("str", 120)
		bp.TinyText("tiny_txt")
		bp.Text("txt")
		bp.MediumText("med_txt")
		bp.LongText("long_txt")
		bp.Binary("bin_col", 16)
		bp.Json("json_col")
		bp.Jsonb("jsonb_col")
		bp.Uuid("uuid_col")
		bp.Ulid("ulid_col")
		bp.IpAddress("ip_col")
		bp.MacAddress("mac_col")
		bp.Year("yr_col")
		bp.Geometry("geom_col", "point", 4326)
		bp.Geography("geog_col")
		bp.Date("d_col")
		bp.DateTime("dt_col", 3).UseCurrent()
		bp.DateTimeTz("dt_tz_col")
		bp.Time("tm_col", 2)
		bp.TimeTz("tm_tz_col")
		bp.Timestamp("ts_col").UseCurrent()
		bp.TimestampTz("ts_tz_col")
		bp.Timestamps()
		bp.TimestampsTz()
		bp.SoftDeletes()
		bp.SoftDeletesTz("removed_at")
		bp.RememberToken()
		bp.RawColumn("raw_col", "numeric")
	})

	assert.Equal(t, []string{
		`create table "all_types" (` +
			`"id" integer not null primary key autoincrement, ` +
			`"big_inc" integer not null primary key autoincrement, ` +
			`"inc" integer not null primary key autoincrement, ` +
			`"med_inc" integer not null primary key autoincrement, ` +
			`"small_inc" integer not null primary key autoincrement, ` +
			`"tiny_inc" integer not null primary key autoincrement, ` +
			`"big_int" integer not null, ` +
			`"int_col" integer not null, ` +
			`"med_int" integer not null, ` +
			`"small_int" integer not null, ` +
			`"tiny_int" integer not null, ` +
			`"flt" float not null, ` +
			`"dbl" double not null, ` +
			`"dec" numeric not null, ` +
			`"flag" tinyint(1) not null default '0', ` +
			`"ch" varchar not null, ` +
			`"str" varchar not null, ` +
			`"tiny_txt" text not null, ` +
			`"txt" text not null, ` +
			`"med_txt" text not null, ` +
			`"long_txt" text not null, ` +
			`"bin_col" blob not null, ` +
			`"json_col" text not null, ` +
			`"jsonb_col" text not null, ` +
			`"uuid_col" varchar not null, ` +
			`"ulid_col" varchar not null, ` +
			`"ip_col" varchar(45) not null, ` +
			`"mac_col" varchar(17) not null, ` +
			`"yr_col" integer not null, ` +
			`"geom_col" geometry not null, ` +
			`"geog_col" geometry not null, ` +
			`"d_col" date not null, ` +
			`"dt_col" datetime not null default CURRENT_TIMESTAMP, ` +
			`"dt_tz_col" datetime not null, ` +
			`"tm_col" time not null, ` +
			`"tm_tz_col" time not null, ` +
			`"ts_col" datetime not null default CURRENT_TIMESTAMP, ` +
			`"ts_tz_col" datetime not null, ` +
			`"created_at" datetime, ` +
			`"updated_at" datetime, ` +
			`"created_at" datetime, ` +
			`"updated_at" datetime, ` +
			`"deleted_at" datetime, ` +
			`"removed_at" datetime, ` +
			`"remember_token" varchar, ` +
			`"raw_col" numeric not null)`,
	}, sqls)

	for _, unsupported := range []func(*frameworkschema.Blueprint){
		func(bp *frameworkschema.Blueprint) { bp.Set("tags", []any{"a", "b"}) },
		func(bp *frameworkschema.Blueprint) { bp.Vector("embedding", 3) },
		func(bp *frameworkschema.Blueprint) { bp.FullText("body") },
		func(bp *frameworkschema.Blueprint) { bp.DropFullText("body") },
		func(bp *frameworkschema.Blueprint) { bp.SpatialIndex("location") },
		func(bp *frameworkschema.Blueprint) { bp.DropSpatialIndex("location") },
	} {
		_, err := compileBlueprint(t, g, "", "items", unsupported)
		require.ErrorIs(t, err, frameworkerrors.SchemaFeatureNotSupported)
	}

	_, err := compileBlueprint(t, g, "", "items", func(bp *frameworkschema.Blueprint) {
		bp.Computed("c", "a + b")
	})
	require.ErrorIs(t, err, frameworkerrors.SchemaComputedRequiresType)
}

func TestSQLiteAlterAddDropRenameAndTableRebuild(t *testing.T) {
	g := sqliteGrammar(t)

	t.Run("alter add column and rename column", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "users", func(bp *frameworkschema.Blueprint) {
			bp.String("email")
			bp.Integer("points").Nullable().Default(0)
			bp.Integer("doubled").StoredAs(`"points" * 2`).Nullable(false)
			bp.RenameColumn("old_name", "new_name")
		})
		assert.Equal(t, []string{
			`alter table "users" add column "email" varchar not null`,
			`alter table "users" add column "points" integer default '0'`,
			`alter table "users" add column "doubled" integer not null as ("points" * 2) stored`,
			`alter table "users" rename column "old_name" to "new_name"`,
		}, sqls)
	})

	t.Run("direct grammar CompileDropColumn for single and multiple columns", func(t *testing.T) {
		pg := sqliteGrammar(t, withPrefix("p_"))
		bp := frameworkschema.NewBlueprint(&stubSchema{}, "p_", "users")
		assert.Equal(t, []string{
			`alter table "p_users" drop column "foo"`,
			`alter table "p_users" drop column "bar"`,
		}, pg.CompileDropColumn(bp, &contractsdriver.Command{
			Name:    frameworkschema.CommandDropColumn,
			Columns: []string{"foo", "bar"},
		}))
	})

	t.Run("in-memory table-rebuild DDL for DropColumn Change RenameColumn and Foreign", func(t *testing.T) {
		planner, ok := g.(contractsdriver.SchemaBlueprintPlanner)
		require.True(t, ok)

		catalog := &stubCatalog{
			columns: []contractsdriver.ColumnMetadata{
				{Name: "id"},
				{Name: "name"},
				{Name: "age"},
				{Name: "stale"},
			},
			selectFunc: func(stmt contractsdriver.SchemaStatement) ([]map[string]any, error) {
				switch {
				case strings.Contains(stmt.SQL, "type = 'table'"):
					return []map[string]any{{
						"sql": `CREATE TABLE "users" ("id" integer not null primary key autoincrement, "name" varchar not null, "age" varchar not null, "stale" integer)`,
					}}, nil
				case strings.Contains(stmt.SQL, "type in ('index', 'trigger')"):
					return []map[string]any{
						{"type": "index", "name": "users_name_index", "sql": `CREATE INDEX "users_name_index" on "users" ("name")`},
						{"type": "index", "name": "users_stale_index", "sql": `CREATE INDEX "users_stale_index" on "users" ("stale")`},
					}, nil
				default:
					return nil, nil
				}
			},
		}

		bp := frameworkschema.NewBlueprint(&stubSchema{}, "", "users")
		bp.RenameColumn("name", "first_name")
		bp.Integer("age").Change()
		bp.DropColumn("stale")
		bp.Foreign("id").References("id").On("accounts").CascadeOnDelete()

		stmts, handled, err := planner.CompileSchemaBlueprint(bp, catalog)
		require.NoError(t, err)
		require.True(t, handled)
		var sqls []string
		for _, stmt := range stmts {
			sqls = append(sqls, stmt.SQL)
		}
		assert.Equal(t, []string{
			`create table "main"."__temp__users" ("id" integer not null primary key autoincrement, "first_name" varchar not null, "age" integer not null, foreign key("id") references "accounts"("id") on delete cascade)`,
			`insert into "main"."__temp__users" ("id", "first_name", "age") select "id", "name", "age" from "main"."users"`,
			`drop table "main"."users"`,
			`alter table "main"."__temp__users" rename to "users"`,
			`create index "main"."users_name_index" on "users" ("first_name")`,
		}, sqls)
	})
}

func TestSQLiteIndexesRenameAndDropTableCommands(t *testing.T) {
	g := sqliteGrammar(t)

	t.Run("unique index rawIndex and drops including schema-qualified tables", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "users", func(bp *frameworkschema.Blueprint) {
			bp.Unique("email")
			bp.Unique("tenant_id", "email").Name("uq_tenant_email")
			bp.Index("name", "created_at")
			bp.Index("status").Name("idx_users_status")
			bp.RawIndex(`(lower("email"))`, "idx_lower_email")
			bp.DropUnique("email")
			bp.DropUniqueByName("uq_tenant_email")
			bp.DropIndex("name", "created_at")
			bp.DropIndexByName("idx_users_status")
		})
		assert.Equal(t, []string{
			`create unique index "users_email_unique" on "users" ("email")`,
			`create unique index "uq_tenant_email" on "users" ("tenant_id", "email")`,
			`create index "users_name_created_at_index" on "users" ("name", "created_at")`,
			`create index "idx_users_status" on "users" ("status")`,
			`create index "idx_lower_email" on "users" ((lower("email")))`,
			`drop index "users_email_unique"`,
			`drop index "uq_tenant_email"`,
			`drop index "users_name_created_at_index"`,
			`drop index "idx_users_status"`,
		}, sqls)

		qualified := mustCompileBlueprint(t, sqliteGrammar(t, withPrefix("p_")), "p_", "attached.users", func(bp *frameworkschema.Blueprint) {
			bp.Index("email")
			bp.DropIndex("email")
		})
		assert.Equal(t, []string{
			`create index "attached"."attached_p_users_email_index" on "p_users" ("email")`,
			`drop index "attached"."attached_p_users_email_index"`,
		}, qualified)
	})

	t.Run("renameIndex drops and recreates plain and unique indexes", func(t *testing.T) {
		stub := &stubSchema{
			indexes: []contractsdriver.Index{
				{Name: "idx_old_plain", Columns: []string{"first_name", "last_name"}, Unique: false},
				{Name: "idx_old_unique", Columns: []string{"email"}, Unique: true},
			},
		}
		sqls, err := compileBlueprintWithSchema(t, sqliteGrammar(t, withPrefix("p_")), stub, "p_", "users", func(bp *frameworkschema.Blueprint) {
			bp.RenameIndex("idx_old_plain", "idx_new_plain")
			bp.RenameIndex("idx_old_unique", "idx_new_unique")
		})
		require.NoError(t, err)
		assert.Equal(t, []string{
			`drop index "idx_old_plain"`,
			`create index "idx_new_plain" on "p_users" ("first_name", "last_name")`,
			`drop index "idx_old_unique"`,
			`create unique index "idx_new_unique" on "p_users" ("email")`,
		}, sqls)
	})

	t.Run("rename drop and dropIfExists", func(t *testing.T) {
		pg := sqliteGrammar(t, withPrefix("p_"))

		assert.Equal(t, []string{
			`alter table "p_users" rename to "p_accounts"`,
		}, mustCompileBlueprint(t, pg, "p_", "users", func(bp *frameworkschema.Blueprint) {
			bp.Rename("accounts")
		}))

		assert.Equal(t, []string{
			`drop table "p_users"`,
		}, mustCompileBlueprint(t, pg, "p_", "users", func(bp *frameworkschema.Blueprint) {
			bp.Drop()
		}))

		assert.Equal(t, []string{
			`drop table if exists "p_users"`,
		}, mustCompileBlueprint(t, pg, "p_", "users", func(bp *frameworkschema.Blueprint) {
			bp.DropIfExists()
		}))
	})
}
