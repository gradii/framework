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

func TestSQLServerCreateTableOptions(t *testing.T) {
	g := sqlserverGrammar(t)

	t.Run("basic create with identity starting value collation and Unicode defaults", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "users", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.ID().StartingValue(100)
			bp.String("name", 80).Collation("Latin1_General_100_CI_AS").Default("O'Reilly")
		})
		assert.Equal(t, []string{
			"create table [users] ([id] bigint not null identity(100,1) primary key, [name] nvarchar(80) collate Latin1_General_100_CI_AS not null default N'O''Reilly')",
		}, sqls)
	})

	t.Run("schema-qualified bracket wrapping prefix and temporary #table", func(t *testing.T) {
		pg := sqlserverGrammar(t, withPrefix("app_"))
		assert.Equal(t, []string{
			"create table [dbo].[app_users] ([id] int not null identity primary key, [email] nvarchar(255) not null)",
		}, mustCompileBlueprint(t, pg, "app_", "dbo.users", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Increments("id")
			bp.String("email")
		}))

		assert.Equal(t, []string{
			"create table [#app_sessions] ([id] bigint not null identity(5,1) primary key)",
		}, mustCompileBlueprint(t, pg, "app_", "sessions", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Temporary()
			bp.BigIncrements("id").From(5)
		}))
	})

	t.Run("identity with composite primary key command", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "events", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Increments("seq")
			bp.Integer("tenant_id")
			bp.Primary("tenant_id", "seq")
		})
		assert.Equal(t, []string{
			"create table [events] ([seq] int not null identity, [tenant_id] int not null)",
			"alter table [events] add constraint [events_tenant_id_seq_primary] primary key ([tenant_id], [seq])",
		}, sqls)
	})

	t.Run("computed persisted VirtualAs StoredAs and validation errors", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "products", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Integer("price")
			bp.Computed("c_virtual", "[price] - 5")
			bp.Computed("c_persisted", frameworkschema.Expression("[price] * 2")).Persisted()
			bp.Computed("c_persisted_nn", "[price] + 1").Persisted().Nullable(false)
			bp.Integer("v_as").VirtualAs("[price] - 1")
			bp.Integer("s_as").StoredAs("[price] * 3").Nullable(false)
		})
		assert.Equal(t, []string{
			"create table [products] ([price] int not null, [c_virtual] as ([price] - 5), [c_persisted] as ([price] * 2) persisted, [c_persisted_nn] as ([price] + 1) persisted not null, [v_as] as ([price] - 1), [s_as] as ([price] * 3) persisted not null)",
		}, sqls)

		_, err := compileBlueprint(t, g, "", "products", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Computed("invalid_nn", "[price] + 1").Nullable(false)
		})
		require.ErrorIs(t, err, frameworkerrors.SchemaComputedNotNullRequiresPersisted)

		_, err = compileBlueprint(t, g, "", "products", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Integer("invalid_virtual_nn").VirtualAs("[price] + 1").Nullable(false)
		})
		require.ErrorIs(t, err, frameworkerrors.SchemaComputedNotNullRequiresPersisted)
	})
}

