package gorm

import (
	"database/sql"
	"database/sql/driver"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/errors"
)

type dwBinaryKeyEntity struct {
	ID   [16]byte `gorm:"primaryKey;column:id"`
	Name string   `gorm:"column:name"`
}

func (dwBinaryKeyEntity) TableName() string { return "dw_binary_entities" }

type dwUserSummaryDTO struct {
	Name  string `gorm:"column:name"`
	Score int    `gorm:"column:score"`
}

// TestModelQueryGeneric_FourDialectToSqlAndSubqueries verifies that contractsorm.Query[T]
// (via contractsorm.NewTx(...).Query[T]()) resolves table metadata, primary keys (WhereKey),
// timestamps (Latest), SoftDeletes, typed nested Where groups, and subqueries (WhereIn +
// SelectSub accepting Query[S] directly) across MySQL, PostgreSQL, SQLite, and SQL Server
// without ever calling .Model(&dwUser{}).
func TestModelQueryGeneric_FourDialectToSqlAndSubqueries(t *testing.T) {
	_ = dwFreezeTime(t)

	type dialectExpected struct {
		whereKeyFirstSql string
		whereKeyFirstRaw string
		nestedCountSql   string
		subqueryGetSql   string
		subqueryGetRaw   string
		softDeleteSql    string
		forceDeleteSql   string
		updateSql        string
	}

	wants := map[string]dialectExpected{
		"mysql": {
			whereKeyFirstSql: "select * from `dw_users` where `dw_users`.`id` = ? and `dw_users`.`deleted_at` is null limit 1",
			whereKeyFirstRaw: "select * from `dw_users` where `dw_users`.`id` = 7 and `dw_users`.`deleted_at` is null limit 1",
			nestedCountSql:   "select count(*) as aggregate from `dw_users` where (`name` = ? or `score` >= ?) and `dw_users`.`deleted_at` is null",
			subqueryGetSql:   "select `id`, `name`, (select count(*) from `dw_posts` where `dw_posts`.`user_id` = `dw_users`.`id` and `title` != ?) as `post_total` from `dw_users` where `id` in (select `user_id` from `dw_posts` where `title` = ?) and `dw_users`.`deleted_at` is null order by `created_at` desc",
			subqueryGetRaw:   "select `id`, `name`, (select count(*) from `dw_posts` where `dw_posts`.`user_id` = `dw_users`.`id` and `title` != 'draft') as `post_total` from `dw_users` where `id` in (select `user_id` from `dw_posts` where `title` = 'Go 1.27') and `dw_users`.`deleted_at` is null order by `created_at` desc",
			softDeleteSql:    "update `dw_users` set `deleted_at` = ?, `updated_at` = ? where `score` < ? and `dw_users`.`deleted_at` is null",
			forceDeleteSql:   "delete from `dw_users` where `score` < ?",
			updateSql:        "update `dw_users` set `name` = ?, `updated_at` = ? where `dw_users`.`id` = ? and `dw_users`.`deleted_at` is null",
		},
		"postgres": {
			whereKeyFirstSql: `select * from "dw_users" where "dw_users"."id" = $1 and "dw_users"."deleted_at" is null limit 1`,
			whereKeyFirstRaw: `select * from "dw_users" where "dw_users"."id" = 7 and "dw_users"."deleted_at" is null limit 1`,
			nestedCountSql:   `select count(*) as aggregate from "dw_users" where ("name" = $1 or "score" >= $2) and "dw_users"."deleted_at" is null`,
			subqueryGetSql:   `select "id", "name", (select count(*) from "dw_posts" where "dw_posts"."user_id" = "dw_users"."id" and "title" != $1) as "post_total" from "dw_users" where "id" in (select "user_id" from "dw_posts" where "title" = $2) and "dw_users"."deleted_at" is null order by "created_at" desc`,
			subqueryGetRaw:   `select "id", "name", (select count(*) from "dw_posts" where "dw_posts"."user_id" = "dw_users"."id" and "title" != 'draft') as "post_total" from "dw_users" where "id" in (select "user_id" from "dw_posts" where "title" = 'Go 1.27') and "dw_users"."deleted_at" is null order by "created_at" desc`,
			softDeleteSql:    `update "dw_users" set "deleted_at" = $1, "updated_at" = $2 where "score" < $3 and "dw_users"."deleted_at" is null`,
			forceDeleteSql:   `delete from "dw_users" where "score" < $1`,
			updateSql:        `update "dw_users" set "name" = $1, "updated_at" = $2 where "dw_users"."id" = $3 and "dw_users"."deleted_at" is null`,
		},
		"sqlite": {
			whereKeyFirstSql: `select * from "dw_users" where "dw_users"."id" = ? and "dw_users"."deleted_at" is null limit 1`,
			whereKeyFirstRaw: `select * from "dw_users" where "dw_users"."id" = 7 and "dw_users"."deleted_at" is null limit 1`,
			nestedCountSql:   `select count(*) as aggregate from "dw_users" where ("name" = ? or "score" >= ?) and "dw_users"."deleted_at" is null`,
			subqueryGetSql:   `select "id", "name", (select count(*) from "dw_posts" where "dw_posts"."user_id" = "dw_users"."id" and "title" != ?) as "post_total" from "dw_users" where "id" in (select "user_id" from "dw_posts" where "title" = ?) and "dw_users"."deleted_at" is null order by "created_at" desc`,
			subqueryGetRaw:   `select "id", "name", (select count(*) from "dw_posts" where "dw_posts"."user_id" = "dw_users"."id" and "title" != 'draft') as "post_total" from "dw_users" where "id" in (select "user_id" from "dw_posts" where "title" = 'Go 1.27') and "dw_users"."deleted_at" is null order by "created_at" desc`,
			softDeleteSql:    `update "dw_users" set "deleted_at" = ?, "updated_at" = ? where "score" < ? and "dw_users"."deleted_at" is null`,
			forceDeleteSql:   `delete from "dw_users" where "score" < ?`,
			updateSql:        `update "dw_users" set "name" = ?, "updated_at" = ? where "dw_users"."id" = ? and "dw_users"."deleted_at" is null`,
		},
		"sqlserver": {
			whereKeyFirstSql: `select top 1 * from [dw_users] where [dw_users].[id] = @p1 and [dw_users].[deleted_at] is null`,
			whereKeyFirstRaw: `select top 1 * from [dw_users] where [dw_users].[id] = 7 and [dw_users].[deleted_at] is null`,
			nestedCountSql:   `select count(*) as aggregate from [dw_users] where ([name] = @p1 or [score] >= @p2) and [dw_users].[deleted_at] is null`,
			subqueryGetSql:   `select [id], [name], (select count(*) from [dw_posts] where [dw_posts].[user_id] = [dw_users].[id] and [title] != @p1) as [post_total] from [dw_users] where [id] in (select [user_id] from [dw_posts] where [title] = @p2) and [dw_users].[deleted_at] is null order by [created_at] desc`,
			subqueryGetRaw:   `select [id], [name], (select count(*) from [dw_posts] where [dw_posts].[user_id] = [dw_users].[id] and [title] != 'draft') as [post_total] from [dw_users] where [id] in (select [user_id] from [dw_posts] where [title] = 'Go 1.27') and [dw_users].[deleted_at] is null order by [created_at] desc`,
			softDeleteSql:    `update [dw_users] set [deleted_at] = @p1, [updated_at] = @p2 where [score] < @p3 and [dw_users].[deleted_at] is null`,
			forceDeleteSql:   `delete from [dw_users] where [score] < @p1`,
			updateSql:        `update [dw_users] set [name] = @p1, [updated_at] = @p2 where [dw_users].[id] = @p3 and [dw_users].[deleted_at] is null`,
		},
	}

	for _, spec := range dwAllDialects() {
		t.Run(spec.key, func(t *testing.T) {
			w := wants[spec.key]
			// Pass nil model to newDialectQuery so Query[T] alone supplies the model metadata.
			rawBase := newDialectQuery(t, spec.dialect(), spec.driver, nil, nil)
			tx := contractsorm.NewTx(rawBase)

			uq := tx.Query[dwUser]()

			assert.Equal(t, w.whereKeyFirstSql, uq.Clone().WhereKey(7).ToSql().First())
			assert.Equal(t, w.whereKeyFirstRaw, uq.Clone().WhereKey(7).ToRawSql().First())

			nested := uq.Clone().Where(func(sub contractsorm.Query[dwUser]) contractsorm.Query[dwUser] {
				return sub.Where("name", "Alice").OrWhere("score", ">=", 90)
			})
			assert.Equal(t, w.nestedCountSql, nested.ToSql().Count())

			postIdsSub := tx.Query[dwPost]().Select("user_id").Where("title", "Go 1.27")
			postCountSub := tx.Query[dwPost]().
				SelectRaw("count(*)").
				WhereColumn("dw_posts.user_id", "dw_users.id").
				Where("title", "!=", "draft")

			withSubs := uq.Clone().
				Select("id", "name").
				SelectSub(postCountSub, "post_total").
				WhereIn("id", postIdsSub).
				Latest()
			assert.Equal(t, w.subqueryGetSql, withSubs.ToSql().Get())
			assert.Equal(t, w.subqueryGetRaw, withSubs.ToRawSql().Get())

			assert.Equal(t, w.softDeleteSql, uq.Clone().Where("score", "<", 10).ToSql().Delete())
			assert.Equal(t, w.forceDeleteSql, uq.Clone().Where("score", "<", 10).ToSql().ForceDelete())
			assert.Equal(t, w.updateSql, uq.Clone().WhereKey(5).ToSql().Update("name", "Bob"))
		})
	}
}

