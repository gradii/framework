package gorm

import (
	"reflect"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/gorm/relations"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/errors"
	mockslog "github.com/gradii/framework/mocks/log"
)

// ---------------------------------------------------------------------------
// Local models for WithAggregate remediation regression tests
// ---------------------------------------------------------------------------

type remTag struct {
	ID     uint `gorm:"column:id;primaryKey"`
	PostID uint `gorm:"column:post_id"`
}

func (remTag) TableName() string { return "rem_tags" }

type remPost struct {
	databaseorm.SoftDeletes

	ID     uint      `gorm:"column:id;primaryKey"`
	UserID uint      `gorm:"column:user_id"`
	Title  string    `gorm:"column:title"`
	Views  int       `gorm:"column:views"`
	Tags   []*remTag `gorm:"-"`
}

func (remPost) TableName() string { return "rem_posts" }

func (remPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Tags": contractsorm.HasMany{
			Related:    &remTag{},
			ForeignKey: "post_id",
			LocalKey:   "id",
		},
	}
}

type remPostNoSD struct {
	ID     uint      `gorm:"column:id;primaryKey"`
	UserID uint      `gorm:"column:user_id"`
	Title  string    `gorm:"column:title"`
	Tags   []*remTag `gorm:"-"`
}

func (remPostNoSD) TableName() string { return "rem_posts" }

func (remPostNoSD) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Tags": contractsorm.HasMany{
			Related:    &remTag{},
			ForeignKey: "post_id",
			LocalKey:   "id",
		},
	}
}

type remUser struct {
	ID             uint           `gorm:"column:id;primaryKey"`
	Email          string         `gorm:"column:email"`
	Posts          []*remPostNoSD `gorm:"-"`
	PostsSD        []*remPost     `gorm:"-"`
	PostsWithCount []*remPostNoSD `gorm:"-"`
	PostsStar      []*remPostNoSD `gorm:"-"`
	RolesWithCount []*remPostNoSD `gorm:"-"`
}

func (remUser) TableName() string { return "rem_users" }

func (remUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{
			Related:    &remPostNoSD{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
		"PostsSD": contractsorm.HasMany{
			Related:    &remPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
		"PostsWithCount": contractsorm.HasMany{
			Related:    &remPostNoSD{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.WithCount(contractsorm.RelationCount{
					Name: "Tags",
					Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Where("id", ">", 3)
					},
				})
			},
		},
		"PostsStar": contractsorm.HasMany{
			Related:    &remPostNoSD{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("star", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.Select("*")
				})
			},
		},
		"RolesWithCount": contractsorm.Many2Many{
			Related:         &remPostNoSD{},
			Table:           "rem_user_posts",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "post_id",
			ParentKey:       "id",
			RelatedKey:      "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.WithCount(contractsorm.RelationCount{
					Name: "Tags",
					Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Where("id", ">", 3)
					},
				})
			},
		},
	}
}

type remMorphComment struct {
	ID                            uint   `gorm:"column:id;primaryKey"`
	CommentableType               string `gorm:"column:commentable_type"`
	CommentableID                 uint   `gorm:"column:commentable_id"`
	Commentable                   any    `gorm:"-"`
	CommentableOnQuerySelect      any    `gorm:"-"`
	CommentableBoundCount         any    `gorm:"-"`
	CommentableOnQuerySelectRaw   any    `gorm:"-"`
	CommentableBoundWithConstrain any    `gorm:"-"`
	CommentableConstrainSelect    any    `gorm:"-"`
}

func (remMorphComment) TableName() string { return "rem_comments" }

func (remMorphComment) Relations() map[string]contractsorm.Relation {
	boundTagsCount := contractsorm.RelationCount{
		Name: "Tags",
		Callback: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("id", ">", 7)
		},
	}

	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name:           "commentable",
			TypeColumn:     "commentable_type",
			IDColumn:       "commentable_id",
			MorphWithCount: map[string][]any{"rem_post": {"Tags"}},
		},
		"CommentableOnQuerySelect": contractsorm.MorphTo{
			Name:       "commentable",
			TypeColumn: "commentable_type",
			IDColumn:   "commentable_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Select("id", "title")
			},
			MorphWithCount: map[string][]any{"rem_post": {"Tags"}},
		},
		"CommentableBoundCount": contractsorm.MorphTo{
			Name:           "commentable",
			TypeColumn:     "commentable_type",
			IDColumn:       "commentable_id",
			MorphWithCount: map[string][]any{"rem_post": {boundTagsCount}},
		},
		"CommentableOnQuerySelectRaw": contractsorm.MorphTo{
			Name:       "commentable",
			TypeColumn: "commentable_type",
			IDColumn:   "commentable_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.SelectRaw("? as tag", "x")
			},
			MorphWithCount: map[string][]any{"rem_post": {boundTagsCount}},
		},
		"CommentableBoundWithConstrain": contractsorm.MorphTo{
			Name:           "commentable",
			TypeColumn:     "commentable_type",
			IDColumn:       "commentable_id",
			MorphWithCount: map[string][]any{"rem_post": {boundTagsCount}},
			Constrain: map[string]contractsorm.RelationCallback{
				"rem_post": func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
					return q.Where("title", "!=", "blocked").SelectRaw("? as constrained_tag", "c")
				},
			},
		},
		"CommentableConstrainSelect": contractsorm.MorphTo{
			Name:           "commentable",
			TypeColumn:     "commentable_type",
			IDColumn:       "commentable_id",
			MorphWithCount: map[string][]any{"rem_post": {boundTagsCount}},
			Constrain: map[string]contractsorm.RelationCallback{
				"rem_post": func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
					return q.Select("id", "title")
				},
			},
		},
	}
}

