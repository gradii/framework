package gorm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/gorm/relations"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
	mockslog "github.com/gradii/framework/mocks/log"
)

// ---------------------------------------------------------------------------
// Fixtures shared across the review-remediation regression tests
// ---------------------------------------------------------------------------

type remSelfComment struct {
	databaseorm.SoftDeletes

	ID              uint              `gorm:"column:id;primaryKey"`
	ParentID        uint              `gorm:"column:parent_id"`
	Body            string            `gorm:"column:body"`
	CommentableType string            `gorm:"column:commentable_type"`
	CommentableID   uint              `gorm:"column:commentable_id"`
	ReplyableType   string            `gorm:"column:replyable_type"`
	ReplyableID     uint              `gorm:"column:replyable_id"`
	ParentComment   *remSelfComment   `gorm:"-"`
	Commentable     any               `gorm:"-"`
	Replies         []*remSelfComment `gorm:"-"`
	LatestReply     *remSelfComment   `gorm:"-"`
}

func (remSelfComment) TableName() string { return "rem_self_comments" }

func (remSelfComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"ParentComment": contractsorm.BelongsTo{
			Related:    &remSelfComment{},
			ForeignKey: "parent_id",
			OwnerKey:   "id",
		},
		"Commentable": contractsorm.MorphTo{
			Name:       "commentable",
			TypeColumn: "commentable_type",
			IDColumn:   "commentable_id",
		},
		"Replies": contractsorm.MorphMany{
			Related: &remSelfComment{},
			Name:    "replyable",
		},
		"LatestReply": contractsorm.MorphOne{
			Related: &remSelfComment{},
			Name:    "replyable",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.LatestOfMany()
			},
		},
	}
}

type remSelfCategory struct {
	ID          uint             `gorm:"column:id;primaryKey"`
	ParentID    uint             `gorm:"column:parent_id"`
	Name        string           `gorm:"column:name"`
	LatestChild *remSelfCategory `gorm:"-"`
}

func (remSelfCategory) TableName() string { return "rem_categories" }

func (remSelfCategory) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"LatestChild": contractsorm.HasOne{
			Related:    &remSelfCategory{},
			ForeignKey: "parent_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.LatestOfMany()
			},
		},
	}
}

type remAliasPost struct {
	ID     uint   `gorm:"column:id;primaryKey"`
	UserID uint   `gorm:"column:user_id"`
	Score  int    `gorm:"column:score"`
	Title  string `gorm:"column:title"`
}

func (remAliasPost) TableName() string { return "rem_alias_posts" }

type remAliasUser struct {
	ID         uint          `gorm:"column:id;primaryKey"`
	Authors    *remAliasPost `gorm:"-"`
	Tags       *remAliasPost `gorm:"-"`
	LatestPost *remAliasPost `gorm:"-"`
}

func (remAliasUser) TableName() string { return "rem_alias_users" }

func (remAliasUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Authors": contractsorm.HasOne{
			Related:    &remAliasPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Join("authors", "authors.user_id", "=", "rem_alias_posts.user_id").LatestOfMany()
			},
		},
		"Tags": contractsorm.HasOne{
			Related:    &remAliasPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OfManyColumns(
					[]contractsorm.OfManyColumn{{Column: "score", Aggregate: "MAX"}},
					func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
						return sub.Join("other_tags as tags", "tags.post_id", "=", "rem_alias_posts.id")
					},
				)
			},
		},
		"LatestPost": contractsorm.HasOne{
			Related:    &remAliasPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.LatestOfMany()
			},
		},
	}
}

type remPgPost struct {
	ID     uint   `gorm:"column:id;primaryKey"`
	UserID uint   `gorm:"column:user_id"`
	Title  string `gorm:"column:title"`
}

func (remPgPost) TableName() string  { return "pg_posts" }
func (remPgPost) Connection() string { return "pg_conn" }

type remPgUser struct {
	ID    uint         `gorm:"column:id;primaryKey"`
	Name  string       `gorm:"column:name"`
	Posts []*remPgPost `gorm:"-"`
}

func (remPgUser) TableName() string  { return "pg_users" }
func (remPgUser) Connection() string { return "pg_conn" }

func (remPgUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{
			Related:    &remPgPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
	}
}

type remScopedOrderPost struct {
	ID     uint   `gorm:"column:id;primaryKey"`
	UserID uint   `gorm:"column:user_id"`
	Score  int    `gorm:"column:score"`
	Title  string `gorm:"column:title"`
}

func (remScopedOrderPost) TableName() string { return "rem_scoped_posts" }

type remScopedOrderUser struct {
	ID         uint                  `gorm:"column:id;primaryKey"`
	Posts      []*remScopedOrderPost `gorm:"-"`
	LatestPost *remScopedOrderPost   `gorm:"-"`
}

func (remScopedOrderUser) TableName() string { return "rem_scoped_users" }

func (remScopedOrderUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{
			Related:    &remScopedOrderPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.
					ApplyScope("a", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery { return sq.Where("a_orig", 1) }).
					ApplyScope("b", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery { return sq.Where("b_orig", 2) })
			},
		},
		"LatestPost": contractsorm.HasOne{
			Related:    &remScopedOrderPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.
					ApplyScope("a", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery { return sq.Where("a_orig", 1) }).
					ApplyScope("b", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery { return sq.Where("b_orig", 2) }).
					OfMany("score", "MAX", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
						return sub.RemoveScope("a").ApplyScope("a", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
							return sq.Where("a_remounted", 9)
						})
					})
			},
		},
	}
}

