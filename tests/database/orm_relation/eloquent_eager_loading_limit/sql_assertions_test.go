package eloquent_eager_loading_limit

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	"github.com/gradii/framework/database/orm/morphmap"
)

func enableEagerLimitQueryLog(t *testing.T, query *contractsorm.Tx) (context.Context, *contractsorm.Tx) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())

	return ctx, query.WithContext(ctx)
}

type sqlAssertMorphItem struct {
	ID           uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title        string `gorm:"column:title" db:"title"`
	ItemableType string `gorm:"column:itemable_type" db:"itemable_type"`
	ItemableID   uint64 `gorm:"column:itemable_id" db:"itemable_id"`

	Itemable            any `gorm:"-" db:"-"`
	ConstrainedItemable any `gorm:"-" db:"-"`
}

func (sqlAssertMorphItem) TableName() string { return "morph_items" }

func (sqlAssertMorphItem) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Itemable": contractsorm.MorphTo{
			Name: "itemable",
		},
		"ConstrainedItemable": contractsorm.MorphTo{
			Name: "itemable",
			Constrain: map[string]contractsorm.RelationCallback{
				"eager_limit_post": contractsorm.Rel[sqlAssertMorphPost](func(q contractsorm.Query[sqlAssertMorphPost]) contractsorm.Query[sqlAssertMorphPost] {
					return q.OrderByDesc("id").Limit(1)
				}),
			},
		},
	}
}