type remNode struct {
	ID       uint       `gorm:"column:id;primaryKey"`
	ParentID uint       `gorm:"column:parent_id"`
	Children []*remNode `gorm:"-"`
	Parent   *remNode   `gorm:"-"`
	Friends  []*remNode `gorm:"-"`
}

func (remNode) TableName() string { return "rem_nodes" }

func (remNode) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Children": contractsorm.HasMany{
			Related:    &remNode{},
			ForeignKey: "parent_id",
			LocalKey:   "id",
		},
		"Parent": contractsorm.BelongsTo{
			Related:    &remNode{},
			ForeignKey: "parent_id",
			OwnerKey:   "id",
		},
		"Friends": contractsorm.Many2Many{
			Related:         &remNode{},
			Table:           "rem_node_friends",
			ForeignPivotKey: "node_id",
			RelatedPivotKey: "friend_id",
			ParentKey:       "id",
			RelatedKey:      "id",
		},
	}
}

type remOfManyUser struct {
	ID                    uint     `gorm:"column:id;primaryKey"`
	LatestScopeClauses    *remPost `gorm:"-"`
	LatestCombinedClauses *remPost `gorm:"-"`
	LatestClosureClauses  *remPost `gorm:"-"`
}

func (remOfManyUser) TableName() string { return "rem_users" }

func (remOfManyUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"LatestScopeClauses": contractsorm.HasOne{
			Related:    &remPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("lim", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.Distinct().Limit(5).Offset(2)
				}).OfMany("id", "max", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.Where("views", ">", 0)
				})
			},
		},
		"LatestCombinedClauses": contractsorm.HasOne{
			Related:    &remPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("agg", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.GroupBy("title").Having("sc_cnt", ">", 200).OrderByDesc("title")
				}).OfMany("id", "max", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.GroupBy("views").Having("fc_cnt", ">", 100).OrderBy("views")
				})
			},
		},
		"LatestClosureClauses": contractsorm.HasOne{
			Related:    &remPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("noop", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.Where("title", "!=", "")
				}).OfMany("id", "max", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.Distinct().Limit(3).Offset(1)
				})
			},
		},
	}
}

var remReservedAliasRe = regexp.MustCompile(`laravel_reserved_\d+`)

// ---------------------------------------------------------------------------
// Finding 1: MorphTo stage ordering (OnQuery -> Callback -> Columns -> MorphWithCount -> MorphConstrain)
// ---------------------------------------------------------------------------

