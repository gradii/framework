package gorm

import (
	"database/sql/driver"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
)

// This file pins the select list of plain and one-of-many through relation reads. Laravel's
// HasOneOrManyThrough::shouldSelect gives get()/first()/cursor()/find()/findMany() the related
// table's columns plus the through key aliased as laravel_through_key — oracle (illuminate/database
// v12.55.1, executed against sqlite): `select "posts".*, "users"."country_id" as
// "laravel_through_key" from "posts" inner join "users" on "users"."id" = "posts"."user_id" where
// "users"."country_id" = ?` — so a hydrated model carries its own columns, not the joined through
// row's. The rel_* statements below re-measure the same shapes with the fixture's names
// (rel_countries/rel_users/rel_posts, second key rel_user_id). The probe snippets are saved at
// .claude/laravel-oracle/_through_read_select_probe.php and _has_one_through_users_probe.php.

// throughReadSelect is the rel_* form of the oracle's get() select: the related columns plus the
// through key aliased as laravel_through_key.
const throughReadSelect = `select "rel_posts".*, "rel_users"."rel_country_id" as "laravel_through_key" from "rel_posts" inner join "rel_users" on "rel_users"."id" = "rel_posts"."rel_user_id" where "rel_users"."rel_country_id" = ?`

func TestThroughRead_PrunedColumnsKeepTheirAlias(t *testing.T) {
	q := newRelQueryWith(t, &relCountry{})
	rel := q.Related(&relCountry{ID: 1}, "Posts").Select("title", "body")
	sql := newRelationSQL(t, rel, &relPost{})

	// Oracle: $country->posts()->first(['title', 'body']) selects `"title", "body",
	// "users"."country_id" as "laravel_through_key"` (limit 1); get(['title', 'body']) the same
	// list without the limit.
	assert.Equal(t, `select "title", "body", "rel_users"."rel_country_id" as "laravel_through_key" from "rel_posts" inner join "rel_users" on "rel_users"."id" = "rel_posts"."rel_user_id" where "rel_users"."rel_country_id" = ?`, sql)
}

func TestThroughRead_FirstAddsTheSelectAndTheAlias(t *testing.T) {
	query, recorder := newRecordingRelQuery(t, &relCountry{})

	post := relPost{}
	require.NoError(t, query.Related(&relCountry{ID: 1}, "Posts").First(&post))

	// Oracle: $country->posts()->first() runs the get() select with `limit 1`.
	assert.Equal(t, throughReadSelect+" limit 1", recorder.last(t).sql)
}

func TestThroughRead_FindWithASliceDelegatesToFindMany(t *testing.T) {
	returnRows := func(recorder *recordingSQLDriver) {
		recorder.returnRows(`from "rel_posts"`, []string{"id", "title", "user_id", "rel_user_id", "laravel_through_key"},
			[]driver.Value{int64(1), "A title", int64(1), int64(1), int64(1)},
			[]driver.Value{int64(2), "Another title", int64(1), int64(1), int64(1)})
	}

	query, recorder := newRecordingRelQuery(t, &relCountry{})
	returnRows(recorder)

	var posts []relPost
	require.NoError(t, query.Related(&relCountry{ID: 1}, "Posts").Find(&posts, []any{1, 2}))

	// Oracle: $country->posts()->find([1, 2]) — and findMany([1, 2]) — run `... where
	// "users"."country_id" = ? and "posts"."id" in (?, ?)` with bindings 1, 1, 2, and collect
	// every match.
	assert.Equal(t, throughReadSelect+` and "rel_posts"."id" in (?, ?)`, recorder.last(t).sql)
	assert.Equal(t, []driver.Value{int64(1), int64(1), int64(2)}, recorder.last(t).args)
	require.Len(t, posts, 2)
	assert.Equal(t, uint(1), posts[0].ID)
	assert.Equal(t, uint(2), posts[1].ID)
	assert.Equal(t, "A title", posts[0].Title)
	assert.Equal(t, "Another title", posts[1].Title)

	// The delegating call and findMany() compile the same statement.
	findMany, findManyRecorder := newRecordingRelQuery(t, &relCountry{})
	returnRows(findManyRecorder)

	var many []relPost
	require.NoError(t, findMany.Related(&relCountry{ID: 1}, "Posts").FindMany(&many, []any{1, 2}))
	assert.Equal(t, recorder.last(t).sql, findManyRecorder.last(t).sql)
	assert.Equal(t, recorder.last(t).args, findManyRecorder.last(t).args)
	require.Len(t, many, 2)
}