type sqlAssertMorphPost struct {
	ID    uint64                `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Items []*sqlAssertMorphItem `gorm:"-" db:"-"`
}

func (sqlAssertMorphPost) TableName() string { return "posts" }

func (sqlAssertMorphPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Items": contractsorm.MorphMany{
			Related: &sqlAssertMorphItem{},
			Name:    "itemable",
		},
	}
}

func TestEloquentEagerLoadingLimitSQL_HasManyWindowedQueryAndCount(t *testing.T) {
	query := newRelationQuery(t)
	eloquentEagerLoadingLimitSetup(t, query)

	ctx, logged := enableEagerLimitQueryLog(t, query)
	users, err := logged.Query[eagerLimitUser]().
		WithRel[eagerLimitPost]("Posts", func(q contractsorm.Query[eagerLimitPost]) contractsorm.Query[eagerLimitPost] {
			return q.Limit(2).Latest()
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, users, 2)
	assert.Equal(t, []uint64{3, 2}, pluckPostIDs(users[0].Posts))
	assert.Equal(t, []uint64{6, 5}, pluckPostIDs(users[1].Posts))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "HasMany eager limit must execute 1 parent + 1 windowed child query (never N+1)")
	assert.Equal(t, `select * from "users" order by "id" asc`, logs[0].Query)
	assert.Equal(t,
		`select * from (select *, row_number() over (partition by "posts"."user_id" order by "created_at" desc) as "laravel_row" from "posts" where "posts"."user_id" in (1, 2)) as "laravel_table" where "laravel_row" <= 2 order by "laravel_row"`,
		logs[1].Query,
	)

	// Verify Limit + Offset window bounds in logged SQL.
	ctxOffset, loggedOffset := enableEagerLimitQueryLog(t, query)
	_, err = loggedOffset.Query[eagerLimitUser]().
		WithRel[eagerLimitPost]("Posts", func(q contractsorm.Query[eagerLimitPost]) contractsorm.Query[eagerLimitPost] {
			return q.Limit(2).Offset(1).Latest()
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	logsOffset := databasedb.GetQueryLog(ctxOffset)
	require.Len(t, logsOffset, 2)
	assert.Equal(t,
		`select * from (select *, row_number() over (partition by "posts"."user_id" order by "created_at" desc) as "laravel_row" from "posts" where "posts"."user_id" in (1, 2)) as "laravel_table" where "laravel_row" <= 3 and "laravel_row" > 1 order by "laravel_row"`,
		logsOffset[1].Query,
	)
}

func TestEloquentEagerLoadingLimitSQL_BelongsToManyPivotPartitionWindowedQuery(t *testing.T) {
	query := newRelationQuery(t)
	eloquentEagerLoadingLimitSetup(t, query)

	ctx, logged := enableEagerLimitQueryLog(t, query)
	users, err := logged.Query[eagerLimitUser]().
		WithRel[eagerLimitRole]("Roles", func(q contractsorm.Query[eagerLimitRole]) contractsorm.Query[eagerLimitRole] {
			return q.Limit(2).Latest()
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, users, 2)
	assert.Equal(t, []uint64{3, 2}, pluckRoleIDs(users[0].Roles))
	assert.Equal(t, []uint64{6, 5}, pluckRoleIDs(users[1].Roles))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "BelongsToMany eager limit must execute 1 parent + 1 windowed child query")
	assert.Equal(t, `select * from "users" order by "id" asc`, logs[0].Query)
	assert.Equal(t,
		`select * from (select "roles".*, "role_user"."user_id" as "pivot_user_id", "role_user"."role_id" as "pivot_role_id", row_number() over (partition by "role_user"."user_id" order by "created_at" desc) as "laravel_row" from "roles" inner join "role_user" ON "role_user"."role_id" = "roles"."id" where "role_user"."user_id" in (1, 2)) as "laravel_table" where "laravel_row" <= 2 order by "laravel_row"`,
		logs[1].Query,
	)

	// Verify Offset(1) with BelongsToMany window bounds.
	ctxOffset, loggedOffset := enableEagerLimitQueryLog(t, query)
	_, err = loggedOffset.Query[eagerLimitUser]().
		WithRel[eagerLimitRole]("Roles", func(q contractsorm.Query[eagerLimitRole]) contractsorm.Query[eagerLimitRole] {
			return q.Limit(2).Offset(1).Latest()
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	logsOffset := databasedb.GetQueryLog(ctxOffset)
	require.Len(t, logsOffset, 2)
	assert.Equal(t,
		`select * from (select "roles".*, "role_user"."user_id" as "pivot_user_id", "role_user"."role_id" as "pivot_role_id", row_number() over (partition by "role_user"."user_id" order by "created_at" desc) as "laravel_row" from "roles" inner join "role_user" ON "role_user"."role_id" = "roles"."id" where "role_user"."user_id" in (1, 2)) as "laravel_table" where "laravel_row" <= 3 and "laravel_row" > 1 order by "laravel_row"`,
		logsOffset[1].Query,
	)
}

func TestEloquentEagerLoadingLimitSQL_HasManyThroughPartitionWindowedQuery(t *testing.T) {
	query := newRelationQuery(t)
	eloquentEagerLoadingLimitSetup(t, query)

	ctx, logged := enableEagerLimitQueryLog(t, query)
	users, err := logged.Query[eagerLimitUser]().
		WithRel[eagerLimitComment]("Comments", func(q contractsorm.Query[eagerLimitComment]) contractsorm.Query[eagerLimitComment] {
			return q.Limit(2).Latest("comments.created_at")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, users, 2)
	assert.Equal(t, []uint64{3, 2}, pluckCommentIDs(users[0].Comments))
	assert.Equal(t, []uint64{6, 5}, pluckCommentIDs(users[1].Comments))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "HasManyThrough eager limit must execute 1 parent + 1 windowed child query")
	assert.Equal(t, `select * from "users" order by "id" asc`, logs[0].Query)
	assert.Equal(t,
		`select * from (select "comments".*, "posts"."user_id" as "laravel_through_key", row_number() over (partition by "posts"."user_id" order by "comments"."created_at" desc) as "laravel_row" from "comments" inner join "posts" on "posts"."id" = "comments"."post_id" where "posts"."user_id" in (1, 2)) as "laravel_table" where "laravel_row" <= 2 order by "laravel_row"`,
		logs[1].Query,
	)

	// Verify Offset(1) with HasManyThrough window bounds.
	ctxOffset, loggedOffset := enableEagerLimitQueryLog(t, query)
	_, err = loggedOffset.Query[eagerLimitUser]().
		WithRel[eagerLimitComment]("Comments", func(q contractsorm.Query[eagerLimitComment]) contractsorm.Query[eagerLimitComment] {
			return q.Limit(2).Offset(1).Latest("comments.created_at")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	logsOffset := databasedb.GetQueryLog(ctxOffset)
	require.Len(t, logsOffset, 2)
	assert.Equal(t,
		`select * from (select "comments".*, "posts"."user_id" as "laravel_through_key", row_number() over (partition by "posts"."user_id" order by "comments"."created_at" desc) as "laravel_row" from "comments" inner join "posts" on "posts"."id" = "comments"."post_id" where "posts"."user_id" in (1, 2)) as "laravel_table" where "laravel_row" <= 3 and "laravel_row" > 1 order by "laravel_row"`,
		logsOffset[1].Query,
	)
}

func TestEloquentEagerLoadingLimitSQL_MorphToPerTypeLimitAndMorphManyWindow(t *testing.T) {
	query := newRelationQuery(t)
	eloquentEagerLoadingLimitSetup(t, query)
	runRelationSchema(t, query,
		`create table morph_items (id integer primary key autoincrement, title text not null, itemable_type text not null, itemable_id integer not null)`,
	)

	morphmap.Register(map[string]any{
		"eager_limit_post": &sqlAssertMorphPost{},
		"eager_limit_role": &eagerLimitRole{},
	})
	t.Cleanup(func() {
		morphmap.Register(map[string]any{})
	})

	itemsSeed := []sqlAssertMorphItem{
		{Title: "p1-a", ItemableType: "eager_limit_post", ItemableID: 1},
		{Title: "p1-b", ItemableType: "eager_limit_post", ItemableID: 1},
		{Title: "p1-c", ItemableType: "eager_limit_post", ItemableID: 1},
		{Title: "p2-a", ItemableType: "eager_limit_post", ItemableID: 2},
		{Title: "p2-b", ItemableType: "eager_limit_post", ItemableID: 2},
		{Title: "p2-c", ItemableType: "eager_limit_post", ItemableID: 2},
		{Title: "r1", ItemableType: "eager_limit_role", ItemableID: 1},
		{Title: "r2", ItemableType: "eager_limit_role", ItemableID: 2},
	}
	for i := range itemsSeed {
		require.NoError(t, query.Query[sqlAssertMorphItem]().Create(&itemsSeed[i]))
	}

	// 1. MorphTo callback Limit(1): 1 parent query + 1 per morph type bucket (2 buckets = 3 queries total),
	// each carrying its own per-type `limit 1`.
	ctxMorphTo, loggedMorphTo := enableEagerLimitQueryLog(t, query)
	loadedItems, err := loggedMorphTo.Query[sqlAssertMorphItem]().
		With("Itemable", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.OrderByDesc("id").Limit(1)
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	logsMorphTo := databasedb.GetQueryLog(ctxMorphTo)
	require.Len(t, logsMorphTo, 3, "MorphTo eager load across 2 morph types must issue 1 parent + 2 per-type queries")
	assert.Equal(t, `select * from "morph_items" order by "id" asc`, logsMorphTo[0].Query)
	assert.Equal(t, `select * from "posts" where "posts"."id" in (1, 2) order by "id" desc limit 1`, logsMorphTo[1].Query)
	assert.Equal(t, `select * from "roles" where "roles"."id" in (1, 2) order by "id" desc limit 1`, logsMorphTo[2].Query)

	// Post 1 items should be nil (per-type limit 1 desc picked post 2), while post 2 items are hydrated.
	assert.Nil(t, loadedItems[0].Itemable)
	require.NotNil(t, loadedItems[3].Itemable)
	assert.Equal(t, uint64(2), loadedItems[3].Itemable.(*sqlAssertMorphPost).ID)

	// 2. MorphTo per-type Constrain Limit(1): limits only eager_limit_post while leaving eager_limit_role unlimited.
	ctxConstrain, loggedConstrain := enableEagerLimitQueryLog(t, query)
	constrainedItems, err := loggedConstrain.Query[sqlAssertMorphItem]().
		With("ConstrainedItemable").
		OrderBy("id").
		Get()
	require.NoError(t, err)

	logsConstrain := databasedb.GetQueryLog(ctxConstrain)
	require.Len(t, logsConstrain, 3)
	assert.Equal(t, `select * from "morph_items" order by "id" asc`, logsConstrain[0].Query)
	assert.Equal(t, `select * from "posts" where "posts"."id" in (1, 2) order by "id" desc limit 1`, logsConstrain[1].Query)
	assert.Equal(t, `select * from "roles" where "roles"."id" in (1, 2)`, logsConstrain[2].Query)
	require.NotNil(t, constrainedItems[6].ConstrainedItemable)
	require.NotNil(t, constrainedItems[7].ConstrainedItemable)

	// 3. MorphMany eager Limit(2): 2 queries total (1 parent + 1 windowed child query with row_number() over partition).
	ctxMorphMany, loggedMorphMany := enableEagerLimitQueryLog(t, query)
	posts, err := loggedMorphMany.Query[sqlAssertMorphPost]().
		WhereIn("id", []any{1, 2}).
		WithRel[sqlAssertMorphItem]("Items", func(q contractsorm.Query[sqlAssertMorphItem]) contractsorm.Query[sqlAssertMorphItem] {
			return q.Limit(2).OrderByDesc("id")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, posts, 2)
	require.Len(t, posts[0].Items, 2)
	require.Len(t, posts[1].Items, 2)
	assert.Equal(t, []uint64{3, 2}, []uint64{posts[0].Items[0].ID, posts[0].Items[1].ID})
	assert.Equal(t, []uint64{6, 5}, []uint64{posts[1].Items[0].ID, posts[1].Items[1].ID})

	logsMorphMany := databasedb.GetQueryLog(ctxMorphMany)
	require.Len(t, logsMorphMany, 2, "MorphMany eager limit must execute 1 parent + 1 windowed child query")
	assert.Equal(t, `select * from "posts" where "id" in (1, 2) order by "id" asc`, logsMorphMany[0].Query)
	assert.Equal(t,
		`select * from (select *, row_number() over (partition by "morph_items"."itemable_id" order by "id" desc) as "laravel_row" from "morph_items" where "morph_items"."itemable_id" in (1, 2) and "morph_items"."itemable_type" = 'eager_limit_post') as "laravel_table" where "laravel_row" <= 2 order by "laravel_row"`,
		logsMorphMany[1].Query,
	)
}