func TestRemediation_MorphToStageOrderWithCountAndConstrain(t *testing.T) {
	morphmap.Reset()
	defer morphmap.Reset()
	morphmap.Register(map[string]any{
		"rem_post": &remPost{},
	})

	parent := &remMorphComment{}
	parents := []reflect.Value{
		reflect.ValueOf(&remMorphComment{ID: 1, CommentableType: "rem_post", CommentableID: 10}).Elem(),
	}

	t.Run("MorphWithCount plus caller callback Select keeps tags_count", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, parent)
		desc, err := relations.ResolveRelation(parent, "Commentable")
		require.NoError(t, err)

		entry := eagerLoadEntry{
			Relation: "Commentable",
			Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.Select("id", "title")
			},
		}
		require.NoError(t, q.loadMorphTo(parents, parent, desc, entry, nil))

		rec := recorder.last(t)
		assert.Equal(t,
			`select "id", "title", (select count(*) from "rem_tags" where "rem_posts"."id" = "rem_tags"."post_id") as "tags_count" from "rem_posts" where "rem_posts"."id" in (?) and "rem_posts"."deleted_at" is null`,
			rec.sql,
		)
		assert.Equal(t, driverBindings([]any{uint(10)}), rec.args)
	})

	t.Run("MorphWithCount plus OnQuery Select keeps tags_count", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, parent)
		desc, err := relations.ResolveRelation(parent, "CommentableOnQuerySelect")
		require.NoError(t, err)

		require.NoError(t, q.loadMorphTo(parents, parent, desc, eagerLoadEntry{Relation: "CommentableOnQuerySelect"}, nil))

		rec := recorder.last(t)
		assert.Equal(t,
			`select "id", "title", (select count(*) from "rem_tags" where "rem_posts"."id" = "rem_tags"."post_id") as "tags_count" from "rem_posts" where "rem_posts"."id" in (?) and "rem_posts"."deleted_at" is null`,
			rec.sql,
		)
		assert.Equal(t, driverBindings([]any{uint(10)}), rec.args)
	})

	t.Run("MorphWithCount bound plus caller SelectRaw preserves column and binding order without spurious wildcard", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, parent)
		desc, err := relations.ResolveRelation(parent, "CommentableBoundCount")
		require.NoError(t, err)

		entry := eagerLoadEntry{
			Relation: "CommentableBoundCount",
			Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.SelectRaw("? as caller_tag", "z")
			},
		}
		require.NoError(t, q.loadMorphTo(parents, parent, desc, entry, nil))

		rec := recorder.last(t)
		assert.Equal(t,
			`select ? as caller_tag, (select count(*) from "rem_tags" where "rem_posts"."id" = "rem_tags"."post_id" and "id" > ?) as "tags_count" from "rem_posts" where "rem_posts"."id" in (?) and "rem_posts"."deleted_at" is null`,
			rec.sql,
		)
		assert.Equal(t, driverBindings([]any{"z", 7, uint(10)}), rec.args)
	})

	t.Run("MorphWithCount bound plus OnQuery SelectRaw preserves column and binding order", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, parent)
		desc, err := relations.ResolveRelation(parent, "CommentableOnQuerySelectRaw")
		require.NoError(t, err)

		require.NoError(t, q.loadMorphTo(parents, parent, desc, eagerLoadEntry{Relation: "CommentableOnQuerySelectRaw"}, nil))

		rec := recorder.last(t)
		assert.Equal(t,
			`select ? as tag, (select count(*) from "rem_tags" where "rem_posts"."id" = "rem_tags"."post_id" and "id" > ?) as "tags_count" from "rem_posts" where "rem_posts"."id" in (?) and "rem_posts"."deleted_at" is null`,
			rec.sql,
		)
		assert.Equal(t, driverBindings([]any{"x", 7, uint(10)}), rec.args)
	})

	t.Run("MorphWithCount bound plus :columns appends count after pruned columns with matching bindings", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, parent)
		desc, err := relations.ResolveRelation(parent, "CommentableBoundCount")
		require.NoError(t, err)

		entries, err := relations.ParseEagerLoad([]any{"CommentableBoundCount:id,title"})
		require.NoError(t, err)
		require.NoError(t, q.loadMorphTo(parents, parent, desc, entries[0], nil))

		rec := recorder.last(t)
		assert.Equal(t,
			`select "id", "title", (select count(*) from "rem_tags" where "rem_posts"."id" = "rem_tags"."post_id" and "id" > ?) as "tags_count" from "rem_posts" where "rem_posts"."id" in (?) and "rem_posts"."deleted_at" is null`,
			rec.sql,
		)
		assert.Equal(t, driverBindings([]any{7, uint(10)}), rec.args)
	})

	t.Run("MorphConstrain runs after :columns and MorphWithCount (SelectRaw and Where)", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, parent)
		desc, err := relations.ResolveRelation(parent, "CommentableBoundWithConstrain")
		require.NoError(t, err)

		entries, err := relations.ParseEagerLoad([]any{"CommentableBoundWithConstrain:id,title"})
		require.NoError(t, err)
		require.NoError(t, q.loadMorphTo(parents, parent, desc, entries[0], nil))

		rec := recorder.last(t)
		assert.Equal(t,
			`select "id", "title", (select count(*) from "rem_tags" where "rem_posts"."id" = "rem_tags"."post_id" and "id" > ?) as "tags_count", ? as constrained_tag from "rem_posts" where "rem_posts"."id" in (?) and "title" != ? and "rem_posts"."deleted_at" is null`,
			rec.sql,
		)
		assert.Equal(t, driverBindings([]any{7, "c", uint(10), "blocked"}), rec.args)
	})

	t.Run("MorphConstrain Select runs after MorphWithCount and clears count select bindings", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, parent)
		desc, err := relations.ResolveRelation(parent, "CommentableConstrainSelect")
		require.NoError(t, err)

		require.NoError(t, q.loadMorphTo(parents, parent, desc, eagerLoadEntry{Relation: "CommentableConstrainSelect"}, nil))

		rec := recorder.last(t)
		assert.Equal(t,
			`select "id", "title" from "rem_posts" where "rem_posts"."id" in (?) and "rem_posts"."deleted_at" is null`,
			rec.sql,
		)
		assert.Equal(t, driverBindings([]any{uint(10)}), rec.args)
	})
}

