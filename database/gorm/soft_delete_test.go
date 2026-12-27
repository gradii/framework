package gorm

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/errors"
)

// softDeleteUser carries the framework's own soft-delete type, which is what makes this package
// build the predicate and the delete rewrite instead of leaving them to GORM.
type softDeleteUser struct {
	ID        uint
	Name      string
	DeletedAt databaseorm.DeletedAt `gorm:"column:deleted_at"`
}

func (softDeleteUser) TableName() string { return "soft_users" }

func (softDeleteUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{Related: &softDeletePost{}, ForeignKey: "user_id"},
	}
}

type softDeletePost struct {
	ID        uint
	UserID    uint
	Title     string
	DeletedAt databaseorm.DeletedAt `gorm:"column:deleted_at"`
}

func (softDeletePost) TableName() string { return "soft_posts" }

type nonSoftDeleteUser struct {
	ID   uint
	Name string
}

func (nonSoftDeleteUser) TableName() string { return "plain_users" }

func softDeleteSQL(t *testing.T, q *OrmBuilder, dest any) string {
	t.Helper()

	statement, _, err := q.forTarget(dest).compileSelect()
	require.NoError(t, err)

	return statement
}

func TestSoftDeletePredicate_AppliesToFrameworkType(t *testing.T) {
	q := newRelQueryWith(t, &softDeleteUser{})

	assert.Contains(t, softDeleteSQL(t, q, &softDeleteUser{}), `"soft_users"."deleted_at" is null`)
}

func TestSoftDeletePredicate_SkippedWhenWithTrashed(t *testing.T) {
	q := newRelQueryWith(t, &softDeleteUser{}).WithTrashed().(*OrmBuilder)

	assert.NotContains(t, softDeleteSQL(t, q, &softDeleteUser{}), "deleted_at")
}

// OnlyTrashed keeps a predicate, but inverts it: the default "is null" is replaced by "is not null",
// exactly as Laravel's SoftDeletes::onlyTrashed drops the scope and adds whereNotNull(deleted_at).
func TestSoftDeletePredicate_OnlyTrashedInvertsPredicate(t *testing.T) {
	q := newRelQueryWith(t, &softDeleteUser{}).OnlyTrashed().(*OrmBuilder)

	sql := softDeleteSQL(t, q, &softDeleteUser{})
	assert.Contains(t, sql, `"soft_users"."deleted_at" is not null`)
	assert.NotContains(t, sql, `"soft_users"."deleted_at" is null`)
}

// OnlyTrashed wins over WithTrashed regardless of call order, matching Laravel where the whereNotNull
// macro's predicate survives the scope removal both ways round.
func TestSoftDeletePredicate_OnlyTrashedOverridesWithTrashed(t *testing.T) {
	q := newRelQueryWith(t, &softDeleteUser{}).WithTrashed().(*OrmBuilder).OnlyTrashed().(*OrmBuilder)

	assert.Contains(t, softDeleteSQL(t, q, &softDeleteUser{}), `"soft_users"."deleted_at" is not null`)
}

// A model carrying the framework's own type has its delete rewritten into an update that stamps
// deleted_at, and the rewrite keeps the "not already deleted" predicate.
func TestSoftDeleteOrDelete_RewritesFrameworkTypeToUpdate(t *testing.T) {
	q := newRelQueryWith(t, &softDeleteUser{}).Where("id", 1).(*OrmBuilder)

	column, ok := q.softDeleteColumn()
	require.True(t, ok, "a delete of this model must be rewritten")

	statement, bindings, err := q.compileSoftDeleteUpdate(map[string]any{column: q.softDeleteValue()})
	require.NoError(t, err)

	assert.Contains(t, statement, `update "soft_users" set "deleted_at" = ?`)
	// The predicate is a structured where, so the grammar renders its lowercase "is null".
	assert.Contains(t, statement, `"soft_users"."deleted_at" is null`)
	assert.Contains(t, statement, `"id" = ?`)
	// The stamped value comes first because the set values precede the where bindings.
	assert.Len(t, bindings, 2)
	assert.Equal(t, 1, bindings[1])
}

// WithTrashed removes only SoftDeletingScope, so Delete still soft-deletes (stamping deleted_at)
// without appending `AND deleted_at IS NULL`, matching Laravel's User::withTrashed()->where(...)->delete().
// Only ForceDelete executes a physical DELETE FROM on soft-deletable models.
func TestSoftDeleteOrDelete_WithTrashedStillSoftDeletesWithoutNullPredicate(t *testing.T) {
	q := newRelQueryWith(t, &softDeleteUser{}).Where("id", 1).(*OrmBuilder).WithTrashed().(*OrmBuilder)

	column, ok := q.softDeleteColumn()
	require.True(t, ok, "WithTrashed().Delete() must still soft-delete soft-deletable models")

	statement, bindings, err := q.compileSoftDeleteUpdate(map[string]any{column: q.softDeleteValue()})
	require.NoError(t, err)

	assert.Equal(t, `update "soft_users" set "deleted_at" = ? where "id" = ?`, statement)
	assert.Len(t, bindings, 2)
	assert.Equal(t, 1, bindings[1])
}

