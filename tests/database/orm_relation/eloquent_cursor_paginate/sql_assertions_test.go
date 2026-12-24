package eloquent_cursor_paginate

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
)

func enableCursorPaginateQueryLog(t *testing.T, query contractsorm.Query) (context.Context, contractsorm.Query) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	withCtx, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must support WithContext")

	return ctx, withCtx.WithContext(ctx)
}

func TestEloquentCursorPaginateSQL_SingleColumnKeysetAndZeroCountQueries(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	_, err := cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert([]map[string]any{
		{"title": "Post 1"},
		{"title": "Post 2"},
		{"title": "Post 3"},
		{"title": "Post 4"},
		{"title": "Post 5"},
	})
	require.NoError(t, err)

	// Page 1: 1 query with limit <perPage+1> (2+1 = 3), 0 count queries.
	ctx1, logged1 := enableCursorPaginateQueryLog(t, query)
	var dest1 []ecpTestPost
	page1, err := logged1.Model(&ecpTestPost{}).
		Select("id", "title").
		OrderBy("test_posts.id").
		CursorPaginate(2, "", &dest1)
	require.NoError(t, err)
	require.Len(t, page1.Items, 2)
	assert.True(t, page1.HasMorePages)
	require.NotNil(t, page1.NextCursor)

	logs1 := databasedb.GetQueryLog(ctx1)
	require.Len(t, logs1, 1, "CursorPaginate must execute exactly 1 query and 0 count queries")
	assert.Equal(t, `select "id", "title" from "test_posts" order by "test_posts"."id" asc limit 3`, logs1[0].Query)

	// Page 2 (forward cursor): 1 query with keyset WHERE ("test_posts"."id" > 2) and limit 3.
	ctx2, logged2 := enableCursorPaginateQueryLog(t, query)
	var dest2 []ecpTestPost
	page2, err := logged2.Model(&ecpTestPost{}).
		Select("id", "title").
		OrderBy("test_posts.id").
		CursorPaginate(2, *page1.NextCursor, &dest2)
	require.NoError(t, err)
	require.Len(t, page2.Items, 2)
	assert.Equal(t, int64(3), page2.Items[0]["id"])
	assert.Equal(t, int64(4), page2.Items[1]["id"])
	require.NotNil(t, page2.PreviousCursor)

	logs2 := databasedb.GetQueryLog(ctx2)
	require.Len(t, logs2, 1)
	assert.Equal(t, `select "id", "title" from "test_posts" where ("test_posts"."id" > 2) order by "test_posts"."id" asc limit 3`, logs2[0].Query)

	// Backward traversal via PreviousCursor: 1 query flipping operator (<) and order direction (desc).
	ctxBack, loggedBack := enableCursorPaginateQueryLog(t, query)
	var destBack []ecpTestPost
	backPage, err := loggedBack.Model(&ecpTestPost{}).
		Select("id", "title").
		OrderBy("test_posts.id").
		CursorPaginate(2, *page2.PreviousCursor, &destBack)
	require.NoError(t, err)
	require.Len(t, backPage.Items, 2)
	assert.Equal(t, int64(1), backPage.Items[0]["id"])
	assert.Equal(t, int64(2), backPage.Items[1]["id"])

	logsBack := databasedb.GetQueryLog(ctxBack)
	require.Len(t, logsBack, 1)
	assert.Equal(t, `select "id", "title" from "test_posts" where ("test_posts"."id" < 3) order by "test_posts"."id" desc limit 3`, logsBack[0].Query)
}