func TestSQLServerAllColumnTypes(t *testing.T) {
	g := sqlserverGrammar(t)
	enumConstraint := expectedEnumConstraintName("all_types", "role")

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
		bp.Float("flt_default")
		bp.Float("flt_24", 24)
		bp.Float("flt_plain", 0)
		bp.Double("dbl")
		bp.Decimal("dec_default")
		bp.Decimal("dec_custom").Total(12).Places(4)
		bp.Boolean("flag").Default(true)
		bp.Char("ch_default")
		bp.Char("ch_10", 10)
		bp.String("str_default")
		bp.String("str_100", 100)
		bp.TinyText("tiny_txt")
		bp.Text("txt")
		bp.MediumText("med_txt")
		bp.LongText("long_txt")
		bp.Binary("bin_max")
		bp.Binary("bin_var", 16)
		bp.Binary("bin_fixed", 16).Fixed()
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
		bp.DateTime("dt_col").UseCurrent()
		bp.DateTime("dt_p", 3)
		bp.DateTimeTz("dt_tz")
		bp.DateTimeTz("dt_tz_p", 3)
		bp.Time("tm_col")
		bp.Time("tm_p", 2)
		bp.TimeTz("tm_tz")
		bp.TimeTz("tm_tz_p", 2)
		bp.Timestamp("ts_col").UseCurrent()
		bp.Timestamp("ts_p", 4)
		bp.TimestampTz("ts_tz").UseCurrent()
		bp.TimestampTz("ts_tz_p", 4)
		bp.Timestamps()
		bp.TimestampsTz(2)
		bp.SoftDeletes()
		bp.SoftDeletesTz("removed_at")
		bp.RememberToken()
		bp.Enum("role", []any{"member", "admin", "manager's"}).Default("member")
		bp.RawColumn("raw_col", "varchar(32)")
	})

	assert.Equal(t, []string{
		"create table [all_types] (" +
			"[id] bigint not null identity primary key, " +
			"[big_inc] bigint not null identity primary key, " +
			"[inc] int not null identity primary key, " +
			"[med_inc] int not null identity primary key, " +
			"[small_inc] smallint not null identity primary key, " +
			"[tiny_inc] tinyint not null identity primary key, " +
			"[big_int] bigint not null, " +
			"[int_col] int not null, " +
			"[med_int] int not null, " +
			"[small_int] smallint not null, " +
			"[tiny_int] tinyint not null, " +
			"[flt_default] float(53) not null, " +
			"[flt_24] float(24) not null, " +
			"[flt_plain] float not null, " +
			"[dbl] double precision not null, " +
			"[dec_default] decimal(8, 2) not null, " +
			"[dec_custom] decimal(12, 4) not null, " +
			"[flag] bit not null default '1', " +
			"[ch_default] nchar(255) not null, " +
			"[ch_10] nchar(10) not null, " +
			"[str_default] nvarchar(255) not null, " +
			"[str_100] nvarchar(100) not null, " +
			"[tiny_txt] nvarchar(255) not null, " +
			"[txt] nvarchar(max) not null, " +
			"[med_txt] nvarchar(max) not null, " +
			"[long_txt] nvarchar(max) not null, " +
			"[bin_max] varbinary(max) not null, " +
			"[bin_var] varbinary(16) not null, " +
			"[bin_fixed] binary(16) not null, " +
			"[json_col] nvarchar(max) not null, " +
			"[jsonb_col] nvarchar(max) not null, " +
			"[uuid_col] uniqueidentifier not null, " +
			"[ulid_col] nchar(26) not null, " +
			"[ip_col] nvarchar(45) not null, " +
			"[mac_col] nvarchar(17) not null, " +
			"[yr_col] integer not null, " +
			"[geom_col] geometry not null, " +
			"[geog_col] geography not null, " +
			"[d_col] date not null, " +
			"[dt_col] datetime not null default CURRENT_TIMESTAMP, " +
			"[dt_p] datetime2(3) not null, " +
			"[dt_tz] datetimeoffset not null, " +
			"[dt_tz_p] datetimeoffset(3) not null, " +
			"[tm_col] time not null, " +
			"[tm_p] time(2) not null, " +
			"[tm_tz] time not null, " +
			"[tm_tz_p] time(2) not null, " +
			"[ts_col] datetime not null default CURRENT_TIMESTAMP, " +
			"[ts_p] datetime2(4) not null, " +
			"[ts_tz] datetimeoffset not null default CURRENT_TIMESTAMP, " +
			"[ts_tz_p] datetimeoffset(4) not null, " +
			"[created_at] datetime null, " +
			"[updated_at] datetime null, " +
			"[created_at] datetimeoffset(2) null, " +
			"[updated_at] datetimeoffset(2) null, " +
			"[deleted_at] datetime null, " +
			"[removed_at] datetimeoffset null, " +
			"[remember_token] nvarchar(100) null, " +
			"[role] nvarchar(255) not null default N'member' constraint [" + enumConstraint + "] check ([role] in (N'member', N'admin', N'manager''s')), " +
			"[raw_col] varchar(32) not null)",
	}, sqls)

	for _, unsupported := range []func(*frameworkschema.Blueprint){
		func(bp *frameworkschema.Blueprint) { bp.Set("flags", []any{"a", "b"}) },
		func(bp *frameworkschema.Blueprint) { bp.Vector("embedding", 3) },
		func(bp *frameworkschema.Blueprint) { bp.FullText("body") },
		func(bp *frameworkschema.Blueprint) { bp.DropFullText("body") },
	} {
		_, err := compileBlueprint(t, g, "", "items", unsupported)
		require.ErrorIs(t, err, frameworkerrors.SchemaFeatureNotSupported)
	}

	_, err := compileBlueprint(t, g, "", "items", func(bp *frameworkschema.Blueprint) {
		bp.Enum("role", nil)
	})
	require.ErrorIs(t, err, frameworkerrors.SchemaEnumValuesRequired)
}

