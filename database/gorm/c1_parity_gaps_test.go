package gorm

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
	mocksorm "github.com/gradii/framework/mocks/database/orm"
)

// ---------------------------------------------------------------------------
// Fixtures & Helpers for C1 Parity Gap Unit Tests
// ---------------------------------------------------------------------------

type c1User struct {
	databaseorm.SoftDeletes

	ID     uint      `gorm:"column:id;primaryKey;autoIncrement"`
	Name   string    `gorm:"column:name"`
	Status string    `gorm:"column:status"`
	Posts  []*c1Post `gorm:"-"`
}

func (c1User) TableName() string { return "c1_users" }

func (c1User) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{
			Related:    &c1Post{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
	}
}

type c1Post struct {
	databaseorm.SoftDeletes

	ID       uint         `gorm:"column:id;primaryKey;autoIncrement"`
	UserID   uint         `gorm:"column:user_id"`
	Title    string       `gorm:"column:title"`
	Category string       `gorm:"column:category"`
	Views    int          `gorm:"column:views"`
	Author   *c1User      `gorm:"-"`
	Comments []*c1Comment `gorm:"-"`
}

func (c1Post) TableName() string { return "c1_posts" }

func (c1Post) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Author": contractsorm.BelongsTo{
			Related:    &c1User{},
			ForeignKey: "user_id",
			OwnerKey:   "id",
		},
		"Comments": contractsorm.HasMany{
			Related:    &c1Comment{},
			ForeignKey: "post_id",
			LocalKey:   "id",
		},
	}
}

type c1Comment struct {
	ID               uint    `gorm:"column:id;primaryKey;autoIncrement"`
	PostID           uint    `gorm:"column:post_id"`
	Body             string  `gorm:"column:body"`
	CommentableID    uint    `gorm:"column:commentable_id"`
	CommentableType  string  `gorm:"column:commentable_type"`
	Commentable      any     `gorm:"-"`
	CustomTargetID   string  `gorm:"column:custom_target_id"`
	CustomTargetType string  `gorm:"column:custom_target_type"`
	CustomTarget     any     `gorm:"-"`
	Post             *c1Post `gorm:"-"`
}

func (c1Comment) TableName() string { return "c1_comments" }

func (c1Comment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable":  contractsorm.MorphTo{Name: "commentable"},
		"CustomTarget": contractsorm.MorphTo{Name: "custom_target", OwnerKey: "slug"},
		"Post":         contractsorm.BelongsTo{Related: &c1Post{}, ForeignKey: "post_id"},
	}
}

type c1Video struct {
	ID    uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Title string `gorm:"column:title"`
}

func (c1Video) TableName() string { return "c1_videos" }

type c1Article struct {
	UUID  string `gorm:"column:uuid;primaryKey"`
	Slug  string `gorm:"column:slug"`
	Title string `gorm:"column:title"`
}

func (c1Article) TableName() string { return "c1_articles" }

// c1SQLiteNullSafeGrammar wraps BaseGrammar and translates MySQL's null-safe `<=>` operator into
// SQLite's `IS` inside WhereBasic, mirroring SQLite's query grammar override.
type c1SQLiteNullSafeGrammar struct {
	*querybuilder.BaseGrammar
}

func newC1SQLiteNullSafeGrammar() *c1SQLiteNullSafeGrammar {
	g := &c1SQLiteNullSafeGrammar{BaseGrammar: querybuilder.NewBaseGrammar("")}
	g.Attach(g)
	return g
}

func (g *c1SQLiteNullSafeGrammar) WhereBasic(b core.Query, where core.Where) string {
	if where.Operator == "<=>" {
		where.Operator = "IS"
	}
	return g.BaseGrammar.WhereBasic(b, where)
}

// withCleanMorphMap snapshots process-wide morphmap entries and strict mode, resets them for the
// test, and restores the prior state in t.Cleanup.
func withCleanMorphMap(t *testing.T) {
	t.Helper()

	prev := morphmap.All()
	prevStrict := morphmap.RequiresMorphMap()

	morphmap.Reset()
	morphmap.RequireMorphMap(false)

	t.Cleanup(func() {
		morphmap.Reset()
		if len(prev) > 0 {
			restored := make(map[string]any, len(prev))
			for alias, typ := range prev {
				restored[alias] = reflect.New(typ).Interface()
			}
			morphmap.Register(restored, false)
		}
		morphmap.RequireMorphMap(prevStrict)
	})
}

// ---------------------------------------------------------------------------
// A. SelectSub
// ---------------------------------------------------------------------------

