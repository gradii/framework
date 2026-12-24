package schema

import (
	"testing"

	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	frameworkschema "github.com/gradii/framework/database/schema"
	frameworkerrors "github.com/gradii/framework/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMySQLCreateTableOptions(t *testing.T) {
	t.Run("basic create with connection charset and collation defaults", func(t *testing.T) {
		g := mysqlGrammar(t, withCharset("utf8mb4"), withCollation("utf8mb4_unicode_ci"))
		sqls := mustCompileBlueprint(t, g, "", "users", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Increments("id")
			bp.String("email")
		})
		assert.Equal(t, []string{
			"create table `users` (`id` int unsigned not null auto_increment primary key, `email` varchar(255) not null) default character set `utf8mb4` collate 'utf8mb4_unicode_ci'",
		}, sqls)
	})

	t.Run("blueprint charset collation engine temporary prefix and composite primary", func(t *testing.T) {
		g := mysqlGrammar(t, withPrefix("app_"), withCharset("utf8"), withCollation("utf8_general_ci"))
		sqls := mustCompileBlueprint(t, g, "app_", "catalog.user_roles", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Temporary()
			bp.Charset("latin1")
			bp.Collation("latin1_swedish_ci")
			bp.Engine("InnoDB")
			bp.UnsignedBigInteger("user_id")
			bp.UnsignedBigInteger("role_id")
			bp.Primary("user_id", "role_id")
		})
		assert.Equal(t, []string{
			"create temporary table `catalog`.`app_user_roles` (`user_id` bigint unsigned not null, `role_id` bigint unsigned not null, primary key (`user_id`, `role_id`)) default character set `latin1` collate 'latin1_swedish_ci' engine = InnoDB",
		}, sqls)
	})

	t.Run("InnoDb helper and auto_increment starting value", func(t *testing.T) {
		g := mysqlGrammar(t, withDatabase("orders_db"))
		sqls := mustCompileBlueprint(t, g, "", "orders", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.InnoDb()
			bp.BigIncrements("id").StartingValue(1000)
			bp.String("number", 32)
		})
		assert.Equal(t, []string{
			"create table `orders` (`id` bigint unsigned not null auto_increment primary key, `number` varchar(32) not null) engine = InnoDB",
			"alter table `orders` auto_increment = 1000",
		}, sqls)
	})

	t.Run("auto_increment with composite primary omits inline primary key on column", func(t *testing.T) {
		g := mysqlGrammar(t)
		sqls := mustCompileBlueprint(t, g, "", "shards", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Increments("seq")
			bp.Integer("tenant_id")
			bp.Primary("tenant_id", "seq")
		})
		assert.Equal(t, []string{
			"create table `shards` (`seq` int unsigned not null auto_increment, `tenant_id` int not null, primary key (`tenant_id`, `seq`))",
		}, sqls)
	})

	t.Run("connection engine config fallback and blueprint override", func(t *testing.T) {
		g := mysqlGrammar(t, withEngine("InnoDB"))
		sqls := mustCompileBlueprint(t, g, "", "users", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.ID()
		})
		assert.Equal(t, []string{
			"create table `users` (`id` bigint unsigned not null auto_increment primary key) engine = InnoDB",
		}, sqls)

		override := mustCompileBlueprint(t, g, "", "users", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Engine("MEMORY")
			bp.ID()
		})
		assert.Equal(t, []string{
			"create table `users` (`id` bigint unsigned not null auto_increment primary key) engine = MEMORY",
		}, override)
	})
}