func TestThroughRead_FindByScalarKeyLimitsToOne(t *testing.T) {
	query, recorder := newRecordingRelQuery(t, &relCountry{})
	recorder.returnRows(`from "rel_posts"`, []string{"id", "title", "user_id", "rel_user_id", "laravel_through_key"},
		[]driver.Value{int64(1), "A title", int64(1), int64(1), int64(1)})

	post := relPost{}
	require.NoError(t, query.Related(&relCountry{ID: 1}, "Posts").Find(&post, 1))

	// Oracle: $country->posts()->find(1) runs the relation's select with `and "posts"."id" = ?
	// limit 1` (bindings 1, 1); a key list stays unlimited (the slice test above). The rel_*
	// fixture measures the same shape with the fixture's names.
	assert.Equal(t, throughReadSelect+` and "rel_posts"."id" = ? limit 1`, recorder.last(t).sql)
	assert.Equal(t, []driver.Value{int64(1), int64(1)}, recorder.last(t).args)
	assert.Equal(t, uint(1), post.ID)
	assert.Equal(t, "A title", post.Title)
}

func TestThroughRead_CursorHydratesTheRelatedModel(t *testing.T) {
	query, recorder := newRecordingRelQuery(t, &relCountry{})
	recorder.returnRows(`from "rel_posts"`, []string{"id", "title", "user_id", "rel_user_id", "laravel_through_key"},
		[]driver.Value{int64(7), "A title", int64(1), int64(1), int64(1)})

	var posts []relPost
	for row := range query.Related(&relCountry{ID: 1}, "Posts").Cursor() {
		require.NoError(t, row.Err())

		post := relPost{}
		require.NoError(t, row.Scan(&post))

		posts = append(posts, post)
	}

	// Oracle: $country->posts()->cursor() runs the same select as get(), so every row hydrates
	// the related model from its own columns; the through key arrives as the laravel_through_key
	// alias and does not land on the model.
	assert.Equal(t, throughReadSelect, recorder.last(t).sql)
	require.Len(t, posts, 1)
	assert.Equal(t, uint(7), posts[0].ID)
	assert.Equal(t, "A title", posts[0].Title)
	assert.Equal(t, uint(1), posts[0].UserID)
	assert.Equal(t, uint(1), posts[0].RelUserID)
}

func TestThroughRead_PluckAndValueKeepTheirOwnSelect(t *testing.T) {
	t.Run("pluck", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &relCountry{})
		recorder.returnRows(`select "title"`, []string{"title"}, []driver.Value{"A title"})

		var titles []string
		require.NoError(t, query.Related(&relCountry{ID: 1}, "Posts").Pluck("title", &titles))

		// Oracle: $country->posts()->pluck('title') runs on the Eloquent builder and replaces the
		// select list — no laravel_through_key alias.
		assert.Equal(t, `select "title" from "rel_posts" inner join "rel_users" on "rel_users"."id" = "rel_posts"."rel_user_id" where "rel_users"."rel_country_id" = ?`, recorder.last(t).sql)
		assert.Equal(t, []string{"A title"}, titles)
	})

	t.Run("value", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &relCountry{})
		recorder.returnRows(`select "title"`, []string{"title"}, []driver.Value{"A title"})

		var title string
		require.NoError(t, query.Related(&relCountry{ID: 1}, "Posts").Value("title", &title))

		// Oracle: $country->posts()->value('title') is first(['title']) on the Eloquent builder:
		// `select "title" ... limit 1`.
		assert.Equal(t, `select "title" from "rel_posts" inner join "rel_users" on "rel_users"."id" = "rel_posts"."rel_user_id" where "rel_users"."rel_country_id" = ? limit 1`, recorder.last(t).sql)
		assert.Equal(t, "A title", title)
	})
}

// --- HasOneThrough + OfMany / LatestOfMany / OfManyColumns -----------------------------------

type trsCountry struct {
	ID uint `gorm:"column:id;primaryKey"`
}