func TestSelectSub_QueryArgumentsAndImmutability(t *testing.T) {
	t.Run("ORM Query argument with Model, Where bindings, SoftDeletingScope, and mounted scopes", func(t *testing.T) {
		sub := newRelQueryWith(t, &c1Post{}).
			Select("title").
			Where("category", "tech").
			OrWhere("category", "go").
			ApplyScope("popular", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Where("views", ">", 100).OrWhere("views", "=", 0)
			}).(*OrmBuilder)

		outer := newRelQueryWith(t, &c1User{}).
			Select("id").
			SelectSub(sub, "featured_title").(*OrmBuilder)

		sql, bindings, err := outer.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "id", (select "title" from "c1_posts" where ("category" = ? or "category" = ?) and "c1_posts"."deleted_at" is null and ("views" > ? or "views" = ?)) as "featured_title" from "c1_users" where "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{"tech", "go", 100, 0}, bindings)
	})

	t.Run("ORM Query immutability across repeated SelectSub calls", func(t *testing.T) {
		sub := newRelQueryWith(t, &c1Post{}).
			Select("views").
			Where("category", "news").
			ApplyScope("min_views", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Where("views", ">=", 10)
			}).(*OrmBuilder)

		origWheresLen := len(sub.query.State().Wheres)
		origBindings := append([]any(nil), sub.query.GetBindings()...)
		origFrom := sub.query.State().From

		outer1 := newRelQueryWith(t, &c1User{}).WithTrashed().SelectSub(sub, "first_views").(*OrmBuilder)
		sql1, bindings1, err := outer1.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select (select "views" from "c1_posts" where "category" = ? and "c1_posts"."deleted_at" is null and "views" >= ?) as "first_views" from "c1_users"`,
			sql1,
		)
		assert.Equal(t, []any{"news", 10}, bindings1)

		// Passed subquery builder must remain completely unmutated.
		assert.False(t, sub.scopesApplied)
		assert.Equal(t, origFrom, sub.query.State().From)
		assert.Len(t, sub.query.State().Wheres, origWheresLen)
		assert.Equal(t, origBindings, sub.query.GetBindings())

		// Reusing the same subquery builder compiles identically a second time.
		outer2 := newRelQueryWith(t, &c1User{}).WithTrashed().SelectSub(sub, "second_views").(*OrmBuilder)
		sql2, bindings2, err := outer2.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select (select "views" from "c1_posts" where "category" = ? and "c1_posts"."deleted_at" is null and "views" >= ?) as "second_views" from "c1_users"`,
			sql2,
		)
		assert.Equal(t, bindings1, bindings2)
	})

	t.Run("ORM closure variants (returning, void, RelationCallback) stay isolated from outer scopes", func(t *testing.T) {
		returningCb := func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sub.Table("c1_posts").Select("title").Where("category", "a")
		}
		voidCb := func(sub contractsorm.EngineQuery) {
			sub.Table("c1_posts").Select("views").Where("category", "b")
		}
		relCb := contractsorm.RelationCallback(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sub.Table("c1_comments").Select("body").Where("post_id", 7)
		})

		outer := newRelQueryWith(t, &c1User{}).
			ApplyScope("tenant", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Where("status", "active")
			}).
			Select("id").
			SelectSub(returningCb, "t_a").
			SelectSub(voidCb, "v_b").
			SelectSub(relCb, "c_body").(*OrmBuilder)

		sql, bindings, err := outer.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "id", (select "title" from "c1_posts" where "category" = ?) as "t_a", (select "views" from "c1_posts" where "category" = ?) as "v_b", (select "body" from "c1_comments" where "post_id" = ?) as "c_body" from "c1_users" where "c1_users"."deleted_at" is null and "status" = ?`,
			sql,
		)
		assert.Equal(t, []any{"a", "b", 7, "active"}, bindings)
	})

	t.Run("native *query.Builder and native query builder closure", func(t *testing.T) {
		outer := newRelQueryWith(t, &c1User{}).WithTrashed().(*OrmBuilder)
		rawSub := querybuilder.NewBuilder(outer.queryGrammar).
			Select("views").
			From("c1_posts", "").
			Where("category", "native")

		outer.
			Select("id").
			SelectSub(rawSub, "native_views").
			SelectSub(func(sub *querybuilder.Builder) *querybuilder.Builder {
				return sub.Select("title").From("c1_posts", "").Where("views", ">", 5)
			}, "native_title")

		sql, bindings, err := outer.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "id", (select "views" from "c1_posts" where "category" = ?) as "native_views", (select "title" from "c1_posts" where "views" > ?) as "native_title" from "c1_users"`,
			sql,
		)
		assert.Equal(t, []any{"native", 5}, bindings)
	})

	t.Run("raw SQL string argument", func(t *testing.T) {
		outer := newRelQueryWith(t, &c1User{}).WithTrashed().
			SelectSub(`select count(*) from "c1_posts" where "c1_posts"."user_id" = "c1_users"."id"`, "posts_total").(*OrmBuilder)

		sql, bindings, err := outer.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select (select count(*) from "c1_posts" where "c1_posts"."user_id" = "c1_users"."id") as "posts_total" from "c1_users"`,
			sql,
		)
		assert.Empty(t, bindings)
	})
}

func TestSelectSub_BindingOrderWithOuterClauses(t *testing.T) {
	t.Run("selectSub bindings precede outer where bindings regardless of call order", func(t *testing.T) {
		sub1 := newRelQueryWith(t, &c1Post{}).WithTrashed().Select("title").Where("category", "s1")
		sub2 := func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Table("c1_posts").Select("views").Where("category", "s2")
		}

		outer := newRelQueryWith(t, &c1User{}).WithTrashed().
			Where("name", "w1").
			SelectSub(sub1, "first_sub").
			Where("status", "w2").
			SelectSub(sub2, "second_sub").
			Where("id", ">", 99).(*OrmBuilder)

		sql, bindings, err := outer.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select (select "title" from "c1_posts" where "category" = ?) as "first_sub", (select "views" from "c1_posts" where "category" = ?) as "second_sub" from "c1_users" where "name" = ? and "status" = ? and "id" > ?`,
			sql,
		)
		assert.Equal(t, []any{"s1", "s2", "w1", "w2", 99}, bindings)
	})

	t.Run("Select plus SelectSub plus Where plus GroupBy plus Having maintains select-where-having order", func(t *testing.T) {
		outer := newRelQueryWith(t, &c1User{}).WithTrashed().
			Select("status").
			Where("name", "alice").
			SelectSub(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Table("c1_posts").SelectRaw("count(*)").Where("category", "go")
			}, "go_posts").
			GroupBy("status").
			Having("go_posts", ">", 3).(*OrmBuilder)

		sql, bindings, err := outer.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "status", (select count(*) from "c1_posts" where "category" = ?) as "go_posts" from "c1_users" where "name" = ? group by "status" having "go_posts" > ?`,
			sql,
		)
		assert.Equal(t, []any{"go", "alice", 3}, bindings)
	})
}

func TestSelectSub_ErrorPropagation(t *testing.T) {
	var (
		nilOrmBuilder *OrmBuilder
		nilOrmClosure func(contractsorm.EngineQuery) contractsorm.EngineQuery
		nilRelCb      contractsorm.RelationCallback
		nilVoidCb     func(contractsorm.EngineQuery)
		nilRawSub     *querybuilder.Builder
		nilRawSubCb   func(*querybuilder.Builder) *querybuilder.Builder
	)

	cases := []struct {
		name  string
		build func(base *OrmBuilder) *OrmBuilder
		want  error
	}{
		{
			name: "ORM Query carrying query.Error",
			build: func(base *OrmBuilder) *OrmBuilder {
				bad := newRelQueryWith(t, &c1Post{}).Select("title").Where("views", ">", nil)
				return base.SelectSub(bad, "x").(*OrmBuilder)
			},
			want: errors.QueryIllegalOperatorAndValue,
		},
		{
			name: "ORM Query carrying conditions.err",
			build: func(base *OrmBuilder) *OrmBuilder {
				bad := newRelQueryWith(t, &c1Post{}).Select("title").Has("Comments", 1.23)
				return base.SelectSub(bad, "x").(*OrmBuilder)
			},
			want: errors.OrmRelationInvalidArgument,
		},
		{
			name: "ORM Query carrying failing mounted scope",
			build: func(base *OrmBuilder) *OrmBuilder {
				bad := newRelQueryWith(t, &c1Post{}).Select("title").ApplyScope("bad", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
					return q.OrderBy("id", "invalid_dir")
				})
				return base.SelectSub(bad, "x").(*OrmBuilder)
			},
			want: errors.QueryOrderDirectionInvalid,
		},
		{
			name: "ORM closure setting invalid OrderBy",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.Table("c1_posts").Select("title").OrderBy("id", "sideways")
				}, "x").(*OrmBuilder)
			},
			want: errors.QueryOrderDirectionInvalid,
		},
		{
			name: "ORM closure returning typed-nil *OrmBuilder",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.SelectSub(func(_ contractsorm.EngineQuery) contractsorm.EngineQuery {
					return nilOrmBuilder
				}, "x").(*OrmBuilder)
			},
			want: errors.QuerySubqueryTypeInvalid,
		},
		{
			name: "ORM closure returning non-OrmBuilder mock Query",
			build: func(base *OrmBuilder) *OrmBuilder {
				mockQ := mocksorm.NewEngineQuery(t)
				return base.SelectSub(func(_ contractsorm.EngineQuery) contractsorm.EngineQuery {
					return mockQ
				}, "x").(*OrmBuilder)
			},
			want: errors.QuerySubqueryTypeInvalid,
		},
		{
			name: "non-OrmBuilder mock Query passed directly",
			build: func(base *OrmBuilder) *OrmBuilder {
				mockQ := mocksorm.NewEngineQuery(t)
				return base.SelectSub(mockQ, "x").(*OrmBuilder)
			},
			want: errors.QuerySubqueryTypeInvalid,
		},
		{
			name: "invalid scalar integer subquery type",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.SelectSub(123, "x").(*OrmBuilder)
			},
			want: errors.QuerySubqueryTypeInvalid,
		},
		{
			name: "untyped nil subquery",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.SelectSub(nil, "x").(*OrmBuilder)
			},
			want: errors.QuerySubqueryTypeInvalid,
		},
		{
			name: "typed-nil *OrmBuilder",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.SelectSub(nilOrmBuilder, "x").(*OrmBuilder)
			},
			want: errors.QuerySubqueryTypeInvalid,
		},
		{
			name: "typed-nil returning ORM closure",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.SelectSub(nilOrmClosure, "x").(*OrmBuilder)
			},
			want: errors.QuerySubqueryTypeInvalid,
		},
		{
			name: "typed-nil RelationCallback",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.SelectSub(nilRelCb, "x").(*OrmBuilder)
			},
			want: errors.QuerySubqueryTypeInvalid,
		},
		{
			name: "typed-nil void ORM closure",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.SelectSub(nilVoidCb, "x").(*OrmBuilder)
			},
			want: errors.QuerySubqueryTypeInvalid,
		},
		{
			name: "typed-nil *query.Builder",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.SelectSub(nilRawSub, "x").(*OrmBuilder)
			},
			want: errors.QuerySubqueryTypeInvalid,
		},
		{
			name: "typed-nil native query builder closure",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.SelectSub(nilRawSubCb, "x").(*OrmBuilder)
			},
			want: errors.QuerySubqueryTypeInvalid,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := tc.build(newRelQueryWith(t, &c1User{}))
			_, _, err := q.compileSelect()
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.want)

			// Terminal execution path must surface the exact same error.
			var users []c1User
			err = tc.build(newRelQueryWith(t, &c1User{})).Get(&users)
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.want)
		})
	}
}

func TestSelectSub_InsideWithCountAndWithExistsCallbacks(t *testing.T) {
	t.Run("WithCount callback with SelectSub keeps count(*) and drops leaked selectSub binding", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			WithCount(contractsorm.RelationCount{
				Name: "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.WithTrashed().SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
						return sub.Table("c1_comments").Select("body").Where("body", "must_not_leak")
					}, "latest_comment")
				},
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_users".*, (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id") as "posts_count" from "c1_users"`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("WithCount callback with SelectSub and Where keeps count(*) and only Where bindings", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			WithCount(contractsorm.RelationCount{
				Name: "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.WithTrashed().
						SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
							return sub.Table("c1_comments").Select("body").Where("body", "leaked_sub_binding")
						}, "latest_comment").
						Where("category", "kept_where_binding")
				},
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_users".*, (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "category" = ?) as "posts_count" from "c1_users"`,
			sql,
		)
		assert.Equal(t, []any{"kept_where_binding"}, bindings)
	})

	t.Run("WithCount callback with explicit Select then SelectSub clamps to column 0 and clears select bindings", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			WithCount(contractsorm.RelationCount{
				Name: "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.WithTrashed().
						Select("id").
						SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
							return sub.Table("c1_comments").Select("body").Where("body", "clamped_out")
						}, "extra_col")
				},
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_users".*, (select "id" from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id") as "posts_count" from "c1_users"`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("WithExists (WithAggregate exists) callback with SelectSub keeps exists(select *) and drops leaked binding", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			WithAggregate("Posts", "*", "exists", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.Table("c1_comments").Select("body").Where("body", "must_not_leak")
				}, "latest_comment")
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_users".*, exists(select * from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id") as "posts_exists" from "c1_users"`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("WithExists (WithAggregate exists) callback with SelectSub and Where keeps only Where bindings", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			WithAggregate("Posts", "*", "exists", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().
					SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
						return sub.Table("c1_comments").Select("body").Where("body", "leaked_exists_sub")
					}, "latest_comment").
					Where("category", "published")
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_users".*, exists(select * from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "category" = ?) as "posts_exists" from "c1_users"`,
			sql,
		)
		assert.Equal(t, []any{"published"}, bindings)
	})

	t.Run("WhereHas callback with SelectSub plus Having preserves selectSub expression and binding order", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			Where("name", "before").
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().
					SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
						return sub.Table("c1_comments").SelectRaw("count(*)").Where("body", "like_sub")
					}, "matching_comments").
					Having("matching_comments", ">", 2)
			}).
			Where("status", "after").(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where "name" = ? and exists (select *, (select count(*) from "c1_comments" where "body" = ?) as "matching_comments" from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" having "matching_comments" > ?) and "status" = ?`,
			sql,
		)
		assert.Equal(t, []any{"before", "like_sub", 2, "after"}, bindings)
	})
}

// ---------------------------------------------------------------------------
// B. ExistenceHavingJoin & ORM Join Callback
// ---------------------------------------------------------------------------

