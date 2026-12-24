package eloquent_paginate

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
)

func enablePaginateQueryLog(t *testing.T, query contractsorm.Query) (context.Context, contractsorm.Query) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	withCtx, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must support WithContext")

	return ctx, withCtx.WithContext(ctx)
}

func TestEloquentPaginateSQL_TwoQueriesStripsOrderByAndAppliesLimitOffset(t *testing.T) {
	query := newRelationQuery(t)
	eloquentPaginateSchema(t, query)

	for i := 1; i <= 20; i++ {
		post := epPost{Title: epStrPtr(fmt.Sprintf("Title %d", i))}
		require.NoError(t, cloneRelationQuery(t, query).Create(&post))
	}

	builder := cloneRelationQuery(t, query).Model(&epPost{}).
		Select("id", "title").
		Where("id", ">", 2).
		OrderBy("id", "desc")
	assert.Equal(t, `select "id", "title" from "posts" where "id" > ? order by "id" desc`, builder.ToSql().Get(&[]epPost{}))
	assert.Equal(t, `select "id", "title" from "posts" where "id" > 2 order by "id" desc`, builder.ToRawSql().Get(&[]epPost{}))

	ctx, logged := enablePaginateQueryLog(t, query)
	var page2 []epPost
	var total int64
	require.NoError(t, logged.Model(&epPost{}).
		Select("id", "title").
		Where("id", ">", 2).
		OrderBy("id", "desc").
		Paginate(2, 5, &page2, &total))

	assert.Equal(t, int64(18), total)
	require.Len(t, page2, 5)
	assert.Equal(t, uint64(15), page2[0].ID)
	assert.Equal(t, uint64(11), page2[4].ID)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "Paginate with non-zero count must execute exactly 2 queries (COUNT + page SELECT)")
	assert.Equal(t, `select count(*) as aggregate from "posts" where "id" > 2`, logs[0].Query,
		"COUNT query must strip ORDER BY and count(*) rather than Select(id, title)")
	assert.Equal(t, `select "id", "title" from "posts" where "id" > 2 order by "id" desc limit 5 offset 5`, logs[1].Query)
}

func TestEloquentPaginateSQL_ZeroCountExecutesSingleCountQueryOnly(t *testing.T) {
	query := newRelationQuery(t)
	eloquentPaginateSchema(t, query)

	// 1. Empty table: count == 0 short-circuits page SELECT.
	ctxEmpty, loggedEmpty := enablePaginateQueryLog(t, query)
	var emptyPage []epPost
	var emptyTotal int64
	require.NoError(t, loggedEmpty.Model(&epPost{}).
		OrderBy("id").
		Paginate(1, 15, &emptyPage, &emptyTotal))

	assert.Equal(t, int64(0), emptyTotal)
	assert.Empty(t, emptyPage)
	logsEmpty := databasedb.GetQueryLog(ctxEmpty)
	require.Len(t, logsEmpty, 1, "Paginate must execute ONLY 1 query when count == 0")
	assert.Equal(t, `select count(*) as aggregate from "posts"`, logsEmpty[0].Query)

	// 2. Non-empty table with unmatched WHERE filter: count == 0 still skips page SELECT.
	require.NoError(t, cloneRelationQuery(t, query).Create(&epPost{Title: epStrPtr("Existing")}))

	ctxFiltered, loggedFiltered := enablePaginateQueryLog(t, query)
	page := []epPost{{ID: 99}}
	var filteredTotal int64
	require.NoError(t, loggedFiltered.Model(&epPost{}).
		Where("title", "NonExistent").
		OrderBy("id", "desc").
		Paginate(3, 10, &page, &filteredTotal))

	assert.Equal(t, int64(0), filteredTotal)
	assert.Empty(t, page, "destination slice must be cleared when count == 0")
	logsFiltered := databasedb.GetQueryLog(ctxFiltered)
	require.Len(t, logsFiltered, 1, "Paginate must skip the page SELECT when filtered count == 0")
	assert.Equal(t, `select count(*) as aggregate from "posts" where "title" = 'NonExistent'`, logsFiltered[0].Query)
}