func TestSQLServerAlterChangeDropRenameAndExtendedProperties(t *testing.T) {
	g := sqlserverGrammar(t)

	t.Run("alter add and computed persisted change without bindings", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "products", func(bp *frameworkschema.Blueprint) {
			bp.String("sku", 40).Default("SKU-0")
			bp.Computed("total", "[price] * [qty]").Persisted().Change()
			bp.Computed("preview", "[price] - 1").Change()
		})
		assert.Equal(t, []string{
			"alter table [products] add [sku] nvarchar(40) not null default N'SKU-0'",
			"alter table [products] alter column [total] add persisted",
			"alter table [products] alter column [preview] drop persisted",
		}, sqls)
	})

	t.Run("Change drops existing default constraint alters column and adds new default", func(t *testing.T) {
		changeFn := func(bp *frameworkschema.Blueprint) {
			bp.String("name", 120).Nullable().Default("updated").Change()
		}
		_, err := compileBlueprint(t, g, "", "dbo.users", changeFn)
		require.ErrorIs(t, err, frameworkerrors.SchemaBindingsRequireExecution)

		stmts, err := compileBlueprintStatements(t, g, "", "dbo.users", changeFn)
		require.NoError(t, err)
		require.Len(t, stmts, 3)
		assert.Contains(t, stmts[0].SQL, "quotename(object_name(c.default_object_id))")
		assert.Equal(t, []any{"[dbo].[users]", "name"}, stmts[0].Bindings)
		assert.Equal(t, "alter table [dbo].[users] alter column [name] nvarchar(120) null", stmts[1].SQL)
		assert.Equal(t, "alter table [dbo].[users] add default N'updated' for [name]", stmts[2].SQL)
	})

	t.Run("Enum Change planning with catalog validation", func(t *testing.T) {
		_, err := compileBlueprintStatements(t, g, "", "users", func(bp *frameworkschema.Blueprint) {
			bp.Enum("state", []any{"open", "closed"}).Change()
		})
		require.ErrorIs(t, err, frameworkerrors.SchemaEnumCatalogRequired)

		planner, ok := g.(contractsdriver.SchemaBlueprintPlanner)
		require.True(t, ok)
		constraintName := expectedEnumConstraintName("users", "state")
		catalog := &stubCatalog{
			selectFunc: func(stmt contractsdriver.SchemaStatement) ([]map[string]any, error) {
				if strings.Contains(stmt.SQL, "sys.check_constraints") {
					return []map[string]any{{
						"name":            constraintName,
						"definition":      "([state]=N'open')",
						"is_system_named": false,
						"single_column":   1,
					}}, nil
				}
				return nil, nil
			},
		}
		bp := frameworkschema.NewBlueprint(&stubSchema{}, "", "users")
		bp.Enum("state", []any{"open", "closed"}).Default("open").Change()
		stmts, handled, err := planner.CompileSchemaBlueprint(bp, catalog)
		require.NoError(t, err)
		require.True(t, handled)
		require.Len(t, stmts, 5)
		assert.Equal(t, "alter table [users] drop constraint ["+constraintName+"]", stmts[0].SQL)
		assert.Equal(t, []any{"[users]", "state"}, stmts[1].Bindings)
		assert.Equal(t, "alter table [users] alter column [state] nvarchar(255) not null", stmts[2].SQL)
		assert.Equal(t, "alter table [users] with check add constraint ["+constraintName+"] check ([state] in (N'open', N'closed'))", stmts[3].SQL)
		assert.Equal(t, "alter table [users] add default N'open' for [state]", stmts[4].SQL)
	})

	t.Run("DropColumn cleans up default constraints before dropping columns", func(t *testing.T) {
		dropFn := func(bp *frameworkschema.Blueprint) {
			bp.DropColumn("foo", "bar")
		}
		_, err := compileBlueprint(t, g, "", "users", dropFn)
		require.ErrorIs(t, err, frameworkerrors.SchemaBindingsRequireExecution)

		stmts, err := compileBlueprintStatements(t, sqlserverGrammar(t, withPrefix("p_")), "p_", "dbo.users", dropFn)
		require.NoError(t, err)
		require.Len(t, stmts, 2)
		assert.Contains(t, stmts[0].SQL, "from sys.columns c where c.object_id = object_id(?) and c.name in (?,?)")
		assert.Equal(t, []any{"[dbo].[p_users]", "foo", "bar"}, stmts[0].Bindings)
		assert.Equal(t, "alter table [dbo].[p_users] drop column [foo], [bar]", stmts[1].SQL)
	})

	t.Run("RenameColumn RenameIndex and Rename via sp_rename", func(t *testing.T) {
		pg := sqlserverGrammar(t, withPrefix("p_"))

		renameColStmts, err := compileBlueprintStatements(t, pg, "p_", "dbo.users", func(bp *frameworkschema.Blueprint) {
			bp.RenameColumn("old_col", "new_col")
		})
		require.NoError(t, err)
		assert.Equal(t, []contractsdriver.SchemaStatement{
			{SQL: "exec sp_rename ?, ?, 'COLUMN'", Bindings: []any{"[dbo].[p_users].[old_col]", "new_col"}},
		}, renameColStmts)

		renameIdxStmts, err := compileBlueprintStatements(t, pg, "p_", "dbo.users", func(bp *frameworkschema.Blueprint) {
			bp.RenameIndex("idx_old", "idx_new")
		})
		require.NoError(t, err)
		assert.Equal(t, []contractsdriver.SchemaStatement{
			{SQL: "exec sp_rename ?, ?, 'INDEX'", Bindings: []any{"[dbo].[p_users].[idx_old]", "idx_new"}},
		}, renameIdxStmts)

		renameTblStmts, err := compileBlueprintStatements(t, pg, "p_", "users", func(bp *frameworkschema.Blueprint) {
			bp.Rename("accounts")
		})
		require.NoError(t, err)
		assert.Equal(t, []contractsdriver.SchemaStatement{
			{SQL: "exec sp_rename ?, ?", Bindings: []any{"[p_users]", "p_accounts"}},
		}, renameTblStmts)
	})

	t.Run("TableComment and column Comment via MS_Description extended properties", func(t *testing.T) {
		pg := sqlserverGrammar(t, withPrefix("p_"))
		stmts, err := compileBlueprintStatements(t, pg, "p_", "dbo.users", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.String("email").Comment("Primary email")
			bp.String("cleared").Comment("")
			bp.Comment("Users table")
		})
		require.NoError(t, err)
		require.Len(t, stmts, 4)
		assert.Equal(t, "create table [dbo].[p_users] ([email] nvarchar(255) not null, [cleared] nvarchar(255) not null)", stmts[0].SQL)
		assert.Contains(t, stmts[1].SQL, "sp_addextendedproperty")
		assert.Equal(t, []any{"dbo", "p_users", "", "Users table"}, stmts[1].Bindings)
		assert.Contains(t, stmts[2].SQL, "@level2type=N'COLUMN'")
		assert.Equal(t, []any{"dbo", "p_users", "email", "Primary email"}, stmts[2].Bindings)
		assert.Contains(t, stmts[3].SQL, "sp_dropextendedproperty")
		assert.Equal(t, []any{"dbo", "p_users", "cleared", ""}, stmts[3].Bindings)
	})
}

