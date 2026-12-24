package eloquent_where_has_morph

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databasegorm "github.com/gradii/framework/database/gorm"
	"github.com/gradii/framework/database/orm/morphmap"
)

func enableWhereHasMorphQueryLog(t *testing.T, query contractsorm.Query) (context.Context, contractsorm.Query) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	withCtx, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must support WithContext")

	return ctx, withCtx.WithContext(ctx)
}

func TestEloquentWhereHasMorphSQL_ExplicitTypesAndSoftDeletes(t *testing.T) {
	query := whmSetup(t)

	builder := cloneRelationQuery(t, query).Model(&whmComment{}).
		WhereHasMorph("Commentable", []any{&whmPost{}, &whmVideo{}}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("title", "foo")
		}).
		OrderBy("id")

	expectedToSQL := `select * from "comments" where (` +
		`("comments"."commentable_type" = ? and exists (select * from "posts" where "comments"."commentable_id" = "posts"."id" and "title" = ? and "posts"."deleted_at" is null)) ` +
		`or ` +
		`("comments"."commentable_type" = ? and exists (select * from "videos" where "comments"."commentable_id" = "videos"."id" and "title" = ?))` +
		`) and "comments"."deleted_at" is null order by "id" asc`
	expectedRawSQL := `select * from "comments" where (` +
		`("comments"."commentable_type" = 'Illuminate\Tests\Integration\Database\EloquentWhereHasMorphTest\Post' and exists (select * from "posts" where "comments"."commentable_id" = "posts"."id" and "title" = 'foo' and "posts"."deleted_at" is null)) ` +
		`or ` +
		`("comments"."commentable_type" = 'Illuminate\Tests\Integration\Database\EloquentWhereHasMorphTest\Video' and exists (select * from "videos" where "comments"."commentable_id" = "videos"."id" and "title" = 'foo'))` +
		`) and "comments"."deleted_at" is null order by "id" asc`

	assert.Equal(t, expectedToSQL, builder.ToSql().Get(&[]whmComment{}))
	assert.Equal(t, expectedRawSQL, builder.ToRawSql().Get(&[]whmComment{}))

	ctx, logged := enableWhereHasMorphQueryLog(t, query)
	var comments []whmComment
	require.NoError(t, logged.Model(&whmComment{}).
		WhereHasMorph("Commentable", []any{&whmPost{}, &whmVideo{}}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get(&comments))

	assert.Equal(t, []uint64{1, 4}, whmCommentIDs(comments))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1, "explicit WhereHasMorph types must not run a morph-type discovery query")
	assert.Equal(t, expectedRawSQL, logs[0].Query)
}

func TestEloquentWhereHasMorphSQL_WildcardDiscoveryAndEmptyTableZeroPredicate(t *testing.T) {
	query := whmSetup(t)

	// Soft-delete all Video comments: wildcard discovery must run unscoped (no deleted_at filter)
	// so Video is still discovered when outer query uses WithTrashed().
	_, err := cloneRelationQuery(t, query).Model(&whmComment{}).
		Where("commentable_type", whmVideoClass).
		Delete()
	require.NoError(t, err)

	ctxWildcard, loggedWildcard := enableWhereHasMorphQueryLog(t, query)
	var wildcardComments []whmComment
	require.NoError(t, loggedWildcard.Model(&whmComment{}).
		WithTrashed().
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get(&wildcardComments))

	assert.Equal(t, []uint64{1, 4}, whmCommentIDs(wildcardComments))

	logsWildcard := databasedb.GetQueryLog(ctxWildcard)
	require.Len(t, logsWildcard, 2, "wildcard WhereHasMorph(['*']) must execute 1 distinct morph-type discovery query + 1 main SELECT")
	assert.Equal(t, `select distinct "commentable_type" from "comments"`, logsWildcard[0].Query)
	assert.Equal(t,
		`select * from "comments" where (`+
			`("comments"."commentable_type" = 'Illuminate\Tests\Integration\Database\EloquentWhereHasMorphTest\Post' and exists (select * from "posts" where "comments"."commentable_id" = "posts"."id" and "title" = 'foo' and "posts"."deleted_at" is null)) `+
			`or `+
			`("comments"."commentable_type" = 'Illuminate\Tests\Integration\Database\EloquentWhereHasMorphTest\Video' and exists (select * from "videos" where "comments"."commentable_id" = "videos"."id" and "title" = 'foo'))`+
			`) order by "id" asc`,
		logsWildcard[1].Query,
	)

	// Remove all non-null morph types (or empty table): wildcard discovery returns 0 types and compiles `where 0 >= 1`.
	_, err = cloneRelationQuery(t, query).Model(&whmComment{}).
		WhereNotNull("commentable_type").
		ForceDelete()
	require.NoError(t, err)

	emptyWildcardBuilder := cloneRelationQuery(t, query).Model(&whmComment{}).
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("title", "foo")
		}).
		OrderBy("id")
	assert.Equal(t, `select * from "comments" where 0 >= ? and "comments"."deleted_at" is null order by "id" asc`, emptyWildcardBuilder.ToSql().Get(&[]whmComment{}))
	assert.Equal(t, `select * from "comments" where 0 >= 1 and "comments"."deleted_at" is null order by "id" asc`, emptyWildcardBuilder.ToRawSql().Get(&[]whmComment{}))

	ctxEmpty, loggedEmpty := enableWhereHasMorphQueryLog(t, query)
	var emptyComments []whmComment
	require.NoError(t, loggedEmpty.Model(&whmComment{}).
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get(&emptyComments))
	assert.Empty(t, emptyComments)

	logsEmpty := databasedb.GetQueryLog(ctxEmpty)
	require.Len(t, logsEmpty, 2)
	assert.Equal(t, `select distinct "commentable_type" from "comments"`, logsEmpty[0].Query)
	assert.Equal(t, `select * from "comments" where 0 >= 1 and "comments"."deleted_at" is null order by "id" asc`, logsEmpty[1].Query)
}