// A delete with nothing naming its rows is refused rather than compiled into a statement that would
// empty the table.
func TestCompileDelete_RefusesEveryRow(t *testing.T) {
	q := newRelQueryWith(t, &softDeleteUser{}).WithTrashed().(*OrmBuilder)

	_, _, err := q.compileDelete()
	assert.ErrorIs(t, err, errors.OrmMissingWhereClause)
}

// A framework soft delete rewritten into an update compiles when nothing but the model's own
// soft-delete predicate names its rows: the predicate is a WHERE the compiled statement carries, and
// the missing-where guard reads the compiled where clause, so `Model(&user{}).Delete()` on a
// soft-delete model soft-deletes the live rows the way Laravel's `User::query()->delete()` does
// (oracle, sqlite: `update "users" set "deleted_at" = ?, "updated_at" = ? where "users"."deleted_at" is null`).
func TestCompileSoftDeleteUpdate_SoftDeleteWhereSatisfiesGuard(t *testing.T) {
	q := newRelQueryWith(t, &softDeleteUser{})

	column, ok := q.softDeleteColumn()
	require.True(t, ok, "a delete of this model must be rewritten into an update")

	statement, bindings, err := q.compileSoftDeleteUpdate(map[string]any{column: q.softDeleteValue()})
	require.NoError(t, err)

	assert.Equal(t, `update "soft_users" set "deleted_at" = ? where "soft_users"."deleted_at" is null`, statement)
	assert.Len(t, bindings, 1)
}

func TestSoftDeletePredicate_WithoutTrashedMatrix(t *testing.T) {
	// Oracle (illuminate/database v12.55.1, sqlite): withoutTrashed() removes SoftDeletingScope and
	// appends whereNull(qualifiedDeletedAtColumn) at the call position, symmetric with onlyTrashed().
	cases := []struct {
		name     string
		build    func() *OrmBuilder
		wantSQL  string
		wantArgs []any
	}{
		{
			name:     "withoutTrashed alone",
			build:    func() *OrmBuilder { return newRelQueryWith(t, &softDeleteUser{}).WithoutTrashed().(*OrmBuilder) },
			wantSQL:  `select * from "soft_users" where "soft_users"."deleted_at" is null`,
			wantArgs: []any{},
		},
		{
			name: "withTrashed then withoutTrashed",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).WithTrashed().WithoutTrashed().(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where "soft_users"."deleted_at" is null`,
			wantArgs: []any{},
		},
		{
			name: "withoutTrashed then withTrashed keeps explicit is null",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).WithoutTrashed().WithTrashed().(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where "soft_users"."deleted_at" is null`,
			wantArgs: []any{},
		},
		{
			name: "onlyTrashed then withoutTrashed",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).OnlyTrashed().WithoutTrashed().(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where "soft_users"."deleted_at" is not null and "soft_users"."deleted_at" is null`,
			wantArgs: []any{},
		},
		{
			name: "withoutTrashed then onlyTrashed",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).WithoutTrashed().OnlyTrashed().(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where "soft_users"."deleted_at" is null and "soft_users"."deleted_at" is not null`,
			wantArgs: []any{},
		},
		{
			name: "where -> withoutTrashed -> where preserves call position",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).Where("name", "a").WithoutTrashed().Where("id", 2).(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where "name" = ? and "soft_users"."deleted_at" is null and "id" = ?`,
			wantArgs: []any{"a", 2},
		},
		{
			name: "orWhere then withoutTrashed is not regrouped",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).Where("name", "a").OrWhere("id", 2).WithoutTrashed().(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where "name" = ? or "id" = ? and "soft_users"."deleted_at" is null`,
			wantArgs: []any{"a", 2},
		},
		{
			name: "withoutTrashed survives RemoveScope(SoftDeletingScope)",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).WithoutTrashed().RemoveScope(contractsorm.SoftDeletingScope).(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where "soft_users"."deleted_at" is null`,
			wantArgs: []any{},
		},
		{
			name: "ApplyScope(SoftDeletingScope) before withoutTrashed is dropped",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).
					ApplyScope(contractsorm.SoftDeletingScope, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
						return q.Where("name", "custom")
					}).
					WithoutTrashed().(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where "soft_users"."deleted_at" is null`,
			wantArgs: []any{},
		},
		{
			name: "ApplyScope(SoftDeletingScope) after withoutTrashed runs after explicit is null",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).
					WithoutTrashed().
					ApplyScope(contractsorm.SoftDeletingScope, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
						return q.Where("name", "custom")
					}).(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where "soft_users"."deleted_at" is null and "name" = ?`,
			wantArgs: []any{"custom"},
		},
		{
			name: "duplicate withoutTrashed calls each write their own predicate",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).WithoutTrashed().WithoutTrashed().(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where "soft_users"."deleted_at" is null and "soft_users"."deleted_at" is null`,
			wantArgs: []any{},
		},
		{
			name: "nested closure withoutTrashed does not remove outer SoftDeletingScope",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).
					Where(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
						return q.WithTrashed().WithoutTrashed()
					}).(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where ("soft_users"."deleted_at" is null) and "soft_users"."deleted_at" is null`,
			wantArgs: []any{},
		},
		{
			name: "whereHas with withTrashed then withoutTrashed emits single is null",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).
					WhereHas("Posts", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
						return q.WithTrashed().WithoutTrashed()
					}).(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where exists (select * from "soft_posts" where "soft_users"."id" = "soft_posts"."user_id" and "soft_posts"."deleted_at" is null) and "soft_users"."deleted_at" is null`,
			wantArgs: []any{},
		},
		{
			name: "whereHas preserves withoutTrashed call position",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).
					WhereHas("Posts", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
						return q.Where("title", "x").WithoutTrashed().Where("id", 7)
					}).(*OrmBuilder)
			},
			wantSQL:  `select * from "soft_users" where exists (select * from "soft_posts" where "soft_users"."id" = "soft_posts"."user_id" and "title" = ? and "soft_posts"."deleted_at" is null and "id" = ?) and "soft_users"."deleted_at" is null`,
			wantArgs: []any{"x", 7},
		},
		{
			name: "withCount with withTrashed then withoutTrashed emits single is null",
			build: func() *OrmBuilder {
				return newRelQueryWith(t, &softDeleteUser{}).
					WithCount(contractsorm.RelationCount{
						Name: "Posts",
						Callback: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
							return q.WithTrashed().WithoutTrashed()
						},
					}).(*OrmBuilder)
			},
			wantSQL:  `select "soft_users".*, (select count(*) from "soft_posts" where "soft_users"."id" = "soft_posts"."user_id" and "soft_posts"."deleted_at" is null) as "posts_count" from "soft_users" where "soft_users"."deleted_at" is null`,
			wantArgs: []any{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			statement, bindings, err := tc.build().forTarget(&softDeleteUser{}).compileSelect()
			require.NoError(t, err)
			assert.Equal(t, tc.wantSQL, statement)
			if len(tc.wantArgs) == 0 {
				assert.Empty(t, bindings)
			} else {
				assert.Equal(t, tc.wantArgs, bindings)
			}
		})
	}
}