func TestModelQueryGeneric_PointerTypeArgumentRejectedWithNamedError(t *testing.T) {
	rawBase := newDialectQuery(t, dwAllDialects()[2].dialect(), dwAllDialects()[2].driver, nil, nil)

	for _, bad := range []contractsorm.Query[*dwUser]{
		contractsorm.NewTx(rawBase).Query[*dwUser](),
		contractsorm.FromQuery[*dwUser](rawBase),
	} {
		got, err := bad.First()
		require.ErrorIs(t, err, errors.OrmQueryTypeMustBeStruct)
		assert.Nil(t, got)

		list, err := bad.Get()
		require.ErrorIs(t, err, errors.OrmQueryTypeMustBeStruct)
		assert.Nil(t, list)

		_, err = bad.Count()
		require.ErrorIs(t, err, errors.OrmQueryTypeMustBeStruct)
	}
}

// TestModelQueryGeneric_TableOverrideWithSoftDeletesAcrossFourDialects pins Query[dwUser].Table("dw_users_archive")
// so WhereKey, OnlyTrashed, Delete, and Destroy qualify primary-key and soft-delete predicates
// with "dw_users_archive" instead of falling back to dwUser.TableName() ("dw_users").
func TestModelQueryGeneric_TableOverrideWithSoftDeletesAcrossFourDialects(t *testing.T) {
	frozen := dwFreezeTime(t)

	type archiveExpected struct {
		whereKeyFirstSql  string
		whereKeyFirstRaw  string
		onlyTrashedGetSql string
		softDeleteSql     string
		destroySelectSql  string
		destroyDeleteSql  string
	}

	wants := map[string]archiveExpected{
		"mysql": {
			whereKeyFirstSql:  "select * from `dw_users_archive` where `dw_users_archive`.`id` = ? and `dw_users_archive`.`deleted_at` is null limit 1",
			whereKeyFirstRaw:  "select * from `dw_users_archive` where `dw_users_archive`.`id` = 7 and `dw_users_archive`.`deleted_at` is null limit 1",
			onlyTrashedGetSql: "select * from `dw_users_archive` where `dw_users_archive`.`deleted_at` is not null",
			softDeleteSql:     "update `dw_users_archive` set `deleted_at` = ?, `updated_at` = ? where `dw_users_archive`.`id` = ? and `dw_users_archive`.`deleted_at` is null",
			destroySelectSql:  "select * from `dw_users_archive` where `id` in (?, ?) and `dw_users_archive`.`deleted_at` is null",
			destroyDeleteSql:  "update `dw_users_archive` set `deleted_at` = ?, `updated_at` = ? where `dw_users_archive`.`deleted_at` is null and `id` = ?",
		},
		"postgres": {
			whereKeyFirstSql:  `select * from "dw_users_archive" where "dw_users_archive"."id" = $1 and "dw_users_archive"."deleted_at" is null limit 1`,
			whereKeyFirstRaw:  `select * from "dw_users_archive" where "dw_users_archive"."id" = 7 and "dw_users_archive"."deleted_at" is null limit 1`,
			onlyTrashedGetSql: `select * from "dw_users_archive" where "dw_users_archive"."deleted_at" is not null`,
			softDeleteSql:     `update "dw_users_archive" set "deleted_at" = $1, "updated_at" = $2 where "dw_users_archive"."id" = $3 and "dw_users_archive"."deleted_at" is null`,
			destroySelectSql:  `select * from "dw_users_archive" where "id" in ($1, $2) and "dw_users_archive"."deleted_at" is null`,
			destroyDeleteSql:  `update "dw_users_archive" set "deleted_at" = $1, "updated_at" = $2 where "dw_users_archive"."deleted_at" is null and "id" = $3`,
		},
		"sqlite": {
			whereKeyFirstSql:  `select * from "dw_users_archive" where "dw_users_archive"."id" = ? and "dw_users_archive"."deleted_at" is null limit 1`,
			whereKeyFirstRaw:  `select * from "dw_users_archive" where "dw_users_archive"."id" = 7 and "dw_users_archive"."deleted_at" is null limit 1`,
			onlyTrashedGetSql: `select * from "dw_users_archive" where "dw_users_archive"."deleted_at" is not null`,
			softDeleteSql:     `update "dw_users_archive" set "deleted_at" = ?, "updated_at" = ? where "dw_users_archive"."id" = ? and "dw_users_archive"."deleted_at" is null`,
			destroySelectSql:  `select * from "dw_users_archive" where "id" in (?, ?) and "dw_users_archive"."deleted_at" is null`,
			destroyDeleteSql:  `update "dw_users_archive" set "deleted_at" = ?, "updated_at" = ? where "dw_users_archive"."deleted_at" is null and "id" = ?`,
		},
		"sqlserver": {
			whereKeyFirstSql:  `select top 1 * from [dw_users_archive] where [dw_users_archive].[id] = @p1 and [dw_users_archive].[deleted_at] is null`,
			whereKeyFirstRaw:  `select top 1 * from [dw_users_archive] where [dw_users_archive].[id] = 7 and [dw_users_archive].[deleted_at] is null`,
			onlyTrashedGetSql: `select * from [dw_users_archive] where [dw_users_archive].[deleted_at] is not null`,
			softDeleteSql:     `update [dw_users_archive] set [deleted_at] = @p1, [updated_at] = @p2 where [dw_users_archive].[id] = @p3 and [dw_users_archive].[deleted_at] is null`,
			destroySelectSql:  `select * from [dw_users_archive] where [id] in (@p1, @p2) and [dw_users_archive].[deleted_at] is null`,
			destroyDeleteSql:  `update [dw_users_archive] set [deleted_at] = @p1, [updated_at] = @p2 where [dw_users_archive].[deleted_at] is null and [id] = @p3`,
		},
	}

	for _, spec := range dwAllDialects() {
		t.Run(spec.key, func(t *testing.T) {
			w := wants[spec.key]
			rawBase, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, nil)
			aq := contractsorm.NewTx(rawBase).Query[dwUser]().Table("dw_users_archive")

			assert.Equal(t, w.whereKeyFirstSql, aq.Clone().WhereKey(7).ToSql().First())
			assert.Equal(t, w.whereKeyFirstRaw, aq.Clone().WhereKey(7).ToRawSql().First())
			assert.Equal(t, w.onlyTrashedGetSql, aq.Clone().OnlyTrashed().ToSql().Get())
			assert.Equal(t, w.softDeleteSql, aq.Clone().WhereKey(7).ToSql().Delete())

			_, err := aq.Clone().WhereKey(7).Delete()
			require.NoError(t, err)
			delStmt := dwLastStatement(t, rec)
			assert.Equal(t, w.softDeleteSql, delStmt.sql)
			assert.Equal(t, []driver.Value{frozen, frozen, int64(7)}, delStmt.args)

			// Destroy must hydrate from dw_users_archive and issue per-model soft-deletes on dw_users_archive.
			rawDestroy, recDestroy := newRecordingDialectQuery(t, spec.dialect(), spec.driver, nil)
			recDestroy.returnRows("dw_users_archive", []string{"id", "name"},
				[]driver.Value{int64(11), "ArchivedOne"},
				[]driver.Value{int64(12), "ArchivedTwo"},
			)

			destroyed, err := contractsorm.NewTx(rawDestroy).Query[dwUser]().Table("dw_users_archive").Destroy(11, 12)
			require.NoError(t, err)
			assert.Equal(t, int64(2), destroyed)

			stmts := dwStatements(recDestroy)
			require.Len(t, stmts, 3)
			assert.Equal(t, w.destroySelectSql, stmts[0].sql)
			assert.Equal(t, []driver.Value{int64(11), int64(12)}, stmts[0].args)
			assert.Equal(t, w.destroyDeleteSql, stmts[1].sql)
			assert.Equal(t, []driver.Value{frozen, frozen, int64(11)}, stmts[1].args)
			assert.Equal(t, w.destroyDeleteSql, stmts[2].sql)
			assert.Equal(t, []driver.Value{frozen, frozen, int64(12)}, stmts[2].args)
		})
	}
}