// ---------------------------------------------------------------------------
// Findings 2 & 8: entry.Columns pruning clears select bindings in HasMany and Many2Many
// ---------------------------------------------------------------------------

func TestRemediation_EagerColumnPruningClearsSelectBindings(t *testing.T) {
	parent := &remUser{}
	parents := []reflect.Value{reflect.ValueOf(&remUser{ID: 1}).Elem()}

	t.Run("HasMany OnQuery WithCount plus :columns drops orphaned select bindings", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, parent)
		desc, err := relations.ResolveRelation(parent, "PostsWithCount")
		require.NoError(t, err)

		entries, err := relations.ParseEagerLoad([]any{"PostsWithCount:id,user_id"})
		require.NoError(t, err)
		require.NoError(t, q.loadHasOneOrMany(parents, parent, desc, entries[0], nil, true))

		rec := recorder.last(t)
		assert.Equal(t,
			`select "id", "user_id" from "rem_posts" where "rem_posts"."user_id" in (?)`,
			rec.sql,
		)
		assert.Equal(t, driverBindings([]any{uint(1)}), rec.args)
	})

	t.Run("HasMany ['Posts' => cb, 'Posts:id,user_id'] runs select first then callback WithCount and preserves bindings", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, parent)
		desc, err := relations.ResolveRelation(parent, "Posts")
		require.NoError(t, err)

		entries, err := relations.ParseEagerLoad([]any{
			map[string]contractsorm.RelationCallback{
				"Posts": func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.WithCount(contractsorm.RelationCount{
						Name: "Tags",
						Callback: func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
							return sub.Where("id", ">", 99)
						},
					})
				},
			},
			"Posts:id,user_id",
		})
		require.NoError(t, err)
		require.Len(t, entries, 1)
		require.NoError(t, q.loadHasOneOrMany(parents, parent, desc, entries[0], nil, true))

		rec := recorder.last(t)
		assert.Equal(t,
			`select "id", "user_id", (select count(*) from "rem_tags" where "rem_posts"."id" = "rem_tags"."post_id" and "id" > ?) as "tags_count" from "rem_posts" where "rem_posts"."user_id" in (?)`,
			rec.sql,
		)
		assert.Equal(t, driverBindings([]any{99, uint(1)}), rec.args)
	})

	t.Run("HasMany reverse order ['Posts:id,user_id', 'Posts' => cb] runs cb first then prunes columns and drops orphaned bindings", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, parent)
		desc, err := relations.ResolveRelation(parent, "Posts")
		require.NoError(t, err)

		entries, err := relations.ParseEagerLoad([]any{
			"Posts:id,user_id",
			map[string]contractsorm.RelationCallback{
				"Posts": func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.WithCount(contractsorm.RelationCount{
						Name: "Tags",
						Callback: func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
							return sub.Where("id", ">", 99)
						},
					})
				},
			},
		})
		require.NoError(t, err)
		require.Len(t, entries, 1)
		require.NoError(t, q.loadHasOneOrMany(parents, parent, desc, entries[0], nil, true))

		rec := recorder.last(t)
		assert.Equal(t,
			`select "id", "user_id" from "rem_posts" where "rem_posts"."user_id" in (?)`,
			rec.sql,
		)
		assert.Equal(t, driverBindings([]any{uint(1)}), rec.args)
	})

	t.Run("Many2Many OnQuery WithCount plus :columns qualifies related columns and drops orphaned select bindings", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, parent)
		desc, err := relations.ResolveRelation(parent, "RolesWithCount")
		require.NoError(t, err)

		entries, err := relations.ParseEagerLoad([]any{"RolesWithCount:id,title"})
		require.NoError(t, err)
		require.NoError(t, q.loadMany2Many(parents, parent, desc, entries[0], nil))

		rec := recorder.last(t)
		assert.Equal(t,
			`select "rem_posts"."id", "rem_posts"."title", "rem_user_posts"."user_id" as "pivot_user_id", "rem_user_posts"."post_id" as "pivot_post_id" from "rem_posts" inner join "rem_user_posts" ON "rem_user_posts"."post_id" = "rem_posts"."id" where "rem_user_posts"."user_id" in (?)`,
			rec.sql,
		)
		assert.Equal(t, driverBindings([]any{uint(1)}), rec.args)
	})
}

// ---------------------------------------------------------------------------
// Finding 3: compileAggregateSubquery compares against r.query.State().From
// ---------------------------------------------------------------------------