func TestMySQLAlterAndModifiers(t *testing.T) {
	g := mysqlGrammar(t)

	sqls := mustCompileBlueprint(t, g, "", "users", func(bp *frameworkschema.Blueprint) {
		bp.Double("amount").Nullable().Invisible().After("name").Change()
		bp.Timestamp("added_at", 4).Nullable(false).UseCurrent().UseCurrentOnUpdate().Change()
		bp.Enum("difficulty", []any{"easy", "hard"}).Default("easy").Charset("utf8mb4").Collation("utf8mb4_unicode_ci").Change()
		bp.Geometry("positions", "multipolygon", 4326).StoredAs("ST_GeomFromText('MULTIPOLYGON(((0 0,1 1,1 0,0 0)))', 4326)").Change()
		bp.BigIncrements("id").First().From(10).Comment("primary's comment\\path").Change()
		bp.String("nickname", 80).Default(frameworkschema.Expression("('guest')")).After("email").Instant()
	})

	assert.Equal(t, []string{
		"alter table `users` modify `amount` double null invisible after `name`",
		"alter table `users` modify `added_at` timestamp(4) not null default CURRENT_TIMESTAMP(4) on update CURRENT_TIMESTAMP(4)",
		"alter table `users` modify `difficulty` enum('easy', 'hard') character set `utf8mb4` collate 'utf8mb4_unicode_ci' not null default 'easy'",
		"alter table `users` modify `positions` multipolygon srid 4326 as (ST_GeomFromText('MULTIPOLYGON(((0 0,1 1,1 0,0 0)))', 4326)) stored",
		"alter table `users` modify `id` bigint unsigned not null auto_increment primary key comment 'primary''s comment\\\\path' first",
		"alter table `users` add `nickname` varchar(80) not null default ('guest') after `email`, algorithm=instant",
		"alter table `users` auto_increment = 10",
	}, sqls)

	generatedSqls := mustCompileBlueprint(t, g, "", "products", func(bp *frameworkschema.Blueprint) {
		bp.Integer("price")
		bp.Integer("virtual_nullable").VirtualAs("price - 5")
		bp.Integer("virtual_not_null").VirtualAs(frameworkschema.Expression("price - 5")).Nullable(false)
		bp.Integer("stored_nullable").StoredAs("price * 2")
		bp.Integer("stored_not_null").StoredAs(frameworkschema.Expression("price * 2")).Nullable(false).Invisible()
	})
	assert.Equal(t, []string{
		"alter table `products` add `price` int not null",
		"alter table `products` add `virtual_nullable` int as (price - 5)",
		"alter table `products` add `virtual_not_null` int as (price - 5) not null",
		"alter table `products` add `stored_nullable` int as (price * 2) stored",
		"alter table `products` add `stored_not_null` int as (price * 2) stored not null invisible",
	}, generatedSqls)
}

