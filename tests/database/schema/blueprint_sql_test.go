package schema

import (
	"testing"

	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	frameworkschema "github.com/gradii/framework/database/schema"
	frameworkerrors "github.com/gradii/framework/errors"
	"github.com/gradii/framework/testing/utils"
	"github.com/gradii/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBlueprintDefaultAndPrefixedIndexNames(t *testing.T) {
	t.Run("default names without prefix", func(t *testing.T) {
		bp := frameworkschema.NewBlueprint(&stubSchema{}, "", "users")
		bp.Primary("id")
		bp.Unique("foo", "bar")
		bp.Index("foo")
		bp.FullText("body", "title")
		bp.Foreign("order_id").References("id").On("orders")

		cmds := bp.GetCommands()
		require.Len(t, cmds, 5)
		assert.Equal(t, "users_id_primary", cmds[0].Index)
		assert.Equal(t, "users_foo_bar_unique", cmds[1].Index)
		assert.Equal(t, "users_foo_index", cmds[2].Index)
		assert.Equal(t, "users_body_title_fulltext", cmds[3].Index)
		assert.Equal(t, "users_order_id_foreign", cmds[4].Index)

		geoBp := frameworkschema.NewBlueprint(&stubSchema{}, "", "geo")
		geoBp.SpatialIndex("coordinates")
		require.Len(t, geoBp.GetCommands(), 1)
		assert.Equal(t, "geo_coordinates_spatialindex", geoBp.GetCommands()[0].Index)
	})

	t.Run("default names with prefix and special characters", func(t *testing.T) {
		bp := frameworkschema.NewBlueprint(&stubSchema{}, "prefix_", "users")
		bp.Unique("foo", "bar")
		bp.Index("foo-bar", "baz.qux")
		bp.FullText("body")
		bp.Foreign("user_id").References("id").On("users")

		cmds := bp.GetCommands()
		require.Len(t, cmds, 4)
		assert.Equal(t, "prefix_users_foo_bar_unique", cmds[0].Index)
		assert.Equal(t, "prefix_users_foo_bar_baz_qux_index", cmds[1].Index)
		assert.Equal(t, "prefix_users_body_fulltext", cmds[2].Index)
		assert.Equal(t, "prefix_users_user_id_foreign", cmds[3].Index)

		schemaBp := frameworkschema.NewBlueprint(&stubSchema{}, "prefix_", "public.users")
		schemaBp.Index("email")
		require.Len(t, schemaBp.GetCommands(), 1)
		assert.Equal(t, "public_prefix_users_email_index", schemaBp.GetCommands()[0].Index)

		geoBp := frameworkschema.NewBlueprint(&stubSchema{}, "prefix_", "geo")
		geoBp.SpatialIndex("coordinates")
		require.Len(t, geoBp.GetCommands(), 1)
		assert.Equal(t, "prefix_geo_coordinates_spatialindex", geoBp.GetCommands()[0].Index)
	})

	t.Run("drop index default names with and without prefix", func(t *testing.T) {
		bp := frameworkschema.NewBlueprint(&stubSchema{}, "", "users")
		bp.DropUnique("foo", "bar")
		bp.DropIndex("foo")
		bp.DropFullText("body")
		bp.DropForeign("order_id")
		bp.DropPrimary("id")

		cmds := bp.GetCommands()
		require.Len(t, cmds, 5)
		assert.Equal(t, "users_foo_bar_unique", cmds[0].Index)
		assert.Equal(t, "users_foo_index", cmds[1].Index)
		assert.Equal(t, "users_body_fulltext", cmds[2].Index)
		assert.Equal(t, "users_order_id_foreign", cmds[3].Index)
		assert.Equal(t, "users_id_primary", cmds[4].Index)

		prefixed := frameworkschema.NewBlueprint(&stubSchema{}, "prefix_", "users")
		prefixed.DropUnique("foo", "bar")
		prefixed.DropIndex("foo")
		prefixed.DropFullText("body")
		prefixed.DropForeign("order_id")

		pCmds := prefixed.GetCommands()
		require.Len(t, pCmds, 4)
		assert.Equal(t, "prefix_users_foo_bar_unique", pCmds[0].Index)
		assert.Equal(t, "prefix_users_foo_index", pCmds[1].Index)
		assert.Equal(t, "prefix_users_body_fulltext", pCmds[2].Index)
		assert.Equal(t, "prefix_users_order_id_foreign", pCmds[3].Index)

		geoBp := frameworkschema.NewBlueprint(&stubSchema{}, "prefix_", "geo")
		geoBp.DropSpatialIndex("coordinates")
		require.Len(t, geoBp.GetCommands(), 1)
		assert.Equal(t, "prefix_geo_coordinates_spatialindex", geoBp.GetCommands()[0].Index)
	})

	t.Run("compiled index and drop index SQL across dialects", func(t *testing.T) {
		fn := func(bp *frameworkschema.Blueprint) {
			bp.Index("foo")
			bp.Unique("foo", "bar")
			bp.Foreign("order_id").References("id").On("orders")
			bp.DropIndex("foo")
			bp.DropUnique("foo", "bar")
			bp.DropForeign("order_id")
		}

		assert.Equal(t, []string{
			"alter table `p_users` add index `p_users_foo_index`(`foo`)",
			"alter table `p_users` add unique `p_users_foo_bar_unique`(`foo`, `bar`)",
			"alter table `p_users` add constraint `p_users_order_id_foreign` foreign key (`order_id`) references `p_orders` (`id`)",
			"alter table `p_users` drop index `p_users_foo_index`",
			"alter table `p_users` drop index `p_users_foo_bar_unique`",
			"alter table `p_users` drop foreign key `p_users_order_id_foreign`",
		}, mustCompileBlueprint(t, mysqlGrammar(t, withPrefix("p_")), "p_", "users", fn))

		assert.Equal(t, []string{
			`create index "p_users_foo_index" on "p_users" ("foo")`,
			`alter table "p_users" add constraint "p_users_foo_bar_unique" unique ("foo", "bar")`,
			`alter table "p_users" add constraint "p_users_order_id_foreign" foreign key ("order_id") references "p_orders" ("id")`,
			`drop index "p_users_foo_index"`,
			`alter table "p_users" drop constraint "p_users_foo_bar_unique"`,
			`alter table "p_users" drop constraint "p_users_order_id_foreign"`,
		}, mustCompileBlueprint(t, postgresGrammar(t, withPrefix("p_")), "p_", "users", fn))

		assert.Equal(t, []string{
			"create index [p_users_foo_index] on [p_users] ([foo])",
			"create unique index [p_users_foo_bar_unique] on [p_users] ([foo], [bar])",
			"alter table [p_users] add constraint [p_users_order_id_foreign] foreign key ([order_id]) references [p_orders] ([id])",
			"drop index [p_users_foo_index] on [p_users]",
			"drop index [p_users_foo_bar_unique] on [p_users]",
			"alter table [p_users] drop constraint [p_users_order_id_foreign]",
		}, mustCompileBlueprint(t, sqlserverGrammar(t, withPrefix("p_")), "p_", "users", fn))

		sqliteFn := func(bp *frameworkschema.Blueprint) {
			bp.Index("foo")
			bp.Unique("foo", "bar")
			bp.DropIndex("foo")
			bp.DropUnique("foo", "bar")
		}
		assert.Equal(t, []string{
			`create index "p_users_foo_index" on "p_users" ("foo")`,
			`create unique index "p_users_foo_bar_unique" on "p_users" ("foo", "bar")`,
			`drop index "p_users_foo_index"`,
			`drop index "p_users_foo_bar_unique"`,
		}, mustCompileBlueprint(t, sqliteGrammar(t, withPrefix("p_")), "p_", "users", sqliteFn))

		ftFn := func(bp *frameworkschema.Blueprint) {
			bp.FullText("body")
			bp.DropFullText("body")
		}
		assert.Equal(t, []string{
			"alter table `p_posts` add fulltext `p_posts_body_fulltext`(`body`)",
			"alter table `p_posts` drop index `p_posts_body_fulltext`",
		}, mustCompileBlueprint(t, mysqlGrammar(t, withPrefix("p_")), "p_", "posts", ftFn))
		assert.Equal(t, []string{
			`create index "p_posts_body_fulltext" on "p_posts" using gin ((to_tsvector('english', "body")))`,
			`drop index "p_posts_body_fulltext"`,
		}, mustCompileBlueprint(t, postgresGrammar(t, withPrefix("p_")), "p_", "posts", ftFn))
	})
}