func TestWhereHas_ExistenceHavingJoinAndGroupBy(t *testing.T) {
	t.Run("WhereHas with Having preserves outer-before, having-inside, outer-after binding order", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			Where("name", "outer_before").
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().Having("views", ">", 100)
			}).
			Where("status", "outer_after").(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where "name" = ? and exists (select * from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" having "views" > ?) and "status" = ?`,
			sql,
		)
		assert.Equal(t, []any{"outer_before", 100, "outer_after"}, bindings)
	})

	t.Run("WhereHas with Where plus OrWhere plus Having regroups wheres and preserves having", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().
					Where("category", "tech").
					OrWhere("category", "go").
					Having("views", ">=", 50)
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where exists (select * from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and ("category" = ? or "category" = ?) having "views" >= ?)`,
			sql,
		)
		assert.Equal(t, []any{"tech", "go", 50}, bindings)
	})

	t.Run("WhereHas with ORM Join callback plus Where plus GroupBy plus Having preserves clauses and bindings order", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			Where("name", "outer_before").
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().
					Join("c1_comments", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
						return j.WhereColumn("c1_comments.post_id", "c1_posts.id").
							Where("c1_comments.body", "pinned")
					}).
					Where("c1_posts.category", "news").
					GroupBy("c1_posts.id").
					Having("c1_posts.views", ">", 25)
			}).
			Where("status", "outer_after").(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where "name" = ? and exists (select * from "c1_posts" inner join "c1_comments" on "c1_comments"."post_id" = "c1_posts"."id" and "c1_comments"."body" = ? where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."category" = ? group by "c1_posts"."id" having "c1_posts"."views" > ?) and "status" = ?`,
			sql,
		)
		assert.Equal(t, []any{"outer_before", "pinned", "news", 25, "outer_after"}, bindings)
	})

	t.Run("WhereHas count subquery (>= 2) preserves Having and GroupBy", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().
					GroupBy("category").
					Having("views", ">", 10)
			}, ">=", 2).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" group by "category" having "views" > ?) >= 2`,
			sql,
		)
		assert.Equal(t, []any{10}, bindings)
	})

	t.Run("WhereHas with GroupBy and raw Having expression", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().
					GroupBy("user_id", "category").
					Having("count(*) >= ?", 3)
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where exists (select * from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" group by "user_id", "category" having count(*) >= ?)`,
			sql,
		)
		assert.Equal(t, []any{3}, bindings)
	})

	t.Run("WithCount and WithExists aggregate callbacks preserve Join, GroupBy, and Having", func(t *testing.T) {
		qCount := newRelQueryWith(t, &c1User{}).WithTrashed().
			WithCount(contractsorm.RelationCount{
				Name: "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.WithTrashed().
						Join("c1_comments", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
							return j.WhereColumn("c1_comments.post_id", "c1_posts.id").Where("c1_comments.body", "ok")
						}).
						GroupBy("c1_posts.id").
						Having("c1_posts.views", ">", 5)
				},
			}).(*OrmBuilder)

		sql, bindings, err := qCount.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_users".*, (select count(*) from "c1_posts" inner join "c1_comments" on "c1_comments"."post_id" = "c1_posts"."id" and "c1_comments"."body" = ? where "c1_users"."id" = "c1_posts"."user_id" group by "c1_posts"."id" having "c1_posts"."views" > ?) as "posts_count" from "c1_users"`,
			sql,
		)
		assert.Equal(t, []any{"ok", 5}, bindings)

		qExists := newRelQueryWith(t, &c1User{}).WithTrashed().
			WithAggregate("Posts", "*", "exists", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().
					Join("c1_comments", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
						return j.WhereColumn("c1_comments.post_id", "c1_posts.id").Where("c1_comments.body", "hi")
					}).
					GroupBy("c1_posts.id").
					Having("c1_posts.views", ">=", 2)
			}).(*OrmBuilder)

		sql, bindings, err = qExists.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_users".*, exists(select * from "c1_posts" inner join "c1_comments" on "c1_comments"."post_id" = "c1_posts"."id" and "c1_comments"."body" = ? where "c1_users"."id" = "c1_posts"."user_id" group by "c1_posts"."id" having "c1_posts"."views" >= ?) as "posts_exists" from "c1_users"`,
			sql,
		)
		assert.Equal(t, []any{"hi", 2}, bindings)
	})

	t.Run("OrderBy, Limit, and Offset inside WhereHas callback remain dropped for SQL Server portability", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().
					Where("category", "go").
					GroupBy("category").
					Having("views", ">", 1).
					OrderBy("views", "desc").
					Limit(5).
					Offset(2)
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where exists (select * from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "category" = ? group by "category" having "views" > ?)`,
			sql,
		)
		assert.NotContains(t, sql, "order by")
		assert.NotContains(t, sql, "limit")
		assert.NotContains(t, sql, "offset")
		assert.Equal(t, []any{"go", 1}, bindings)
	})
}

func TestJoinCallback_VariantsAndErrorPropagation(t *testing.T) {
	t.Run("Join with void func(Query), RelationCallback, returning func, and native builder callback", func(t *testing.T) {
		voidCb := func(j contractsorm.EngineQuery) {
			j.WhereColumn("c1_posts.user_id", "c1_users.id").Where("c1_posts.category", "void_cb")
		}
		relCb := contractsorm.RelationCallback(func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
			return j.WhereColumn("c1_comments.post_id", "c1_posts.id").Where("c1_comments.body", "rel_cb")
		})
		nativeCb := func(j *querybuilder.Builder) *querybuilder.Builder {
			return j.WhereColumn("c1_videos.id", "=", "c1_comments.commentable_id", core.BooleanAnd).
				Where("c1_videos.title", "native_cb")
		}

		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			Join("c1_posts", voidCb).
			Join("c1_comments", relCb).
			Join("c1_videos", nativeCb).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" inner join "c1_posts" on "c1_posts"."user_id" = "c1_users"."id" and "c1_posts"."category" = ? inner join "c1_comments" on "c1_comments"."post_id" = "c1_posts"."id" and "c1_comments"."body" = ? inner join "c1_videos" on "c1_videos"."id" = "c1_comments"."commentable_id" and "c1_videos"."title" = ?`,
			sql,
		)
		assert.Equal(t, []any{"void_cb", "rel_cb", "native_cb"}, bindings)
	})

	t.Run("WhereHas with void func(Query) and RelationCallback inside Join", func(t *testing.T) {
		voidCb := func(j contractsorm.EngineQuery) {
			j.WhereColumn("c1_comments.post_id", "c1_posts.id").Where("c1_comments.body", "from_void")
		}
		relCb := contractsorm.RelationCallback(func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
			return j.WhereColumn("c1_videos.id", "c1_comments.commentable_id").Where("c1_videos.title", "from_relcb")
		})

		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().
					Join("c1_comments", voidCb).
					Join("c1_videos", relCb)
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where exists (select * from "c1_posts" inner join "c1_comments" on "c1_comments"."post_id" = "c1_posts"."id" and "c1_comments"."body" = ? inner join "c1_videos" on "c1_videos"."id" = "c1_comments"."commentable_id" and "c1_videos"."title" = ? where "c1_users"."id" = "c1_posts"."user_id")`,
			sql,
		)
		assert.Equal(t, []any{"from_void", "from_relcb"}, bindings)
	})

	t.Run("typed-nil join callbacks are guarded against panics", func(t *testing.T) {
		var (
			nilReturning func(contractsorm.EngineQuery) contractsorm.EngineQuery
			nilRelCb     contractsorm.RelationCallback
			nilVoid      func(contractsorm.EngineQuery)
			nilNative    func(*querybuilder.Builder) *querybuilder.Builder
		)
		for _, cb := range []any{nilReturning, nilRelCb, nilVoid, nilNative} {
			q := newRelQueryWith(t, &c1User{}).WithTrashed().Join("c1_posts", cb).(*OrmBuilder)
			sql, bindings, err := q.compileSelect()
			require.NoError(t, err)
			assert.Equal(t, `select * from "c1_users" inner join "c1_posts"`, sql)
			assert.Empty(t, bindings)
		}
	})

	t.Run("error propagation from inside Join callback on outer builder", func(t *testing.T) {
		var nilOrmBuilder *OrmBuilder

		cases := []struct {
			name  string
			build func(base *OrmBuilder) *OrmBuilder
			want  error
		}{
			{
				name: "conditions.err from returning Join callback",
				build: func(base *OrmBuilder) *OrmBuilder {
					return base.Join("c1_posts", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
						return j.WhereColumn("c1_posts.user_id", "c1_users.id").Has("Comments", 1.23)
					}).(*OrmBuilder)
				},
				want: errors.OrmRelationInvalidArgument,
			},
			{
				name: "conditions.err from void Join callback",
				build: func(base *OrmBuilder) *OrmBuilder {
					return base.Join("c1_posts", func(j contractsorm.EngineQuery) {
						j.WhereColumn("c1_posts.user_id", "c1_users.id").WhereBelongsTo([]*c1User{}, "Author")
					}).(*OrmBuilder)
				},
				want: errors.OrmWhereBelongsToEmpty,
			},
			{
				name: "query.Error from returning Join callback",
				build: func(base *OrmBuilder) *OrmBuilder {
					return base.Join("c1_posts", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
						return j.WhereColumn("c1_posts.user_id", "c1_users.id").Where("c1_posts.views", ">", nil)
					}).(*OrmBuilder)
				},
				want: errors.QueryIllegalOperatorAndValue,
			},
			{
				name: "query.Error from void Join callback",
				build: func(base *OrmBuilder) *OrmBuilder {
					return base.Join("c1_posts", func(j contractsorm.EngineQuery) {
						j.WhereColumn("c1_posts.user_id", "c1_users.id").OrderBy("id", "invalid")
					}).(*OrmBuilder)
				},
				want: errors.QueryOrderDirectionInvalid,
			},
			{
				name: "returning typed-nil *OrmBuilder from Join callback",
				build: func(base *OrmBuilder) *OrmBuilder {
					return base.Join("c1_posts", func(_ contractsorm.EngineQuery) contractsorm.EngineQuery {
						return nilOrmBuilder
					}).(*OrmBuilder)
				},
				want: errors.QuerySubqueryTypeInvalid,
			},
			{
				name: "returning non-OrmBuilder mock Query from Join callback",
				build: func(base *OrmBuilder) *OrmBuilder {
					mockQ := mocksorm.NewEngineQuery(t)
					return base.Join("c1_posts", func(_ contractsorm.EngineQuery) contractsorm.EngineQuery {
						return mockQ
					}).(*OrmBuilder)
				},
				want: errors.QuerySubqueryTypeInvalid,
			},
			{
				name: "native builder Join callback error",
				build: func(base *OrmBuilder) *OrmBuilder {
					return base.Join("c1_posts", func(j *querybuilder.Builder) *querybuilder.Builder {
						return j.Where("c1_posts.views", ">", nil)
					}).(*OrmBuilder)
				},
				want: errors.QueryIllegalOperatorAndValue,
			},
			{
				name: "conditions.err from Join callback inside WhereHas",
				build: func(base *OrmBuilder) *OrmBuilder {
					return base.WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Join("c1_comments", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
							return j.Has("Post", 1.23)
						})
					}).(*OrmBuilder)
				},
				want: errors.OrmRelationInvalidArgument,
			},
			{
				name: "query.Error from Join callback inside WhereHas",
				build: func(base *OrmBuilder) *OrmBuilder {
					return base.WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Join("c1_comments", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
							return j.Where("c1_comments.body", ">", nil)
						})
					}).(*OrmBuilder)
				},
				want: errors.QueryIllegalOperatorAndValue,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				base := newRelQueryWith(t, &c1User{})

				q := tc.build(base)

				_, _, err := q.compileSelect()
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.want)

				var users []c1User
				err = tc.build(newRelQueryWith(t, &c1User{})).Get(&users)
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.want)
			})
		}
	})
}

// ---------------------------------------------------------------------------
// C. WhereMorphedTo / OrWhereMorphedTo / WhereNotMorphedTo / OrWhereNotMorphedTo
// ---------------------------------------------------------------------------

func TestWhereMorphedTo_ModelsAndSlices(t *testing.T) {
	withCleanMorphMap(t)

	t.Run("single model pointer and value struct", func(t *testing.T) {
		qPtr := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", &c1Post{ID: 7}).(*OrmBuilder)
		sql, bindings, err := qPtr.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where (("c1_comments"."commentable_type" = ? and "c1_comments"."commentable_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{"c1_posts", uint(7)}, bindings)

		qVal := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", c1Post{ID: 8}).(*OrmBuilder)
		sql, bindings, err = qVal.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where (("c1_comments"."commentable_type" = ? and "c1_comments"."commentable_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{"c1_posts", uint(8)}, bindings)

		qOr := newRelQueryWith(t, &c1Comment{}).Where("id", 1).OrWhereMorphedTo("Commentable", &c1Video{ID: 9}).(*OrmBuilder)
		sql, bindings, err = qOr.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where "id" = ? or (("c1_comments"."commentable_type" = ? and "c1_comments"."commentable_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{1, "c1_videos", uint(9)}, bindings)
	})

	t.Run("homogeneous slices ([]*Model and []Model)", func(t *testing.T) {
		qPtrSlice := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", []*c1Post{{ID: 1}, {ID: 2}}).(*OrmBuilder)
		sql, bindings, err := qPtrSlice.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where (("c1_comments"."commentable_type" = ? and "c1_comments"."commentable_id" in (?, ?)))`,
			sql,
		)
		assert.Equal(t, []any{"c1_posts", uint(1), uint(2)}, bindings)

		qValSlice := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", []c1Post{{ID: 3}, {ID: 4}}).(*OrmBuilder)
		sql, bindings, err = qValSlice.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where (("c1_comments"."commentable_type" = ? and "c1_comments"."commentable_id" in (?, ?)))`,
			sql,
		)
		assert.Equal(t, []any{"c1_posts", uint(3), uint(4)}, bindings)
	})

	t.Run("heterogeneous slice preserves first-seen group order and bindings", func(t *testing.T) {
		q := newRelQueryWith(t, &c1Comment{}).
			WhereMorphedTo("Commentable", []any{&c1Post{ID: 1}, &c1Video{ID: 2}, &c1Post{ID: 3}}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where (("c1_comments"."commentable_type" = ? and "c1_comments"."commentable_id" in (?, ?)) or ("c1_comments"."commentable_type" = ? and "c1_comments"."commentable_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{"c1_posts", uint(1), uint(3), "c1_videos", uint(2)}, bindings)

		// Reversing first-seen order puts c1_videos first.
		qRev := newRelQueryWith(t, &c1Comment{}).
			WhereMorphedTo("Commentable", []any{c1Video{ID: 10}, &c1Post{ID: 20}, &c1Video{ID: 30}}).(*OrmBuilder)
		sql, bindings, err = qRev.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where (("c1_comments"."commentable_type" = ? and "c1_comments"."commentable_id" in (?, ?)) or ("c1_comments"."commentable_type" = ? and "c1_comments"."commentable_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{"c1_videos", uint(10), uint(30), "c1_posts", uint(20)}, bindings)
	})

	t.Run("nil and typed-nil struct pointer emit morph_type is null for WhereMorphedTo and OrWhereMorphedTo", func(t *testing.T) {
		var typedNilPost *c1Post

		for _, target := range []any{nil, typedNilPost} {
			q := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", target).(*OrmBuilder)
			sql, bindings, err := q.compileSelect()
			require.NoError(t, err)
			assert.Equal(t, `select * from "c1_comments" where "c1_comments"."commentable_type" is null`, sql)
			assert.Empty(t, bindings)

			qOr := newRelQueryWith(t, &c1Comment{}).Where("id", 1).OrWhereMorphedTo("Commentable", target).(*OrmBuilder)
			sql, bindings, err = qOr.compileSelect()
			require.NoError(t, err)
			assert.Equal(t, `select * from "c1_comments" where "id" = ? or "c1_comments"."commentable_type" is null`, sql)
			assert.Equal(t, []any{1}, bindings)
		}
	})

	t.Run("WhereNotMorphedTo and OrWhereNotMorphedTo reject nil and typed-nil struct pointer", func(t *testing.T) {
		var typedNilPost *c1Post

		for _, target := range []any{nil, typedNilPost} {
			q := newRelQueryWith(t, &c1Comment{}).WhereNotMorphedTo("Commentable", target).(*OrmBuilder)
			_, _, err := q.compileSelect()
			require.Error(t, err)
			assert.ErrorIs(t, err, errors.OrmWhereMorphedToEmpty)

			qOr := newRelQueryWith(t, &c1Comment{}).Where("id", 1).OrWhereNotMorphedTo("Commentable", target).(*OrmBuilder)
			_, _, err = qOr.compileSelect()
			require.Error(t, err)
			assert.ErrorIs(t, err, errors.OrmWhereMorphedToEmpty)
		}
	})

	t.Run("empty slice and typed-nil slice return OrmWhereMorphedToEmpty", func(t *testing.T) {
		var (
			typedNilPostSlice []*c1Post
			typedNilAnySlice  []any
		)
		emptyTargets := []any{
			[]*c1Post{},
			[]c1Post{},
			[]any{},
			typedNilPostSlice,
			typedNilAnySlice,
			[]*c1Post{nil},
		}

		for _, target := range emptyTargets {
			q := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", target).(*OrmBuilder)
			_, _, err := q.compileSelect()
			require.Error(t, err)
			assert.ErrorIs(t, err, errors.OrmWhereMorphedToEmpty)

			qNot := newRelQueryWith(t, &c1Comment{}).WhereNotMorphedTo("Commentable", target).(*OrmBuilder)
			_, _, err = qNot.compileSelect()
			require.Error(t, err)
			assert.ErrorIs(t, err, errors.OrmWhereMorphedToEmpty)
		}
	})
}

func TestWhereMorphedTo_ClassStringsReflectTypeAndMorphMap(t *testing.T) {
	t.Run("string class or morph type without morphmap", func(t *testing.T) {
		withCleanMorphMap(t)

		q := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", "c1_posts").(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "c1_comments" where "c1_comments"."commentable_type" = ?`, sql)
		assert.Equal(t, []any{"c1_posts"}, bindings)

		qOr := newRelQueryWith(t, &c1Comment{}).Where("id", 1).OrWhereMorphedTo("Commentable", "c1_videos").(*OrmBuilder)
		sql, bindings, err = qOr.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "c1_comments" where "id" = ? or "c1_comments"."commentable_type" = ?`, sql)
		assert.Equal(t, []any{1, "c1_videos"}, bindings)
	})

	t.Run("string mapped alias lookup via morphmap", func(t *testing.T) {
		withCleanMorphMap(t)
		morphmap.Register(map[string]any{
			"post_alias":  &c1Post{},
			"video_alias": &c1Video{},
		})

		postType := reflect.TypeOf(c1Post{})
		fullClassName := postType.PkgPath() + "." + postType.Name()

		for _, arg := range []string{"post_alias", "c1_posts", fullClassName, postType.String()} {
			q := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", arg).(*OrmBuilder)
			sql, bindings, err := q.compileSelect()
			require.NoError(t, err, "arg=%s", arg)
			assert.Equal(t, `select * from "c1_comments" where "c1_comments"."commentable_type" = ?`, sql)
			assert.Equal(t, []any{"post_alias"}, bindings, "arg=%s must resolve to mapped alias", arg)
		}

		// Unregistered raw morph type string passes through unchanged.
		qPassthrough := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", "legacy_type").(*OrmBuilder)
		sql, bindings, err := qPassthrough.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "c1_comments" where "c1_comments"."commentable_type" = ?`, sql)
		assert.Equal(t, []any{"legacy_type"}, bindings)
	})

	t.Run("reflect.Type with and without morphmap", func(t *testing.T) {
		withCleanMorphMap(t)

		// Without morphmap: falls back to table name for both struct and pointer reflect.Type.
		for _, typ := range []reflect.Type{reflect.TypeOf(c1Post{}), reflect.TypeOf(&c1Post{})} {
			q := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", typ).(*OrmBuilder)
			sql, bindings, err := q.compileSelect()
			require.NoError(t, err)
			assert.Equal(t, `select * from "c1_comments" where "c1_comments"."commentable_type" = ?`, sql)
			assert.Equal(t, []any{"c1_posts"}, bindings)
		}

		// With morphmap: resolves to registered alias.
		morphmap.Register(map[string]any{"post_alias": &c1Post{}})
		for _, typ := range []reflect.Type{reflect.TypeOf(c1Post{}), reflect.TypeOf(&c1Post{})} {
			q := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", typ).(*OrmBuilder)
			sql, bindings, err := q.compileSelect()
			require.NoError(t, err)
			assert.Equal(t, `select * from "c1_comments" where "c1_comments"."commentable_type" = ?`, sql)
			assert.Equal(t, []any{"post_alias"}, bindings)
		}
	})

	t.Run("strict morphmap violation error on unmapped model and reflect.Type", func(t *testing.T) {
		withCleanMorphMap(t)
		morphmap.RequireMorphMap()

		qModel := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", &c1Post{ID: 1}).(*OrmBuilder)
		_, _, err := qModel.compileSelect()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.OrmClassMorphViolation)

		qType := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", reflect.TypeOf(c1Post{})).(*OrmBuilder)
		_, _, err = qType.compileSelect()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.OrmClassMorphViolation)

		// Registering the model under strict mode succeeds and uses the alias.
		morphmap.Register(map[string]any{"strict_post": &c1Post{}})

		qMappedModel := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", &c1Post{ID: 4}).(*OrmBuilder)
		sql, bindings, err := qMappedModel.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where (("c1_comments"."commentable_type" = ? and "c1_comments"."commentable_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{"strict_post", uint(4)}, bindings)

		qMappedType := newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", reflect.TypeOf(c1Post{})).(*OrmBuilder)
		sql, bindings, err = qMappedType.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "c1_comments" where "c1_comments"."commentable_type" = ?`, sql)
		assert.Equal(t, []any{"strict_post"}, bindings)
	})
}

func TestWhereMorphedTo_NullSafeOperatorDialects(t *testing.T) {
	withCleanMorphMap(t)

	t.Run("BaseGrammar and PostgreSQL emit is not distinct from with grouped class negation", func(t *testing.T) {
		// Single model form.
		qModel := newRelQueryWith(t, &c1Comment{}).WhereNotMorphedTo("Commentable", &c1Post{ID: 5}).(*OrmBuilder)
		sql, bindings, err := qModel.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where not (("c1_comments"."commentable_type" is not distinct from ? and "c1_comments"."commentable_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{"c1_posts", uint(5)}, bindings)

		// Collection (heterogeneous) form with OrWhereNotMorphedTo.
		qOrColl := newRelQueryWith(t, &c1Comment{}).
			Where("id", 1).
			OrWhereNotMorphedTo("Commentable", []any{&c1Post{ID: 5}, &c1Video{ID: 6}}).(*OrmBuilder)
		sql, bindings, err = qOrColl.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where "id" = ? or not (("c1_comments"."commentable_type" is not distinct from ? and "c1_comments"."commentable_id" in (?)) or ("c1_comments"."commentable_type" is not distinct from ? and "c1_comments"."commentable_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{1, "c1_posts", uint(5), "c1_videos", uint(6)}, bindings)

		// Class string / reflect.Type forms wrap in not (...).
		qClass := newRelQueryWith(t, &c1Comment{}).WhereNotMorphedTo("Commentable", "c1_posts").(*OrmBuilder)
		sql, bindings, err = qClass.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "c1_comments" where not ("c1_comments"."commentable_type" is not distinct from ?)`, sql)
		assert.Equal(t, []any{"c1_posts"}, bindings)

		qOrClass := newRelQueryWith(t, &c1Comment{}).
			Where("id", 1).
			OrWhereNotMorphedTo("Commentable", reflect.TypeOf(c1Video{})).(*OrmBuilder)
		sql, bindings, err = qOrClass.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "c1_comments" where "id" = ? or not ("c1_comments"."commentable_type" is not distinct from ?)`, sql)
		assert.Equal(t, []any{1, "c1_videos"}, bindings)
	})

	t.Run("SQLite, MySQL, and SQL Server emit dialect-specific whereNullSafeEquals for WhereNotMorphedTo", func(t *testing.T) {
		newSQLiteQuery := func() *OrmBuilder {
			return rebindGrammar(newRelQueryWith(t, &c1Comment{}), "sqlite", newC1SQLiteNullSafeGrammar())
		}

		// Single model form (SQLite -> lowercase `is`).
		qModel := newSQLiteQuery().WhereNotMorphedTo("Commentable", &c1Post{ID: 5}).(*OrmBuilder)
		sql, bindings, err := qModel.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where not (("c1_comments"."commentable_type" is ? and "c1_comments"."commentable_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{"c1_posts", uint(5)}, bindings)

		// Collection (heterogeneous) form with OrWhereNotMorphedTo.
		qOrColl := newSQLiteQuery().
			Where("id", 1).
			OrWhereNotMorphedTo("Commentable", []any{&c1Post{ID: 5}, &c1Video{ID: 6}}).(*OrmBuilder)
		sql, bindings, err = qOrColl.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where "id" = ? or not (("c1_comments"."commentable_type" is ? and "c1_comments"."commentable_id" in (?)) or ("c1_comments"."commentable_type" is ? and "c1_comments"."commentable_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{1, "c1_posts", uint(5), "c1_videos", uint(6)}, bindings)

		// Class string / reflect.Type forms.
		qClass := newSQLiteQuery().WhereNotMorphedTo("Commentable", "c1_posts").(*OrmBuilder)
		sql, bindings, err = qClass.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "c1_comments" where not ("c1_comments"."commentable_type" is ?)`, sql)
		assert.Equal(t, []any{"c1_posts"}, bindings)

		qOrClass := newSQLiteQuery().
			Where("id", 1).
			OrWhereNotMorphedTo("Commentable", reflect.TypeOf(c1Video{})).(*OrmBuilder)
		sql, bindings, err = qOrClass.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "c1_comments" where "id" = ? or not ("c1_comments"."commentable_type" is ?)`, sql)
		assert.Equal(t, []any{1, "c1_videos"}, bindings)

		// MySQL -> `<=>`.
		mysqlG := querybuilder.NewBaseGrammar("")
		mysqlG.SetValueWrapper(func(s string) string { return "`" + s + "`" })
		mysqlG.Attach(mysqlG)
		qMySQL := rebindGrammar(newRelQueryWith(t, &c1Comment{}), "mysql", mysqlG).
			WhereNotMorphedTo("Commentable", &c1Post{ID: 5}).(*OrmBuilder)
		sqlMySQL, bindingsMySQL, err := qMySQL.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, "select * from `c1_comments` where not ((`c1_comments`.`commentable_type` <=> ? and `c1_comments`.`commentable_id` in (?)))", sqlMySQL)
		assert.Equal(t, []any{"c1_posts", uint(5)}, bindingsMySQL)

		// SQL Server -> `exists (select [col] intersect select ?)`.
		sqlsrvG := querybuilder.NewBaseGrammar("")
		sqlsrvG.SetValueWrapper(func(s string) string { return "[" + s + "]" })
		sqlsrvG.Attach(sqlsrvG)
		qSQLServer := rebindGrammar(newRelQueryWith(t, &c1Comment{}), "sqlserver", sqlsrvG).
			WhereNotMorphedTo("Commentable", &c1Post{ID: 5}).(*OrmBuilder)
		sqlSrv, bindingsSrv, err := qSQLServer.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, "select * from [c1_comments] where not ((exists (select [c1_comments].[commentable_type] intersect select ?) and [c1_comments].[commentable_id] in (?)))", sqlSrv)
		assert.Equal(t, []any{"c1_posts", uint(5)}, bindingsSrv)
	})
}

func TestWhereMorphedTo_CustomKeysAndErrors(t *testing.T) {
	withCleanMorphMap(t)

	t.Run("custom primary key model with default MorphTo reads primary key", func(t *testing.T) {
		q := newRelQueryWith(t, &c1Comment{}).
			WhereMorphedTo("Commentable", &c1Article{UUID: "uuid-42", Slug: "go-orm"}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where (("c1_comments"."commentable_type" = ? and "c1_comments"."commentable_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{"c1_articles", "uuid-42"}, bindings)
	})

	t.Run("custom primary key model with explicit MorphOwnerKey reads target model primary key (Laravel getKey parity)", func(t *testing.T) {
		q := newRelQueryWith(t, &c1Comment{}).
			WhereMorphedTo("CustomTarget", &c1Article{UUID: "uuid-42", Slug: "go-orm"}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where (("c1_comments"."custom_target_type" = ? and "c1_comments"."custom_target_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{"c1_articles", "uuid-42"}, bindings)
	})

	t.Run("heterogeneous slice with explicit MorphOwnerKey reads each model primary key without failing", func(t *testing.T) {
		q := newRelQueryWith(t, &c1Comment{}).
			WhereMorphedTo("CustomTarget", []any{
				&c1Article{UUID: "uuid-42", Slug: "go-orm"},
				&c1Post{ID: 5},
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where (("c1_comments"."custom_target_type" = ? and "c1_comments"."custom_target_id" in (?)) or ("c1_comments"."custom_target_type" = ? and "c1_comments"."custom_target_id" in (?)))`,
			sql,
		)
		assert.Equal(t, []any{"c1_articles", "uuid-42", "c1_posts", uint(5)}, bindings)
	})

	t.Run("error cases: missing parent, unknown relation, non-MorphTo, invalid slice elements", func(t *testing.T) {
		nonStructInt := 99

		cases := []struct {
			name  string
			build func() *OrmBuilder
			want  error
		}{
			{
				name: "missing parent model",
				build: func() *OrmBuilder {
					return newRelQuery(t).WhereMorphedTo("Commentable", &c1Post{ID: 1}).(*OrmBuilder)
				},
				want: errors.OrmQueryInvalidModel,
			},
			{
				name: "unknown relation",
				build: func() *OrmBuilder {
					return newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("NoSuchRelation", &c1Post{ID: 1}).(*OrmBuilder)
				},
				want: errors.OrmRelationNotFound,
			},
			{
				name: "non-MorphTo relation",
				build: func() *OrmBuilder {
					return newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Post", &c1Post{ID: 1}).(*OrmBuilder)
				},
				want: errors.OrmWhereMorphedToNotMorphTo,
			},
			{
				name: "non-struct element in []any slice (int)",
				build: func() *OrmBuilder {
					return newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", []any{&c1Post{ID: 1}, 42}).(*OrmBuilder)
				},
				want: errors.OrmQueryInvalidModel,
			},
			{
				name: "non-struct pointer element in []any slice (*int)",
				build: func() *OrmBuilder {
					return newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", []any{&c1Post{ID: 1}, &nonStructInt}).(*OrmBuilder)
				},
				want: errors.OrmQueryInvalidModel,
			},
			{
				name: "typed-nil non-struct pointer alone in []any slice ((*int)(nil))",
				build: func() *OrmBuilder {
					return newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", []any{(*int)(nil)}).(*OrmBuilder)
				},
				want: errors.OrmQueryInvalidModel,
			},
			{
				name: "typed-nil non-struct pointer mixed in []any slice",
				build: func() *OrmBuilder {
					return newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", []any{&c1Post{ID: 1}, (*int)(nil)}).(*OrmBuilder)
				},
				want: errors.OrmQueryInvalidModel,
			},
			{
				name: "slice of non-structs ([]int)",
				build: func() *OrmBuilder {
					return newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", []int{1, 2}).(*OrmBuilder)
				},
				want: errors.OrmQueryInvalidModel,
			},
			{
				name: "non-struct reflect.Type",
				build: func() *OrmBuilder {
					return newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", reflect.TypeOf(0)).(*OrmBuilder)
				},
				want: errors.OrmQueryInvalidModel,
			},
			{
				name: "non-struct scalar argument",
				build: func() *OrmBuilder {
					return newRelQueryWith(t, &c1Comment{}).WhereMorphedTo("Commentable", 123).(*OrmBuilder)
				},
				want: errors.OrmQueryInvalidModel,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, _, err := tc.build().compileSelect()
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.want)
			})
		}
	})
}