func TestSoftDeletePredicate_WithoutTrashedDeleteAndNonSoftDelete(t *testing.T) {
	t.Run("withTrashed then withoutTrashed re-enables soft delete rewrite", func(t *testing.T) {
		q := newRelQueryWith(t, &softDeleteUser{}).Where("id", 1).WithTrashed().WithoutTrashed().(*OrmBuilder)

		column, ok := q.softDeleteColumn()
		require.True(t, ok, "WithoutTrashed after WithTrashed must restore soft-delete rewrite")

		statement, bindings, err := q.compileSoftDeleteUpdate(map[string]any{column: q.softDeleteValue()})
		require.NoError(t, err)
		assert.Equal(t, `update "soft_users" set "deleted_at" = ? where "id" = ? and "soft_users"."deleted_at" is null`, statement)
		assert.Len(t, bindings, 2)
		assert.Equal(t, 1, bindings[1])
	})

	t.Run("forceDelete preserves explicit withoutTrashed predicate", func(t *testing.T) {
		q := newRelQueryWith(t, &softDeleteUser{}).WithoutTrashed().Where("id", 1).(*OrmBuilder)

		statement, bindings, err := q.compileForceDelete()
		require.NoError(t, err)
		assert.Equal(t, `delete from "soft_users" where "soft_users"."deleted_at" is null and "id" = ?`, statement)
		assert.Equal(t, []any{1}, bindings)
	})

	t.Run("non-soft-delete model treats WithoutTrashed as no-op and rejects unguarded delete", func(t *testing.T) {
		q := newRelQueryWith(t, &nonSoftDeleteUser{}).WithoutTrashed().(*OrmBuilder)

		statement, bindings, err := q.forTarget(&nonSoftDeleteUser{}).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "plain_users"`, statement)
		assert.Empty(t, bindings)

		_, _, err = q.compileDelete()
		assert.ErrorIs(t, err, errors.OrmMissingWhereClause)
	})
}