func TestBlueprintDateTimeAndTimestampUseCurrentAcrossDialects(t *testing.T) {
	t.Run("DateTime UseCurrent and UseCurrentOnUpdate", func(t *testing.T) {
		useCurrentFn := func(bp *frameworkschema.Blueprint) {
			bp.DateTime("created").UseCurrent()
		}
		assert.Equal(t, []string{
			"alter table `users` add `created` datetime not null default CURRENT_TIMESTAMP",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "users", useCurrentFn))
		assert.Equal(t, []string{
			`alter table "users" add column "created" timestamp(0) without time zone not null default CURRENT_TIMESTAMP`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "users", useCurrentFn))
		assert.Equal(t, []string{
			`alter table "users" add column "created" datetime not null default CURRENT_TIMESTAMP`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "users", useCurrentFn))
		assert.Equal(t, []string{
			"alter table [users] add [created] datetime not null default CURRENT_TIMESTAMP",
		}, mustCompileBlueprint(t, sqlserverGrammar(t), "", "users", useCurrentFn))

		withPrecisionAndOnUpdateFn := func(bp *frameworkschema.Blueprint) {
			bp.DateTime("updated", 3).UseCurrent().UseCurrentOnUpdate()
		}
		assert.Equal(t, []string{
			"alter table `users` add `updated` datetime(3) not null default CURRENT_TIMESTAMP(3) on update CURRENT_TIMESTAMP(3)",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "users", withPrecisionAndOnUpdateFn))
		assert.Equal(t, []string{
			`alter table "users" add column "updated" timestamp(3) without time zone not null default CURRENT_TIMESTAMP`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "users", withPrecisionAndOnUpdateFn))
		assert.Equal(t, []string{
			`alter table "users" add column "updated" datetime not null default CURRENT_TIMESTAMP`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "users", withPrecisionAndOnUpdateFn))
		assert.Equal(t, []string{
			"alter table [users] add [updated] datetime2(3) not null default CURRENT_TIMESTAMP",
		}, mustCompileBlueprint(t, sqlserverGrammar(t), "", "users", withPrecisionAndOnUpdateFn))
	})

	t.Run("Timestamp UseCurrent and UseCurrentOnUpdate", func(t *testing.T) {
		useCurrentFn := func(bp *frameworkschema.Blueprint) {
			bp.Timestamp("created").UseCurrent()
		}
		assert.Equal(t, []string{
			"alter table `users` add `created` timestamp not null default CURRENT_TIMESTAMP",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "users", useCurrentFn))
		assert.Equal(t, []string{
			`alter table "users" add column "created" timestamp(0) without time zone not null default CURRENT_TIMESTAMP`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "users", useCurrentFn))
		assert.Equal(t, []string{
			`alter table "users" add column "created" datetime not null default CURRENT_TIMESTAMP`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "users", useCurrentFn))
		assert.Equal(t, []string{
			"alter table [users] add [created] datetime not null default CURRENT_TIMESTAMP",
		}, mustCompileBlueprint(t, sqlserverGrammar(t), "", "users", useCurrentFn))

		withPrecisionAndOnUpdateFn := func(bp *frameworkschema.Blueprint) {
			bp.Timestamp("updated", 4).UseCurrent().UseCurrentOnUpdate()
		}
		assert.Equal(t, []string{
			"alter table `users` add `updated` timestamp(4) not null default CURRENT_TIMESTAMP(4) on update CURRENT_TIMESTAMP(4)",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "users", withPrecisionAndOnUpdateFn))
		assert.Equal(t, []string{
			`alter table "users" add column "updated" timestamp(4) without time zone not null default CURRENT_TIMESTAMP`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "users", withPrecisionAndOnUpdateFn))
		assert.Equal(t, []string{
			`alter table "users" add column "updated" datetime not null default CURRENT_TIMESTAMP`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "users", withPrecisionAndOnUpdateFn))
		assert.Equal(t, []string{
			"alter table [users] add [updated] datetime2(4) not null default CURRENT_TIMESTAMP",
		}, mustCompileBlueprint(t, sqlserverGrammar(t), "", "users", withPrecisionAndOnUpdateFn))
	})
}