// ---------------------------------------------------------------------------
// Finding #1: Empty-rendering WhereHasMorph cannot bypass missing-WHERE guard
// ---------------------------------------------------------------------------

func TestFinding1_EmptyWhereHasMorphRefusedByMissingWhereGuard(t *testing.T) {
	t.Run("ForceDelete with unresolvable WhereHasMorph target returns OrmMissingWhereClause", func(t *testing.T) {
		q := newRelQueryWith(t, &c1Comment{}).WhereHasMorph("Commentable", []any{"nonexistent"}).(*OrmBuilder)
		_, _, err := q.compileForceDelete()
		require.ErrorIs(t, err, errors.OrmMissingWhereClause)
	})

	t.Run("Delete and Update on non-soft-delete model with empty WhereHasMorph in ApplyScope return OrmMissingWhereClause", func(t *testing.T) {
		scoped := func() *OrmBuilder {
			return newRelQueryWith(t, &c1Comment{}).
				ApplyScope("empty_morph", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sq.WhereHasMorph("Commentable", []any{"nonexistent"})
				}).(*OrmBuilder)
		}

		_, _, errDel := scoped().compileDelete()
		require.ErrorIs(t, errDel, errors.OrmMissingWhereClause)

		_, _, errUpd := scoped().compileUpdate(map[string]any{"body": "x"})
		require.ErrorIs(t, errUpd, errors.OrmMissingWhereClause)
	})

	t.Run("valid WhereHasMorph still satisfies missing-WHERE guard", func(t *testing.T) {
		q := newRelQueryWith(t, &c1Comment{}).WhereHasMorph("Commentable", []any{&c1Post{}}).(*OrmBuilder)
		sqlStr, _, err := q.compileForceDelete()
		require.NoError(t, err)
		assert.Contains(t, sqlStr, `delete from "c1_comments" where`)
	})
}

// ---------------------------------------------------------------------------
// Finding #2: BelongsToManyRelation & OrmBuilder writes surface deferred errors
// ---------------------------------------------------------------------------

func TestFinding2_RelationAndUpsertWritesSurfaceDeferredErrors(t *testing.T) {
	newBrokenM2M := func() (contractsorm.BelongsToManyRelation, *recordingSQLDriver) {
		q, rec := newRecordingRelQuery(t, &relUser{})
		rel := q.Related(&relUser{ID: 1}, "Roles").(contractsorm.BelongsToManyRelation)
		return rel.WherePivotIn("role_id", "not-a-slice"), rec
	}

	t.Run("all BelongsToManyRelation writes and query-creates fail immediately with 0 SQL statements", func(t *testing.T) {
		ops := []struct {
			name string
			run  func(rel contractsorm.BelongsToManyRelation) error
		}{
			{"Detach", func(rel contractsorm.BelongsToManyRelation) error { _, err := rel.Detach(); return err }},
			{"DetachOrFail", func(rel contractsorm.BelongsToManyRelation) error { _, err := rel.DetachOrFail(); return err }},
			{"Attach", func(rel contractsorm.BelongsToManyRelation) error { return rel.Attach([]any{1}) }},
			{"AttachOrFail", func(rel contractsorm.BelongsToManyRelation) error { return rel.AttachOrFail([]any{1}) }},
			{"AttachWithPivot", func(rel contractsorm.BelongsToManyRelation) error {
				return rel.AttachWithPivot(map[any]map[string]any{1: {"note": "x"}})
			}},
			{"Sync", func(rel contractsorm.BelongsToManyRelation) error { _, err := rel.Sync([]any{1}); return err }},
			{"SyncOrFail", func(rel contractsorm.BelongsToManyRelation) error { _, err := rel.SyncOrFail([]any{1}); return err }},
			{"SyncWithoutDetaching", func(rel contractsorm.BelongsToManyRelation) error {
				_, err := rel.SyncWithoutDetaching([]any{1})
				return err
			}},
			{"SyncWithoutDetachingOrFail", func(rel contractsorm.BelongsToManyRelation) error {
				_, err := rel.SyncWithoutDetachingOrFail([]any{1})
				return err
			}},
			{"Toggle", func(rel contractsorm.BelongsToManyRelation) error { _, err := rel.Toggle([]any{1}); return err }},
			{"ToggleOrFail", func(rel contractsorm.BelongsToManyRelation) error { _, err := rel.ToggleOrFail([]any{1}); return err }},
			{"UpdateExistingPivot", func(rel contractsorm.BelongsToManyRelation) error {
				_, err := rel.UpdateExistingPivot(1, map[string]any{"note": "x"})
				return err
			}},
			{"UpdateExistingPivotOrFail", func(rel contractsorm.BelongsToManyRelation) error {
				_, err := rel.UpdateExistingPivotOrFail(1, map[string]any{"note": "x"})
				return err
			}},
			{"Save", func(rel contractsorm.BelongsToManyRelation) error { return rel.Save(&relRole{Name: "r"}) }},
			{"Create", func(rel contractsorm.BelongsToManyRelation) error { return rel.Create(&relRole{Name: "r"}) }},
			{"FindOrNew", func(rel contractsorm.BelongsToManyRelation) error { return rel.FindOrNew(1, &relRole{}) }},
			{"FirstOrNew", func(rel contractsorm.BelongsToManyRelation) error {
				return rel.FirstOrNew(&relRole{}, map[string]any{"name": "r"})
			}},
			{"FirstOrCreate", func(rel contractsorm.BelongsToManyRelation) error {
				return rel.FirstOrCreate(&relRole{}, map[string]any{"name": "r"})
			}},
			{"UpdateOrCreate", func(rel contractsorm.BelongsToManyRelation) error {
				return rel.UpdateOrCreate(&relRole{}, map[string]any{"name": "r"}, map[string]any{"name": "r2"})
			}},
			{"CreateOrFirst", func(rel contractsorm.BelongsToManyRelation) error {
				return rel.CreateOrFirst(&relRole{}, map[string]any{"name": "r"})
			}},
		}

		for _, op := range ops {
			t.Run(op.name, func(t *testing.T) {
				rel, rec := newBrokenM2M()
				err := op.run(rel)
				require.ErrorIs(t, err, errors.QueryWhereInValuesInvalid)
				assert.Equal(t, 0, rec.count(), "no SQL may execute when a deferred error is present")
			})
		}
	})

	t.Run("CreateOrFirst and UpdateOrCreate abort on deferred WhereIn error", func(t *testing.T) {
		q1, rec1 := newRecordingRelQuery(t, &relUser{})
		err := q1.WhereIn("id", "bad").CreateOrFirst(&relUser{}, map[string]any{"name": "alice"})
		require.ErrorIs(t, err, errors.QueryWhereInValuesInvalid)
		assert.Equal(t, 0, rec1.count())

		q2, rec2 := newRecordingRelQuery(t, &relUser{})
		err = q2.WhereIn("id", "bad").UpdateOrCreate(&relUser{}, map[string]any{"name": "alice"}, map[string]any{"name": "bob"})
		require.ErrorIs(t, err, errors.QueryWhereInValuesInvalid)
		assert.Equal(t, 0, rec2.count())
	})
}