func (trsCountry) TableName() string { return "trs_countries" }

func (trsCountry) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"LatestPost": contractsorm.HasOneThrough{
			Related:        &trsPost{},
			Through:        &trsUser{},
			FirstKey:       "country_id",
			SecondKey:      "user_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery:        func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.OfMany("", "") },
		},
		"LatestPostShortcut": contractsorm.HasOneThrough{
			Related:        &trsPost{},
			Through:        &trsUser{},
			FirstKey:       "country_id",
			SecondKey:      "user_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery:        func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.LatestOfMany() },
		},
		"MultiColPost": contractsorm.HasOneThrough{
			Related:        &trsPost{},
			Through:        &trsUser{},
			FirstKey:       "country_id",
			SecondKey:      "user_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OfManyColumns([]contractsorm.OfManyColumn{
					{Column: "published_at", Aggregate: "max"},
					{Column: "id", Aggregate: "max"},
				})
			},
		},
	}
}

type trsUser struct {
	ID        uint `gorm:"column:id;primaryKey"`
	CountryID uint `gorm:"column:country_id"`
}

func (trsUser) TableName() string { return "trs_users" }

type trsPost struct {
	ID          uint   `gorm:"column:id;primaryKey"`
	Title       string `gorm:"column:title"`
	Views       int    `gorm:"column:views"`
	PublishedAt string `gorm:"column:published_at"`
	UserID      uint   `gorm:"column:user_id"`
}

func (trsPost) TableName() string { return "trs_posts" }

func (trsPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Comments": contractsorm.HasMany{Related: &trsComment{}, ForeignKey: "post_id"},
	}
}

type trsComment struct {
	ID     uint `gorm:"column:id;primaryKey"`
	PostID uint `gorm:"column:post_id"`
}

func (trsComment) TableName() string { return "trs_comments" }

const trsOfManyFrom = `from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" inner join (select MAX("trs_posts"."id") as "id_aggregate", "trs_users"."country_id" from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" where "trs_users"."country_id" = ? group by "trs_users"."country_id") as "latest_post" on "latest_post"."id_aggregate" = "trs_posts"."id" and "latest_post"."country_id" = "trs_users"."country_id" where "trs_users"."country_id" = ?`