// ---------------------------------------------------------------------------
// D. WithoutTrashed Interaction Checks
// ---------------------------------------------------------------------------

func TestWithoutTrashed_C1Interactions(t *testing.T) {
	t.Run("WithoutTrashed inside WhereHas callback after WithTrashed preserves single is null at call position", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.Where("category", "tech").WithTrashed().WithoutTrashed().Where("views", ">", 10)
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where exists (select * from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "category" = ? and "c1_posts"."deleted_at" is null and "views" > ?) and "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{"tech", 10}, bindings)
	})

	t.Run("WithoutTrashed inside WithCount callback after WithTrashed", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).
			WithCount(contractsorm.RelationCount{
				Name: "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.WithTrashed().WithoutTrashed().Where("category", "go")
				},
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_users".*, (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null and "category" = ?) as "posts_count" from "c1_users" where "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{"go"}, bindings)
	})

	t.Run("WithoutTrashed inside WithExists (WithAggregate exists) callback after WithTrashed", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).
			WithAggregate("Posts", "*", "exists", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().WithoutTrashed().Where("views", ">", 5)
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_users".*, exists(select * from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null and "views" > ?) as "posts_exists" from "c1_users" where "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{5}, bindings)
	})

	t.Run("WithoutTrashed inside SelectSub ORM Query argument keeps subquery unmutated", func(t *testing.T) {
		sub := newRelQueryWith(t, &c1Post{}).
			Select("title").
			Where("category", "news").
			WithTrashed().
			WithoutTrashed().
			Where("views", ">", 20).(*OrmBuilder)

		outer := newRelQueryWith(t, &c1User{}).
			Select("id").
			SelectSub(sub, "latest_news").(*OrmBuilder)

		sql, bindings, err := outer.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "id", (select "title" from "c1_posts" where "category" = ? and "c1_posts"."deleted_at" is null and "views" > ?) as "latest_news" from "c1_users" where "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{"news", 20}, bindings)
		assert.False(t, sub.scopesApplied)
	})

	t.Run("WithoutTrashed inside SelectSub closure argument preserves call position without duplicate deleted_at", func(t *testing.T) {
		outer := newRelQueryWith(t, &c1User{}).WithTrashed().
			Select("id").
			SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.Model(&c1Post{}).
					Select("title").
					Where("category", "tech").
					WithTrashed().
					WithoutTrashed().
					Where("views", ">", 5)
			}, "tech_title").(*OrmBuilder)

		sql, bindings, err := outer.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "id", (select "title" from "c1_posts" where "category" = ? and "c1_posts"."deleted_at" is null and "views" > ?) as "tech_title" from "c1_users"`,
			sql,
		)
		assert.Equal(t, []any{"tech", 5}, bindings)
	})
}

// ---------------------------------------------------------------------------
// E. Phase 3 Review Remediation Regression Tests
// ---------------------------------------------------------------------------

type c1PlainUser struct {
	ID   uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Name string `gorm:"column:name"`
}

func (c1PlainUser) TableName() string { return "plain_users" }

func (c1PlainUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{
			Related:    &c1Post{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
	}
}

type c1TypedNilUnwrapper struct {
	contractsorm.EngineQuery
	inner contractsorm.EngineQuery
}

func (u *c1TypedNilUnwrapper) UnwrapBuilder() contractsorm.EngineQuery {
	return u.inner
}

func TestRemediation_NestedTrashedDoesNotBypassMissingWhereGuard(t *testing.T) {
	t.Run("compileForceDelete refuses nested WithoutTrashed and OnlyTrashed on non-soft-delete model", func(t *testing.T) {
		qWithout := newRelQueryWith(t, &c1PlainUser{}).
			Where(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.WithoutTrashed()
			}).(*OrmBuilder)
		_, _, err := qWithout.compileForceDelete()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.OrmMissingWhereClause)

		qOnly := newRelQueryWith(t, &c1PlainUser{}).
			Where(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.OnlyTrashed()
			}).(*OrmBuilder)
		_, _, err = qOnly.compileForceDelete()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.OrmMissingWhereClause)
	})

	t.Run("compileDelete and compileUpdate refuse mounted scope with nested WithoutTrashed on non-soft-delete model", func(t *testing.T) {
		q := newRelQueryWith(t, &c1PlainUser{}).
			ApplyScope("s", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
				return s.Where(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.WithoutTrashed()
				})
			}).(*OrmBuilder)

		_, _, err := q.compileDelete()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.OrmMissingWhereClause)

		_, _, err = q.compileUpdate(map[string]any{"name": "x"})
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.OrmMissingWhereClause)
	})

	t.Run("nested WhereHas still satisfies missing-WHERE guard on compileForceDelete", func(t *testing.T) {
		q := newRelQueryWith(t, &c1PlainUser{}).
			Where(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.WhereHas("Posts")
			}).(*OrmBuilder)

		sql, bindings, err := q.compileForceDelete()
		require.NoError(t, err)
		assert.Equal(t,
			`delete from "plain_users" where (exists (select * from "c1_posts" where "plain_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null))`,
			sql,
		)
		assert.Empty(t, bindings)
	})
}