func TestBlueprintMorphsAcrossDialects(t *testing.T) {
	origMorphType := frameworkschema.GetDefaultMorphKeyType()
	t.Cleanup(func() {
		frameworkschema.SetDefaultMorphKeyType(origMorphType)
	})

	t.Run("default int Morphs and NullableMorphs across 4 dialects", func(t *testing.T) {
		frameworkschema.SetDefaultMorphKeyType(frameworkschema.MorphKeyTypeInt)

		morphFn := func(bp *frameworkschema.Blueprint) {
			bp.Morphs("commentable")
		}
		assert.Equal(t, []string{
			"alter table `comments` add `commentable_type` varchar(255) not null",
			"alter table `comments` add `commentable_id` bigint unsigned not null",
			"alter table `comments` add index `comments_commentable_type_commentable_id_index`(`commentable_type`, `commentable_id`)",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "comments", morphFn))
		assert.Equal(t, []string{
			`alter table "comments" add column "commentable_type" varchar(255) not null`,
			`alter table "comments" add column "commentable_id" bigint not null`,
			`create index "comments_commentable_type_commentable_id_index" on "comments" ("commentable_type", "commentable_id")`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "comments", morphFn))
		assert.Equal(t, []string{
			`alter table "comments" add column "commentable_type" varchar not null`,
			`alter table "comments" add column "commentable_id" integer not null`,
			`create index "comments_commentable_type_commentable_id_index" on "comments" ("commentable_type", "commentable_id")`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "comments", morphFn))
		assert.Equal(t, []string{
			"alter table [comments] add [commentable_type] nvarchar(255) not null",
			"alter table [comments] add [commentable_id] bigint not null",
			"create index [comments_commentable_type_commentable_id_index] on [comments] ([commentable_type], [commentable_id])",
		}, mustCompileBlueprint(t, sqlserverGrammar(t), "", "comments", morphFn))

		nullableFn := func(bp *frameworkschema.Blueprint) {
			bp.NullableMorphs("commentable")
		}
		assert.Equal(t, []string{
			"alter table `comments` add `commentable_type` varchar(255) null",
			"alter table `comments` add `commentable_id` bigint unsigned null",
			"alter table `comments` add index `comments_commentable_type_commentable_id_index`(`commentable_type`, `commentable_id`)",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "comments", nullableFn))
		assert.Equal(t, []string{
			`alter table "comments" add column "commentable_type" varchar(255) null`,
			`alter table "comments" add column "commentable_id" bigint null`,
			`create index "comments_commentable_type_commentable_id_index" on "comments" ("commentable_type", "commentable_id")`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "comments", nullableFn))
		assert.Equal(t, []string{
			`alter table "comments" add column "commentable_type" varchar`,
			`alter table "comments" add column "commentable_id" integer`,
			`create index "comments_commentable_type_commentable_id_index" on "comments" ("commentable_type", "commentable_id")`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "comments", nullableFn))
		assert.Equal(t, []string{
			"alter table [comments] add [commentable_type] nvarchar(255) null",
			"alter table [comments] add [commentable_id] bigint null",
			"create index [comments_commentable_type_commentable_id_index] on [comments] ([commentable_type], [commentable_id])",
		}, mustCompileBlueprint(t, sqlserverGrammar(t), "", "comments", nullableFn))
	})

	t.Run("SetDefaultMorphKeyType uuid and ulid for Morphs and NullableMorphs", func(t *testing.T) {
		frameworkschema.SetDefaultMorphKeyType(frameworkschema.MorphKeyTypeUuid)

		uuidMorphFn := func(bp *frameworkschema.Blueprint) {
			bp.Morphs("commentable")
		}
		assert.Equal(t, []string{
			"alter table `comments` add `commentable_type` varchar(255) not null",
			"alter table `comments` add `commentable_id` char(36) not null",
			"alter table `comments` add index `comments_commentable_type_commentable_id_index`(`commentable_type`, `commentable_id`)",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "comments", uuidMorphFn))
		assert.Equal(t, []string{
			`alter table "comments" add column "commentable_type" varchar(255) not null`,
			`alter table "comments" add column "commentable_id" uuid not null`,
			`create index "comments_commentable_type_commentable_id_index" on "comments" ("commentable_type", "commentable_id")`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "comments", uuidMorphFn))
		assert.Equal(t, []string{
			`alter table "comments" add column "commentable_type" varchar not null`,
			`alter table "comments" add column "commentable_id" varchar not null`,
			`create index "comments_commentable_type_commentable_id_index" on "comments" ("commentable_type", "commentable_id")`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "comments", uuidMorphFn))
		assert.Equal(t, []string{
			"alter table [comments] add [commentable_type] nvarchar(255) not null",
			"alter table [comments] add [commentable_id] uniqueidentifier not null",
			"create index [comments_commentable_type_commentable_id_index] on [comments] ([commentable_type], [commentable_id])",
		}, mustCompileBlueprint(t, sqlserverGrammar(t), "", "comments", uuidMorphFn))

		nullableUuidFn := func(bp *frameworkschema.Blueprint) {
			bp.NullableMorphs("commentable")
		}
		assert.Equal(t, []string{
			"alter table `comments` add `commentable_type` varchar(255) null",
			"alter table `comments` add `commentable_id` char(36) null",
			"alter table `comments` add index `comments_commentable_type_commentable_id_index`(`commentable_type`, `commentable_id`)",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "comments", nullableUuidFn))

		frameworkschema.SetDefaultMorphKeyType(frameworkschema.MorphKeyTypeUlid)

		ulidMorphFn := func(bp *frameworkschema.Blueprint) {
			bp.Morphs("commentable")
		}
		assert.Equal(t, []string{
			"alter table `comments` add `commentable_type` varchar(255) not null",
			"alter table `comments` add `commentable_id` char(26) not null",
			"alter table `comments` add index `comments_commentable_type_commentable_id_index`(`commentable_type`, `commentable_id`)",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "comments", ulidMorphFn))
		assert.Equal(t, []string{
			`alter table "comments" add column "commentable_type" varchar(255) not null`,
			`alter table "comments" add column "commentable_id" char(26) not null`,
			`create index "comments_commentable_type_commentable_id_index" on "comments" ("commentable_type", "commentable_id")`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "comments", ulidMorphFn))
		assert.Equal(t, []string{
			`alter table "comments" add column "commentable_type" varchar not null`,
			`alter table "comments" add column "commentable_id" varchar not null`,
			`create index "comments_commentable_type_commentable_id_index" on "comments" ("commentable_type", "commentable_id")`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "comments", ulidMorphFn))
		assert.Equal(t, []string{
			"alter table [comments] add [commentable_type] nvarchar(255) not null",
			"alter table [comments] add [commentable_id] nchar(26) not null",
			"create index [comments_commentable_type_commentable_id_index] on [comments] ([commentable_type], [commentable_id])",
		}, mustCompileBlueprint(t, sqlserverGrammar(t), "", "comments", ulidMorphFn))

		nullableUlidFn := func(bp *frameworkschema.Blueprint) {
			bp.NullableMorphs("commentable")
		}
		assert.Equal(t, []string{
			"alter table `comments` add `commentable_type` varchar(255) null",
			"alter table `comments` add `commentable_id` char(26) null",
			"alter table `comments` add index `comments_commentable_type_commentable_id_index`(`commentable_type`, `commentable_id`)",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "comments", nullableUlidFn))
	})

	t.Run("explicit NumericMorphs UuidMorphs UlidMorphs and Nullable variants across 4 dialects", func(t *testing.T) {
		frameworkschema.SetDefaultMorphKeyType(frameworkschema.MorphKeyTypeInt)

		explicitFn := func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.NumericMorphs("num", "custom_num_idx")
			bp.NullableNumericMorphs("opt_num")
			bp.UuidMorphs("uid")
			bp.NullableUuidMorphs("opt_uid")
			bp.UlidMorphs("ulid_ref")
			bp.NullableUlidMorphs("opt_ulid", "custom_ulid_idx")
		}

		assert.Equal(t, []string{
			"create table `items` (`num_type` varchar(255) not null, `num_id` bigint unsigned not null, `opt_num_type` varchar(255) null, `opt_num_id` bigint unsigned null, `uid_type` varchar(255) not null, `uid_id` char(36) not null, `opt_uid_type` varchar(255) null, `opt_uid_id` char(36) null, `ulid_ref_type` varchar(255) not null, `ulid_ref_id` char(26) not null, `opt_ulid_type` varchar(255) null, `opt_ulid_id` char(26) null)",
			"alter table `items` add index `custom_num_idx`(`num_type`, `num_id`)",
			"alter table `items` add index `items_opt_num_type_opt_num_id_index`(`opt_num_type`, `opt_num_id`)",
			"alter table `items` add index `items_uid_type_uid_id_index`(`uid_type`, `uid_id`)",
			"alter table `items` add index `items_opt_uid_type_opt_uid_id_index`(`opt_uid_type`, `opt_uid_id`)",
			"alter table `items` add index `items_ulid_ref_type_ulid_ref_id_index`(`ulid_ref_type`, `ulid_ref_id`)",
			"alter table `items` add index `custom_ulid_idx`(`opt_ulid_type`, `opt_ulid_id`)",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "items", explicitFn))

		assert.Equal(t, []string{
			`create table "items" ("num_type" varchar(255) not null, "num_id" bigint not null, "opt_num_type" varchar(255) null, "opt_num_id" bigint null, "uid_type" varchar(255) not null, "uid_id" uuid not null, "opt_uid_type" varchar(255) null, "opt_uid_id" uuid null, "ulid_ref_type" varchar(255) not null, "ulid_ref_id" char(26) not null, "opt_ulid_type" varchar(255) null, "opt_ulid_id" char(26) null)`,
			`create index "custom_num_idx" on "items" ("num_type", "num_id")`,
			`create index "items_opt_num_type_opt_num_id_index" on "items" ("opt_num_type", "opt_num_id")`,
			`create index "items_uid_type_uid_id_index" on "items" ("uid_type", "uid_id")`,
			`create index "items_opt_uid_type_opt_uid_id_index" on "items" ("opt_uid_type", "opt_uid_id")`,
			`create index "items_ulid_ref_type_ulid_ref_id_index" on "items" ("ulid_ref_type", "ulid_ref_id")`,
			`create index "custom_ulid_idx" on "items" ("opt_ulid_type", "opt_ulid_id")`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "items", explicitFn))

		assert.Equal(t, []string{
			`create table "items" ("num_type" varchar not null, "num_id" integer not null, "opt_num_type" varchar, "opt_num_id" integer, "uid_type" varchar not null, "uid_id" varchar not null, "opt_uid_type" varchar, "opt_uid_id" varchar, "ulid_ref_type" varchar not null, "ulid_ref_id" varchar not null, "opt_ulid_type" varchar, "opt_ulid_id" varchar)`,
			`create index "custom_num_idx" on "items" ("num_type", "num_id")`,
			`create index "items_opt_num_type_opt_num_id_index" on "items" ("opt_num_type", "opt_num_id")`,
			`create index "items_uid_type_uid_id_index" on "items" ("uid_type", "uid_id")`,
			`create index "items_opt_uid_type_opt_uid_id_index" on "items" ("opt_uid_type", "opt_uid_id")`,
			`create index "items_ulid_ref_type_ulid_ref_id_index" on "items" ("ulid_ref_type", "ulid_ref_id")`,
			`create index "custom_ulid_idx" on "items" ("opt_ulid_type", "opt_ulid_id")`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "items", explicitFn))

		assert.Equal(t, []string{
			"create table [items] ([num_type] nvarchar(255) not null, [num_id] bigint not null, [opt_num_type] nvarchar(255) null, [opt_num_id] bigint null, [uid_type] nvarchar(255) not null, [uid_id] uniqueidentifier not null, [opt_uid_type] nvarchar(255) null, [opt_uid_id] uniqueidentifier null, [ulid_ref_type] nvarchar(255) not null, [ulid_ref_id] nchar(26) not null, [opt_ulid_type] nvarchar(255) null, [opt_ulid_id] nchar(26) null)",
			"create index [custom_num_idx] on [items] ([num_type], [num_id])",
			"create index [items_opt_num_type_opt_num_id_index] on [items] ([opt_num_type], [opt_num_id])",
			"create index [items_uid_type_uid_id_index] on [items] ([uid_type], [uid_id])",
			"create index [items_opt_uid_type_opt_uid_id_index] on [items] ([opt_uid_type], [opt_uid_id])",
			"create index [items_ulid_ref_type_ulid_ref_id_index] on [items] ([ulid_ref_type], [ulid_ref_id])",
			"create index [custom_ulid_idx] on [items] ([opt_ulid_type], [opt_ulid_id])",
		}, mustCompileBlueprint(t, sqlserverGrammar(t), "", "items", explicitFn))
	})

	t.Run("DropMorphs drops index before columns matching Laravel 12.x", func(t *testing.T) {
		// Faithful Laravel 12.x test (Illuminate\Database\Schema\Blueprint::dropMorphs):
		// exposes framework bug in database/schema/blueprint_options.go:113-120 where DropColumn
		// is currently emitted before DropIndex instead of DropIndex before DropColumn.
		dropFn := func(bp *frameworkschema.Blueprint) {
			bp.DropMorphs("imageable")
		}
		assert.Equal(t, []string{
			"alter table `photos` drop index `photos_imageable_type_imageable_id_index`",
			"alter table `photos` drop `imageable_type`, drop `imageable_id`",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "photos", dropFn))
		assert.Equal(t, []string{
			`drop index "photos_imageable_type_imageable_id_index"`,
			`alter table "photos" drop column "imageable_type", drop column "imageable_id"`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "photos", dropFn))
	})
}