// ---------------------------------------------------------------------------
// Findings #4 & #5: Self-referential MorphTo/MorphMany + nested existenceAlias
// ---------------------------------------------------------------------------

func TestFinding4And5_SelfReferentialMorphAndExistenceAlias(t *testing.T) {
	withCleanMorphMap(t)
	morphmap.Register(map[string]any{
		"rem_self_comments": &remSelfComment{},
		"c1_posts":          &c1Post{},
	})

	t.Run("self-referential MorphTo WhereHasMorph aliases inner table and flips correlation", func(t *testing.T) {
		selfJoinAliasCount.Store(0)
		q := newRelQueryWith(t, &remSelfComment{}).
			WithTrashed().
			WhereHasMorph("Commentable", []any{&remSelfComment{}, &c1Post{}}, func(sq contractsorm.EngineQuery, _ string) contractsorm.EngineQuery {
				return sq.Where("id", ">", 0)
			}).(*OrmBuilder)

		sqlStr, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rem_self_comments" where (("rem_self_comments"."commentable_type" = ? and exists (select * from "rem_self_comments" as "laravel_reserved_0" where "laravel_reserved_0"."id" = "rem_self_comments"."commentable_id" and "id" > ? and "laravel_reserved_0"."deleted_at" is null)) or ("rem_self_comments"."commentable_type" = ? and exists (select * from "c1_posts" where "rem_self_comments"."commentable_id" = "c1_posts"."id" and "id" > ? and "c1_posts"."deleted_at" is null)))`,
			sqlStr,
		)
		assert.Equal(t, []any{"rem_self_comments", 0, "c1_posts", 0}, bindings)
	})

	t.Run("self-referential MorphMany Has aliases inner table", func(t *testing.T) {
		selfJoinAliasCount.Store(0)
		q := newRelQueryWith(t, &remSelfComment{}).WithTrashed().Has("Replies").(*OrmBuilder)

		sqlStr, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rem_self_comments" where exists (select * from "rem_self_comments" as "laravel_reserved_0" where "rem_self_comments"."id" = "laravel_reserved_0"."replyable_id" and "laravel_reserved_0"."replyable_type" = ? and "laravel_reserved_0"."deleted_at" is null)`,
			sqlStr,
		)
		assert.Equal(t, []any{"rem_self_comments"}, bindings)
	})

	t.Run("polymorphic existence inside self-relation callback uses parent existenceAlias", func(t *testing.T) {
		selfJoinAliasCount.Store(0)
		q, rec := newRecordingRelQuery(t, &remSelfComment{})
		rec.returnRows(`distinct "commentable_type"`, []string{"commentable_type"}, []driver.Value{"c1_posts"})

		built := q.WithTrashed().WhereHas("ParentComment", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.
				WhereHasMorph("Commentable", []any{&c1Post{}}).
				DoesntHave("Commentable")
		}).(*OrmBuilder)

		sqlStr, bindings, err := built.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rem_self_comments" where exists (select * from "rem_self_comments" as "laravel_reserved_0" where "laravel_reserved_0"."id" = "rem_self_comments"."parent_id" and (("laravel_reserved_0"."commentable_type" = ? and exists (select * from "c1_posts" where "laravel_reserved_0"."commentable_id" = "c1_posts"."id" and "c1_posts"."deleted_at" is null))) and (("laravel_reserved_0"."commentable_type" = ? and not exists (select * from "c1_posts" where "laravel_reserved_0"."commentable_id" = "c1_posts"."id" and "c1_posts"."deleted_at" is null)) or "laravel_reserved_0"."commentable_type" is null) and "laravel_reserved_0"."deleted_at" is null)`,
			sqlStr,
		)
		assert.Equal(t, []any{"c1_posts", "c1_posts"}, bindings)
	})
}

