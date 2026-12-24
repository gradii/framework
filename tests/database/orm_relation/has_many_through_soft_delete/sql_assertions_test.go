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

func enableThroughSDQueryLog(t *testing.T, query contractsorm.Query) (context.Context, contractsorm.Query) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	withCtx, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must support WithContext")

	return ctx, withCtx.WithContext(ctx)
}

// sqlAssertSDPost adds SoftDeletes on the related model alongside the soft-deletable through model
// (tchUser) so we can verify WithTrashedParents() removes ONLY `"users"."deleted_at" is null` while
// keeping `"sd_posts"."deleted_at" is null`.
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
	query := newRelationQuery(t)
	tchSchema(t, query)
	tchSeed(t, query)

	// 1. Default lazy HasManyThrough SQL includes `"users"."deleted_at" is null`.
	defaultRel := cloneRelationQuery(t, query).Related(&tchCountry{ID: 1}, "Posts")
	assert.Equal(t,
		`select "posts".*, "users"."country_id" as "laravel_through_key" from "posts" inner join "users" on "users"."id" = "posts"."user_id" where "users"."country_id" = ? and "users"."deleted_at" is null`,
		defaultRel.ToSql().Get(&[]tchPost{}),
	)
	assert.Equal(t,
		`select "posts".*, "users"."country_id" as "laravel_through_key" from "posts" inner join "users" on "users"."id" = "posts"."user_id" where "users"."country_id" = 1 and "users"."deleted_at" is null`,
		defaultRel.ToRawSql().Get(&[]tchPost{}),
	)

	// 2. WithTrashedParents() omits `"users"."deleted_at" is null`.
	withTrashedParentsRel := cloneRelationQuery(t, query).
		Related(&tchCountry{ID: 1}, "Posts").(contractsorm.HasManyThroughRelation).
		WithTrashedParents()
	assert.Equal(t,
		`select "posts".*, "users"."country_id" as "laravel_through_key" from "posts" inner join "users" on "users"."id" = "posts"."user_id" where "users"."country_id" = ?`,
		withTrashedParentsRel.ToSql().Get(&[]tchPost{}),
	)

	// 3. Eager With("Posts") vs With("Posts", WithTrashedParents) logged SQL.
	ctxDefault, loggedDefault := enableThroughSDQueryLog(t, query)
	var defaultCountries []tchCountry
	require.NoError(t, loggedDefault.Model(&tchCountry{}).With("Posts").Get(&defaultCountries))
	require.Len(t, defaultCountries, 1)
	require.Len(t, defaultCountries[0].Posts, 1)

	logsDefault := databasedb.GetQueryLog(ctxDefault)
	require.Len(t, logsDefault, 2)
	assert.Equal(t, `select * from "countries"`, logsDefault[0].Query)
	assert.Equal(t,
		`select "posts".*, "users"."country_id" as "laravel_through_key" from "posts" inner join "users" on "users"."id" = "posts"."user_id" where "users"."country_id" in (1) and "users"."deleted_at" is null`,
		logsDefault[1].Query,
	)

	ctxTrashedParents, loggedTrashedParents := enableThroughSDQueryLog(t, query)
	var trashedParentsCountries []tchCountry
	require.NoError(t, loggedTrashedParents.Model(&tchCountry{}).
		With("Posts", func(q contractsorm.Query) contractsorm.Query {
			return q.(contractsorm.HasManyThroughRelation).WithTrashedParents()
		}).
		Get(&trashedParentsCountries))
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
	query := newRelationQuery(t)
	tchSchema(t, query)
	tchSeed(t, query)
	runRelationSchema(t, query,
		`create table sd_posts (id integer primary key autoincrement, user_id integer not null, title varchar not null, deleted_at datetime null)`,
	)

	// User 1 is live; user 2 is soft-deleted by tchSeed.
	liveUserLivePost := sqlAssertSDPost{UserID: 1, Title: "LiveUser-LivePost"}
	liveUserDeletedPost := sqlAssertSDPost{UserID: 1, Title: "LiveUser-DeletedPost"}
	deletedUserLivePost := sqlAssertSDPost{UserID: 2, Title: "DeletedUser-LivePost"}
	deletedUserDeletedPost := sqlAssertSDPost{UserID: 2, Title: "DeletedUser-DeletedPost"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&liveUserLivePost))
	require.NoError(t, cloneRelationQuery(t, query).Create(&liveUserDeletedPost))
	require.NoError(t, cloneRelationQuery(t, query).Create(&deletedUserLivePost))
	require.NoError(t, cloneRelationQuery(t, query).Create(&deletedUserDeletedPost))
	_, err := cloneRelationQuery(t, query).Delete(&liveUserDeletedPost)
	require.NoError(t, err)
	_, err = cloneRelationQuery(t, query).Delete(&deletedUserDeletedPost)
	require.NoError(t, err)

	// 1. Default lazy & eager read: BOTH `"sd_posts"."deleted_at" is null` AND `"users"."deleted_at" is null`.
	defaultRel := cloneRelationQuery(t, query).Related(&sqlAssertSDCountry{ID: 1}, "SDPosts")
	assert.Equal(t,
		`select "sd_posts".*, "users"."country_id" as "laravel_through_key" from "sd_posts" inner join "users" on "users"."id" = "sd_posts"."user_id" where "users"."country_id" = ? and "sd_posts"."deleted_at" is null and "users"."deleted_at" is null`,
		defaultRel.ToSql().Get(&[]sqlAssertSDPost{}),
	)

	ctxDefault, loggedDefault := enableThroughSDQueryLog(t, query)
	var defaultPosts []sqlAssertSDPost
	require.NoError(t, loggedDefault.Related(&sqlAssertSDCountry{ID: 1}, "SDPosts").OrderBy("sd_posts.id").Get(&defaultPosts))
	require.Len(t, defaultPosts, 1)
	assert.Equal(t, "LiveUser-LivePost", defaultPosts[0].Title)

	logsDefault := databasedb.GetQueryLog(ctxDefault)
	require.Len(t, logsDefault, 1)
	assert.Equal(t,
		`select "sd_posts".*, "users"."country_id" as "laravel_through_key" from "sd_posts" inner join "users" on "users"."id" = "sd_posts"."user_id" where "users"."country_id" = 1 and "sd_posts"."deleted_at" is null and "users"."deleted_at" is null order by "sd_posts"."id" asc`,
		logsDefault[0].Query,
	)

	// 2. WithTrashedParents(): omits `"users"."deleted_at" is null` while KEEPING `"sd_posts"."deleted_at" is null`.
	trashedParentsRel := cloneRelationQuery(t, query).
		Related(&sqlAssertSDCountry{ID: 1}, "SDPosts").(contractsorm.HasManyThroughRelation).
		WithTrashedParents()
	assert.Equal(t,
		`select "sd_posts".*, "users"."country_id" as "laravel_through_key" from "sd_posts" inner join "users" on "users"."id" = "sd_posts"."user_id" where "users"."country_id" = ? and "sd_posts"."deleted_at" is null`,
		trashedParentsRel.ToSql().Get(&[]sqlAssertSDPost{}),
	)

	ctxLazyTP, loggedLazyTP := enableThroughSDQueryLog(t, query)
	var tpPosts []sqlAssertSDPost
	require.NoError(t, loggedLazyTP.
		Related(&sqlAssertSDCountry{ID: 1}, "SDPosts").(contractsorm.HasManyThroughRelation).
		WithTrashedParents().
		OrderBy("sd_posts.id").
		Get(&tpPosts))
	require.Len(t, tpPosts, 2)
	assert.Equal(t, []string{"LiveUser-LivePost", "DeletedUser-LivePost"}, []string{tpPosts[0].Title, tpPosts[1].Title})

	logsLazyTP := databasedb.GetQueryLog(ctxLazyTP)
	require.Len(t, logsLazyTP, 1)
	assert.Equal(t,
		`select "sd_posts".*, "users"."country_id" as "laravel_through_key" from "sd_posts" inner join "users" on "users"."id" = "sd_posts"."user_id" where "users"."country_id" = 1 and "sd_posts"."deleted_at" is null order by "sd_posts"."id" asc`,
		logsLazyTP[0].Query,
	)

	// 3. Eager With("SDPosts", WithTrashedParents) logged SQL also keeps `"sd_posts"."deleted_at" is null` and omits `"users"."deleted_at" is null`.
	ctxEagerTP, loggedEagerTP := enableThroughSDQueryLog(t, query)
	var countries []sqlAssertSDCountry
	require.NoError(t, loggedEagerTP.Model(&sqlAssertSDCountry{}).
		With("SDPosts", func(q contractsorm.Query) contractsorm.Query {
			return q.(contractsorm.HasManyThroughRelation).WithTrashedParents().OrderBy("sd_posts.id")
		}).
		Get(&countries))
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