// TestModelQueryGeneric_PluckSumToSqlAndScanDTOPreserveTableAndSoftDeletes ensures that read
// projections (ToSql().Pluck, ToSql().Sum, PluckValues, and Scan into a non-model DTO slice)
// keep Query[dwUser]'s bound table ("dw_users") and SoftDeletes scope rather than overwriting
// target metadata with the destination slice type.
func TestModelQueryGeneric_PluckSumToSqlAndScanDTOPreserveTableAndSoftDeletes(t *testing.T) {
	type projectionExpected struct {
		pluckSql string
		pluckRaw string
		sumSql   string
		sumRaw   string
		scanSql  string
	}

	wants := map[string]projectionExpected{
		"mysql": {
			pluckSql: "select `name` from `dw_users` where `score` > ? and `dw_users`.`deleted_at` is null",
			pluckRaw: "select `name` from `dw_users` where `score` > 0 and `dw_users`.`deleted_at` is null",
			sumSql:   "select sum(`score`) as aggregate from `dw_users` where `score` > ? and `dw_users`.`deleted_at` is null",
			sumRaw:   "select sum(`score`) as aggregate from `dw_users` where `score` > 0 and `dw_users`.`deleted_at` is null",
			scanSql:  "select `name`, `score` from `dw_users` where `score` >= ? and `dw_users`.`deleted_at` is null",
		},
		"postgres": {
			pluckSql: `select "name" from "dw_users" where "score" > $1 and "dw_users"."deleted_at" is null`,
			pluckRaw: `select "name" from "dw_users" where "score" > 0 and "dw_users"."deleted_at" is null`,
			sumSql:   `select sum("score") as aggregate from "dw_users" where "score" > $1 and "dw_users"."deleted_at" is null`,
			sumRaw:   `select sum("score") as aggregate from "dw_users" where "score" > 0 and "dw_users"."deleted_at" is null`,
			scanSql:  `select "name", "score" from "dw_users" where "score" >= $1 and "dw_users"."deleted_at" is null`,
		},
		"sqlite": {
			pluckSql: `select "name" from "dw_users" where "score" > ? and "dw_users"."deleted_at" is null`,
			pluckRaw: `select "name" from "dw_users" where "score" > 0 and "dw_users"."deleted_at" is null`,
			sumSql:   `select sum("score") as aggregate from "dw_users" where "score" > ? and "dw_users"."deleted_at" is null`,
			sumRaw:   `select sum("score") as aggregate from "dw_users" where "score" > 0 and "dw_users"."deleted_at" is null`,
			scanSql:  `select "name", "score" from "dw_users" where "score" >= ? and "dw_users"."deleted_at" is null`,
		},
		"sqlserver": {
			pluckSql: `select [name] from [dw_users] where [score] > @p1 and [dw_users].[deleted_at] is null`,
			pluckRaw: `select [name] from [dw_users] where [score] > 0 and [dw_users].[deleted_at] is null`,
			sumSql:   `select sum([score]) as aggregate from [dw_users] where [score] > @p1 and [dw_users].[deleted_at] is null`,
			sumRaw:   `select sum([score]) as aggregate from [dw_users] where [score] > 0 and [dw_users].[deleted_at] is null`,
			scanSql:  `select [name], [score] from [dw_users] where [score] >= @p1 and [dw_users].[deleted_at] is null`,
		},
	}

	for _, spec := range dwAllDialects() {
		t.Run(spec.key, func(t *testing.T) {
			w := wants[spec.key]
			rawBase, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, nil)
			rec.returnRows("dw_users", []string{"name", "score"},
				[]driver.Value{"Alice", int64(95)},
				[]driver.Value{"Bob", int64(80)},
			)

			uq := contractsorm.NewTx(rawBase).Query[dwUser]()

			assert.Equal(t, w.pluckSql, uq.Clone().Where("score", ">", 0).ToSql().Pluck("name"))
			assert.Equal(t, w.pluckRaw, uq.Clone().Where("score", ">", 0).ToRawSql().Pluck("name"))
			assert.Equal(t, w.sumSql, uq.Clone().Where("score", ">", 0).ToSql().Sum("score"))
			assert.Equal(t, w.sumRaw, uq.Clone().Where("score", ">", 0).ToRawSql().Sum("score"))

			var dtos []dwUserSummaryDTO
			err := uq.Clone().Select("name", "score").Where("score", ">=", 50).Scan(&dtos)
			require.NoError(t, err)
			require.Len(t, dtos, 2)
			assert.Equal(t, dwUserSummaryDTO{Name: "Alice", Score: 95}, dtos[0])
			assert.Equal(t, dwUserSummaryDTO{Name: "Bob", Score: 80}, dtos[1])

			stmt := dwLastStatement(t, rec)
			assert.Equal(t, w.scanSql, stmt.sql)
			assert.Equal(t, []driver.Value{int64(50)}, stmt.args)
		})
	}
}