func TestRemediation_CompileAggregateSubqueryRespectsFromTable(t *testing.T) {
	t.Run("HasMany self-relation with Table(custom) does not alias", func(t *testing.T) {
		q := newRelQueryWith(t, &remNode{}).Table("custom").WithCount("Children").(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "custom".*, (select count(*) from "rem_nodes" where "custom"."id" = "rem_nodes"."parent_id") as "children_count" from "custom"`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("HasMany self-relation with Table(rem_nodes as n) does not alias", func(t *testing.T) {
		q := newRelQueryWith(t, &remNode{}).Table("rem_nodes as n").WithMax("Children", "id").(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "n".*, (select max("rem_nodes"."id") from "rem_nodes" where "n"."id" = "rem_nodes"."parent_id") as "children_max_id" from "rem_nodes" as "n"`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("BelongsTo self-relation with Table(custom) does not alias or flip operands", func(t *testing.T) {
		q := newRelQueryWith(t, &remNode{}).Table("custom").WithCount("Parent").(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "custom".*, (select count(*) from "rem_nodes" where "custom"."parent_id" = "rem_nodes"."id") as "parent_count" from "custom"`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("Many2Many self-relation with Table(custom) does not alias", func(t *testing.T) {
		q := newRelQueryWith(t, &remNode{}).Table("custom").WithCount("Friends").(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "custom".*, (select count(*) from "rem_nodes" inner join "rem_node_friends" on "rem_nodes"."id" = "rem_node_friends"."friend_id" where "custom"."id" = "rem_node_friends"."node_id") as "friends_count" from "custom"`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("Reverse direction User::Table(rem_posts)->WithCount(PostsSD) aliases matching table", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).Table("rem_posts").WithCount("PostsSD").(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		normalized := remReservedAliasRe.ReplaceAllString(sql, "laravel_reserved_N")
		assert.Equal(t,
			`select "rem_posts".*, (select count(*) from "rem_posts" as "laravel_reserved_N" where "rem_posts"."id" = "laravel_reserved_N"."user_id" and "laravel_reserved_N"."deleted_at" is null) as "posts_s_d_count" from "rem_posts"`,
			normalized,
		)
		assert.Empty(t, bindings)
	})
}

// ---------------------------------------------------------------------------
// Finding 4: explicit Select("*") inside aggregate callback or mounted scope is preserved
// ---------------------------------------------------------------------------

func TestRemediation_AggregateSubqueryPreservesExplicitSelectStar(t *testing.T) {
	t.Run("WithCount callback explicit Select(*)", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).WithCount(contractsorm.RelationCount{
			Name: "PostsSD",
			Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.Select("*")
			},
		}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_users".*, (select * from "rem_posts" where "rem_users"."id" = "rem_posts"."user_id" and "rem_posts"."deleted_at" is null) as "posts_s_d_count" from "rem_users"`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("WithMax callback explicit Select(*)", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).WithMax("Posts", "id", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
			return rel.Select("*")
		}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_users".*, (select * from "rem_posts" where "rem_users"."id" = "rem_posts"."user_id") as "posts_max_id" from "rem_users"`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("Mounted scope calling Select(*) on related model", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).WithCount("PostsStar").(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_users".*, (select * from "rem_posts" where "rem_users"."id" = "rem_posts"."user_id") as "posts_star_count" from "rem_users"`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("WithCount callback appending SelectRaw clamps back to seeded count(*) and clears bindings", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).WithCount(contractsorm.RelationCount{
			Name: "Posts",
			Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
				return rel.SelectRaw("? as extra", "drop_me")
			},
		}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_users".*, (select count(*) from "rem_posts" where "rem_users"."id" = "rem_posts"."user_id") as "posts_count" from "rem_users"`,
			sql,
		)
		assert.Empty(t, bindings)
	})
}

// ---------------------------------------------------------------------------
// Findings 5 & 10: pre-existing r.query.Error() is preserved and prevents mutation
// ---------------------------------------------------------------------------

func TestRemediation_WithAggregateHonorsPreExistingQueryError(t *testing.T) {
	t.Run("SelectSub error is not masked by WithCount unknown relation", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).SelectSub(12345, "bad").WithCount("NonExistent").(*OrmBuilder)
		assert.ErrorIs(t, q.err(), errors.QuerySubqueryTypeInvalid)
		assert.Empty(t, q.query.State().Columns)
		_, _, err := q.compileSelect()
		assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)
	})

	t.Run("WhereIn nil error is not masked by WithCount unknown relation", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).WhereIn("id", nil).WithCount("NonExistent").(*OrmBuilder)
		assert.ErrorIs(t, q.err(), errors.QueryNilValueListNotAllowed)
		_, _, err := q.compileSelect()
		assert.ErrorIs(t, err, errors.QueryNilValueListNotAllowed)
	})

	t.Run("SelectSub error is not masked by WithCount invalid arg", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).SelectSub(12345, "bad").WithCount(999).(*OrmBuilder)
		assert.ErrorIs(t, q.err(), errors.QuerySubqueryTypeInvalid)
		_, _, err := q.compileSelect()
		assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)
	})

	t.Run("SelectSub error is not masked by WithExists unknown relation", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).SelectSub(12345, "bad").WithExists("NonExistent").(*OrmBuilder)
		assert.ErrorIs(t, q.err(), errors.QuerySubqueryTypeInvalid)
		_, _, err := q.compileSelect()
		assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)
	})

	t.Run("SelectSub error short-circuits WithCount and WithExists without mutating Columns", func(t *testing.T) {
		qCount := newRelQueryWith(t, &remUser{}).SelectSub(12345, "bad").WithCount("Posts").(*OrmBuilder)
		assert.Empty(t, qCount.query.State().Columns)
		_, _, err := qCount.compileSelect()
		assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)

		qExists := newRelQueryWith(t, &remUser{}).SelectSub(12345, "bad").WithExists("Posts").(*OrmBuilder)
		assert.Empty(t, qExists.query.State().Columns)
		_, _, err = qExists.compileSelect()
		assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)

		qAgg := newRelQueryWith(t, &remUser{}).SelectSub(12345, "bad").WithAggregate("Posts", "id", "max").(*OrmBuilder)
		assert.Empty(t, qAgg.query.State().Columns)
		_, _, err = qAgg.compileSelect()
		assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)
	})
}