func TestThroughRead_OfMany_ModelReadsEmitLaravelThroughKey(t *testing.T) {
	t.Run("OfMany direct Get", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &trsCountry{})
		recorder.returnRows(`from "trs_posts"`, []string{"id", "title", "views", "published_at", "user_id", "laravel_through_key"},
			[]driver.Value{int64(10), "Latest", int64(42), "2026-01-01", int64(2), int64(1)})

		var posts []trsPost
		require.NoError(t, query.Related(&trsCountry{ID: 1}, "LatestPost").Get(&posts))

		assert.Equal(t, `select "trs_posts".*, "trs_users"."country_id" as "laravel_through_key" `+trsOfManyFrom, recorder.last(t).sql)
		require.Len(t, posts, 1)
		assert.Equal(t, uint(10), posts[0].ID)
		assert.Equal(t, "Latest", posts[0].Title)
		assert.Equal(t, uint(2), posts[0].UserID)
	})

	t.Run("LatestOfMany direct Get", func(t *testing.T) {
		q := newRelQueryWith(t, &trsCountry{})
		rel := q.Related(&trsCountry{ID: 1}, "LatestPostShortcut")
		sql := newRelationSQL(t, rel, &[]trsPost{})

		assert.Equal(t, `select "trs_posts".*, "trs_users"."country_id" as "laravel_through_key" from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" inner join (select MAX("trs_posts"."id") as "id_aggregate", "trs_users"."country_id" from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" where "trs_users"."country_id" = ? group by "trs_users"."country_id") as "latest_post_shortcut" on "latest_post_shortcut"."id_aggregate" = "trs_posts"."id" and "latest_post_shortcut"."country_id" = "trs_users"."country_id" where "trs_users"."country_id" = ?`, sql)
	})

	t.Run("OfManyColumns direct Get", func(t *testing.T) {
		q := newRelQueryWith(t, &trsCountry{})
		rel := q.Related(&trsCountry{ID: 1}, "MultiColPost")
		sql := newRelationSQL(t, rel, &[]trsPost{})

		assert.Equal(t, `select "trs_posts".*, "trs_users"."country_id" as "laravel_through_key" from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" inner join (select max("trs_posts"."id") as "id_aggregate", min("trs_posts"."published_at") as "published_at_aggregate", "trs_users"."country_id" from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" inner join (select max("trs_posts"."published_at") as "published_at_aggregate", "trs_users"."country_id" from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" where "trs_users"."country_id" = ? group by "trs_users"."country_id") as "multi_col_post" on "multi_col_post"."published_at_aggregate" = "trs_posts"."published_at" and "multi_col_post"."country_id" = "trs_users"."country_id" group by "trs_users"."country_id") as "multi_col_post" on "multi_col_post"."id_aggregate" = "trs_posts"."id" and "multi_col_post"."published_at_aggregate" = "trs_posts"."published_at" and "multi_col_post"."country_id" = "trs_users"."country_id" where "trs_users"."country_id" = ?`, sql)
	})

	t.Run("First", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &trsCountry{})
		recorder.returnRows(`from "trs_posts"`, []string{"id", "title", "views", "published_at", "user_id", "laravel_through_key"},
			[]driver.Value{int64(10), "Latest", int64(42), "2026-01-01", int64(2), int64(1)})

		var post trsPost
		require.NoError(t, query.Related(&trsCountry{ID: 1}, "LatestPost").First(&post))

		assert.Equal(t, `select "trs_posts".*, "trs_users"."country_id" as "laravel_through_key" `+trsOfManyFrom+` limit 1`, recorder.last(t).sql)
		assert.Equal(t, uint(10), post.ID)
		assert.Equal(t, "Latest", post.Title)
	})

	t.Run("Find scalar key", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &trsCountry{})
		recorder.returnRows(`from "trs_posts"`, []string{"id", "title", "views", "published_at", "user_id", "laravel_through_key"},
			[]driver.Value{int64(10), "Latest", int64(42), "2026-01-01", int64(2), int64(1)})

		var post trsPost
		require.NoError(t, query.Related(&trsCountry{ID: 1}, "LatestPost").Find(&post, 10))

		assert.Equal(t, `select "trs_posts".*, "trs_users"."country_id" as "laravel_through_key" `+trsOfManyFrom+` and "trs_posts"."id" = ? limit 1`, recorder.last(t).sql)
		assert.Equal(t, uint(10), post.ID)
	})

	t.Run("Find slice key", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &trsCountry{})
		recorder.returnRows(`from "trs_posts"`, []string{"id", "title", "views", "published_at", "user_id", "laravel_through_key"},
			[]driver.Value{int64(10), "Latest", int64(42), "2026-01-01", int64(2), int64(1)})

		var posts []trsPost
		require.NoError(t, query.Related(&trsCountry{ID: 1}, "LatestPost").Find(&posts, []any{10, 11}))

		assert.Equal(t, `select "trs_posts".*, "trs_users"."country_id" as "laravel_through_key" `+trsOfManyFrom+` and "trs_posts"."id" in (?, ?)`, recorder.last(t).sql)
		require.Len(t, posts, 1)
		assert.Equal(t, uint(10), posts[0].ID)
	})

	t.Run("explicit Select preserves chosen columns and appends laravel_through_key", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &trsCountry{})
		recorder.returnRows(`from "trs_posts"`, []string{"id", "title", "laravel_through_key"},
			[]driver.Value{int64(10), "Latest", int64(1)})

		var posts []trsPost
		require.NoError(t, query.Related(&trsCountry{ID: 1}, "LatestPost").Select("trs_posts.id", "trs_posts.title").Get(&posts))

		assert.Equal(t, `select "trs_posts"."id", "trs_posts"."title", "trs_users"."country_id" as "laravel_through_key" `+trsOfManyFrom, recorder.last(t).sql)
		require.Len(t, posts, 1)
		assert.Equal(t, uint(10), posts[0].ID)
		assert.Equal(t, "Latest", posts[0].Title)
	})

	t.Run("WithCount on relation read appends count subselect before laravel_through_key", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &trsCountry{})
		recorder.returnRows(`from "trs_posts"`, []string{"id", "title", "views", "published_at", "user_id", "comments_count", "laravel_through_key"},
			[]driver.Value{int64(10), "Latest", int64(42), "2026-01-01", int64(2), int64(3), int64(1)})

		var posts []trsPost
		require.NoError(t, query.Related(&trsCountry{ID: 1}, "LatestPost").WithCount("Comments").Get(&posts))

		assert.Equal(t, `select "trs_posts".*, (select count(*) from "trs_comments" where "trs_posts"."id" = "trs_comments"."post_id") as "comments_count", "trs_users"."country_id" as "laravel_through_key" `+trsOfManyFrom, recorder.last(t).sql)
	})

	t.Run("repeated compileSelect never duplicates laravel_through_key", func(t *testing.T) {
		q := newRelQueryWith(t, &trsCountry{})
		rel, ok := ormBuilderOf(q.Related(&trsCountry{ID: 1}, "LatestPost"))
		require.True(t, ok)

		want := `select "trs_posts".*, "trs_users"."country_id" as "laravel_through_key" ` + trsOfManyFrom
		for attempt := range 3 {
			sql, bindings, err := rel.compileSelect()
			require.NoError(t, err, "attempt %d", attempt+1)
			assert.Equal(t, want, sql, "attempt %d", attempt+1)
			assert.Equal(t, 1, strings.Count(sql, `"laravel_through_key"`), "attempt %d", attempt+1)
			assert.Equal(t, []any{uint(1), uint(1)}, bindings, "attempt %d", attempt+1)
		}

		// With a mounted user scope, repeated compilation still emits the alias exactly once.
		scopedRel, ok := ormBuilderOf(q.Related(&trsCountry{ID: 1}, "LatestPost").ApplyScope("popular", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("views", ">", 5)
		}))
		require.True(t, ok)

		wantScoped := `select "trs_posts".*, "trs_users"."country_id" as "laravel_through_key" ` + trsOfManyFrom + ` and "views" > ?`
		for attempt := range 3 {
			sql, bindings, err := scopedRel.compileSelect()
			require.NoError(t, err, "scoped attempt %d", attempt+1)
			assert.Equal(t, wantScoped, sql, "scoped attempt %d", attempt+1)
			assert.Equal(t, 1, strings.Count(sql, `"laravel_through_key"`), "scoped attempt %d", attempt+1)
			assert.Equal(t, []any{uint(1), uint(1), 5}, bindings, "scoped attempt %d", attempt+1)
		}
	})
}