func TestRemediation_WhereHasCountComparisonPreservesCallbackSelects(t *testing.T) {
	t.Run("WhereHas >= 2 with WithCount and Having", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithCount("Comments").Having("comments_count", ">", 1)
			}, ">=", 2).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where (select count(*), (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id") as "comments_count" from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null having "comments_count" > ?) >= 2 and "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{1}, bindings)
	})

	t.Run("WhereHas >= 2 with SelectSub and bindings plus Having", func(t *testing.T) {
		sub := newRelQueryWith(t, &c1Comment{}).SelectRaw("count(*)").Where("body", "like", "%x%")
		q := newRelQueryWith(t, &c1User{}).
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.SelectSub(sub, "cc").Having("cc", ">", 1)
			}, ">=", 2).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where (select count(*), (select count(*) from "c1_comments" where "body" like ?) as "cc" from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null having "cc" > ?) >= 2 and "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{"%x%", 1}, bindings)
	})

	t.Run("WhereHas >= 2 with explicit Select replaces count(*)", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.Select("title").Where("views", ">", 5)
			}, ">=", 2).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where (select "title" from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "views" > ? and "c1_posts"."deleted_at" is null) >= 2 and "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{5}, bindings)
	})

	t.Run("WhereHas >= 2 with Select(*) replaces count(*)", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.Select("*")
			}, ">=", 2).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where (select * from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) >= 2 and "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("WhereHas >= 2 with SelectRaw appends alongside count(*)", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.SelectRaw("count(distinct category)")
			}, ">=", 2).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where (select count(*), count(distinct category) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) >= 2 and "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("WhereHasMorph >= 2 preserves callback SelectSub and bindings", func(t *testing.T) {
		withCleanMorphMap(t)
		sub := newRelQueryWith(t, &c1Comment{}).SelectRaw("count(*)").Where("body", "like", "%z%")
		q := newRelQueryWith(t, &c1Comment{}).
			WhereHasMorph("Commentable", []any{&c1Post{}}, func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.SelectSub(sub, "cc").Having("cc", ">", 1)
			}, ">=", 2).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_comments" where (("c1_comments"."commentable_type" = ? and (select count(*), (select count(*) from "c1_comments" where "body" like ?) as "cc" from "c1_posts" where "c1_comments"."commentable_id" = "c1_posts"."id" and "c1_posts"."deleted_at" is null having "cc" > ?) >= 2))`,
			sql,
		)
		assert.Equal(t, []any{"c1_posts", "%z%", 1}, bindings)
	})
}