// ---------------------------------------------------------------------------
// Finding 6: Count() and ToSql.Count() compute countColumns after mounted scopes run
// ---------------------------------------------------------------------------

func TestRemediation_CountComputesColumnsAfterMountedScopes(t *testing.T) {
	mockLog := mockslog.NewLog(t)

	t.Run("ToSql.Count with Select plus mounted scope WithCount emits count(*)", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).
			Select("email").
			ApplyScope("wc", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
				return s.WithCount("Posts")
			}).(*OrmBuilder)

		assert.Equal(t,
			`select count(*) as aggregate from "rem_users"`,
			NewToSql(q, mockLog, false).Count(),
		)
	})

	t.Run("compileAggregate(count, nil) used by OrmBuilder.Count emits count(*) when scope adds WithCount", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).
			Select("email").
			ApplyScope("wc", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
				return s.WithCount("Posts")
			}).(*OrmBuilder)

		sql, bindings, err := q.compileAggregate("count", nil)
		require.NoError(t, err)
		assert.Equal(t, `select count(*) as aggregate from "rem_users"`, sql)
		assert.Empty(t, bindings)
	})

	t.Run("ToSql.Count with mounted scope selecting a single column counts that column", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).
			ApplyScope("sel", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
				return s.Select("email")
			}).(*OrmBuilder)

		assert.Equal(t,
			`select count("email") as aggregate from "rem_users"`,
			NewToSql(q, mockLog, false).Count(),
		)
	})
}

// ---------------------------------------------------------------------------
// Finding 7: WithCount and WithExists deduplication and empty-name rejection
// ---------------------------------------------------------------------------