// ---------------------------------------------------------------------------
// Finding #6: Self-referential oneOfManyJoin qualifies outer ON with laravel_reserved_N
// ---------------------------------------------------------------------------

func TestFinding6_SelfReferentialOneOfManyOuterOnUsesReservedAlias(t *testing.T) {
	t.Run("HasOne LatestOfMany WhereHas and WithCount", func(t *testing.T) {
		selfJoinAliasCount.Store(0)
		qWhere := newRelQueryWith(t, &remSelfCategory{}).WhereHas("LatestChild").(*OrmBuilder)
		sqlWhere, _, err := qWhere.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rem_categories" where exists (select * from "rem_categories" as "laravel_reserved_0" inner join (select MAX("rem_categories"."id") as "id_aggregate", "rem_categories"."parent_id" from "rem_categories" group by "rem_categories"."parent_id") as "latest_child" on "latest_child"."id_aggregate" = "laravel_reserved_0"."id" and "latest_child"."parent_id" = "laravel_reserved_0"."parent_id" where "rem_categories"."id" = "laravel_reserved_0"."parent_id")`,
			sqlWhere,
		)

		selfJoinAliasCount.Store(0)
		qCount := newRelQueryWith(t, &remSelfCategory{}).WithCount("LatestChild").(*OrmBuilder)
		sqlCount, _, err := qCount.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select "rem_categories".*, (select count(*) from "rem_categories" as "laravel_reserved_0" inner join (select MAX("rem_categories"."id") as "id_aggregate", "rem_categories"."parent_id" from "rem_categories" group by "rem_categories"."parent_id") as "latest_child" on "latest_child"."id_aggregate" = "laravel_reserved_0"."id" and "latest_child"."parent_id" = "laravel_reserved_0"."parent_id" where "rem_categories"."id" = "laravel_reserved_0"."parent_id") as "latest_child_count" from "rem_categories"`,
			sqlCount,
		)
	})

	t.Run("MorphOne LatestOfMany WhereHas", func(t *testing.T) {
		selfJoinAliasCount.Store(0)
		qMorph := newRelQueryWith(t, &remSelfComment{}).WithTrashed().WhereHas("LatestReply").(*OrmBuilder)
		sqlMorph, bindings, err := qMorph.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rem_self_comments" where exists (select * from "rem_self_comments" as "laravel_reserved_0" inner join (select MAX("rem_self_comments"."id") as "id_aggregate", "rem_self_comments"."replyable_id", "rem_self_comments"."replyable_type" from "rem_self_comments" where "rem_self_comments"."deleted_at" is null group by "rem_self_comments"."replyable_id", "rem_self_comments"."replyable_type") as "latest_reply" on "latest_reply"."id_aggregate" = "laravel_reserved_0"."id" and "latest_reply"."replyable_type" = "laravel_reserved_0"."replyable_type" and "latest_reply"."replyable_id" = "laravel_reserved_0"."replyable_id" where "rem_self_comments"."id" = "laravel_reserved_0"."replyable_id" and "laravel_reserved_0"."replyable_type" = ? and "laravel_reserved_0"."deleted_at" is null)`,
			sqlMorph,
		)
		assert.Equal(t, []any{"rem_self_comments"}, bindings)
	})
}

// ---------------------------------------------------------------------------
// Finding #7: loadThrough hydrates from laravel_through_key without SecondKey
// ---------------------------------------------------------------------------

func TestFinding7_LoadThroughMatchesByLaravelThroughKeyWithoutForcingSecondKey(t *testing.T) {
	q, recorder := newRecordingRelQuery(t, &relCountry{})
	desc, err := relations.ResolveRelation(&relCountry{}, "Posts")
	require.NoError(t, err)

	// Return rows omitting rel_user_id completely — only id, title, and laravel_through_key!
	recorder.returnRows(`from "rel_posts"`,
		[]string{"id", "title", "laravel_through_key"},
		[]driver.Value{int64(70), "Post A", int64(1)},
	)

	c1 := &relCountry{ID: 1}
	c2 := &relCountry{ID: 2}
	parents := []reflect.Value{reflect.ValueOf(c1).Elem(), reflect.ValueOf(c2).Elem()}

	entries, err := relations.ParseEagerLoad([]any{"Posts:rel_posts.id,rel_posts.title"})
	require.NoError(t, err)
	require.NoError(t, q.loadThrough(parents, &relCountry{}, desc, entries[0], nil, true))

	require.Equal(t, 1, recorder.count())
	stmt := recorder.at(t, 0)
	assert.Equal(t,
		`select "rel_posts"."id", "rel_posts"."title", "rel_users"."rel_country_id" as "laravel_through_key" from "rel_posts" inner join "rel_users" on "rel_users"."id" = "rel_posts"."rel_user_id" where "rel_users"."rel_country_id" in (?, ?)`,
		stmt.sql,
	)
	require.Len(t, c1.Posts, 1)
	assert.Equal(t, uint(70), c1.Posts[0].ID)
	assert.Equal(t, "Post A", c1.Posts[0].Title)
	assert.Empty(t, c2.Posts)
}

