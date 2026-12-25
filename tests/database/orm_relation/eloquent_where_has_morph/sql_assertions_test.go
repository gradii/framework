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

func enableWhereHasMorphQueryLog(t *testing.T, tx *contractsorm.Tx) (context.Context, *contractsorm.Tx) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	return ctx, tx.WithContext(ctx)
}

func TestEloquentWhereHasMorphSQL_ExplicitTypesAndSoftDeletes(t *testing.T) {
	tx := whmSetup(t)

	builder := tx.Query[whmComment]().
		WhereHasMorph("Commentable", []any{&whmPost{}, &whmVideo{}}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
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

	assert.Equal(t, expectedToSQL, builder.ToSql().Get())
	assert.Equal(t, expectedRawSQL, builder.ToRawSql().Get())

	ctx, logged := enableWhereHasMorphQueryLog(t, tx)
	comments, err := logged.Query[whmComment]().
		WhereHasMorph("Commentable", []any{&whmPost{}, &whmVideo{}}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{1, 4}, whmCommentIDs(comments))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1, "explicit WhereHasMorph types must not run a morph-type discovery query")
	assert.Equal(t, expectedRawSQL, logs[0].Query)
}

func TestEloquentWhereHasMorphSQL_WildcardDiscoveryAndEmptyTableZeroPredicate(t *testing.T) {
	tx := whmSetup(t)

	// Soft-delete all Video comments: wildcard discovery must run unscoped (no deleted_at filter)
	// so Video is still discovered when outer query uses WithTrashed().
	_, err := tx.Query[whmComment]().
		Where("commentable_type", whmVideoClass).
		Delete()
	require.NoError(t, err)

	ctxWildcard, loggedWildcard := enableWhereHasMorphQueryLog(t, tx)
	wildcardComments, err := loggedWildcard.Query[whmComment]().
		WithTrashed().
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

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
	_, err = tx.Query[whmComment]().
		WhereNotNull("commentable_type").
		ForceDelete()
	require.NoError(t, err)

	emptyWildcardBuilder := tx.Query[whmComment]().
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("title", "foo")
		}).
		OrderBy("id")
	assert.Equal(t, `select * from "comments" where 0 >= ? and "comments"."deleted_at" is null order by "id" asc`, emptyWildcardBuilder.ToSql().Get())
	assert.Equal(t, `select * from "comments" where 0 >= 1 and "comments"."deleted_at" is null order by "id" asc`, emptyWildcardBuilder.ToRawSql().Get())

	ctxEmpty, loggedEmpty := enableWhereHasMorphQueryLog(t, tx)
	emptyComments, err := loggedEmpty.Query[whmComment]().
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)
	assert.Empty(t, emptyComments)

	logsEmpty := databasedb.GetQueryLog(ctxEmpty)
	require.Len(t, logsEmpty, 2)
	assert.Equal(t, `select distinct "commentable_type" from "comments"`, logsEmpty[0].Query)
	assert.Equal(t, `select * from "comments" where 0 >= 1 and "comments"."deleted_at" is null order by "id" asc`, logsEmpty[1].Query)
}

func TestEloquentWhereHasMorphSQL_CustomMorphMapExplicitAndWildcard(t *testing.T) {
	tx := whmSetup(t)

	morphmap.Register(map[string]any{"posts": &whmPost{}})
	defer whmResetMorphMap()

	_, err := tx.Query[whmComment]().
		Where("commentable_type", whmPostClass).
		Update("commentable_type", "posts")
	require.NoError(t, err)

	explicitBuilder := tx.Query[whmComment]().
		WhereHasMorph("Commentable", []any{&whmPost{}, &whmVideo{}}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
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

	assert.Equal(t, expectedToSQL, explicitBuilder.ToSql().Get())
	assert.Equal(t, expectedRawSQL, explicitBuilder.ToRawSql().Get())

	// After ToSql preview (which compiles on a clone), execute wildcard discovery with custom morphMap.
	_ = explicitBuilder.Unwrap().(*databasegorm.OrmBuilder)
	ctx, logged := enableWhereHasMorphQueryLog(t, tx)
	comments, err := logged.Query[whmComment]().
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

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
