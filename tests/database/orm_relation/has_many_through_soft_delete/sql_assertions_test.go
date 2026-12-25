package has_many_through_soft_delete

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databaseorm "github.com/gradii/framework/database/orm"
)

func enableThroughSDQueryLog(tx *contractsorm.Tx) (context.Context, *contractsorm.Tx) {
	ctx := databasedb.EnableQueryLog(context.Background())
	return ctx, tx.WithContext(ctx)
}

type sqlAssertSDPost struct {
	databaseorm.SoftDeletes

	ID     uint   `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID uint   `gorm:"column:user_id" db:"user_id"`
	Title  string `gorm:"column:title" db:"title"`
}

func (sqlAssertSDPost) TableName() string { return "sd_posts" }

type sqlAssertSDCountry struct {
	ID      uint               `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name    string             `gorm:"column:name" db:"name"`
	SDPosts []*sqlAssertSDPost `gorm:"-" db:"-"`
}

func (sqlAssertSDCountry) TableName() string { return "countries" }

func (sqlAssertSDCountry) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"SDPosts": contractsorm.HasManyThrough{
			Related:        &sqlAssertSDPost{},
			Through:        &tchUser{},
			FirstKey:       "country_id",
			SecondKey:      "user_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
		},
	}
}

func TestHasManyThroughSoftDeleteSQL_ThroughSoftDeleteVsWithTrashedParentsOnPlainRelated(t *testing.T) {
	tx := newRelationQuery(t)
	tchSchema(t, tx)
	tchSeed(t, tx)

	// 1. Default lazy HasManyThrough SQL includes `"users"."deleted_at" is null`.
	defaultRel := tx.HasManyThrough[tchPost](&tchCountry{ID: 1}, "Posts")
	assert.Equal(t,
		`select "posts".*, "users"."country_id" as "laravel_through_key" from "posts" inner join "users" on "users"."id" = "posts"."user_id" where "users"."country_id" = ? and "users"."deleted_at" is null`,
		defaultRel.ToSql().Get(),
	)
	assert.Equal(t,
		`select "posts".*, "users"."country_id" as "laravel_through_key" from "posts" inner join "users" on "users"."id" = "posts"."user_id" where "users"."country_id" = 1 and "users"."deleted_at" is null`,
		defaultRel.ToRawSql().Get(),
	)

	// 2. WithTrashedParents() omits `"users"."deleted_at" is null`.
	withTrashedParentsRel := tx.HasManyThrough[tchPost](&tchCountry{ID: 1}, "Posts").WithTrashedParents()
	assert.Equal(t,
		`select "posts".*, "users"."country_id" as "laravel_through_key" from "posts" inner join "users" on "users"."id" = "posts"."user_id" where "users"."country_id" = ?`,
		withTrashedParentsRel.ToSql().Get(),
	)

	// 3. Eager With("Posts") vs With("Posts", WithTrashedParents) logged SQL.
	ctxDefault, loggedDefault := enableThroughSDQueryLog(tx)
	defaultCountries, err := loggedDefault.Query[tchCountry]().With("Posts").Get()
	require.NoError(t, err)
	require.Len(t, defaultCountries, 1)
	require.Len(t, defaultCountries[0].Posts, 1)

	logsDefault := databasedb.GetQueryLog(ctxDefault)
	require.Len(t, logsDefault, 2)
	assert.Equal(t, `select * from "countries"`, logsDefault[0].Query)
	assert.Equal(t,
		`select "posts".*, "users"."country_id" as "laravel_through_key" from "posts" inner join "users" on "users"."id" = "posts"."user_id" where "users"."country_id" in (1) and "users"."deleted_at" is null`,
		logsDefault[1].Query,
	)

	ctxTrashedParents, loggedTrashedParents := enableThroughSDQueryLog(tx)
	trashedParentsCountries, err := loggedTrashedParents.Query[tchCountry]().
		With("Posts", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.(contractsorm.HasManyThroughRelation).WithTrashedParents()
		}).
		Get()
	require.NoError(t, err)
	require.Len(t, trashedParentsCountries, 1)
	require.Len(t, trashedParentsCountries[0].Posts, 2)

	logsTrashedParents := databasedb.GetQueryLog(ctxTrashedParents)
	require.Len(t, logsTrashedParents, 2)
	assert.Equal(t, `select * from "countries"`, logsTrashedParents[0].Query)
	assert.Equal(t,
		`select "posts".*, "users"."country_id" as "laravel_through_key" from "posts" inner join "users" on "users"."id" = "posts"."user_id" where "users"."country_id" in (1)`,
		logsTrashedParents[1].Query,
	)
}