// ---------------------------------------------------------------------------
// Finding #9: OnlyTrashed and ApplyScope(SoftDeletingScope) reset withTrashed
// ---------------------------------------------------------------------------

func TestFinding9_OnlyTrashedAndApplySoftDeletingScopeResetWithTrashedOnDelete(t *testing.T) {
	mockLog := mockslog.NewLog(t)

	qOnly := newRelQueryWith(t, &remPost{}).WithTrashed().OnlyTrashed().Where("id", 1).(*OrmBuilder)
	sqlOnly := NewToSql(qOnly, mockLog, false).Delete()
	assert.True(t, strings.HasPrefix(sqlOnly, `update "rem_posts" set "deleted_at" = ?`), "expected soft-delete UPDATE, got %s", sqlOnly)

	qMounted := newRelQueryWith(t, &remPost{}).
		WithTrashed().
		ApplyScope(contractsorm.SoftDeletingScope, func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.WhereNull("rem_posts.deleted_at")
		}).
		Where("id", 1).(*OrmBuilder)
	sqlMounted := NewToSql(qMounted, mockLog, false).Delete()
	assert.True(t, strings.HasPrefix(sqlMounted, `update "rem_posts" set "deleted_at" = ?`), "expected soft-delete UPDATE, got %s", sqlMounted)
}

// ---------------------------------------------------------------------------
// Finding #11: OnQuery OfMany installs <related>.* before eager callback
// ---------------------------------------------------------------------------

func TestFinding11_OnQueryOfManyInstallsTableStarBeforeSelectSubCallback(t *testing.T) {
	q, recorder := newRecordingRelQuery(t, &remAliasUser{})
	desc, err := relations.ResolveRelation(&remAliasUser{}, "LatestPost")
	require.NoError(t, err)

	recorder.returnRows(`from "rem_alias_posts"`,
		[]string{"id", "user_id", "score", "title", "extra"},
		[]driver.Value{int64(11), int64(1), int64(5), "latest", int64(2)},
	)

	u := &remAliasUser{ID: 1}
	parents := []reflect.Value{reflect.ValueOf(u).Elem()}

	entries, err := relations.ParseEagerLoad([]any{
		"LatestPost",
		func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.SelectSub("select 2", "extra")
		},
	})
	require.NoError(t, err)
	require.NoError(t, q.loadHasOneOrMany(parents, &remAliasUser{}, desc, entries[0], nil, false))

	stmt := recorder.at(t, 0)
	assert.Contains(t, stmt.sql, `select "rem_alias_posts".*, (select 2) as "extra" from "rem_alias_posts"`)
	require.NotNil(t, u.LatestPost)
	assert.Equal(t, uint(11), u.LatestPost.ID)
	assert.Equal(t, "latest", u.LatestPost.Title)
}

// ---------------------------------------------------------------------------
// Finding #12: oneOfManyJoin wraps subquery alias with connection table prefix
// ---------------------------------------------------------------------------

func TestFinding12_OneOfManyJoinUsesTablePrefixOnSubqueryAlias(t *testing.T) {
	prefixedGrammar := querybuilder.NewBaseGrammar("app_")
	prefixedGrammar.Attach(prefixedGrammar)
	q := rebindGrammar(newRelQueryWith(t, &remAliasUser{}), "sqlite", prefixedGrammar)
	q.dbConfig.Prefix = "app_"

	t.Run("single-column LatestOfMany", func(t *testing.T) {
		built := q.WhereHas("LatestPost").(*OrmBuilder)
		sqlStr, _, err := built.compileSelect()
		require.NoError(t, err)
		assert.Contains(t, sqlStr, `) as "app_latest_post" on "app_latest_post"."id_aggregate" = "app_rem_alias_posts"."id"`)
	})

	t.Run("multi-column OfManyColumns", func(t *testing.T) {
		built := q.WhereHas("Tags").(*OrmBuilder)
		sqlStr, _, err := built.compileSelect()
		require.NoError(t, err)
		assert.Contains(t, sqlStr, `) as "app_tags_of_many" on "app_tags_of_many"."score_aggregate" = "app_rem_alias_posts"."score"`)
		assert.Contains(t, sqlStr, `) as "app_tags_of_many" on "app_tags_of_many"."id_aggregate" = "app_rem_alias_posts"."id"`)
	})
}

// ---------------------------------------------------------------------------
// Finding #13: ModelWithConnection dialect used for SelectSub / WhereIn / Subquery
// ---------------------------------------------------------------------------