func TestMySQLAllColumnTypes(t *testing.T) {
	g := mysqlGrammar(t)

	t.Run("incrementing and integer family", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "numbers", func(bp *frameworkschema.Blueprint) {
			bp.BigIncrements("big_inc")
			bp.Increments("inc")
			bp.IntegerIncrements("int_inc")
			bp.MediumIncrements("med_inc")
			bp.SmallIncrements("small_inc")
			bp.TinyIncrements("tiny_inc")
			bp.BigInteger("big_val")
			bp.Integer("int_val")
			bp.MediumInteger("med_val")
			bp.SmallInteger("small_val")
			bp.TinyInteger("tiny_val")
			bp.UnsignedBigInteger("ubig_val")
			bp.UnsignedInteger("uint_val")
			bp.UnsignedMediumInteger("umed_val")
			bp.UnsignedSmallInteger("usmall_val")
			bp.UnsignedTinyInteger("utiny_val")
		})
		assert.Equal(t, []string{
			"alter table `numbers` add `big_inc` bigint unsigned not null auto_increment primary key",
			"alter table `numbers` add `inc` int unsigned not null auto_increment primary key",
			"alter table `numbers` add `int_inc` int unsigned not null auto_increment primary key",
			"alter table `numbers` add `med_inc` mediumint unsigned not null auto_increment primary key",
			"alter table `numbers` add `small_inc` smallint unsigned not null auto_increment primary key",
			"alter table `numbers` add `tiny_inc` tinyint unsigned not null auto_increment primary key",
			"alter table `numbers` add `big_val` bigint not null",
			"alter table `numbers` add `int_val` int not null",
			"alter table `numbers` add `med_val` mediumint not null",
			"alter table `numbers` add `small_val` smallint not null",
			"alter table `numbers` add `tiny_val` tinyint not null",
			"alter table `numbers` add `ubig_val` bigint unsigned not null",
			"alter table `numbers` add `uint_val` int unsigned not null",
			"alter table `numbers` add `umed_val` mediumint unsigned not null",
			"alter table `numbers` add `usmall_val` smallint unsigned not null",
			"alter table `numbers` add `utiny_val` tinyint unsigned not null",
		}, sqls)
	})

	t.Run("floating decimal boolean strings texts binary json enum set uuid ulid vector", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "types", func(bp *frameworkschema.Blueprint) {
			bp.Float("f_default")
			bp.Float("f_custom", 24)
			bp.Float("f_plain", 0)
			bp.Double("dbl")
			bp.Decimal("dec_default")
			bp.Decimal("dec_custom").Total(12).Places(4)
			bp.Boolean("active").Default(true)
			bp.Boolean("archived").Default(false)
			bp.Char("code_default")
			bp.Char("code_fixed", 4)
			bp.String("title_default")
			bp.String("title_short", 64)
			bp.TinyText("tiny_txt")
			bp.Text("txt")
			bp.MediumText("med_txt")
			bp.LongText("long_txt")
			bp.Binary("bin_blob")
			bp.Binary("bin_var", 16)
			bp.Binary("bin_fixed", 16).Fixed()
			bp.Json("meta_json")
			bp.Jsonb("meta_jsonb")
			bp.Enum("status", []any{"draft", "published", "it's_archived"})
			bp.Set("tags", []any{"go", "sql"})
			bp.Uuid("uuid_col")
			bp.Ulid("ulid_default")
			bp.Ulid("ulid_custom", 32)
			bp.IpAddress("ip")
			bp.MacAddress("mac")
			bp.Vector("vec_any")
			bp.Vector("vec_384", 384)
			bp.RememberToken()
			bp.RawColumn("raw_col", "bit(4)")
		})
		assert.Equal(t, []string{
			"alter table `types` add `f_default` float(53) not null",
			"alter table `types` add `f_custom` float(24) not null",
			"alter table `types` add `f_plain` float not null",
			"alter table `types` add `dbl` double not null",
			"alter table `types` add `dec_default` decimal(8, 2) not null",
			"alter table `types` add `dec_custom` decimal(12, 4) not null",
			"alter table `types` add `active` tinyint(1) not null default '1'",
			"alter table `types` add `archived` tinyint(1) not null default '0'",
			"alter table `types` add `code_default` char(255) not null",
			"alter table `types` add `code_fixed` char(4) not null",
			"alter table `types` add `title_default` varchar(255) not null",
			"alter table `types` add `title_short` varchar(64) not null",
			"alter table `types` add `tiny_txt` tinytext not null",
			"alter table `types` add `txt` text not null",
			"alter table `types` add `med_txt` mediumtext not null",
			"alter table `types` add `long_txt` longtext not null",
			"alter table `types` add `bin_blob` blob not null",
			"alter table `types` add `bin_var` varbinary(16) not null",
			"alter table `types` add `bin_fixed` binary(16) not null",
			"alter table `types` add `meta_json` json not null",
			"alter table `types` add `meta_jsonb` json not null",
			"alter table `types` add `status` enum('draft', 'published', 'it''s_archived') not null",
			"alter table `types` add `tags` set('go', 'sql') not null",
			"alter table `types` add `uuid_col` char(36) not null",
			"alter table `types` add `ulid_default` char(26) not null",
			"alter table `types` add `ulid_custom` char(32) not null",
			"alter table `types` add `ip` varchar(45) not null",
			"alter table `types` add `mac` varchar(17) not null",
			"alter table `types` add `vec_any` vector not null",
			"alter table `types` add `vec_384` vector(384) not null",
			"alter table `types` add `remember_token` varchar(100) null",
			"alter table `types` add `raw_col` bit(4) not null",
		}, sqls)
	})

	t.Run("temporal soft-delete and spatial types", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "events", func(bp *frameworkschema.Blueprint) {
			bp.Date("event_date")
			bp.Year("birth_year")
			bp.DateTime("dt")
			bp.DateTime("dt_p", 3)
			bp.DateTimeTz("dt_tz")
			bp.DateTimeTz("dt_tz_p", 3)
			bp.Time("tm")
			bp.Time("tm_p", 2)
			bp.TimeTz("tm_tz")
			bp.TimeTz("tm_tz_p", 2)
			bp.Timestamp("ts").Default("2025-01-01 00:00:00")
			bp.Timestamp("ts_p", 6)
			bp.TimestampTz("ts_tz")
			bp.TimestampTz("ts_tz_p", 6)
			bp.SoftDeletes()
			bp.SoftDeletes("archived_at")
			bp.SoftDeletesTz("archived_tz_at")
			bp.SoftDeletesDatetime("deleted_dt_at")
			bp.Timestamps()
			bp.TimestampsTz(3)
			bp.DateTimes(2)
			bp.Geometry("geom_default")
			bp.Geometry("geom_pt", "point")
			bp.Geometry("geom_pt_srid", "point", 4326)
			bp.Geometry("geom_ls", "linestring")
			bp.Geometry("geom_poly", "polygon")
			bp.Geometry("geom_gc", "geometrycollection")
			bp.Geometry("geom_mpt", "multipoint")
			bp.Geometry("geom_mls", "multilinestring")
			bp.Geometry("geom_mpoly", "multipolygon")
			bp.Geography("geog_default")
		})
		assert.Equal(t, []string{
			"alter table `events` add `event_date` date not null",
			"alter table `events` add `birth_year` year not null",
			"alter table `events` add `dt` datetime not null",
			"alter table `events` add `dt_p` datetime(3) not null",
			"alter table `events` add `dt_tz` datetime not null",
			"alter table `events` add `dt_tz_p` datetime(3) not null",
			"alter table `events` add `tm` time not null",
			"alter table `events` add `tm_p` time(2) not null",
			"alter table `events` add `tm_tz` time not null",
			"alter table `events` add `tm_tz_p` time(2) not null",
			"alter table `events` add `ts` timestamp not null default '2025-01-01 00:00:00'",
			"alter table `events` add `ts_p` timestamp(6) not null",
			"alter table `events` add `ts_tz` timestamp not null",
			"alter table `events` add `ts_tz_p` timestamp(6) not null",
			"alter table `events` add `deleted_at` timestamp null",
			"alter table `events` add `archived_at` timestamp null",
			"alter table `events` add `archived_tz_at` timestamp null",
			"alter table `events` add `deleted_dt_at` datetime null",
			"alter table `events` add `created_at` timestamp null",
			"alter table `events` add `updated_at` timestamp null",
			"alter table `events` add `created_at` timestamp(3) null",
			"alter table `events` add `updated_at` timestamp(3) null",
			"alter table `events` add `created_at` datetime(2) null",
			"alter table `events` add `updated_at` datetime(2) null",
			"alter table `events` add `geom_default` geometry not null",
			"alter table `events` add `geom_pt` point not null",
			"alter table `events` add `geom_pt_srid` point srid 4326 not null",
			"alter table `events` add `geom_ls` linestring not null",
			"alter table `events` add `geom_poly` polygon not null",
			"alter table `events` add `geom_gc` geometrycollection not null",
			"alter table `events` add `geom_mpt` multipoint not null",
			"alter table `events` add `geom_mls` multilinestring not null",
			"alter table `events` add `geom_mpoly` multipolygon not null",
			"alter table `events` add `geog_default` geometry srid 4326 not null",
		}, sqls)
	})

	t.Run("Computed without type returns SchemaComputedRequiresType", func(t *testing.T) {
		_, err := compileBlueprint(t, g, "", "items", func(bp *frameworkschema.Blueprint) {
			bp.Computed("total", "price * qty")
		})
		require.ErrorIs(t, err, frameworkerrors.SchemaComputedRequiresType)
	})
}