// TestModelQueryGeneric_StringPrimaryKeyFindPreservesKeyAndLimitOne ensures that passing a
// single string primary key (such as a ULID or UUID) to Query[stringKeyEntity].Find(...) and
// ToSql().Find(...) compiles WHERE insert_key_entities.id = ? with LIMIT 1 rather than
// dropping the string ID.
func TestModelQueryGeneric_StringPrimaryKeyFindPreservesKeyAndLimitOne(t *testing.T) {
	const ulid = "01AN4Z07BY79KA1307SR9X4MV3"

	wantsSql := map[string]string{
		"mysql":     "select * from `insert_key_entities` where `insert_key_entities`.`id` = ? limit 1",
		"postgres":  `select * from "insert_key_entities" where "insert_key_entities"."id" = $1 limit 1`,
		"sqlite":    `select * from "insert_key_entities" where "insert_key_entities"."id" = ? limit 1`,
		"sqlserver": `select top 1 * from [insert_key_entities] where [insert_key_entities].[id] = @p1`,
	}
	wantsRaw := map[string]string{
		"mysql":     "select * from `insert_key_entities` where `insert_key_entities`.`id` = '" + ulid + "' limit 1",
		"postgres":  `select * from "insert_key_entities" where "insert_key_entities"."id" = '` + ulid + `' limit 1`,
		"sqlite":    `select * from "insert_key_entities" where "insert_key_entities"."id" = '` + ulid + `' limit 1`,
		"sqlserver": `select top 1 * from [insert_key_entities] where [insert_key_entities].[id] = '` + ulid + `'`,
	}

	for _, spec := range dwAllDialects() {
		t.Run(spec.key, func(t *testing.T) {
			rawHit, recHit := newRecordingDialectQuery(t, spec.dialect(), spec.driver, nil)
			recHit.returnRows("insert_key_entities", []string{"id", "name"},
				[]driver.Value{ulid, "ulid-row"},
			)

			sq := contractsorm.NewTx(rawHit).Query[stringKeyEntity]()
			assert.Equal(t, wantsSql[spec.key], sq.Clone().ToSql().Find(ulid))
			assert.Equal(t, wantsRaw[spec.key], sq.Clone().ToRawSql().Find(ulid))

			got, err := sq.Clone().Find(ulid)
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Equal(t, ulid, got.ID)
			assert.Equal(t, "ulid-row", got.Name)

			stmtHit := dwLastStatement(t, recHit)
			assert.Equal(t, wantsSql[spec.key], stmtHit.sql)
			assert.Equal(t, []driver.Value{ulid}, stmtHit.args)

			rawMiss, recMiss := newRecordingDialectQuery(t, spec.dialect(), spec.driver, nil)
			missed, err := contractsorm.NewTx(rawMiss).Query[stringKeyEntity]().Find(ulid)
			require.NoError(t, err)
			assert.Nil(t, missed)
			stmtMiss := dwLastStatement(t, recMiss)
			assert.Equal(t, wantsSql[spec.key], stmtMiss.sql)
			assert.Equal(t, []driver.Value{ulid}, stmtMiss.args)
		})
	}
}