func TestRemediation_WithCountAndWithExistsDedupAndEmptyNames(t *testing.T) {
	t.Run("WithCount deduplicates repeated names in a single call while chained calls emit two", func(t *testing.T) {
		qSingle := newRelQueryWith(t, &remUser{}).WithCount("Posts", "Posts").(*OrmBuilder)
		sqlSingle, bindingsSingle, err := qSingle.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_users".*, (select count(*) from "rem_posts" where "rem_users"."id" = "rem_posts"."user_id") as "posts_count" from "rem_users"`,
			sqlSingle,
		)
		assert.Empty(t, bindingsSingle)

		qChained := newRelQueryWith(t, &remUser{}).WithCount("Posts").WithCount("Posts").(*OrmBuilder)
		sqlChained, _, err := qChained.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_users".*, (select count(*) from "rem_posts" where "rem_users"."id" = "rem_posts"."user_id") as "posts_count", (select count(*) from "rem_posts" where "rem_users"."id" = "rem_posts"."user_id") as "posts_count" from "rem_users"`,
			sqlChained,
		)
	})

	t.Run("WithCount deduplicates with callback precedence and preserves distinct aliases", func(t *testing.T) {
		qLastWins := newRelQueryWith(t, &remUser{}).WithCount(
			contractsorm.RelationCount{
				Name:     "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery { return rel.Where("id", ">", 1) },
			},
			contractsorm.RelationCount{
				Name:     "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery { return rel.Where("id", ">", 2) },
			},
		).(*OrmBuilder)
		sqlLastWins, bindsLastWins, err := qLastWins.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_users".*, (select count(*) from "rem_posts" where "rem_users"."id" = "rem_posts"."user_id" and "id" > ?) as "posts_count" from "rem_users"`,
			sqlLastWins,
		)
		assert.Equal(t, []any{2}, bindsLastWins)

		qBareAfterCb := newRelQueryWith(t, &remUser{}).WithCount(
			contractsorm.RelationCount{
				Name:     "Posts",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery { return rel.Where("id", ">", 5) },
			},
			"Posts",
		).(*OrmBuilder)
		sqlBareAfterCb, bindsBareAfterCb, err := qBareAfterCb.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_users".*, (select count(*) from "rem_posts" where "rem_users"."id" = "rem_posts"."user_id" and "id" > ?) as "posts_count" from "rem_users"`,
			sqlBareAfterCb,
		)
		assert.Equal(t, []any{5}, bindsBareAfterCb)

		qAliased := newRelQueryWith(t, &remUser{}).WithCount(
			contractsorm.RelationCount{
				Name:     "Posts",
				Alias:    "a_count",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery { return rel.Where("id", 1) },
			},
			contractsorm.RelationCount{
				Name:     "Posts",
				Alias:    "b_count",
				Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery { return rel.Where("id", 2) },
			},
		).(*OrmBuilder)
		sqlAliased, bindsAliased, err := qAliased.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_users".*, (select count(*) from "rem_posts" where "rem_users"."id" = "rem_posts"."user_id" and "id" = ?) as "a_count", (select count(*) from "rem_posts" where "rem_users"."id" = "rem_posts"."user_id" and "id" = ?) as "b_count" from "rem_users"`,
			sqlAliased,
		)
		assert.Equal(t, []any{1, 2}, bindsAliased)
	})

	t.Run("WithExists deduplicates repeated names in a single call", func(t *testing.T) {
		q := newRelQueryWith(t, &remUser{}).WithExists("Posts", "Posts").(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_users".*, exists(select * from "rem_posts" where "rem_users"."id" = "rem_posts"."user_id") as "posts_exists" from "rem_users"`,
			sql,
		)
		assert.Empty(t, bindings)
	})

	t.Run("Empty relation names fail in WithCount and WithExists while WithAggregate empty and zero-arg calls are no-ops", func(t *testing.T) {
		qCountEmpty := newRelQueryWith(t, &remUser{}).WithCount("").(*OrmBuilder)
		assert.ErrorIs(t, qCountEmpty.err(), errors.OrmQueryEmptyRelation)

		qCountEmptyList := newRelQueryWith(t, &remUser{}).WithCount("", "Posts").(*OrmBuilder)
		assert.ErrorIs(t, qCountEmptyList.err(), errors.OrmQueryEmptyRelation)
		assert.Empty(t, qCountEmptyList.query.State().Columns)

		qExistsEmpty := newRelQueryWith(t, &remUser{}).WithExists("").(*OrmBuilder)
		assert.ErrorIs(t, qExistsEmpty.err(), errors.OrmQueryEmptyRelation)

		qExistsEmptyList := newRelQueryWith(t, &remUser{}).WithExists("", "Posts").(*OrmBuilder)
		assert.ErrorIs(t, qExistsEmptyList.err(), errors.OrmQueryEmptyRelation)
		assert.Empty(t, qExistsEmptyList.query.State().Columns)

		// Scalar empty string on WithAggregate and empty variadic WithCount/WithExists remain no-ops.
		qAggNoop := newRelQueryWith(t, &remUser{}).WithAggregate("", "*", "count").(*OrmBuilder)
		assert.NoError(t, qAggNoop.err())
		assert.Empty(t, qAggNoop.query.State().Columns)

		qCountNoop := newRelQueryWith(t, &remUser{}).WithCount().(*OrmBuilder)
		assert.NoError(t, qCountNoop.err())
		assert.Empty(t, qCountNoop.query.State().Columns)

		qExistsNoop := newRelQueryWith(t, &remUser{}).WithExists().(*OrmBuilder)
		assert.NoError(t, qExistsNoop.err())
		assert.Empty(t, qExistsNoop.query.State().Columns)
	})
}

// ---------------------------------------------------------------------------
// Finding 9: oneOfManyJoin copies groupBy/having/order/limit/offset/distinct before mounted scopes
// ---------------------------------------------------------------------------