func TestHasManyThroughSoftDeleteSQL_BothThroughAndRelatedSoftDeletes(t *testing.T) {
	tx := newRelationQuery(t)
	tchSchema(t, tx)
	tchSeed(t, tx)
	runRelationSchema(t, tx,
		`create table sd_posts (id integer primary key autoincrement, user_id integer not null, title varchar not null, deleted_at datetime null)`,
	)

	liveUserLivePost := sqlAssertSDPost{UserID: 1, Title: "LiveUser-LivePost"}
	liveUserDeletedPost := sqlAssertSDPost{UserID: 1, Title: "LiveUser-DeletedPost"}
	deletedUserLivePost := sqlAssertSDPost{UserID: 2, Title: "DeletedUser-LivePost"}
	deletedUserDeletedPost := sqlAssertSDPost{UserID: 2, Title: "DeletedUser-DeletedPost"}
	require.NoError(t, tx.Query[sqlAssertSDPost]().Create(&liveUserLivePost))
	require.NoError(t, tx.Query[sqlAssertSDPost]().Create(&liveUserDeletedPost))
	require.NoError(t, tx.Query[sqlAssertSDPost]().Create(&deletedUserLivePost))
	require.NoError(t, tx.Query[sqlAssertSDPost]().Create(&deletedUserDeletedPost))
	_, err := tx.Query[sqlAssertSDPost]().Delete(&liveUserDeletedPost)
	require.NoError(t, err)
	_, err = tx.Query[sqlAssertSDPost]().Delete(&deletedUserDeletedPost)
	require.NoError(t, err)

	// 1. Default lazy & eager read: BOTH `"sd_posts"."deleted_at" is null` AND `"users"."deleted_at" is null`.
	defaultRel := tx.HasManyThrough[sqlAssertSDPost](&sqlAssertSDCountry{ID: 1}, "SDPosts")
	assert.Equal(t,
		`select "sd_posts".*, "users"."country_id" as "laravel_through_key" from "sd_posts" inner join "users" on "users"."id" = "sd_posts"."user_id" where "users"."country_id" = ? and "sd_posts"."deleted_at" is null and "users"."deleted_at" is null`,
		defaultRel.ToSql().Get(),
	)

	ctxDefault, loggedDefault := enableThroughSDQueryLog(tx)
	defaultPosts, err := loggedDefault.HasManyThrough[sqlAssertSDPost](&sqlAssertSDCountry{ID: 1}, "SDPosts").OrderBy("sd_posts.id").Get()
	require.NoError(t, err)
	require.Len(t, defaultPosts, 1)
	assert.Equal(t, "LiveUser-LivePost", defaultPosts[0].Title)

	logsDefault := databasedb.GetQueryLog(ctxDefault)
	require.Len(t, logsDefault, 1)
	assert.Equal(t,
		`select "sd_posts".*, "users"."country_id" as "laravel_through_key" from "sd_posts" inner join "users" on "users"."id" = "sd_posts"."user_id" where "users"."country_id" = 1 and "sd_posts"."deleted_at" is null and "users"."deleted_at" is null order by "sd_posts"."id" asc`,
		logsDefault[0].Query,
	)

	// 2. WithTrashedParents(): omits `"users"."deleted_at" is null` while KEEPING `"sd_posts"."deleted_at" is null`.
	trashedParentsRel := tx.HasManyThrough[sqlAssertSDPost](&sqlAssertSDCountry{ID: 1}, "SDPosts").WithTrashedParents()
	assert.Equal(t,
		`select "sd_posts".*, "users"."country_id" as "laravel_through_key" from "sd_posts" inner join "users" on "users"."id" = "sd_posts"."user_id" where "users"."country_id" = ? and "sd_posts"."deleted_at" is null`,
		trashedParentsRel.ToSql().Get(),
	)

	ctxLazyTP, loggedLazyTP := enableThroughSDQueryLog(tx)
	tpPosts, err := loggedLazyTP.
		HasManyThrough[sqlAssertSDPost](&sqlAssertSDCountry{ID: 1}, "SDPosts").
		WithTrashedParents().
		OrderBy("sd_posts.id").
		Get()
	require.NoError(t, err)
	require.Len(t, tpPosts, 2)
	assert.Equal(t, []string{"LiveUser-LivePost", "DeletedUser-LivePost"}, []string{tpPosts[0].Title, tpPosts[1].Title})

	logsLazyTP := databasedb.GetQueryLog(ctxLazyTP)
	require.Len(t, logsLazyTP, 1)
	assert.Equal(t,
		`select "sd_posts".*, "users"."country_id" as "laravel_through_key" from "sd_posts" inner join "users" on "users"."id" = "sd_posts"."user_id" where "users"."country_id" = 1 and "sd_posts"."deleted_at" is null order by "sd_posts"."id" asc`,
		logsLazyTP[0].Query,
	)

	// 3. Eager With("SDPosts", WithTrashedParents) logged SQL also keeps `"sd_posts"."deleted_at" is null` and omits `"users"."deleted_at" is null`.
	ctxEagerTP, loggedEagerTP := enableThroughSDQueryLog(tx)
	countries, err := loggedEagerTP.Query[sqlAssertSDCountry]().
		With("SDPosts", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.(contractsorm.HasManyThroughRelation).WithTrashedParents().OrderBy("sd_posts.id")
		}).
		Get()
	require.NoError(t, err)
	require.Len(t, countries, 1)
	require.Len(t, countries[0].SDPosts, 2)

	logsEagerTP := databasedb.GetQueryLog(ctxEagerTP)
	require.Len(t, logsEagerTP, 2)
	assert.Equal(t, `select * from "countries"`, logsEagerTP[0].Query)
	assert.Equal(t,
		`select "sd_posts".*, "users"."country_id" as "laravel_through_key" from "sd_posts" inner join "users" on "users"."id" = "sd_posts"."user_id" where "users"."country_id" in (1) and "sd_posts"."deleted_at" is null order by "sd_posts"."id" asc`,
		logsEagerTP[1].Query,
	)
}