func TestFinding13_ModelWithConnectionUsesTargetDialectForSubqueriesAndSelectSub(t *testing.T) {
	mysqlG := querybuilder.NewBaseGrammar("")
	mysqlG.SetValueWrapper(func(s string) string { return "`" + s + "`" })
	mysqlG.Attach(mysqlG)

	pgG := querybuilder.NewBaseGrammar("")
	pgG.Attach(pgG)

	source := rebindGrammar(compiledQuery(t, nil), "mysql", mysqlG)
	source.dbConfig = contractsdatabase.Config{Driver: "mysql", Connection: "default"}

	pgTarget := rebindGrammar(compiledQuery(t, nil), "postgres", pgG)
	pgTarget.dbConfig = contractsdatabase.Config{Driver: "postgres", Connection: "pg_conn"}

	source.queries = map[string]*OrmBuilder{"pg_conn": pgTarget}
	pgTarget.queries = source.queries

	sub := source.Clone().Model(&remPgPost{}).SelectRaw("count(*)").WhereColumn("pg_posts.user_id", "pg_users.id")
	outer := source.Clone().Model(&remPgUser{}).
		Select("pg_users.*").
		SelectSub(sub, "posts_count").
		WhereIn("id", source.Clone().Model(&remPgPost{}).Select("user_id")).
		WithCount("Posts").(*OrmBuilder)

	refreshed := outer.bindConnection()
	sqlStr, _, err := refreshed.compileSelect()
	require.NoError(t, err)
	assert.NotContains(t, sqlStr, "`", "must not freeze MySQL backticks onto PostgreSQL model query")
	assert.Contains(t, sqlStr, `(select count(*) from "pg_posts" where "pg_posts"."user_id" = "pg_users"."id") as "posts_count"`)
	assert.Contains(t, sqlStr, `where "id" in (select "user_id" from "pg_posts")`)
	assert.Contains(t, sqlStr, `as "posts_count"`)
}

// ---------------------------------------------------------------------------
// Finding #14: oneOfManyAlias avoids explicit Join tables and as-aliases
// ---------------------------------------------------------------------------

func TestFinding14_OneOfManyAliasAvoidsBuilderAndClosureJoinAliases(t *testing.T) {
	q := newRelQueryWith(t, &remAliasUser{})

	t.Run("builder OnQuery Join('authors', ...) collides with Authors relation", func(t *testing.T) {
		eagerQ, rec := newRecordingRelQuery(t, &remAliasUser{})
		rec.returnRows(`from "rem_alias_users"`, []string{"id"}, []driver.Value{int64(1)})
		var users []remAliasUser
		require.NoError(t, eagerQ.With("Authors").Get(&users))
		eagerChildSQL := rec.at(t, 1).sql
		assert.Contains(t, eagerChildSQL, `inner join "authors" on "authors"."user_id" = "rem_alias_posts"."user_id"`)
		assert.Contains(t, eagerChildSQL, `) as "authors_of_many" on "authors_of_many"."id_aggregate" = "rem_alias_posts"."id"`)

		sqlStr, _, err := q.Clone().WhereHas("Authors").(*OrmBuilder).compileSelect()
		require.NoError(t, err)
		assert.Contains(t, sqlStr, `) as "authors_of_many" on "authors_of_many"."id_aggregate" = "rem_alias_posts"."id"`)
	})

	t.Run("OfManyColumns closure Join('other_tags as tags', ...) collides with Tags relation", func(t *testing.T) {
		sqlStr, _, err := q.Clone().WhereHas("Tags").(*OrmBuilder).compileSelect()
		require.NoError(t, err)
		assert.Contains(t, sqlStr, `inner join "other_tags" as "tags"`)
		assert.Contains(t, sqlStr, `) as "tags_of_many" on "tags_of_many"."score_aggregate" = "rem_alias_posts"."score"`)
		assert.Contains(t, sqlStr, `) as "tags_of_many" on "tags_of_many"."id_aggregate" = "rem_alias_posts"."id"`)
	})
}

// ---------------------------------------------------------------------------
// Finding #15: UpdateOrCreate isolates createWithUniqueRetry and clean Save
// ---------------------------------------------------------------------------

type uniqueRaceDriver struct {
	recordingSQLDriver
	failInsertOnce bool
	selectCount    int
}

type uniqueRaceConn struct {
	recordingConn
	raceDriver *uniqueRaceDriver
}

type uniqueRaceStmt struct {
	driver *uniqueRaceDriver
	query  string
}

func (s *uniqueRaceStmt) Close() error  { return nil }
func (s *uniqueRaceStmt) NumInput() int { return -1 }
func (s *uniqueRaceStmt) Exec(args []driver.Value) (driver.Result, error) {
	s.driver.record(s.query, args)
	if s.driver.failInsertOnce && strings.HasPrefix(strings.ToLower(strings.TrimSpace(s.query)), "insert ") {
		s.driver.failInsertOnce = false
		return nil, errors.New("UNIQUE constraint failed: rel_users.name")
	}
	return &recordingResult{id: 1}, nil
}
func (s *uniqueRaceStmt) Query(args []driver.Value) (driver.Rows, error) {
	s.driver.record(s.query, args)
	s.driver.selectCount++
	if s.driver.selectCount == 1 {
		return emptyDriverRows{}, nil
	}
	return &cannedDriverRows{
		columns: []string{"id", "name"},
		rows:    [][]driver.Value{{int64(42), "alice"}},
	}, nil
}

func (c *uniqueRaceConn) Prepare(query string) (driver.Stmt, error) {
	return &uniqueRaceStmt{driver: c.raceDriver, query: query}, nil
}

type uniqueRaceConnector struct{ driver *uniqueRaceDriver }

func (c uniqueRaceConnector) Connect(context.Context) (driver.Conn, error) {
	return &uniqueRaceConn{recordingConn: recordingConn{driver: &c.driver.recordingSQLDriver}, raceDriver: c.driver}, nil
}
func (c uniqueRaceConnector) Driver() driver.Driver { return &c.driver.recordingSQLDriver }