func TestRemediation_OneOfManyJoinMountedScopeClausesAndOrder(t *testing.T) {
	t.Run("Mounted scope Distinct/Limit/Offset survives when OfMany closure does not set them", func(t *testing.T) {
		rel, ok := ormBuilderOf(newRelQueryWith(t, &remOfManyUser{}).Related(&remOfManyUser{ID: 7}, "LatestScopeClauses"))
		require.True(t, ok)

		sql, bindings, err := rel.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select distinct "rem_posts".* from "rem_posts" inner join (select distinct max("rem_posts"."id") as "id_aggregate", "rem_posts"."user_id" from "rem_posts" where "views" > ? and "rem_posts"."user_id" = ? and "rem_posts"."user_id" is not null and "rem_posts"."deleted_at" is null group by "rem_posts"."user_id" limit 5 offset 2) as "latest_scope_clauses" on "latest_scope_clauses"."id_aggregate" = "rem_posts"."id" and "latest_scope_clauses"."user_id" = "rem_posts"."user_id" where "rem_posts"."user_id" = ? and "rem_posts"."user_id" is not null and "rem_posts"."deleted_at" is null limit 5 offset 2`,
			sql,
		)
		assert.Equal(t, []any{0, uint(7), uint(7)}, bindings)
	})

	t.Run("GroupBy, Having, and OrderBy emit relation groupCols -> closure -> mounted scope order", func(t *testing.T) {
		rel, ok := ormBuilderOf(newRelQueryWith(t, &remOfManyUser{}).Related(&remOfManyUser{ID: 7}, "LatestCombinedClauses"))
		require.True(t, ok)

		sql, bindings, err := rel.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_posts".* from "rem_posts" inner join (select max("rem_posts"."id") as "id_aggregate", "rem_posts"."user_id" from "rem_posts" where "rem_posts"."user_id" = ? and "rem_posts"."user_id" is not null and "rem_posts"."deleted_at" is null group by "rem_posts"."user_id", "views", "title" having "fc_cnt" > ? and "sc_cnt" > ? order by "views" asc, "title" desc) as "latest_combined_clauses" on "latest_combined_clauses"."id_aggregate" = "rem_posts"."id" and "latest_combined_clauses"."user_id" = "rem_posts"."user_id" where "rem_posts"."user_id" = ? and "rem_posts"."user_id" is not null and "rem_posts"."deleted_at" is null group by "title" having "sc_cnt" > ? order by "title" desc`,
			sql,
		)
		assert.Equal(t, []any{uint(7), 100, 200, uint(7), 200}, bindings)
	})

	t.Run("Closure Distinct/Limit/Offset survives when mounted scope does not set them", func(t *testing.T) {
		rel, ok := ormBuilderOf(newRelQueryWith(t, &remOfManyUser{}).Related(&remOfManyUser{ID: 7}, "LatestClosureClauses"))
		require.True(t, ok)

		sql, bindings, err := rel.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_posts".* from "rem_posts" inner join (select distinct max("rem_posts"."id") as "id_aggregate", "rem_posts"."user_id" from "rem_posts" where "rem_posts"."user_id" = ? and "rem_posts"."user_id" is not null and "rem_posts"."deleted_at" is null and "title" != ? group by "rem_posts"."user_id" limit 3 offset 1) as "latest_closure_clauses" on "latest_closure_clauses"."id_aggregate" = "rem_posts"."id" and "latest_closure_clauses"."user_id" = "rem_posts"."user_id" where "rem_posts"."user_id" = ? and "rem_posts"."user_id" is not null and "rem_posts"."deleted_at" is null and "title" != ?`,
			sql,
		)
		assert.Equal(t, []any{uint(7), "", uint(7), ""}, bindings)
	})
}

// ---------------------------------------------------------------------------
// Finding 11: nil safety when r.query, r.queryGrammar, or r.query.Grammar() is nil
// ---------------------------------------------------------------------------

func TestRemediation_WithAggregateNilSafety(t *testing.T) {
	grammar := newRelQueryWith(t, &remUser{}).queryGrammar

	cases := []struct {
		name  string
		build func() *OrmBuilder
	}{
		{
			name: "nil query and nil queryGrammar",
			build: func() *OrmBuilder {
				return &OrmBuilder{model: &remUser{}}
			},
		},
		{
			name: "query with nil grammar and nil queryGrammar",
			build: func() *OrmBuilder {
				return &OrmBuilder{
					query: querybuilder.NewBuilder(nil),
					model: &remUser{},
				}
			},
		},
		{
			name: "query with nil grammar and non-nil queryGrammar",
			build: func() *OrmBuilder {
				return &OrmBuilder{
					query:        querybuilder.NewBuilder(nil),
					queryGrammar: grammar,
					model:        &remUser{},
				}
			},
		},
		{
			name: "non-nil query with grammar and nil queryGrammar",
			build: func() *OrmBuilder {
				return &OrmBuilder{
					query: querybuilder.NewBuilder(grammar),
					model: &remUser{},
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				gotCount := tc.build().WithCount("Posts").(*OrmBuilder)
				assert.ErrorIs(t, gotCount.err(), errors.DatabaseDialectComponentsMissing)

				gotExists := tc.build().WithExists("Posts").(*OrmBuilder)
				assert.ErrorIs(t, gotExists.err(), errors.DatabaseDialectComponentsMissing)

				gotAgg := tc.build().WithAggregate("Posts", "id", "max").(*OrmBuilder)
				assert.ErrorIs(t, gotAgg.err(), errors.DatabaseDialectComponentsMissing)
			})
		})
	}
}