func TestMySQLIndexesForeignKeysAndTableCommands(t *testing.T) {
	g := mysqlGrammar(t)

	t.Run("indexes and index drops and renames", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "users", func(bp *frameworkschema.Blueprint) {
			bp.Primary("id")
			bp.Unique("email")
			bp.Unique("tenant_id", "email").Name("uq_tenant_email").Algorithm("btree")
			bp.Index("created_at")
			bp.Index("first_name", "last_name").Name("idx_full_name").Algorithm("hash")
			bp.FullText("bio")
			bp.FullText("title", "bio").Name("ft_search")
			bp.SpatialIndex("location")
			bp.RawIndex("(lower(`email`))", "idx_lower_email")
			bp.RenameIndex("idx_old", "idx_new")
			bp.DropPrimary()
			bp.DropUnique("email")
			bp.DropUniqueByName("uq_tenant_email")
			bp.DropIndex("created_at")
			bp.DropIndexByName("idx_full_name")
			bp.DropFullText("bio")
			bp.DropFullTextByName("ft_search")
			bp.DropSpatialIndex("location")
		})
		assert.Equal(t, []string{
			"alter table `users` add primary key (`id`)",
			"alter table `users` add unique `users_email_unique`(`email`)",
			"alter table `users` add unique `uq_tenant_email` using btree(`tenant_id`, `email`)",
			"alter table `users` add index `users_created_at_index`(`created_at`)",
			"alter table `users` add index `idx_full_name` using hash(`first_name`, `last_name`)",
			"alter table `users` add fulltext `users_bio_fulltext`(`bio`)",
			"alter table `users` add fulltext `ft_search`(`title`, `bio`)",
			// NOTE(goravel-mysql/schema_compiler.go:191): emits "add spatial `...`" (valid MySQL synonym for Laravel's "add spatial index `...`").
			"alter table `users` add spatial `users_location_spatialindex`(`location`)",
			"alter table `users` add index `idx_lower_email`((lower(`email`)))",
			"alter table `users` rename index `idx_old` to `idx_new`",
			"alter table `users` drop primary key",
			"alter table `users` drop index `users_email_unique`",
			"alter table `users` drop index `uq_tenant_email`",
			"alter table `users` drop index `users_created_at_index`",
			"alter table `users` drop index `idx_full_name`",
			"alter table `users` drop index `users_bio_fulltext`",
			"alter table `users` drop index `ft_search`",
			"alter table `users` drop index `users_location_spatialindex`",
		}, sqls)
	})

	t.Run("foreign keys and referential actions", func(t *testing.T) {
		sqls := mustCompileBlueprint(t, g, "", "posts", func(bp *frameworkschema.Blueprint) {
			bp.Foreign("user_id").References("id").On("users").CascadeOnDelete().CascadeOnUpdate()
			bp.Foreign("category_id").References("id").On("categories").Name("fk_post_cat").RestrictOnDelete().RestrictOnUpdate()
			bp.Foreign("editor_id").References("id").On("users").NullOnDelete().NoActionOnUpdate()
			bp.Foreign("reviewer_id").References("id").On("users").NoActionOnDelete()
			bp.ForeignUuid("org_id").Constrained("organizations", "id", "fk_post_org")
			bp.ForeignUlid("team_id").Constrained("teams", "id", "fk_post_team")
			bp.DropForeign("user_id")
			bp.DropForeignByName("fk_post_cat")
			bp.DropConstrainedForeignId("editor_id")
		})
		assert.Equal(t, []string{
			"alter table `posts` add constraint `posts_user_id_foreign` foreign key (`user_id`) references `users` (`id`) on delete cascade on update cascade",
			"alter table `posts` add constraint `fk_post_cat` foreign key (`category_id`) references `categories` (`id`) on delete restrict on update restrict",
			"alter table `posts` add constraint `posts_editor_id_foreign` foreign key (`editor_id`) references `users` (`id`) on delete set null on update no action",
			"alter table `posts` add constraint `posts_reviewer_id_foreign` foreign key (`reviewer_id`) references `users` (`id`) on delete no action",
			"alter table `posts` add `org_id` char(36) not null",
			"alter table `posts` add constraint `fk_post_org` foreign key (`org_id`) references `organizations` (`id`)",
			"alter table `posts` add `team_id` char(26) not null",
			"alter table `posts` add constraint `fk_post_team` foreign key (`team_id`) references `teams` (`id`)",
			"alter table `posts` drop foreign key `posts_user_id_foreign`",
			"alter table `posts` drop foreign key `fk_post_cat`",
			"alter table `posts` drop foreign key `posts_editor_id_foreign`",
			"alter table `posts` drop `editor_id`",
		}, sqls)
	})

	t.Run("rename drop dropIfExists dropColumn and tableComment", func(t *testing.T) {
		assert.Equal(t, []string{
			"rename table `p_users` to `p_accounts`",
		}, mustCompileBlueprint(t, mysqlGrammar(t, withPrefix("p_")), "p_", "users", func(bp *frameworkschema.Blueprint) {
			bp.Rename("accounts")
		}))

		assert.Equal(t, []string{
			"drop table `p_users`",
		}, mustCompileBlueprint(t, mysqlGrammar(t, withPrefix("p_")), "p_", "users", func(bp *frameworkschema.Blueprint) {
			bp.Drop()
		}))

		assert.Equal(t, []string{
			"drop table if exists `p_users`",
		}, mustCompileBlueprint(t, mysqlGrammar(t, withPrefix("p_")), "p_", "users", func(bp *frameworkschema.Blueprint) {
			bp.DropIfExists()
		}))

		assert.Equal(t, []string{
			"alter table `users` drop `first`, drop `second`",
		}, mustCompileBlueprint(t, g, "", "users", func(bp *frameworkschema.Blueprint) {
			bp.DropColumn("first", "second")
		}))

		assert.Equal(t, []string{
			"alter table `users` comment = 'User accounts'",
		}, mustCompileBlueprint(t, g, "", "users", func(bp *frameworkschema.Blueprint) {
			bp.Comment("User accounts")
		}))
	})
}