func TestBlueprintRenameColumnAndDropColumnAcrossDialects(t *testing.T) {
	t.Run("RenameColumn across 4 dialects and MySQL 5.7 / MariaDB legacy", func(t *testing.T) {
		renameFn := func(bp *frameworkschema.Blueprint) {
			bp.RenameColumn("foo", "bar")
		}

		assert.Equal(t, []string{
			"alter table `users` rename column `foo` to `bar`",
		}, mustCompileBlueprint(t, mysqlGrammar(t, withServerVersion("8.0.32")), "", "users", renameFn))

		assert.Equal(t, []string{
			`alter table "users" rename column "foo" to "bar"`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "users", renameFn))

		assert.Equal(t, []string{
			`alter table "users" rename column "foo" to "bar"`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "users", renameFn))

		_, err := compileBlueprint(t, sqlserverGrammar(t), "", "users", renameFn)
		require.ErrorIs(t, err, frameworkerrors.SchemaBindingsRequireExecution)
		stmts, err := compileBlueprintStatements(t, sqlserverGrammar(t), "", "users", renameFn)
		require.NoError(t, err)
		require.Equal(t, []contractsdriver.SchemaStatement{
			{SQL: "exec sp_rename ?, ?, 'COLUMN'", Bindings: []any{"[users].[foo]", "bar"}},
		}, stmts)

		expr := "expression"
		legacyStub := &stubSchema{
			columns: []contractsdriver.Column{
				{Name: "name", Type: "varchar(255)", TypeName: "varchar", Nullable: true, Collation: "utf8mb4_unicode_ci", DefaultKnown: true, DefaultValue: "foo"},
				{Name: "id", Type: "bigint unsigned", TypeName: "bigint", Nullable: false, Comment: "lorem ipsum", Autoincrement: true},
				{Name: "generated", Type: "int", TypeName: "int", Nullable: false, Generation: &contractsdriver.ColumnGeneration{Type: "stored", Expression: &expr}},
			},
		}
		sqls, err := compileBlueprintWithSchema(t, mysqlGrammar(t, withServerVersion("5.7.44")), legacyStub, "", "users", func(bp *frameworkschema.Blueprint) {
			bp.RenameColumn("name", "title")
			bp.RenameColumn("id", "key")
			bp.RenameColumn("generated", "new_generated")
		})
		require.NoError(t, err)
		assert.Equal(t, []string{
			"alter table `users` change `name` `title` varchar(255) collate `utf8mb4_unicode_ci` null default 'foo'",
			"alter table `users` change `id` `key` bigint unsigned not null auto_increment comment 'lorem ipsum'",
			"alter table `users` change `generated` `new_generated` int as (expression) stored not null",
		}, sqls)
	})

	t.Run("DropColumn and convenience drop helpers across dialects", func(t *testing.T) {
		dropSingle := func(bp *frameworkschema.Blueprint) {
			bp.DropColumn("foo")
		}
		assert.Equal(t, []string{
			"alter table `users` drop `foo`",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "users", dropSingle))
		assert.Equal(t, []string{
			`alter table "users" drop column "foo"`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "users", dropSingle))

		// SQLite routes blueprint DropColumn through its table-rebuild planner (requiring a live catalog),
		// while SchemaGrammar.CompileDropColumn compiles native SQLite 3.35+ DROP COLUMN statements directly.
		_, err := compileBlueprint(t, sqliteGrammar(t), "", "users", dropSingle)
		require.ErrorIs(t, err, frameworkerrors.DatabaseConnectionIsNil)
		sqliteBp := frameworkschema.NewBlueprint(&stubSchema{}, "", "users")
		assert.Equal(t, []string{
			`alter table "users" drop column "foo"`,
		}, sqliteGrammar(t).CompileDropColumn(sqliteBp, &contractsdriver.Command{
			Name:    frameworkschema.CommandDropColumn,
			Columns: []string{"foo"},
		}))

		stmts, err := compileBlueprintStatements(t, sqlserverGrammar(t), "", "users", dropSingle)
		require.NoError(t, err)
		require.Len(t, stmts, 2)
		assert.Equal(t, []any{"[users]", "foo"}, stmts[0].Bindings)
		assert.Equal(t, "alter table [users] drop column [foo]", stmts[1].SQL)

		dropHelpers := func(bp *frameworkschema.Blueprint) {
			bp.DropTimestamps()
			bp.DropSoftDeletes()
			bp.DropRememberToken()
		}
		assert.Equal(t, []string{
			"alter table `users` drop `created_at`, drop `updated_at`",
			"alter table `users` drop `deleted_at`",
			"alter table `users` drop `remember_token`",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "users", dropHelpers))
		assert.Equal(t, []string{
			`alter table "users" drop column "created_at", drop column "updated_at"`,
			`alter table "users" drop column "deleted_at"`,
			`alter table "users" drop column "remember_token"`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "users", dropHelpers))
	})
}