// TestModelQueryGeneric_MultiModelDeleteForceDeleteAndNilModelRejection pins multi-model
// Delete(&u1, &u2) and ForceDelete(&u1, &u2) IN-list compilation + execution across all 4
// dialects and verifies that nil model pointers are rejected with errors.OrmQueryInvalidModel.
func TestModelQueryGeneric_MultiModelDeleteForceDeleteAndNilModelRejection(t *testing.T) {
	frozen := dwFreezeTime(t)
	tsRaw := "2026-04-01 10:20:30"

	type deleteExpected struct {
		softMultiSql  string
		softMultiRaw  string
		forceMultiSql string
		forceMultiRaw string
	}

	wants := map[string]deleteExpected{
		"mysql": {
			softMultiSql:  "update `dw_users` set `deleted_at` = ?, `updated_at` = ? where `dw_users`.`deleted_at` is null and `id` in (?, ?)",
			softMultiRaw:  "update `dw_users` set `deleted_at` = '" + tsRaw + "', `updated_at` = '" + tsRaw + "' where `dw_users`.`deleted_at` is null and `id` in (10, 20)",
			forceMultiSql: "delete from `dw_users` where `id` in (?, ?)",
			forceMultiRaw: "delete from `dw_users` where `id` in (10, 20)",
		},
		"postgres": {
			softMultiSql:  `update "dw_users" set "deleted_at" = $1, "updated_at" = $2 where "dw_users"."deleted_at" is null and "id" in ($3, $4)`,
			softMultiRaw:  `update "dw_users" set "deleted_at" = '` + tsRaw + `', "updated_at" = '` + tsRaw + `' where "dw_users"."deleted_at" is null and "id" in (10, 20)`,
			forceMultiSql: `delete from "dw_users" where "id" in ($1, $2)`,
			forceMultiRaw: `delete from "dw_users" where "id" in (10, 20)`,
		},
		"sqlite": {
			softMultiSql:  `update "dw_users" set "deleted_at" = ?, "updated_at" = ? where "dw_users"."deleted_at" is null and "id" in (?, ?)`,
			softMultiRaw:  `update "dw_users" set "deleted_at" = '` + tsRaw + `', "updated_at" = '` + tsRaw + `' where "dw_users"."deleted_at" is null and "id" in (10, 20)`,
			forceMultiSql: `delete from "dw_users" where "id" in (?, ?)`,
			forceMultiRaw: `delete from "dw_users" where "id" in (10, 20)`,
		},
		"sqlserver": {
			softMultiSql:  `update [dw_users] set [deleted_at] = @p1, [updated_at] = @p2 where [dw_users].[deleted_at] is null and [id] in (@p3, @p4)`,
			softMultiRaw:  `update [dw_users] set [deleted_at] = '` + tsRaw + `', [updated_at] = '` + tsRaw + `' where [dw_users].[deleted_at] is null and [id] in (10, 20)`,
			forceMultiSql: `delete from [dw_users] where [id] in (@p1, @p2)`,
			forceMultiRaw: `delete from [dw_users] where [id] in (10, 20)`,
		},
	}

	for _, spec := range dwAllDialects() {
		t.Run(spec.key, func(t *testing.T) {
			w := wants[spec.key]
			rawBase, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, nil)
			uq := contractsorm.NewTx(rawBase).Query[dwUser]()

			u1 := dwUser{Model: databaseorm.Model{ID: 10}}
			u2 := dwUser{Model: databaseorm.Model{ID: 20}}

			assert.Equal(t, w.softMultiSql, uq.Clone().ToSql().Delete(&u1, &u2))
			assert.Equal(t, w.softMultiRaw, uq.Clone().ToRawSql().Delete(&u1, &u2))
			assert.Equal(t, w.forceMultiSql, uq.Clone().ToSql().ForceDelete(&u1, &u2))
			assert.Equal(t, w.forceMultiRaw, uq.Clone().ToRawSql().ForceDelete(&u1, &u2))

			_, err := uq.Clone().Delete(&u1, &u2)
			require.NoError(t, err)
			softStmt := dwLastStatement(t, rec)
			assert.Equal(t, w.softMultiSql, softStmt.sql)
			assert.Equal(t, []driver.Value{frozen, frozen, int64(10), int64(20)}, softStmt.args)

			_, err = uq.Clone().ForceDelete(&u1, &u2)
			require.NoError(t, err)
			forceStmt := dwLastStatement(t, rec)
			assert.Equal(t, w.forceMultiSql, forceStmt.sql)
			assert.Equal(t, []driver.Value{int64(10), int64(20)}, forceStmt.args)

			// Nil model pointers must fail cleanly with OrmQueryInvalidModel and never execute SQL.
			beforeCount := len(dwStatements(rec))
			_, err = uq.Clone().Delete((*dwUser)(nil))
			require.ErrorIs(t, err, errors.OrmQueryInvalidModel)
			_, err = uq.Clone().Delete(&u1, (*dwUser)(nil))
			require.ErrorIs(t, err, errors.OrmQueryInvalidModel)
			_, err = uq.Clone().ForceDelete((*dwUser)(nil))
			require.ErrorIs(t, err, errors.OrmQueryInvalidModel)
			_, err = uq.Clone().ForceDelete(&u1, (*dwUser)(nil))
			require.ErrorIs(t, err, errors.OrmQueryInvalidModel)
			assert.Empty(t, uq.Clone().ToSql().Delete((*dwUser)(nil)))
			assert.Empty(t, uq.Clone().ToSql().ForceDelete((*dwUser)(nil)))
			assert.Len(t, dwStatements(rec), beforeCount)
		})
	}
}