func TestSQLServerIndexesForeignKeysAndDropTableCommands(t *testing.T) {
	g := sqlserverGrammar(t)

	t.Run("primary unique index spatial raw and drops", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "dbo.users", func(bp *frameworkschema.Blueprint) {
			bp.Primary("id")
			bp.Unique("email")
			bp.Unique("tenant_id", "email").Name("uq_tenant_email")
			bp.Index("created_at")
			bp.Index("first_name", "last_name").Name("idx_full_name")
			bp.SpatialIndex("location")
			bp.RawIndex("([email] asc)", "idx_raw_email")
			bp.DropPrimary("id")
			bp.DropUnique("email")
			bp.DropUniqueByName("uq_tenant_email")
			bp.DropIndex("created_at")
			bp.DropIndexByName("idx_full_name")
			bp.DropSpatialIndex("location")
		})
		assert.Equal(t, []string{
			"alter table [dbo].[users] add constraint [dbo_users_id_primary] primary key ([id])",
			"create unique index [dbo_users_email_unique] on [dbo].[users] ([email])",
			"create unique index [uq_tenant_email] on [dbo].[users] ([tenant_id], [email])",
			"create index [dbo_users_created_at_index] on [dbo].[users] ([created_at])",
			"create index [idx_full_name] on [dbo].[users] ([first_name], [last_name])",
			"create spatial index [dbo_users_location_spatialindex] on [dbo].[users] ([location])",
			"create index [idx_raw_email] on [dbo].[users] (([email] asc))",
			"alter table [dbo].[users] drop constraint [dbo_users_id_primary]",
			"drop index [dbo_users_email_unique] on [dbo].[users]",
			"drop index [uq_tenant_email] on [dbo].[users]",
			"drop index [dbo_users_created_at_index] on [dbo].[users]",
			"drop index [idx_full_name] on [dbo].[users]",
			"drop index [dbo_users_location_spatialindex] on [dbo].[users]",
		}, sqls)
	})

	t.Run("foreign keys and drop / dropIfExists", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "posts", func(bp *frameworkschema.Blueprint) {
			bp.Foreign("user_id").References("id").On("users").CascadeOnDelete().CascadeOnUpdate()
			bp.Foreign("category_id").References("id").On("categories").Name("fk_posts_cat").RestrictOnDelete()
			bp.Foreign("editor_id").References("id").On("users").NullOnDelete().NoActionOnUpdate()
			bp.ForeignUuid("org_id").Constrained("organizations", "id", "fk_posts_org")
			bp.ForeignUlid("team_id").Constrained("teams", "id", "fk_posts_team")
			bp.DropForeign("user_id")
			bp.DropForeignByName("fk_posts_cat")
		})
		assert.Equal(t, []string{
			"alter table [posts] add constraint [posts_user_id_foreign] foreign key ([user_id]) references [users] ([id]) on delete cascade on update cascade",
			"alter table [posts] add constraint [fk_posts_cat] foreign key ([category_id]) references [categories] ([id]) on delete restrict",
			"alter table [posts] add constraint [posts_editor_id_foreign] foreign key ([editor_id]) references [users] ([id]) on delete set null on update no action",
			"alter table [posts] add [org_id] uniqueidentifier not null",
			"alter table [posts] add constraint [fk_posts_org] foreign key ([org_id]) references [organizations] ([id])",
			"alter table [posts] add [team_id] nchar(26) not null",
			"alter table [posts] add constraint [fk_posts_team] foreign key ([team_id]) references [teams] ([id])",
			"alter table [posts] drop constraint [posts_user_id_foreign]",
			"alter table [posts] drop constraint [fk_posts_cat]",
		}, sqls)

		pg := sqlserverGrammar(t, withPrefix("p_"))
		assert.Equal(t, []string{
			"drop table [dbo].[p_users]",
		}, mustCompileBlueprint(t, pg, "p_", "dbo.users", func(bp *frameworkschema.Blueprint) {
			bp.Drop()
		}))
		assert.Equal(t, []string{
			"if object_id('[dbo].[p_users]', 'U') is not null drop table [dbo].[p_users]",
		}, mustCompileBlueprint(t, pg, "p_", "dbo.users", func(bp *frameworkschema.Blueprint) {
			bp.DropIfExists()
		}))
	})
}