func TestEloquentCursorPaginateSQL_MultiColumnTupleRangeKeysetWhere(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	_, err := cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert([]map[string]any{
		{"title": "U1-P1", "user_id": 10},
		{"title": "U1-P2", "user_id": 10},
		{"title": "U2-P3", "user_id": 20},
		{"title": "U2-P4", "user_id": 20},
	})
	require.NoError(t, err)

	// Mixed-direction multi-column ordering: user_id ASC, id DESC.
	// Expected row sequence: (10, 2), (10, 1), (20, 4), (20, 3).
	ctx1, logged1 := enableCursorPaginateQueryLog(t, query)
	var dest []ecpTestPost
	p1, err := logged1.Model(&ecpTestPost{}).
		Select("id", "user_id", "title").
		OrderBy("user_id", "asc").
		OrderBy("id", "desc").
		CursorPaginate(1, "", &dest)
	require.NoError(t, err)
	require.Len(t, p1.Items, 1)
	assert.Equal(t, int64(10), p1.Items[0]["user_id"])
	assert.Equal(t, int64(2), p1.Items[0]["id"])
	require.NotNil(t, p1.NextCursor)
	assert.Equal(t, []string{"user_id", "id"}, cursorParameterNames(t, *p1.NextCursor))

	logs1 := databasedb.GetQueryLog(ctx1)
	require.Len(t, logs1, 1)
	assert.Equal(t, `select "id", "user_id", "title" from "test_posts" order by "user_id" asc, "id" desc limit 2`, logs1[0].Query)

	// Page 2 from (user_id=10, id=2): must emit lexicographic range predicate for (user_id > 10) OR (user_id = 10 AND id < 2).
	ctx2, logged2 := enableCursorPaginateQueryLog(t, query)
	dest = nil
	p2, err := logged2.Model(&ecpTestPost{}).
		Select("id", "user_id", "title").
		OrderBy("user_id", "asc").
		OrderBy("id", "desc").
		CursorPaginate(2, *p1.NextCursor, &dest)
	require.NoError(t, err)
	require.Len(t, p2.Items, 2)
	assert.Equal(t, int64(1), p2.Items[0]["id"])
	assert.Equal(t, int64(4), p2.Items[1]["id"])
	require.NotNil(t, p2.NextCursor)

	logs2 := databasedb.GetQueryLog(ctx2)
	require.Len(t, logs2, 1)
	assert.Equal(t,
		`select "id", "user_id", "title" from "test_posts" where ("user_id" > 10 or ("user_id" = 10 and ("id" < 2))) order by "user_id" asc, "id" desc limit 3`,
		logs2[0].Query,
	)

	// Backward from p3 (previous cursor at user_id=20, id=3 -> flips to user_id < 20 or (user_id = 20 and id > 3) ordered user_id desc, id asc).
	dest = nil
	p3, err := cloneRelationQuery(t, query).Model(&ecpTestPost{}).
		Select("id", "user_id", "title").
		OrderBy("user_id", "asc").
		OrderBy("id", "desc").
		CursorPaginate(2, *p2.NextCursor, &dest)
	require.NoError(t, err)
	require.Len(t, p3.Items, 1)
	assert.Equal(t, int64(3), p3.Items[0]["id"])
	require.NotNil(t, p3.PreviousCursor)

	ctxBack, loggedBack := enableCursorPaginateQueryLog(t, query)
	dest = nil
	backFromP3, err := loggedBack.Model(&ecpTestPost{}).
		Select("id", "user_id", "title").
		OrderBy("user_id", "asc").
		OrderBy("id", "desc").
		CursorPaginate(2, *p3.PreviousCursor, &dest)
	require.NoError(t, err)
	require.Len(t, backFromP3.Items, 2)
	assert.Equal(t, int64(1), backFromP3.Items[0]["id"])
	assert.Equal(t, int64(4), backFromP3.Items[1]["id"])

	logsBack := databasedb.GetQueryLog(ctxBack)
	require.Len(t, logsBack, 1)
	assert.Equal(t,
		`select "id", "user_id", "title" from "test_posts" where ("user_id" < 20 or ("user_id" = 20 and ("id" > 3))) order by "user_id" desc, "id" asc limit 3`,
		logsBack[0].Query,
	)
}

func TestEloquentCursorPaginateSQL_AliasedOrderByResolvesUnderlyingColumnInWhere(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	_, err := cloneRelationQuery(t, query).Model(&ecpTestUser{}).FillAndInsert([]map[string]any{
		{"name": "u1"},
		{"name": "u2"},
		{"name": "u3"},
		{"name": "u4"},
	})
	require.NoError(t, err)

	cursorAfter2 := encodeTestCursor(t, "user_id", 2, true)
	ctxForward, loggedForward := enableCursorPaginateQueryLog(t, query)
	var dest []map[string]any
	forwardPage, err := loggedForward.Model(&ecpTestUser{}).
		Select("id as user_id").
		OrderBy("user_id").
		CursorPaginate(2, cursorAfter2, &dest)
	require.NoError(t, err)
	require.Len(t, forwardPage.Items, 2)
	assert.Equal(t, int64(3), forwardPage.Items[0]["user_id"])
	assert.Equal(t, int64(4), forwardPage.Items[1]["user_id"])
	require.NotNil(t, forwardPage.PreviousCursor)
	assert.Equal(t, []string{"user_id"}, cursorParameterNames(t, *forwardPage.PreviousCursor))

	logsForward := databasedb.GetQueryLog(ctxForward)
	require.Len(t, logsForward, 1, "aliased CursorPaginate must issue a single SELECT without count")
	assert.Equal(t,
		`select "id" as "user_id" from "test_users" where ("id" > 2) order by "user_id" asc limit 3`,
		logsForward[0].Query,
		"aliased OrderBy column must resolve back to underlying column in keyset WHERE",
	)

	ctxBackward, loggedBackward := enableCursorPaginateQueryLog(t, query)
	dest = nil
	backwardPage, err := loggedBackward.Model(&ecpTestUser{}).
		Select("id as user_id").
		OrderBy("user_id").
		CursorPaginate(2, *forwardPage.PreviousCursor, &dest)
	require.NoError(t, err)
	require.Len(t, backwardPage.Items, 2)
	assert.Equal(t, int64(1), backwardPage.Items[0]["user_id"])
	assert.Equal(t, int64(2), backwardPage.Items[1]["user_id"])

	logsBackward := databasedb.GetQueryLog(ctxBackward)
	require.Len(t, logsBackward, 1)
	assert.Equal(t,
		`select "id" as "user_id" from "test_users" where ("id" < 3) order by "user_id" desc limit 3`,
		logsBackward[0].Query,
	)
}