func TestMySQLAndMariaDBVersionBranches(t *testing.T) {
	expr := "price * quantity"
	legacyColumns := []contractsdriver.Column{
		{
			Name:         "title",
			Type:         "varchar(120)",
			TypeName:     "varchar",
			Collation:    "utf8mb4_bin",
			Nullable:     true,
			DefaultKnown: true,
			DefaultValue: "untitled",
			Comment:      "book's title",
		},
		{
			Name:         "count",
			Type:         "int unsigned",
			TypeName:     "int",
			Nullable:     false,
			DefaultKnown: true,
			DefaultValue: 0,
			Extra:        "INVISIBLE",
		},
		{
			Name:         "touched_at",
			Type:         "timestamp(3)",
			TypeName:     "timestamp",
			Nullable:     false,
			DefaultKnown: true,
			DefaultValue: "CURRENT_TIMESTAMP(3)",
			Extra:        "DEFAULT_GENERATED on update CURRENT_TIMESTAMP(3)",
		},
		{
			Name:       "total",
			Type:       "int",
			TypeName:   "int",
			Nullable:   true,
			Generation: &contractsdriver.ColumnGeneration{Type: "virtual", Expression: &expr},
		},
	}

	t.Run("MySQL 8.0.3+ vs MySQL 5.7 / 8.0.2 rename column", func(t *testing.T) {
		for _, ver := range []string{"8.0.3", "8.0.32", "8.4.0"} {
			g := mysqlGrammar(t, withServerVersion(ver))
			sqls := mustCompileBlueprint(t, g, "", "books", func(bp *frameworkschema.Blueprint) {
				bp.RenameColumn("title", "heading")
			})
			assert.Equal(t, []string{"alter table `books` rename column `title` to `heading`"}, sqls)
		}

		for _, ver := range []string{"5.7.44", "8.0.2"} {
			g := mysqlGrammar(t, withServerVersion(ver))
			sqls, err := compileBlueprintWithSchema(t, g, &stubSchema{columns: legacyColumns}, "", "books", func(bp *frameworkschema.Blueprint) {
				bp.RenameColumn("title", "heading")
				bp.RenameColumn("count", "views")
				bp.RenameColumn("touched_at", "updated_at")
				bp.RenameColumn("total", "grand_total")
			})
			require.NoError(t, err)
			assert.Equal(t, []string{
				"alter table `books` change `title` `heading` varchar(120) collate `utf8mb4_bin` null default 'untitled' comment 'book''s title'",
				"alter table `books` change `count` `views` int unsigned not null default 0 invisible",
				"alter table `books` change `touched_at` `updated_at` timestamp(3) not null default CURRENT_TIMESTAMP(3) on update CURRENT_TIMESTAMP(3)",
				"alter table `books` change `total` `grand_total` int as (price * quantity) virtual null",
			}, sqls)
		}
	})

	t.Run("MariaDB 10.5.2+ vs MariaDB 10.4 / 10.5.1 rename column and spatial ref_system_id", func(t *testing.T) {
		for _, ver := range []string{"10.5.2-MariaDB", "10.11.8-MariaDB", "5.5.5-10.11.6-MariaDB"} {
			g := mysqlGrammar(t, withDriverName("mariadb"), withServerVersion(ver))
			sqls := mustCompileBlueprint(t, g, "", "books", func(bp *frameworkschema.Blueprint) {
				bp.RenameColumn("title", "heading")
			})
			assert.Equal(t, []string{"alter table `books` rename column `title` to `heading`"}, sqls)
		}

		for _, ver := range []string{"10.4.32-MariaDB", "10.5.1-MariaDB", "5.5.5-10.4.32-MariaDB"} {
			g := mysqlGrammar(t, withDriverName("mariadb"), withServerVersion(ver))
			sqls, err := compileBlueprintWithSchema(t, g, &stubSchema{columns: legacyColumns[:1]}, "", "books", func(bp *frameworkschema.Blueprint) {
				bp.RenameColumn("title", "heading")
			})
			require.NoError(t, err)
			assert.Equal(t, []string{
				"alter table `books` change `title` `heading` varchar(120) collate `utf8mb4_bin` null default untitled comment 'book''s title'",
			}, sqls)
		}

		mariaGrammar := mysqlGrammar(t, withDriverName("mariadb"), withServerVersion("10.11.8-MariaDB"))
		sqls := mustCompileBlueprint(t, mariaGrammar, "", "places", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Geometry("pt", "point", 4326)
			bp.Geography("geog")
			bp.Uuid("id")
			bp.Json("payload")
		})
		assert.Equal(t, []string{
			"create table `places` (`pt` point ref_system_id=4326 not null, `geog` geometry ref_system_id=4326 not null, `id` uuid not null, `payload` json not null)",
		}, sqls)

		mariaLegacyUuid := mysqlGrammar(t, withDriverName("mariadb"), withServerVersion("10.6.16-MariaDB"))
		legacyUuidSQL := mustCompileBlueprint(t, mariaLegacyUuid, "", "places", func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Uuid("id")
		})
		assert.Equal(t, []string{
			"create table `places` (`id` char(36) not null)",
		}, legacyUuidSQL)
	})

	t.Run("server version error propagation", func(t *testing.T) {
		g := mysqlGrammar(t, withServerVersionError(frameworkerrors.DatabaseConnectionIsNil))
		_, err := compileBlueprint(t, g, "", "places", func(bp *frameworkschema.Blueprint) {
			bp.Geometry("pt", "point", 4326)
		})
		require.ErrorIs(t, err, frameworkerrors.DatabaseConnectionIsNil)
	})
}