// TestModelQueryGeneric_WithRelOrderByBeforeLimitPreservesPerParentGroupLimit ensures that
// chaining OrderByDesc before Limit inside WithRel[dwPost]("Posts", ...) preserves the
// RelationQuery wrapper and compiles the per-parent ROW_NUMBER() OVER (PARTITION BY ...)
// window query across all 4 dialects.
func TestModelQueryGeneric_WithRelOrderByBeforeLimitPreservesPerParentGroupLimit(t *testing.T) {
	type eagerExpected struct {
		parentSql string
		childSql  string
	}

	wants := map[string]eagerExpected{
		"mysql": {
			parentSql: "select * from `dw_users` where `dw_users`.`deleted_at` is null",
			childSql:  "select * from (select *, row_number() over (partition by `dw_posts`.`user_id` order by `id` desc) as `laravel_row` from `dw_posts` where `dw_posts`.`user_id` in (?, ?)) as `laravel_table` where `laravel_row` <= 2 order by `laravel_row`",
		},
		"postgres": {
			parentSql: `select * from "dw_users" where "dw_users"."deleted_at" is null`,
			childSql:  `select * from (select *, row_number() over (partition by "dw_posts"."user_id" order by "id" desc) as "laravel_row" from "dw_posts" where "dw_posts"."user_id" in ($1, $2)) as "laravel_table" where "laravel_row" <= 2 order by "laravel_row"`,
		},
		"sqlite": {
			parentSql: `select * from "dw_users" where "dw_users"."deleted_at" is null`,
			childSql:  `select * from (select *, row_number() over (partition by "dw_posts"."user_id" order by "id" desc) as "laravel_row" from "dw_posts" where "dw_posts"."user_id" in (?, ?)) as "laravel_table" where "laravel_row" <= 2 order by "laravel_row"`,
		},
		"sqlserver": {
			parentSql: `select * from [dw_users] where [dw_users].[deleted_at] is null`,
			childSql:  `select * from (select *, row_number() over (partition by [dw_posts].[user_id] order by [id] desc) as [laravel_row] from [dw_posts] where [dw_posts].[user_id] in (@p1, @p2)) as [laravel_table] where [laravel_row] <= 2 order by [laravel_row]`,
		},
	}

	for _, spec := range dwAllDialects() {
		t.Run(spec.key, func(t *testing.T) {
			w := wants[spec.key]
			rawBase, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, nil)
			rec.returnRows("dw_users", []string{"id", "name"},
				[]driver.Value{int64(1), "Alice"},
				[]driver.Value{int64(2), "Bob"},
			)
			rec.returnRows("partition by", []string{"id", "user_id", "title"},
				[]driver.Value{int64(12), int64(1), "A-Newest"},
				[]driver.Value{int64(11), int64(1), "A-Second"},
				[]driver.Value{int64(21), int64(2), "B-Newest"},
			)

			users, err := contractsorm.NewTx(rawBase).Query[dwUser]().
				WithRel[dwPost]("Posts", func(q contractsorm.Query[dwPost]) contractsorm.Query[dwPost] {
				return q.OrderByDesc("id").Limit(2)
			}).
				Get()
			require.NoError(t, err)
			require.Len(t, users, 2)
			require.Len(t, users[0].Posts, 2)
			assert.Equal(t, uint(12), users[0].Posts[0].ID)
			assert.Equal(t, uint(11), users[0].Posts[1].ID)
			require.Len(t, users[1].Posts, 1)
			assert.Equal(t, uint(21), users[1].Posts[0].ID)

			stmts := dwStatements(rec)
			require.Len(t, stmts, 2)
			assert.Equal(t, w.parentSql, stmts[0].sql)
			assert.Empty(t, stmts[0].args)
			assert.Equal(t, w.childSql, stmts[1].sql)
			assert.Equal(t, []driver.Value{int64(1), int64(2)}, stmts[1].args)
		})
	}
}