func TestRemediation_WithCountAndSelectSubOrderAndWildcard(t *testing.T) {
	t.Run("WithCount followed by SelectSub keeps table.* and preserves column/binding order", func(t *testing.T) {
		subPost := newRelQueryWith(t, &c1Post{}).Select("title").Where("category", "tech").Limit(1)
		q := newRelQueryWith(t, &c1User{}).
			WithCount(contractsorm.RelationCount{
				Name: "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.Where("views", ">", 5)
				},
			}).
			SelectSub(subPost, "s").(*OrmBuilder)

		wantSQL := `select "c1_users".*, (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "views" > ? and "c1_posts"."deleted_at" is null) as "posts_count", (select "title" from "c1_posts" where "category" = ? and "c1_posts"."deleted_at" is null limit 1) as "s" from "c1_users" where "c1_users"."deleted_at" is null`
		wantBindings := []any{5, "tech"}

		for attempt := range 2 {
			sql, bindings, err := q.compileSelect()
			require.NoError(t, err, "attempt %d", attempt+1)
			assert.Equal(t, wantSQL, sql)
			assert.Equal(t, wantBindings, bindings)
		}
	})

	t.Run("Select followed by WithCount followed by SelectSub preserves order", func(t *testing.T) {
		subPost := newRelQueryWith(t, &c1Post{}).Select("title").Where("category", "tech").Limit(1)
		q := newRelQueryWith(t, &c1User{}).
			Select("id").
			WithCount(contractsorm.RelationCount{
				Name: "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.Where("views", ">", 5)
				},
			}).
			SelectSub(subPost, "s").(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "id", (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "views" > ? and "c1_posts"."deleted_at" is null) as "posts_count", (select "title" from "c1_posts" where "category" = ? and "c1_posts"."deleted_at" is null limit 1) as "s" from "c1_users" where "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{5, "tech"}, bindings)
	})

	t.Run("SelectSub followed by WithCount omits table.* and preserves order", func(t *testing.T) {
		subPost := newRelQueryWith(t, &c1Post{}).Select("title").Where("category", "tech").Limit(1)
		q := newRelQueryWith(t, &c1User{}).
			SelectSub(subPost, "s").
			WithCount(contractsorm.RelationCount{
				Name: "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.Where("views", ">", 5)
				},
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select (select "title" from "c1_posts" where "category" = ? and "c1_posts"."deleted_at" is null limit 1) as "s", (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "views" > ? and "c1_posts"."deleted_at" is null) as "posts_count" from "c1_users" where "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{"tech", 5}, bindings)
	})

	t.Run("WhereHas callback WithCount followed by SelectSub preserves order and bindings", func(t *testing.T) {
		subComment := newRelQueryWith(t, &c1Comment{}).Select("body").Where("body", "s_bind").Limit(1)
		q := newRelQueryWith(t, &c1User{}).
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.
					WithCount(contractsorm.RelationCount{
						Name: "Comments",
						Callback: func(c contractsorm.EngineQuery) contractsorm.EngineQuery {
							return c.Where("body", "c_bind")
						},
					}).
					SelectSub(subComment, "v_body")
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where exists (select *, (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id" and "body" = ?) as "comments_count", (select "body" from "c1_comments" where "body" = ? limit 1) as "v_body" from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) and "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{"c_bind", "s_bind"}, bindings)
	})
}

func TestRemediation_RelationCallbacksPreserveDistinctAndMountedScopeSelectSubs(t *testing.T) {
	t.Run("Distinct inside WhereHas, WhereHas >= 2, and WithCount", func(t *testing.T) {
		q1 := newRelQueryWith(t, &c1User{}).
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.Select("id").Distinct()
			}).(*OrmBuilder)
		sql, bindings, err := q1.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where exists (select distinct "id" from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) and "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Empty(t, bindings)

		q2 := newRelQueryWith(t, &c1User{}).
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.Distinct()
			}).(*OrmBuilder)
		sql, _, err = q2.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where exists (select distinct * from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) and "c1_users"."deleted_at" is null`,
			sql,
		)

		q3 := newRelQueryWith(t, &c1User{}).
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.Distinct()
			}, ">=", 2).(*OrmBuilder)
		sql, _, err = q3.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where (select distinct count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) >= 2 and "c1_users"."deleted_at" is null`,
			sql,
		)

		q4 := newRelQueryWith(t, &c1User{}).
			WithCount(contractsorm.RelationCount{
				Name: "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.Select("category").Distinct()
				},
			}).(*OrmBuilder)
		sql, _, err = q4.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_users".*, (select distinct "category" from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) as "posts_count" from "c1_users" where "c1_users"."deleted_at" is null`,
			sql,
		)

		q5 := newRelQueryWith(t, &c1User{}).
			WithCount(contractsorm.RelationCount{
				Name: "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.Distinct()
				},
			}).(*OrmBuilder)
		sql, _, err = q5.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_users".*, (select distinct count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) as "posts_count" from "c1_users" where "c1_users"."deleted_at" is null`,
			sql,
		)
	})

	t.Run("mounted scope inside WhereHas compiles WithCount eagerly (EXISTS and count >= 2)", func(t *testing.T) {
		qExists := newRelQueryWith(t, &c1User{}).
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.ApplyScope("wc", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.WithCount("Comments")
				})
			}).(*OrmBuilder)

		sql, bindings, err := qExists.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where exists (select *, (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id") as "comments_count" from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) and "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Empty(t, bindings)

		qCount := newRelQueryWith(t, &c1User{}).
			WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.ApplyScope("wc", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.WithCount("Comments")
				})
			}, ">=", 2).(*OrmBuilder)

		sql, bindings, err = qCount.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" where (select count(*), (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id") as "comments_count" from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) >= 2 and "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Empty(t, bindings)
	})
}