func TestBlueprintCommentsTemporaryIDAndForeignIDAcrossDialects(t *testing.T) {
	t.Run("table and column comments across dialects", func(t *testing.T) {
		tableCommentFn := func(bp *frameworkschema.Blueprint) {
			bp.Comment("Look at my comment, it's amazing")
		}
		assert.Equal(t, []string{
			"alter table `posts` comment = 'Look at my comment, it''s amazing'",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "posts", tableCommentFn))
		assert.Equal(t, []string{
			`comment on table "posts" is 'Look at my comment, it''s amazing'`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "posts", tableCommentFn))
		assert.Empty(t, mustCompileBlueprint(t, sqliteGrammar(t), "", "posts", tableCommentFn))

		ssStmts, err := compileBlueprintStatements(t, sqlserverGrammar(t), "", "posts", tableCommentFn)
		require.NoError(t, err)
		require.Len(t, ssStmts, 1)
		assert.Contains(t, ssStmts[0].SQL, "sp_addextendedproperty")
		assert.Equal(t, []any{"", "posts", "", "Look at my comment, it's amazing"}, ssStmts[0].Bindings)

		colCommentFn := func(bp *frameworkschema.Blueprint) {
			bp.String("note").Comment("Author's note")
		}
		assert.Equal(t, []string{
			"alter table `posts` add `note` varchar(255) not null comment 'Author''s note'",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "posts", colCommentFn))
		assert.Equal(t, []string{
			`alter table "posts" add column "note" varchar(255) not null`,
			`comment on column "posts"."note" is 'Author''s note'`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "posts", colCommentFn))
		assert.Equal(t, []string{
			`alter table "posts" add column "note" varchar not null`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "posts", colCommentFn))

		ssColStmts, err := compileBlueprintStatements(t, sqlserverGrammar(t), "", "posts", colCommentFn)
		require.NoError(t, err)
		require.Len(t, ssColStmts, 2)
		assert.Equal(t, "alter table [posts] add [note] nvarchar(255) not null", ssColStmts[0].SQL)
		assert.Equal(t, []any{"", "posts", "note", "Author's note"}, ssColStmts[1].Bindings)
	})

	t.Run("Temporary and ID across 4 dialects", func(t *testing.T) {
		tempFn := func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.Temporary()
			bp.ID()
			bp.ID("external_id")
		}
		assert.Equal(t, []string{
			"create temporary table `p_sessions` (`id` bigint unsigned not null auto_increment primary key, `external_id` bigint unsigned not null auto_increment primary key)",
		}, mustCompileBlueprint(t, mysqlGrammar(t, withPrefix("p_")), "p_", "sessions", tempFn))
		assert.Equal(t, []string{
			`create temporary table "p_sessions" ("id" bigserial not null primary key, "external_id" bigserial not null primary key)`,
		}, mustCompileBlueprint(t, postgresGrammar(t, withPrefix("p_")), "p_", "sessions", tempFn))
		assert.Equal(t, []string{
			`create temporary table "p_sessions" ("id" integer not null primary key autoincrement, "external_id" integer not null primary key autoincrement)`,
		}, mustCompileBlueprint(t, sqliteGrammar(t, withPrefix("p_")), "p_", "sessions", tempFn))
		assert.Equal(t, []string{
			"create table [#p_sessions] ([id] bigint not null identity primary key, [external_id] bigint not null identity primary key)",
		}, mustCompileBlueprint(t, sqlserverGrammar(t, withPrefix("p_")), "p_", "sessions", tempFn))
	})

	t.Run("ForeignID Constrained CascadeOnDelete CascadeOnUpdate across 4 dialects", func(t *testing.T) {
		explicitNameFn := func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.ID()
			bp.ForeignID("user_id").Constrained("", "", "fk_posts_user").CascadeOnDelete().CascadeOnUpdate()
		}
		assert.Equal(t, []string{
			"create table `posts` (`id` bigint unsigned not null auto_increment primary key, `user_id` bigint unsigned not null)",
			"alter table `posts` add constraint `fk_posts_user` foreign key (`user_id`) references `users` (`id`) on delete cascade on update cascade",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "posts", explicitNameFn))
		assert.Equal(t, []string{
			`create table "posts" ("id" bigserial not null primary key, "user_id" bigint not null)`,
			`alter table "posts" add constraint "fk_posts_user" foreign key ("user_id") references "users" ("id") on delete cascade on update cascade`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "posts", explicitNameFn))
		assert.Equal(t, []string{
			`create table "posts" ("id" integer not null primary key autoincrement, "user_id" integer not null, foreign key("user_id") references "users"("id") on delete cascade on update cascade)`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "posts", explicitNameFn))
		assert.Equal(t, []string{
			"create table [posts] ([id] bigint not null identity primary key, [user_id] bigint not null)",
			"alter table [posts] add constraint [fk_posts_user] foreign key ([user_id]) references [users] ([id]) on delete cascade on update cascade",
		}, mustCompileBlueprint(t, sqlserverGrammar(t), "", "posts", explicitNameFn))

		// Faithful Laravel 12.x test for default constraint name when indexName == "":
		// exposes framework bug in database/schema/index.go:142-144 where References(column, "")
		// calls .Name("") and overwrites the default `posts_user_id_foreign` constraint name with "".
		createConstrainedFn := func(bp *frameworkschema.Blueprint) {
			bp.Create()
			bp.ID()
			bp.ForeignID("user_id").Constrained("", "", "").CascadeOnDelete().CascadeOnUpdate()
		}

		assert.Equal(t, []string{
			"create table `posts` (`id` bigint unsigned not null auto_increment primary key, `user_id` bigint unsigned not null)",
			"alter table `posts` add constraint `posts_user_id_foreign` foreign key (`user_id`) references `users` (`id`) on delete cascade on update cascade",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "posts", createConstrainedFn))

		assert.Equal(t, []string{
			`create table "posts" ("id" bigserial not null primary key, "user_id" bigint not null)`,
			`alter table "posts" add constraint "posts_user_id_foreign" foreign key ("user_id") references "users" ("id") on delete cascade on update cascade`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "posts", createConstrainedFn))

		assert.Equal(t, []string{
			`create table "posts" ("id" integer not null primary key autoincrement, "user_id" integer not null, foreign key("user_id") references "users"("id") on delete cascade on update cascade)`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "posts", createConstrainedFn))

		assert.Equal(t, []string{
			"create table [posts] ([id] bigint not null identity primary key, [user_id] bigint not null)",
			"alter table [posts] add constraint [posts_user_id_foreign] foreign key ([user_id]) references [users] ([id]) on delete cascade on update cascade",
		}, mustCompileBlueprint(t, sqlserverGrammar(t), "", "posts", createConstrainedFn))
	})

	t.Run("TinyText RawColumn DefaultStringLength and apostrophe defaults across 4 dialects", func(t *testing.T) {
		t.Cleanup(func() {
			require.NoError(t, frameworkschema.SetDefaultStringLength(frameworkschema.DefaultStringLength))
			require.NoError(t, frameworkschema.SetDefaultTimePrecision(0))
		})
		require.NoError(t, frameworkschema.SetDefaultStringLength(191))
		require.NoError(t, frameworkschema.SetDefaultTimePrecision(2))

		fn := func(bp *frameworkschema.Blueprint) {
			bp.String("slug").Default("this'll work")
			bp.TinyText("note").Nullable()
			bp.RawColumn("legacy_flag", "INT").Nullable()
			bp.Timestamp("happened_at")
		}

		assert.Equal(t, []string{
			"alter table `posts` add `slug` varchar(191) not null default 'this''ll work'",
			"alter table `posts` add `note` tinytext null",
			"alter table `posts` add `legacy_flag` INT null",
			"alter table `posts` add `happened_at` timestamp(2) not null",
		}, mustCompileBlueprint(t, mysqlGrammar(t), "", "posts", fn))

		assert.Equal(t, []string{
			`alter table "posts" add column "slug" varchar(191) not null default 'this''ll work'`,
			`alter table "posts" add column "note" varchar(255) null`,
			`alter table "posts" add column "legacy_flag" INT null`,
			`alter table "posts" add column "happened_at" timestamp(2) without time zone not null`,
		}, mustCompileBlueprint(t, postgresGrammar(t), "", "posts", fn))

		assert.Equal(t, []string{
			`alter table "posts" add column "slug" varchar not null default 'this''ll work'`,
			`alter table "posts" add column "note" text`,
			`alter table "posts" add column "legacy_flag" INT`,
			`alter table "posts" add column "happened_at" datetime not null`,
		}, mustCompileBlueprint(t, sqliteGrammar(t), "", "posts", fn))

		assert.Equal(t, []string{
			"alter table [posts] add [slug] nvarchar(191) not null default N'this''ll work'",
			"alter table [posts] add [note] nvarchar(255) null",
			"alter table [posts] add [legacy_flag] INT null",
			"alter table [posts] add [happened_at] datetime2(2) not null",
		}, mustCompileBlueprint(t, sqlserverGrammar(t), "", "posts", fn))
	})

	t.Run("Per-instance Schema DefaultStringLength and DefaultTimePrecision do not pollute sibling connections", func(t *testing.T) {
		cfg := newInMemoryConfig("conn_a", postgres.Name, grammarOptions{})
		cfg.Add("database.connections.conn_b.driver", postgres.Name)
		cfg.Add("database.connections.conn_b.database", "goravel")

		drvA := postgres.NewPostgres(cfg, utils.NewTestLog(), nil, "conn_a")
		drvB := postgres.NewPostgres(cfg, utils.NewTestLog(), nil, "conn_b")
		applyServerVersion(drvA, grammarOptions{}, "18.0")
		applyServerVersion(drvB, grammarOptions{}, "18.0")

		schemaA, err := frameworkschema.NewSchema(cfg, utils.NewTestLog(), nil, drvA, nil)
		require.NoError(t, err)
		schemaB, err := frameworkschema.NewSchema(cfg, utils.NewTestLog(), nil, drvB, nil)
		require.NoError(t, err)

		require.NoError(t, schemaA.DefaultStringLength(191))
		require.NoError(t, schemaA.DefaultTimePrecision(2))

		bpA := frameworkschema.NewBlueprint(schemaA, "", "posts")
		bpA.String("slug")
		bpA.Timestamp("happened_at")
		sqlA, err := bpA.ToSql(drvA.Grammar())
		require.NoError(t, err)
		assert.Equal(t, []string{
			`alter table "posts" add column "slug" varchar(191) not null`,
			`alter table "posts" add column "happened_at" timestamp(2) without time zone not null`,
		}, sqlA)

		bpB := frameworkschema.NewBlueprint(schemaB, "", "posts")
		bpB.String("slug")
		bpB.Timestamp("happened_at")
		sqlB, err := bpB.ToSql(drvB.Grammar())
		require.NoError(t, err)
		assert.Equal(t, []string{
			`alter table "posts" add column "slug" varchar(255) not null`,
			`alter table "posts" add column "happened_at" timestamp(0) without time zone not null`,
		}, sqlB)
	})
}