func TestModelQueryGeneric_DeepReviewRegressionsAcrossFourDialects(t *testing.T) {
	const ulid = "01AN4Z07BY79KA1307SR9X4MV3"
	uuidBytes := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}

	type regressionExpected struct {
		cleanPostSql     string
		archiveFreshSql  string
		archiveHasSql    string
		archiveCountSql  string
		whenGroupSql     string
		binaryFindSql    string
		valuerFindSql    string
		scopedFindSql    string
		closureSubGetSql string
	}

	wants := map[string]regressionExpected{
		"mysql": {
			cleanPostSql:     "select * from `dw_posts` where `title` = ?",
			archiveFreshSql:  "select * from `dw_users_archive` where `id` = ? limit 1",
			archiveHasSql:    "select * from `dw_users_archive` where exists (select * from `dw_posts` where `dw_users_archive`.`id` = `dw_posts`.`user_id`) and `dw_users_archive`.`deleted_at` is null",
			archiveCountSql:  "select `dw_users_archive`.*, (select count(*) from `dw_posts` where `dw_users_archive`.`id` = `dw_posts`.`user_id`) as `posts_count` from `dw_users_archive` where `dw_users_archive`.`deleted_at` is null",
			whenGroupSql:     "select * from (select *, row_number() over (partition by `dw_posts`.`user_id` order by `id` desc) as `laravel_row` from `dw_posts` where `dw_posts`.`user_id` in (?, ?)) as `laravel_table` where `laravel_row` <= 2 order by `laravel_row`",
			binaryFindSql:    "select * from `dw_binary_entities` where `dw_binary_entities`.`id` = ? limit 1",
			valuerFindSql:    "select * from `insert_key_entities` where `insert_key_entities`.`id` = ? limit 1",
			scopedFindSql:    "select * from `dw_users` where `dw_users`.`id` = ? and `dw_users`.`deleted_at` is null and `avatar` = ? limit 1",
			closureSubGetSql: "select `id`, (select count(*) from `dw_posts` where `dw_posts`.`user_id` = `dw_users`.`id`) as `post_total` from `dw_users` where `score` >= (select max(score) from `dw_users` where `dw_users`.`deleted_at` is null) and `id` in (select `user_id` from `dw_posts` where `title` = ?) and `dw_users`.`deleted_at` is null",
		},
		"postgres": {
			cleanPostSql:     `select * from "dw_posts" where "title" = $1`,
			archiveFreshSql:  `select * from "dw_users_archive" where "id" = $1 limit 1`,
			archiveHasSql:    `select * from "dw_users_archive" where exists (select * from "dw_posts" where "dw_users_archive"."id" = "dw_posts"."user_id") and "dw_users_archive"."deleted_at" is null`,
			archiveCountSql:  `select "dw_users_archive".*, (select count(*) from "dw_posts" where "dw_users_archive"."id" = "dw_posts"."user_id") as "posts_count" from "dw_users_archive" where "dw_users_archive"."deleted_at" is null`,
			whenGroupSql:     `select * from (select *, row_number() over (partition by "dw_posts"."user_id" order by "id" desc) as "laravel_row" from "dw_posts" where "dw_posts"."user_id" in ($1, $2)) as "laravel_table" where "laravel_row" <= 2 order by "laravel_row"`,
			binaryFindSql:    `select * from "dw_binary_entities" where "dw_binary_entities"."id" = $1 limit 1`,
			valuerFindSql:    `select * from "insert_key_entities" where "insert_key_entities"."id" = $1 limit 1`,
			scopedFindSql:    `select * from "dw_users" where "dw_users"."id" = $1 and "dw_users"."deleted_at" is null and "avatar" = $2 limit 1`,
			closureSubGetSql: `select "id", (select count(*) from "dw_posts" where "dw_posts"."user_id" = "dw_users"."id") as "post_total" from "dw_users" where "score" >= (select max(score) from "dw_users" where "dw_users"."deleted_at" is null) and "id" in (select "user_id" from "dw_posts" where "title" = $1) and "dw_users"."deleted_at" is null`,
		},
		"sqlite": {
			cleanPostSql:     `select * from "dw_posts" where "title" = ?`,
			archiveFreshSql:  `select * from "dw_users_archive" where "id" = ? limit 1`,
			archiveHasSql:    `select * from "dw_users_archive" where exists (select * from "dw_posts" where "dw_users_archive"."id" = "dw_posts"."user_id") and "dw_users_archive"."deleted_at" is null`,
			archiveCountSql:  `select "dw_users_archive".*, (select count(*) from "dw_posts" where "dw_users_archive"."id" = "dw_posts"."user_id") as "posts_count" from "dw_users_archive" where "dw_users_archive"."deleted_at" is null`,
			whenGroupSql:     `select * from (select *, row_number() over (partition by "dw_posts"."user_id" order by "id" desc) as "laravel_row" from "dw_posts" where "dw_posts"."user_id" in (?, ?)) as "laravel_table" where "laravel_row" <= 2 order by "laravel_row"`,
			binaryFindSql:    `select * from "dw_binary_entities" where "dw_binary_entities"."id" = ? limit 1`,
			valuerFindSql:    `select * from "insert_key_entities" where "insert_key_entities"."id" = ? limit 1`,
			scopedFindSql:    `select * from "dw_users" where "dw_users"."id" = ? and "dw_users"."deleted_at" is null and "avatar" = ? limit 1`,
			closureSubGetSql: `select "id", (select count(*) from "dw_posts" where "dw_posts"."user_id" = "dw_users"."id") as "post_total" from "dw_users" where "score" >= (select max(score) from "dw_users" where "dw_users"."deleted_at" is null) and "id" in (select "user_id" from "dw_posts" where "title" = ?) and "dw_users"."deleted_at" is null`,
		},
		"sqlserver": {
			cleanPostSql:     `select * from [dw_posts] where [title] = @p1`,
			archiveFreshSql:  `select top 1 * from [dw_users_archive] where [id] = @p1`,
			archiveHasSql:    `select * from [dw_users_archive] where exists (select * from [dw_posts] where [dw_users_archive].[id] = [dw_posts].[user_id]) and [dw_users_archive].[deleted_at] is null`,
			archiveCountSql:  `select [dw_users_archive].*, (select count(*) from [dw_posts] where [dw_users_archive].[id] = [dw_posts].[user_id]) as [posts_count] from [dw_users_archive] where [dw_users_archive].[deleted_at] is null`,
			whenGroupSql:     `select * from (select *, row_number() over (partition by [dw_posts].[user_id] order by [id] desc) as [laravel_row] from [dw_posts] where [dw_posts].[user_id] in (@p1, @p2)) as [laravel_table] where [laravel_row] <= 2 order by [laravel_row]`,
			binaryFindSql:    `select top 1 * from [dw_binary_entities] where [dw_binary_entities].[id] = @p1`,
			valuerFindSql:    `select top 1 * from [insert_key_entities] where [insert_key_entities].[id] = @p1`,
			scopedFindSql:    `select top 1 * from [dw_users] where [dw_users].[id] = @p1 and [dw_users].[deleted_at] is null and [avatar] = @p2`,
			closureSubGetSql: `select [id], (select count(*) from [dw_posts] where [dw_posts].[user_id] = [dw_users].[id]) as [post_total] from [dw_users] where [score] >= (select max(score) from [dw_users] where [dw_users].[deleted_at] is null) and [id] in (select [user_id] from [dw_posts] where [title] = @p1) and [dw_users].[deleted_at] is null`,
		},
	}

	for _, spec := range dwAllDialects() {
		t.Run(spec.key, func(t *testing.T) {
			w := wants[spec.key]
			rawBase, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, nil)
			tx := contractsorm.NewTx(rawBase)
			uq := tx.Query[dwUser]()

			// C2: WithRel with pointer or mismatched struct type fails loudly with named error.
			_, err := uq.Clone().WithRel[*dwPost]("Posts", func(q contractsorm.Query[*dwPost]) contractsorm.Query[*dwPost] {
				return q.Where("title", "x")
			}).Get()
			require.ErrorIs(t, err, errors.OrmQueryTypeMustBeStruct)

			rawMismatch, recMismatch := newRecordingDialectQuery(t, spec.dialect(), spec.driver, nil)
			recMismatch.returnRows("dw_users", []string{"id", "name"},
				[]driver.Value{int64(1), "Alice"},
			)
			_, err = contractsorm.NewTx(rawMismatch).Query[dwUser]().
				WithRel[dwRole]("Posts", func(q contractsorm.Query[dwRole]) contractsorm.Query[dwRole] {
					return q.Where("name", "admin")
				}).
				Get()
			require.ErrorIs(t, err, errors.OrmRelationModelMismatch)

			// C3: Zero-PK multi-model Delete / ForceDelete / Restore and 0-arg Delete require WHERE.
			beforeStmts := len(dwStatements(rec))
			_, err = uq.Clone().Delete(&dwUser{}, &dwUser{})
			require.ErrorIs(t, err, errors.OrmMissingWhereClause)
			_, err = uq.Clone().ForceDelete(&dwUser{}, &dwUser{})
			require.ErrorIs(t, err, errors.OrmMissingWhereClause)
			_, err = uq.Clone().Restore(&dwUser{}, &dwUser{})
			require.ErrorIs(t, err, errors.OrmMissingWhereClause)
			_, err = uq.Clone().Delete()
			require.ErrorIs(t, err, errors.OrmMissingWhereClause)
			assert.Len(t, dwStatements(rec), beforeStmts)

			// H3: Tx derived from a filtered Query[dwUser] gives clean session queries for Query[dwPost].
			dirtyUserQuery := uq.Clone().Where("score", ">", 50)
			derivedTx := dirtyUserQuery.Tx()
			assert.Equal(t, w.cleanPostSql, derivedTx.Query[dwPost]().Where("title", "clean").ToSql().Get())

			// H4: Table("dw_users_archive") propagates to WhereHas, WithCount, and Fresh.
			aq := uq.Clone().Table("dw_users_archive")
			assert.Equal(t, w.archiveHasSql, aq.Clone().WhereHas("Posts").ToSql().Get())
			assert.Equal(t, w.archiveCountSql, aq.Clone().WithCount("Posts").ToSql().Get())
			_, err = aq.Clone().Fresh(&dwUser{Model: databaseorm.Model{ID: 7}})
			require.NoError(t, err)
			assert.Equal(t, w.archiveFreshSql, dwLastStatement(t, rec).sql)

			// H6: WithRel callback chaining When(true, ...) and When(true, nil) preserves GroupLimit.
			rawWhen, recWhen := newRecordingDialectQuery(t, spec.dialect(), spec.driver, nil)
			recWhen.returnRows("dw_users", []string{"id", "name"},
				[]driver.Value{int64(1), "Alice"},
				[]driver.Value{int64(2), "Bob"},
			)
			recWhen.returnRows("partition by", []string{"id", "user_id", "title"},
				[]driver.Value{int64(12), int64(1), "A2"},
			)
			_, err = contractsorm.NewTx(rawWhen).Query[dwUser]().
				WithRel[dwPost]("Posts", func(q contractsorm.Query[dwPost]) contractsorm.Query[dwPost] {
					return q.
						When(true, nil).
						When(true, func(q contractsorm.Query[dwPost]) contractsorm.Query[dwPost] {
							return q.OrderByDesc("id").Limit(2)
						})
				}).
				Get()
			require.NoError(t, err)
			whenStmts := dwStatements(recWhen)
			require.Len(t, whenStmts, 2)
			assert.Equal(t, w.whenGroupSql, whenStmts[1].sql)

			// H7: [16]byte UUID key Find, driver.Valuer key Find, and ApplyScope in ToSql().Find.
			assert.Equal(t, w.binaryFindSql, tx.Query[dwBinaryKeyEntity]().ToSql().Find(uuidBytes))
			assert.Equal(t, w.valuerFindSql, tx.Query[stringKeyEntity]().ToSql().Find(sql.NullString{String: ulid, Valid: true}))
			scopedUser := uq.Clone().ApplyScope("avatar", func(sc contractsorm.Query[dwUser]) contractsorm.Query[dwUser] {
				return sc.Where("avatar", "custom.png")
			})
			assert.Equal(t, w.scopedFindSql, scopedUser.ToSql().Find(7))

			// M2: Generic func(Query[T]) Query[T] closures in 3-arg Where, WhereIn, and SelectSub.
			closureSub := uq.Clone().
				Select("id").
				SelectSub(func(sub contractsorm.Query[dwPost]) contractsorm.Query[dwPost] {
					return sub.SelectRaw("count(*)").WhereColumn("dw_posts.user_id", "dw_users.id")
				}, "post_total").
				Where("score", ">=", func(sub contractsorm.Query[dwUser]) contractsorm.Query[dwUser] {
					return sub.SelectRaw("max(score)")
				}).
				WhereIn("id", func(sub contractsorm.Query[dwPost]) contractsorm.Query[dwPost] {
					return sub.Select("user_id").Where("title", "Go 1.27")
				})
			assert.Equal(t, w.closureSubGetSql, closureSub.ToSql().Get())

			// S-H1: Void generic subquery closure func(Query[dwPost]) preserves target table & clauses.
			voidClosureSub := uq.Clone().
				Select("id").
				SelectSub(func(sub contractsorm.Query[dwPost]) {
					sub.SelectRaw("count(*)").WhereColumn("dw_posts.user_id", "dw_users.id")
				}, "post_total").
				Where("score", ">=", func(sub contractsorm.Query[dwUser]) {
					sub.SelectRaw("max(score)")
				}).
				WhereIn("id", func(sub contractsorm.Query[dwPost]) {
					sub.Select("user_id").Where("title", "Go 1.27")
				})
			assert.Equal(t, w.closureSubGetSql, voidClosureSub.ToSql().Get())

			// S-H2: Direct typed closure in WhereHas (without orm.Rel) and structured typed Join closure.
			directWhereHasSql := uq.Clone().WhereHas("Posts", func(q contractsorm.Query[dwPost]) contractsorm.Query[dwPost] {
				return q.Where("title", "Go 1.27")
			}).ToSql().Get()
			relWhereHasSql := uq.Clone().WhereHasRel[dwPost]("Posts", func(q contractsorm.Query[dwPost]) contractsorm.Query[dwPost] {
				return q.Where("title", "Go 1.27")
			}).ToSql().Get()
			assert.NotEmpty(t, directWhereHasSql)
			assert.Equal(t, relWhereHasSql, directWhereHasSql)

			typedJoinSql := uq.Clone().Join("dw_posts", func(j contractsorm.Query[dwUser]) contractsorm.Query[dwUser] {
				return j.WhereColumn("dw_users.id", "dw_posts.user_id").Where("dw_posts.title", "Go 1.27")
			}).ToSql().Get()
			engineJoinSql := uq.Clone().Join("dw_posts", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
				return j.WhereColumn("dw_users.id", "dw_posts.user_id").Where("dw_posts.title", "Go 1.27")
			}).ToSql().Get()
			assert.NotEmpty(t, typedJoinSql)
			assert.Equal(t, engineJoinSql, typedJoinSql)

			// S-M4: Table("dw_users as u") strips alias on INSERT compilation.
			aliasedInsertSql := tx.Query[dwPlainUser]().Table("dw_plain_users as u").ToSql().Create(&dwPlainUser{Name: "Aliased"})
			plainInsertSql := tx.Query[dwPlainUser]().Table("dw_plain_users").ToSql().Create(&dwPlainUser{Name: "Aliased"})
			assert.NotEmpty(t, aliasedInsertSql)
			assert.Equal(t, plainInsertSql, aliasedInsertSql)
		})
	}
}