type remUniqueUser struct {
	ID   uint   `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
}

func (remUniqueUser) TableName() string { return "rel_users" }

func TestFinding15_UpdateOrCreateAfterUniqueRaceEmitsCleanPrimaryKeyUpdate(t *testing.T) {
	drv := &uniqueRaceDriver{failInsertOnce: true}
	sqlDB := sql.OpenDB(uniqueRaceConnector{driver: drv})
	t.Cleanup(func() { _ = sqlDB.Close() })

	q := newDialectQuery(context.Background(), nil, contractsdatabase.Config{Driver: "sqlite"}, sqlDB, nil, nil, nil, nil, nil)
	q.model = &remUniqueUser{}

	var dest remUniqueUser
	err := q.UpdateOrCreate(&dest, map[string]any{"name": "alice"}, map[string]any{"name": "alice_updated"})
	require.NoError(t, err)
	assert.Equal(t, uint(42), dest.ID)
	assert.Equal(t, "alice_updated", dest.Name)

	// Receiver q must remain completely clean (no leaked WHERE or LIMIT 1).
	assert.Empty(t, q.query.State().Wheres)
	assert.Nil(t, q.query.State().Limit)

	// Final statement must be a clean primary-key UPDATE without `limit 1` or `rowid in (...)`.
	updateStmt := drv.last(t)
	assert.Equal(t, `update "rel_users" set "name" = ? where "id" = ?`, updateStmt.sql)
	assert.Equal(t, driverBindings([]any{"alice_updated", uint(42)}), updateStmt.args)
}

// ---------------------------------------------------------------------------
// Finding #16: mergeMountedScopes preserves RemoveScope + ApplyScope tail order
// ---------------------------------------------------------------------------

func TestFinding16_MergeMountedScopesPreservesRemountTailOrder(t *testing.T) {
	q := newRelQueryWith(t, &remScopedOrderUser{})

	t.Run("WhereHas callback RemoveScope('a').ApplyScope('a', ...) runs after 'b'", func(t *testing.T) {
		built := q.Clone().WhereHas("Posts", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.RemoveScope("a").ApplyScope("a", func(inner contractsorm.EngineQuery) contractsorm.EngineQuery {
				return inner.Where("a_remounted", 9)
			})
		}).(*OrmBuilder)

		sqlStr, bindings, err := built.compileSelect()
		require.NoError(t, err)
		assert.Contains(t, sqlStr, `and "b_orig" = ? and "a_remounted" = ?`)
		assert.Equal(t, []any{2, 9}, bindings)
	})

	t.Run("WhereHas callback ApplyScope('a', ...) without RemoveScope replaces in place before 'b'", func(t *testing.T) {
		built := q.Clone().WhereHas("Posts", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.ApplyScope("a", func(inner contractsorm.EngineQuery) contractsorm.EngineQuery {
				return inner.Where("a_replaced", 9)
			})
		}).(*OrmBuilder)

		sqlStr, bindings, err := built.compileSelect()
		require.NoError(t, err)
		assert.Contains(t, sqlStr, `and "a_replaced" = ? and "b_orig" = ?`)
		assert.Equal(t, []any{9, 2}, bindings)
	})

	t.Run("OfMany closure RemoveScope('a').ApplyScope('a', ...) runs after 'b' on every aggregate level", func(t *testing.T) {
		built := q.Clone().WhereHas("LatestPost").(*OrmBuilder)
		sqlStr, bindings, err := built.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, 2, strings.Count(sqlStr, `"b_orig" = ? and "a_remounted" = ?`), "expected remount order in both OfMany levels, got: %s", sqlStr)
		assert.Equal(t, []any{2, 9, 2, 9, 1, 2}, bindings)
	})
}

// ---------------------------------------------------------------------------
// Finding #17: External query returned by mounted scope is never mutated
// ---------------------------------------------------------------------------

func TestFinding17_MountedScopeReturningExternalQueryDoesNotMutateExternalHandle(t *testing.T) {
	other := newRelQueryWith(t, &relUser{}).Where("a", 1).OrWhere("b", 2).(*OrmBuilder)
	wantOtherSQL, wantOtherBindings, err := other.compileSelect()
	require.NoError(t, err)

	outer := newRelQueryWith(t, &relUser{}).
		Where("seed", 0).
		ApplyScope("s1", func(_ contractsorm.EngineQuery) contractsorm.EngineQuery { return other }).
		ApplyScope("s2", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery { return sq.Where("c", 3) }).(*OrmBuilder)

	outerSQL, outerBindings, err := outer.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select * from "rel_users" where ("a" = ? or "b" = ?) and "c" = ?`, outerSQL)
	assert.Equal(t, []any{1, 2, 3}, outerBindings)

	gotOtherSQL, gotOtherBindings, err := other.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, wantOtherSQL, gotOtherSQL, "external handle must remain ungrouped and without s2's clause")
	assert.Equal(t, wantOtherBindings, gotOtherBindings)
	assert.False(t, other.scopesApplied)
}

// ---------------------------------------------------------------------------
// Findings #19, #20, #21, #22, #23: Nested isolation, SelectSub, nil guards,
// first-error preservation, and zero-clone transient error cleanup
// ---------------------------------------------------------------------------