func TestEloquentWhereHasMorphSQL_CustomMorphMapExplicitAndWildcard(t *testing.T) {
	query := whmSetup(t)

	morphmap.Register(map[string]any{"posts": &whmPost{}})
	defer whmResetMorphMap()

	_, err := cloneRelationQuery(t, query).Model(&whmComment{}).
		Where("commentable_type", whmPostClass).
		Update("commentable_type", "posts")
	require.NoError(t, err)

	explicitBuilder := cloneRelationQuery(t, query).Model(&whmComment{}).
		WhereHasMorph("Commentable", []any{&whmPost{}, &whmVideo{}}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("title", "foo")
		}).
		OrderBy("id")

	expectedToSQL := `select * from "comments" where (` +
		`("comments"."commentable_type" = ? and exists (select * from "posts" where "comments"."commentable_id" = "posts"."id" and "title" = ? and "posts"."deleted_at" is null)) ` +
		`or ` +
		`("comments"."commentable_type" = ? and exists (select * from "videos" where "comments"."commentable_id" = "videos"."id" and "title" = ?))` +
		`) and "comments"."deleted_at" is null order by "id" asc`
	expectedRawSQL := `select * from "comments" where (` +
		`("comments"."commentable_type" = 'posts' and exists (select * from "posts" where "comments"."commentable_id" = "posts"."id" and "title" = 'foo' and "posts"."deleted_at" is null)) ` +
		`or ` +
		`("comments"."commentable_type" = 'Illuminate\Tests\Integration\Database\EloquentWhereHasMorphTest\Video' and exists (select * from "videos" where "comments"."commentable_id" = "videos"."id" and "title" = 'foo'))` +
		`) and "comments"."deleted_at" is null order by "id" asc`

	assert.Equal(t, expectedToSQL, explicitBuilder.ToSql().Get(&[]whmComment{}))
	assert.Equal(t, expectedRawSQL, explicitBuilder.ToRawSql().Get(&[]whmComment{}))

	// After ToSql preview (which compiles on a clone), execute wildcard discovery with custom morphMap.
	_ = explicitBuilder.(*databasegorm.OrmBuilder)
	ctx, logged := enableWhereHasMorphQueryLog(t, query)
	var comments []whmComment
	require.NoError(t, logged.Model(&whmComment{}).
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get(&comments))

	assert.Equal(t, []uint64{1, 4}, whmCommentIDs(comments))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2)
	assert.Equal(t, `select distinct "commentable_type" from "comments"`, logs[0].Query)
	assert.Equal(t,
		`select * from "comments" where (`+
			`("comments"."commentable_type" = 'Illuminate\Tests\Integration\Database\EloquentWhereHasMorphTest\Video' and exists (select * from "videos" where "comments"."commentable_id" = "videos"."id" and "title" = 'foo')) `+
			`or `+
			`("comments"."commentable_type" = 'posts' and exists (select * from "posts" where "comments"."commentable_id" = "posts"."id" and "title" = 'foo' and "posts"."deleted_at" is null))`+
			`) and "comments"."deleted_at" is null order by "id" asc`,
		logs[1].Query,
	)
}