func TestThroughRead_OfMany_NonModelReadsAndSubqueriesOmitLaravelThroughKey(t *testing.T) {
	t.Run("Pluck preserves related.* without laravel_through_key", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &trsCountry{})
		recorder.returnRows(`from "trs_posts"`, []string{"id", "title", "views", "published_at", "user_id"},
			[]driver.Value{int64(10), "Latest", int64(42), "2026-01-01", int64(2)})

		var titles []string
		require.NoError(t, query.Related(&trsCountry{ID: 1}, "LatestPost").Pluck("title", &titles))

		assert.Equal(t, `select "trs_posts".* `+trsOfManyFrom, recorder.last(t).sql)
		assert.NotContains(t, recorder.last(t).sql, "laravel_through_key")
		assert.Equal(t, []string{"Latest"}, titles)
	})

	t.Run("Value preserves related.* without laravel_through_key", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &trsCountry{})
		recorder.returnRows(`from "trs_posts"`, []string{"id", "title", "views", "published_at", "user_id"},
			[]driver.Value{int64(10), "Latest", int64(42), "2026-01-01", int64(2)})

		var title string
		require.NoError(t, query.Related(&trsCountry{ID: 1}, "LatestPost").Value("title", &title))

		assert.Equal(t, `select "trs_posts".* `+trsOfManyFrom+` limit 1`, recorder.last(t).sql)
		assert.NotContains(t, recorder.last(t).sql, "laravel_through_key")
		assert.Equal(t, "Latest", title)
	})

	t.Run("ValueOrFail preserves related.* without laravel_through_key", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &trsCountry{})
		recorder.returnRows(`from "trs_posts"`, []string{"id", "title", "views", "published_at", "user_id"},
			[]driver.Value{int64(10), "Latest", int64(42), "2026-01-01", int64(2)})

		var title string
		require.NoError(t, query.Related(&trsCountry{ID: 1}, "LatestPost").ValueOrFail("title", &title))

		assert.Equal(t, `select "trs_posts".* `+trsOfManyFrom+` limit 1`, recorder.last(t).sql)
		assert.NotContains(t, recorder.last(t).sql, "laravel_through_key")
		assert.Equal(t, "Latest", title)
	})

	t.Run("Exists preserves related.* without laravel_through_key", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &trsCountry{})
		recorder.returnRows(`select exists(`, []string{"exists"}, []driver.Value{int64(1)})

		exists, err := query.Related(&trsCountry{ID: 1}, "LatestPost").Exists()
		require.NoError(t, err)
		assert.True(t, exists)
		assert.Equal(t, `select exists(select "trs_posts".* `+trsOfManyFrom+`) as "exists"`, recorder.last(t).sql)
		assert.NotContains(t, recorder.last(t).sql, "laravel_through_key")
	})

	t.Run("Count omits laravel_through_key", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &trsCountry{})
		recorder.returnRows(`select count(*)`, []string{"aggregate"}, []driver.Value{int64(1)})

		count, err := query.Related(&trsCountry{ID: 1}, "LatestPost").Count()
		require.NoError(t, err)
		assert.Equal(t, int64(1), count)
		assert.Equal(t, `select count(*) as aggregate `+trsOfManyFrom, recorder.last(t).sql)
		assert.NotContains(t, recorder.last(t).sql, "laravel_through_key")
	})

	t.Run("Sum omits laravel_through_key", func(t *testing.T) {
		query, recorder := newRecordingRelQuery(t, &trsCountry{})
		recorder.returnRows(`select sum(`, []string{"aggregate"}, []driver.Value{int64(42)})

		var total int
		require.NoError(t, query.Related(&trsCountry{ID: 1}, "LatestPost").Sum("views", &total))
		assert.Equal(t, 42, total)
		assert.Equal(t, `select sum("views") as aggregate `+trsOfManyFrom, recorder.last(t).sql)
		assert.NotContains(t, recorder.last(t).sql, "laravel_through_key")
	})

	t.Run("WhereHas omits laravel_through_key", func(t *testing.T) {
		q := newRelQueryWith(t, &trsCountry{}).WhereHas("LatestPost").(*OrmBuilder)
		sql, _, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "trs_countries" where exists (select * from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" inner join (select MAX("trs_posts"."id") as "id_aggregate", "trs_users"."country_id" from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" group by "trs_users"."country_id") as "latest_post" on "latest_post"."id_aggregate" = "trs_posts"."id" and "latest_post"."country_id" = "trs_users"."country_id" where "trs_countries"."id" = "trs_users"."country_id")`, sql)
		assert.NotContains(t, sql, "laravel_through_key")
	})

	t.Run("WithCount omits laravel_through_key", func(t *testing.T) {
		q := newRelQueryWith(t, &trsCountry{}).WithCount("LatestPost").(*OrmBuilder)
		sql, _, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select "trs_countries".*, (select count(*) from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" inner join (select MAX("trs_posts"."id") as "id_aggregate", "trs_users"."country_id" from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" group by "trs_users"."country_id") as "latest_post" on "latest_post"."id_aggregate" = "trs_posts"."id" and "latest_post"."country_id" = "trs_users"."country_id" where "trs_countries"."id" = "trs_users"."country_id") as "latest_post_count" from "trs_countries"`, sql)
		assert.NotContains(t, sql, "laravel_through_key")
	})

	t.Run("WithExists omits laravel_through_key", func(t *testing.T) {
		q := newRelQueryWith(t, &trsCountry{}).WithExists("LatestPost").(*OrmBuilder)
		sql, _, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select "trs_countries".*, exists(select * from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" inner join (select MAX("trs_posts"."id") as "id_aggregate", "trs_users"."country_id" from "trs_posts" inner join "trs_users" on "trs_users"."id" = "trs_posts"."user_id" group by "trs_users"."country_id") as "latest_post" on "latest_post"."id_aggregate" = "trs_posts"."id" and "latest_post"."country_id" = "trs_users"."country_id" where "trs_countries"."id" = "trs_users"."country_id") as "latest_post_exists" from "trs_countries"`, sql)
		assert.NotContains(t, sql, "laravel_through_key")
	})
}