func TestFinding19_OrmWhereClosureReturningExternalBuilderIsIsolated(t *testing.T) {
	shared := newRelQueryWith(t, &relUser{}).Where("status", "active").(*OrmBuilder)
	outer := newRelQueryWith(t, &relUser{}).
		Where(func(contractsorm.EngineQuery) contractsorm.EngineQuery { return shared }).(*OrmBuilder)

	// Mutate shared after embedding it into outer.
	shared.Where("role", "admin")

	sqlStr, bindings, err := outer.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select * from "rel_users" where ("status" = ?)`, sqlStr)
	assert.Equal(t, []any{"active"}, bindings)
}

func TestFinding20_OrmSelectSubShortCircuitsOnPriorErrorAndHandlesNilGrammarBuilder(t *testing.T) {
	called := false
	q := newRelQueryWith(t, &relUser{}).
		WhereIn("id", "not-a-slice").
		SelectSub(func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			called = true
			return sq.Table("rel_posts").Select("id")
		}, "x").(*OrmBuilder)
	assert.False(t, called, "SelectSub must not invoke closure when receiver already carries an error")
	_, _, err := q.compileSelect()
	require.ErrorIs(t, err, errors.QueryWhereInValuesInvalid)

	grammarlessSub := querybuilder.NewBuilder(nil).From("rel_posts", "").Select("title").Where("id", 7)
	q2 := newRelQueryWith(t, &relUser{}).Select("id").SelectSub(grammarlessSub, "post_title").(*OrmBuilder)
	sqlStr, bindings, err := q2.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select "id", (select "title" from "rel_posts" where "id" = ?) as "post_title" from "rel_users"`, sqlStr)
	assert.Equal(t, []any{7}, bindings)
}

func TestFinding21_UninitializedOrmBuilderSubqueryAndNestedWhereDoNotPanic(t *testing.T) {
	cases := []struct {
		name  string
		build func() *OrmBuilder
	}{
		{
			name: "Where RHS subquery",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &relUser{}).Where("id", "=", &OrmBuilder{}).(*OrmBuilder)
			},
		},
		{
			name: "SelectSub",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &relUser{}).SelectSub(&OrmBuilder{}, "x").(*OrmBuilder)
			},
		},
		{
			name: "Where nested closure",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &relUser{}).Where(func(contractsorm.EngineQuery) contractsorm.EngineQuery {
					return &OrmBuilder{}
				}).(*OrmBuilder)
			},
		},
		{
			name: "Array tuple nested closure",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &relUser{}).Where([]any{
					[]any{func(contractsorm.EngineQuery) contractsorm.EngineQuery { return &OrmBuilder{} }},
				}).(*OrmBuilder)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.NotPanics(t, func() {
				q := tc.build()
				_, _, err := q.compileSelect()
				require.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)
			})
		})
	}
}

func TestFinding22_WithErrorPreservesEarlierQueryBuilderError(t *testing.T) {
	q := newRelQueryWith(t, &relUser{}).
		WhereIn("id", "not-a-slice").
		WhereAll([]string{"name"}).
		WhereAny([]string{"name"}).
		WhereNone([]string{"name"}).(*OrmBuilder)

	_, _, err := q.compileSelect()
	require.ErrorIs(t, err, errors.QueryWhereInValuesInvalid)

	qMorph := newRelQueryWith(t, &c1Comment{}).
		WhereIn("id", "not-a-slice").
		WhereNotMorphedTo("Commentable", nil).(*OrmBuilder)
	_, _, err = qMorph.compileSelect()
	require.ErrorIs(t, err, errors.QueryWhereInValuesInvalid)
}

type transientFailGrammar struct {
	*querybuilder.BaseGrammar
	failNext bool
}

func (g *transientFailGrammar) CompileSelect(b core.Query) string {
	if g.failNext {
		g.failNext = false
		b.SetError(errors.DatabaseDialectComponentsMissing)
		return ""
	}
	return g.BaseGrammar.CompileSelect(b)
}

func TestFinding23_ZeroCloneCompileBuilderClearsTransientGrammarError(t *testing.T) {
	g := &transientFailGrammar{BaseGrammar: querybuilder.NewBaseGrammar(""), failNext: true}
	g.Attach(g)

	q, rec := newRecordingRelQuery(t, &relUser{})
	q = rebindGrammar(q, "sqlite", g).Where("id", 1).(*OrmBuilder)

	// First compile fails via transient grammar SetError on the zero-clone path.
	_, _, err := q.compileSelect()
	require.ErrorIs(t, err, errors.DatabaseDialectComponentsMissing)
	assert.NoError(t, q.query.Error(), "zero-clone restore must clear transient compile error from r.query")

	// Subsequent compile on the same unowned receiver succeeds cleanly!
	sqlStr, bindings, err := q.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select * from "rel_users" where "id" = ?`, sqlStr)
	assert.Equal(t, []any{1}, bindings)

	// Also verify GetCountForPagination and CursorPaginate report transient grammar error while leaving q.query clean.
	g.failNext = true
	_, err = q.GetCountForPagination()
	require.ErrorIs(t, err, errors.DatabaseDialectComponentsMissing)
	assert.NoError(t, q.query.Error())

	g.failNext = true
	var users []relUser
	_, err = q.OrderBy("id").CursorPaginate(10, "", &users)
	require.ErrorIs(t, err, errors.DatabaseDialectComponentsMissing)
	assert.NoError(t, q.query.Error())
	_ = rec
}