func TestRemediation_JoinCallbackDeferredWheresClonesAndNilGuard(t *testing.T) {
	t.Run("join callback resolves deferred WithoutTrashed and WhereHas without leaking markers", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).
			Join("c1_posts", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
				return j.Model(&c1Post{}).
					WhereColumn("c1_posts.user_id", "c1_users.id").
					WithoutTrashed().
					WhereHas("Comments", func(c contractsorm.EngineQuery) contractsorm.EngineQuery {
						return c.Where("body", "hi")
					})
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" inner join "c1_posts" on "c1_posts"."user_id" = "c1_users"."id" and "c1_posts"."deleted_at" is null and exists (select * from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id" and "body" = ?) where "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{"hi"}, bindings)
	})

	t.Run("join callback returning Clone preserves ON clauses for ORM and native query builders", func(t *testing.T) {
		qORM := newRelQueryWith(t, &c1User{}).
			Join("c1_posts", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
				return j.(*OrmBuilder).Clone().WhereColumn("c1_posts.user_id", "c1_users.id").Where("c1_posts.views", ">", 3)
			}).(*OrmBuilder)

		sql, bindings, err := qORM.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" inner join "c1_posts" on "c1_posts"."user_id" = "c1_users"."id" and "c1_posts"."views" > ? where "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{3}, bindings)

		qNative := newRelQueryWith(t, &c1User{}).
			Join("c1_posts", func(j *querybuilder.Builder) *querybuilder.Builder {
				return j.Clone().WhereColumn("c1_posts.user_id", "=", "c1_users.id", core.BooleanAnd).Where("c1_posts.views", ">", 7)
			}).(*OrmBuilder)

		sql, bindings, err = qNative.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "c1_users" inner join "c1_posts" on "c1_posts"."user_id" = "c1_users"."id" and "c1_posts"."views" > ? where "c1_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{7}, bindings)
	})

	t.Run("join callback returning uninitialized OrmBuilder does not panic and records error", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).
			Join("c1_posts", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
				return &OrmBuilder{}
			}).(*OrmBuilder)

		_, _, err := q.compileSelect()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)
	})
}

func TestRemediation_TypedNilUnwrapperDoesNotPanic(t *testing.T) {
	var nilWrapper *c1TypedNilUnwrapper
	built, ok := ormBuilderOf(nilWrapper)
	assert.False(t, ok)
	assert.Nil(t, built)

	var nilOrm *OrmBuilder
	built, ok = ormBuilderOf(nilOrm)
	assert.False(t, ok)
	assert.Nil(t, built)

	q := newRelQueryWith(t, &c1User{}).
		WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
			rel.Where("views", ">", 2)
			return nilWrapper
		}).(*OrmBuilder)

	sql, bindings, err := q.compileSelect()
	require.NoError(t, err)
	assert.Equal(t,
		`select * from "c1_users" where exists (select * from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "views" > ? and "c1_posts"."deleted_at" is null) and "c1_users"."deleted_at" is null`,
		sql,
	)
	assert.Equal(t, []any{2}, bindings)
}

// ---------------------------------------------------------------------------
// Eager 1:1 Laravel WithAggregate Parity Tests
// ---------------------------------------------------------------------------

type c1SelfNode struct {
	ID       uint          `gorm:"column:id;primaryKey;autoIncrement"`
	ParentID uint          `gorm:"column:parent_id"`
	Children []*c1SelfNode `gorm:"-"`
}

func (c1SelfNode) TableName() string { return "c1_self_nodes" }

func (c1SelfNode) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Children": contractsorm.HasMany{
			Related:    &c1SelfNode{},
			ForeignKey: "parent_id",
			LocalKey:   "id",
		},
	}
}

type c1OfmUser struct {
	ID         uint    `gorm:"column:id;primaryKey;autoIncrement"`
	LatestPost *c1Post `gorm:"-"`
}

func (c1OfmUser) TableName() string { return "c1_ofm_users" }

func (c1OfmUser) Relations() map[string]contractsorm.Relation {
	scopeWithCount := func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.WithCount(contractsorm.RelationCount{
			Name:  "Comments",
			Alias: "sc_count",
			Callback: func(c contractsorm.EngineQuery) contractsorm.EngineQuery {
				return c.Where("id", ">", 20)
			},
		})
	}
	closureSelectAndCount := func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.SelectRaw("? as marker", 9).
			WithCount(contractsorm.RelationCount{
				Name:  "Comments",
				Alias: "fc",
				Callback: func(c contractsorm.EngineQuery) contractsorm.EngineQuery {
					return c.Where("id", ">", 10)
				},
			}).
			Having("fc", ">", 0)
	}
	return map[string]contractsorm.Relation{
		"LatestPost": contractsorm.HasOne{
			Related:    &c1Post{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("sc", scopeWithCount).OfMany("id", "max", closureSelectAndCount)
			},
		},
		"LatestMultiPost": contractsorm.HasOne{
			Related:    &c1Post{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("sc", scopeWithCount).OfManyColumns([]contractsorm.OfManyColumn{
					{Column: "views", Aggregate: "max"},
					{Column: "id", Aggregate: "max"},
				}, closureSelectAndCount)
			},
		},
		"LatestSelectOverride": contractsorm.HasOne{
			Related:    &c1Post{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OfMany("id", "max", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.Select("title").WithCount("Comments")
				})
			},
		},
	}
}