func TestEloquentPaginateSQL_DistinctJoinAndGroupByCountWrapping(t *testing.T) {
	query := newRelationQuery(t)
	eloquentPaginateSchema(t, query)

	for i := 1; i <= 3; i++ {
		user := epUser{}
		require.NoError(t, cloneRelationQuery(t, query).Create(&user))
		uid := user.ID
		for j := 1; j <= 2; j++ {
			title := "Alpha"
			if j == 2 {
				title = "Beta"
			}
			require.NoError(t, cloneRelationQuery(t, query).Create(&epPost{
				Title:  epStrPtr(title),
				UserID: &uid,
			}))
		}
	}

	// 1. Bare Distinct() + Select("title"): getCountForPagination(['*']) counts rows (count(*)), while page SELECT carries distinct "title".
	ctxBareDistinct, loggedBareDistinct := enablePaginateQueryLog(t, query)
	var bareDistinctPage []epPost
	var bareDistinctTotal int64
	require.NoError(t, loggedBareDistinct.Model(&epPost{}).
		Distinct().
		Select("title").
		OrderBy("title").
		Paginate(1, 15, &bareDistinctPage, &bareDistinctTotal))

	assert.Equal(t, int64(6), bareDistinctTotal)
	require.Len(t, bareDistinctPage, 2)
	logsBareDistinct := databasedb.GetQueryLog(ctxBareDistinct)
	require.Len(t, logsBareDistinct, 2)
	assert.Equal(t, `select count(*) as aggregate from "posts"`, logsBareDistinct[0].Query)
	assert.Equal(t, `select distinct "title" from "posts" order by "title" asc limit 15 offset 0`, logsBareDistinct[1].Query)

	// 2. Distinct("title") + Select("title"): COUNT query compiles count(distinct "title") and strips ORDER BY.
	ctxColDistinct, loggedColDistinct := enablePaginateQueryLog(t, query)
	var colDistinctPage []epPost
	var colDistinctTotal int64
	require.NoError(t, loggedColDistinct.Model(&epPost{}).
		Distinct("title").
		Select("title").
		OrderBy("title").
		Paginate(1, 15, &colDistinctPage, &colDistinctTotal))

	assert.Equal(t, int64(2), colDistinctTotal)
	require.Len(t, colDistinctPage, 2)
	logsColDistinct := databasedb.GetQueryLog(ctxColDistinct)
	require.Len(t, logsColDistinct, 2)
	assert.Equal(t, `select count(distinct "title") as aggregate from "posts"`, logsColDistinct[0].Query)
	assert.Equal(t, `select distinct "title" from "posts" order by "title" asc limit 15 offset 0`, logsColDistinct[1].Query)

	// 3. Join + Distinct("users.id") + Select("users.*") + OrderBy("users.id"):
	// COUNT preserves JOIN + count(distinct "users"."id") and strips ORDER BY.
	ctxJoin, loggedJoin := enablePaginateQueryLog(t, query)
	var joinPage []epUser
	var joinTotal int64
	require.NoError(t, loggedJoin.Model(&epUser{}).
		Join("posts", "posts.user_id", "=", "users.id").
		Distinct("users.id").
		Select("users.*").
		OrderBy("users.id", "desc").
		Paginate(1, 2, &joinPage, &joinTotal))

	assert.Equal(t, int64(3), joinTotal)
	require.Len(t, joinPage, 2)
	logsJoin := databasedb.GetQueryLog(ctxJoin)
	require.Len(t, logsJoin, 2)
	assert.Equal(t,
		`select count(distinct "users"."id") as aggregate from "users" inner join "posts" on "posts"."user_id" = "users"."id"`,
		logsJoin[0].Query,
	)
	assert.Equal(t,
		`select distinct "users".* from "users" inner join "posts" on "posts"."user_id" = "users"."id" order by "users"."id" desc limit 2 offset 0`,
		logsJoin[1].Query,
	)

	// 4. GroupBy("title"): COUNT wraps grouped query in derived table "aggregate_table" without ORDER BY.
	ctxGroup, loggedGroup := enablePaginateQueryLog(t, query)
	var groupPage []epPost
	var groupTotal int64
	require.NoError(t, loggedGroup.Model(&epPost{}).
		Select("title").
		GroupBy("title").
		OrderBy("title").
		Paginate(1, 15, &groupPage, &groupTotal))

	assert.Equal(t, int64(2), groupTotal)
	require.Len(t, groupPage, 2)
	logsGroup := databasedb.GetQueryLog(ctxGroup)
	require.Len(t, logsGroup, 2)
	assert.Equal(t,
		`select count(*) as aggregate from (select "title" from "posts" group by "title") as "aggregate_table"`,
		logsGroup[0].Query,
	)
	assert.Equal(t,
		`select "title" from "posts" group by "title" order by "title" asc limit 15 offset 0`,
		logsGroup[1].Query,
	)
}