func TestWithAggregate_EagerLaravelParity(t *testing.T) {
	t.Run("WithCount eagerly populates Columns and Select clears columns and select bindings", func(t *testing.T) {
		q := newRelQueryWith(t, &c1User{}).WithTrashed().
			WithCount(contractsorm.RelationCount{
				Name: "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.WithTrashed().Where("views", ">", 5)
				},
			}).(*OrmBuilder)

		cols := q.query.State().Columns
		require.Len(t, cols, 2)
		assert.Equal(t, "c1_users.*", cols[0])
		expr, ok := cols[1].(querybuilder.Expression)
		require.True(t, ok, "aggregate subselect should be a compiled querybuilder.Expression")
		assert.Equal(t, `(select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "views" > ?) as "posts_count"`, expr.Value)
		assert.Equal(t, []any{5}, q.query.State().Bindings["select"])

		// Select replaces both the columns and the select bindings immediately (Laravel select()).
		q.Select("id")
		assert.Equal(t, []any{"id"}, q.query.State().Columns)
		assert.Empty(t, q.query.State().Bindings["select"])

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select "id" from "c1_users"`, sql)
		assert.Empty(t, bindings)
	})

	t.Run("WithCount AddSelect SelectSub SelectRaw in any interleaving order", func(t *testing.T) {
		// Order 1: WithCount -> AddSelect -> SelectSub -> SelectRaw
		q1 := newRelQueryWith(t, &c1User{}).WithTrashed().(*OrmBuilder)
		q1.WithCount(contractsorm.RelationCount{
			Name:  "Posts",
			Alias: "p_cnt",
			Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().Where("category", "a")
			},
		})
		q1.query.AddSelect("name")
		q1.SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sub.Table("c1_posts").Select("title").Where("category", "b")
		}, "sub_title")
		q1.SelectRaw("? as tag", "c")

		sql1, bindings1, err := q1.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_users".*, (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "category" = ?) as "p_cnt", "name", (select "title" from "c1_posts" where "category" = ?) as "sub_title", ? as tag from "c1_users"`,
			sql1,
		)
		assert.Equal(t, []any{"a", "b", "c"}, bindings1)

		// Order 2: SelectRaw -> WithCount -> SelectSub -> AddSelect
		q2 := newRelQueryWith(t, &c1User{}).WithTrashed().(*OrmBuilder)
		q2.SelectRaw("? as tag", "x")
		q2.WithCount(contractsorm.RelationCount{
			Name:  "Posts",
			Alias: "p_cnt",
			Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().Where("category", "y")
			},
		})
		q2.SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sub.Table("c1_posts").Select("title").Where("category", "z")
		}, "sub_title")
		q2.query.AddSelect("id")

		sql2, bindings2, err := q2.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select ? as tag, (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "category" = ?) as "p_cnt", (select "title" from "c1_posts" where "category" = ?) as "sub_title", "id" from "c1_users"`,
			sql2,
		)
		assert.Equal(t, []any{"x", "y", "z"}, bindings2)

		// Order 3: SelectSub -> AddSelect -> SelectRaw -> WithExists -> WithCount
		q3 := newRelQueryWith(t, &c1User{}).WithTrashed().(*OrmBuilder)
		q3.SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sub.Table("c1_posts").Select("title").Where("category", "m")
		}, "sub_title")
		q3.query.AddSelect("id")
		q3.SelectRaw("? as tag", "n")
		q3.WithExists("Posts")
		q3.WithCount(contractsorm.RelationCount{
			Name:  "Posts",
			Alias: "p_cnt",
			Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().Where("category", "o")
			},
		})

		sql3, bindings3, err := q3.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select (select "title" from "c1_posts" where "category" = ?) as "sub_title", "id", ? as tag, exists(select * from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) as "posts_exists", (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "category" = ?) as "p_cnt" from "c1_users"`,
			sql3,
		)
		assert.Equal(t, []any{"m", "n", "o"}, bindings3)
	})

	t.Run("WithCount plus Clone independence", func(t *testing.T) {
		base := newRelQueryWith(t, &c1User{}).WithTrashed().
			WithCount(contractsorm.RelationCount{
				Name:  "Posts",
				Alias: "base_count",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.WithTrashed().Where("views", ">", 1)
				},
			}).(*OrmBuilder)

		branchA := base.Clone().(*OrmBuilder)
		branchA.WithCount(contractsorm.RelationCount{
			Name:  "Posts",
			Alias: "branch_a_count",
			Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.WithTrashed().Where("views", ">", 10)
			},
		})

		branchB := base.Clone().(*OrmBuilder)
		branchB.Select("id")

		sqlBase, bindingsBase, err := base.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select "c1_users".*, (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "views" > ?) as "base_count" from "c1_users"`, sqlBase)
		assert.Equal(t, []any{1}, bindingsBase)

		sqlA, bindingsA, err := branchA.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select "c1_users".*, (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "views" > ?) as "base_count", (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "views" > ?) as "branch_a_count" from "c1_users"`, sqlA)
		assert.Equal(t, []any{1, 10}, bindingsA)

		sqlB, bindingsB, err := branchB.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select "id" from "c1_users"`, sqlB)
		assert.Empty(t, bindingsB)
	})

	t.Run("WithCount on self-relation compiled twice keeps identical SQL and alias", func(t *testing.T) {
		q := newRelQueryWith(t, &c1SelfNode{}).WithCount("Children").(*OrmBuilder)

		sql1, bindings1, err := q.compileSelect()
		require.NoError(t, err)
		sql2, bindings2, err := q.compileSelect()
		require.NoError(t, err)

		assert.Equal(t, sql1, sql2, "repeated compilation must keep the exact same laravel_reserved_N alias")
		assert.Equal(t, bindings1, bindings2)
		assert.Contains(t, sql1, `from "c1_self_nodes" as "laravel_reserved_`)
		assert.Contains(t, sql1, `as "children_count" from "c1_self_nodes"`)
	})

	t.Run("WithCount with custom Table plus Model qualifies outer select and parent correlation", func(t *testing.T) {
		qCustom := newRelQuery(t).Table("custom_users").Model(&c1User{}).WithTrashed().WithCount("Posts").(*OrmBuilder)
		sqlCustom, bindingsCustom, err := qCustom.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "custom_users".*, (select count(*) from "c1_posts" where "custom_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) as "posts_count" from "custom_users"`,
			sqlCustom,
		)
		assert.Empty(t, bindingsCustom)

		qAlias := newRelQuery(t).Table("c1_users as u").Model(&c1User{}).WithTrashed().WithCount("Posts").(*OrmBuilder)
		sqlAlias, bindingsAlias, err := qAlias.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "u".*, (select count(*) from "c1_posts" where "u"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) as "posts_count" from "c1_users" as "u"`,
			sqlAlias,
		)
		assert.Empty(t, bindingsAlias)

		// Table prefix applies once to table.* and inner tables, never to the aggregate alias.
		qPrefixed := newRelQuery(t)
		qPrefixed.queryGrammar = querybuilder.NewBaseGrammar("pre_")
		qPrefixed.query = querybuilder.NewBuilder(qPrefixed.queryGrammar)
		qPrefixed.Table("custom_users").Model(&c1User{}).WithTrashed().WithCount("Posts").WithExists("Posts")
		sqlPrefixed, bindingsPrefixed, err := qPrefixed.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "pre_custom_users".*, (select count(*) from "pre_c1_posts" where "pre_custom_users"."id" = "pre_c1_posts"."user_id" and "pre_c1_posts"."deleted_at" is null) as "posts_count", exists(select * from "pre_c1_posts" where "pre_custom_users"."id" = "pre_c1_posts"."user_id" and "pre_c1_posts"."deleted_at" is null) as "posts_exists" from "pre_custom_users"`,
			sqlPrefixed,
		)
		assert.Empty(t, bindingsPrefixed)
	})

	t.Run("WithCount and WithExists preserve the first error in multi-call chains", func(t *testing.T) {
		qCount := newRelQueryWith(t, &c1User{}).WithCount("Missing", "Posts").(*OrmBuilder)
		require.Error(t, qCount.err())
		assert.ErrorIs(t, qCount.err(), errors.OrmRelationNotFound)
		assert.ErrorContains(t, qCount.err(), "Missing")
		assert.Empty(t, qCount.query.State().Columns)
		_, _, err := qCount.compileSelect()
		assert.ErrorIs(t, err, errors.OrmRelationNotFound)

		qCountBadSecond := newRelQueryWith(t, &c1User{}).WithCount("Missing", 123).(*OrmBuilder)
		assert.ErrorIs(t, qCountBadSecond.err(), errors.OrmRelationNotFound)

		qExists := newRelQueryWith(t, &c1User{}).WithExists("Missing", "Posts").(*OrmBuilder)
		require.Error(t, qExists.err())
		assert.ErrorIs(t, qExists.err(), errors.OrmRelationNotFound)
		assert.ErrorContains(t, qExists.err(), "Missing")
		assert.Empty(t, qExists.query.State().Columns)
	})

	t.Run("WithCount without Model returns OrmQueryEmptyRelation", func(t *testing.T) {
		q := newRelQuery(t).WithCount("Posts").(*OrmBuilder)
		require.Error(t, q.err())
		assert.ErrorIs(t, q.err(), errors.OrmQueryEmptyRelation)
		assert.Empty(t, q.query.State().Columns)

		_, _, err := q.compileSelect()
		assert.ErrorIs(t, err, errors.OrmQueryEmptyRelation)
	})

	t.Run("WithCount followed by Count compiles count(*) and keeps having derived-table selects", func(t *testing.T) {
		qPlain := newRelQueryWith(t, &c1User{}).WithTrashed().WithCount("Posts").(*OrmBuilder)
		sqlPlain, bindingsPlain, err := qPlain.compileAggregate("count", countColumns(qPlain))
		require.NoError(t, err)
		assert.Equal(t, `select count(*) as aggregate from "c1_users"`, sqlPlain)
		assert.Empty(t, bindingsPlain)

		qHaving := newRelQueryWith(t, &c1User{}).WithTrashed().WithCount("Posts").GroupBy("id").Having("posts_count", ">", 0).(*OrmBuilder)
		sqlHaving, bindingsHaving, err := qHaving.compileAggregate("count", countColumns(qHaving))
		require.NoError(t, err)
		assert.Equal(t,
			`select count(*) as aggregate from (select "c1_users".*, (select count(*) from "c1_posts" where "c1_users"."id" = "c1_posts"."user_id" and "c1_posts"."deleted_at" is null) as "posts_count" from "c1_users" group by "id" having "posts_count" > ?) as "temp_table"`,
			sqlHaving,
		)
		assert.Equal(t, []any{0}, bindingsHaving)
	})

	t.Run("OfMany closure combining SelectRaw plus WithCount plus mounted scope WithCount preserves column and binding order", func(t *testing.T) {
		rel, ok := ormBuilderOf(newRelQueryWith(t, &c1OfmUser{}).Related(&c1OfmUser{ID: 7}, "LatestPost"))
		require.True(t, ok)
		sql, bindings, err := rel.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_posts".*, (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id" and "id" > ?) as "sc_count" from "c1_posts" inner join (select max("c1_posts"."id") as "id_aggregate", "c1_posts"."user_id", ? as marker, (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id" and "id" > ?) as "fc", (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id" and "id" > ?) as "sc_count" from "c1_posts" where "c1_posts"."user_id" = ? and "c1_posts"."user_id" is not null and "c1_posts"."deleted_at" is null group by "c1_posts"."user_id" having "fc" > ?) as "latest_post" on "latest_post"."id_aggregate" = "c1_posts"."id" and "latest_post"."user_id" = "c1_posts"."user_id" where "c1_posts"."user_id" = ? and "c1_posts"."user_id" is not null and "c1_posts"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{20, 9, 10, 20, uint(7), 0, uint(7)}, bindings)

		// Multi-level OfManyColumns keeps both levels' closure and mounted-scope select columns and bindings in order.
		relMulti, ok := ormBuilderOf(newRelQueryWith(t, &c1OfmUser{}).Related(&c1OfmUser{ID: 7}, "LatestMultiPost"))
		require.True(t, ok)
		sqlMulti, bindingsMulti, err := relMulti.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_posts".*, (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id" and "id" > ?) as "sc_count" from "c1_posts" inner join (select max("c1_posts"."id") as "id_aggregate", min("c1_posts"."views") as "views_aggregate", "c1_posts"."user_id", ? as marker, (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id" and "id" > ?) as "fc", (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id" and "id" > ?) as "sc_count" from "c1_posts" inner join (select max("c1_posts"."views") as "views_aggregate", "c1_posts"."user_id", ? as marker, (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id" and "id" > ?) as "fc", (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id" and "id" > ?) as "sc_count" from "c1_posts" where "c1_posts"."user_id" = ? and "c1_posts"."user_id" is not null and "c1_posts"."deleted_at" is null group by "c1_posts"."user_id" having "fc" > ?) as "latest_multi_post" on "latest_multi_post"."views_aggregate" = "c1_posts"."views" and "latest_multi_post"."user_id" = "c1_posts"."user_id" where "c1_posts"."deleted_at" is null group by "c1_posts"."user_id" having "fc" > ?) as "latest_multi_post" on "latest_multi_post"."id_aggregate" = "c1_posts"."id" and "latest_multi_post"."views_aggregate" = "c1_posts"."views" and "latest_multi_post"."user_id" = "c1_posts"."user_id" where "c1_posts"."user_id" = ? and "c1_posts"."user_id" is not null and "c1_posts"."deleted_at" is null`,
			sqlMulti,
		)
		assert.Equal(t, []any{20, 9, 10, 20, 9, 10, 20, uint(7), 0, 0, uint(7)}, bindingsMulti)

		// OfMany closure calling Select replaces seeded columns, and subsequent WithCount appends without re-injecting table.*.
		relOverride, ok := ormBuilderOf(newRelQueryWith(t, &c1OfmUser{}).Related(&c1OfmUser{ID: 7}, "LatestSelectOverride"))
		require.True(t, ok)
		sqlOverride, bindingsOverride, err := relOverride.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "c1_posts".* from "c1_posts" inner join (select "title", (select count(*) from "c1_comments" where "c1_posts"."id" = "c1_comments"."post_id") as "comments_count" from "c1_posts" where "c1_posts"."user_id" = ? and "c1_posts"."user_id" is not null and "c1_posts"."deleted_at" is null group by "c1_posts"."user_id") as "latest_select_override" on "latest_select_override"."id_aggregate" = "c1_posts"."id" and "latest_select_override"."user_id" = "c1_posts"."user_id" where "c1_posts"."user_id" = ? and "c1_posts"."user_id" is not null and "c1_posts"."deleted_at" is null`,
			sqlOverride,
		)
		assert.Equal(t, []any{uint(7), uint(7)}, bindingsOverride)
	})
}
