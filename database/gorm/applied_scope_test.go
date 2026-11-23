package gorm

import (
	"database/sql/driver"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/errors"
)

// This file pins the builder-local scope surface: ApplyScope mounts a named scope on one query and
// RemoveScope removes it — Laravel's withGlobalScope($name, $scope) / withoutGlobalScope($name) on
// the builder rather than on the model. The scope belongs to the query, runs when a statement is
// prepared from it, and is copied by Clone(); nothing here reaches a query built elsewhere, which is
// the difference from the model-declared global scopes the same machinery used to serve.
//
// The model-declared form is pinned next door (scope_test.go, named_scope_removal_test.go); the two
// share the application step (withScopesApplied) and the removal gate (scopeRemoved), so the
// grouping, ordering and removal semantics below are the same semantics those files pin.
//
// Oracle (illuminate/database v12.55.1, real sqlite,
// /Users/dog/.claude/jobs/013c27a0/tmp/phaseb/builder_scope_probe.php -> builder_scope_probe.out):
// withGlobalScope on the builder mounts in call order and re-mounting a name replaces its callback in
// place (A: `where "z_col" = ? and "b_col" = ?`); withoutGlobalScope drops the entry so a later mount
// appends last (B: `where "b_col" = ? and "z_col" = ?`); a scope removing a later one makes it not run
// (C: `where "a_col" = ?`); a removal leaves a clause a scope already wrote (D: onlyTrashed then
// withoutGlobalScope(SoftDeletingScope::class) keeps `"deleted_at" is not null`); an or-chain groups
// as its own nested where (E); and removing a name nothing registered is a no-op that the later mount
// still applies (G).

// appliedScopeUser is a soft-delete model that declares no scopes of its own: the built-in
// soft-delete predicate is then the only thing that constrains a query on it besides what the
// builder mounts.
type appliedScopeUser struct {
	ID   uint
	Name string

	databaseorm.SoftDeletes
}

func (appliedScopeUser) TableName() string { return "asu_users" }

// appliedScopeSQL compiles the read a caller's query performs, which is where the mounted scopes
// land: compileSelect goes through newBuilder, and newBuilder applies them on the statement's copy.
func appliedScopeSQL(t *testing.T, q *OrmBuilder) (string, []any) {
	t.Helper()

	statement, bindings, err := q.compileSelect()
	require.NoError(t, err)

	return statement, bindings
}

// TestApplyScope_MountsInOrderAndAppliesOnCompile pins the mount order as the application order, the
// way a model's scopes applied in registration order, and pins that the receiver keeps its mounts
// across compiles: the statement is built from a copy, so nothing is consumed.
func TestApplyScope_MountsInOrderAndAppliesOnCompile(t *testing.T) {
	query := compiledQuery(t, &relUser{}, Conditions{}).
		ApplyScope("first_scope", func(q contractsorm.Query) contractsorm.Query { return q.Where("a_col", 1) }).
		ApplyScope("second_scope", func(q contractsorm.Query) contractsorm.Query { return q.Where("b_col", 2) }).(*OrmBuilder)

	statement, bindings := appliedScopeSQL(t, query)
	assert.Contains(t, statement, `where "a_col" = ? and "b_col" = ?`)
	assert.Equal(t, []any{1, 2}, bindings)

	// A second compile reads the same statement: the mounts stay on the query.
	again, bindings := appliedScopeSQL(t, query)
	assert.Equal(t, statement, again)
	assert.Equal(t, []any{1, 2}, bindings)
}

// TestApplyScope_RemountReplacesInPlace pins the identity rule: the name is the scope's key, so
// mounting it again replaces the callback and keeps the position the first mount gave it.
func TestApplyScope_RemountReplacesInPlace(t *testing.T) {
	query := compiledQuery(t, &relUser{}, Conditions{}).
		ApplyScope("first_scope", func(q contractsorm.Query) contractsorm.Query { return q.Where("a_col", 1) }).
		ApplyScope("second_scope", func(q contractsorm.Query) contractsorm.Query { return q.Where("b_col", 2) }).
		ApplyScope("first_scope", func(q contractsorm.Query) contractsorm.Query { return q.Where("z_col", 9) }).(*OrmBuilder)

	statement, bindings := appliedScopeSQL(t, query)
	assert.Contains(t, statement, `where "z_col" = ? and "b_col" = ?`)
	assert.NotContains(t, statement, `"a_col"`)
	assert.Equal(t, []any{9, 2}, bindings)
}

// TestApplyScope_AfterRemoveScopeIsAFreshMount pins the other half of the identity rule: RemoveScope
// drops the entry, so mounting the name again appends it at the end — a fresh mount, not a
// resurrection of the old position — and clears the removal it recorded.
func TestApplyScope_AfterRemoveScopeIsAFreshMount(t *testing.T) {
	query := compiledQuery(t, &relUser{}, Conditions{}).
		ApplyScope("first_scope", func(q contractsorm.Query) contractsorm.Query { return q.Where("a_col", 1) }).
		ApplyScope("second_scope", func(q contractsorm.Query) contractsorm.Query { return q.Where("b_col", 2) }).
		RemoveScope("first_scope").
		ApplyScope("first_scope", func(q contractsorm.Query) contractsorm.Query { return q.Where("z_col", 9) }).(*OrmBuilder)

	statement, bindings := appliedScopeSQL(t, query)
	assert.Contains(t, statement, `where "b_col" = ? and "z_col" = ?`)
	assert.Equal(t, []any{2, 9}, bindings)
}

// TestRemoveScope_DropsTheBuiltInSoftDeleteScope pins that the removal reaches the predicate the
// framework mounts by itself: the soft-delete scope is mounted when the statement is prepared, after
// the caller's removal was recorded, so the removal is what governs it — the remove-before-resolve
// rule, expressed through the name Laravel registers the scope under.
func TestRemoveScope_DropsTheBuiltInSoftDeleteScope(t *testing.T) {
	defaultStatement, _ := appliedScopeSQL(t, compiledQuery(t, &appliedScopeUser{}, Conditions{}))
	assert.Contains(t, defaultStatement, `"asu_users"."deleted_at" is null`)

	removed, ok := compiledQuery(t, &appliedScopeUser{}, Conditions{}).
		RemoveScope(contractsorm.SoftDeletingScope).(*OrmBuilder)
	require.True(t, ok)

	statement, _ := appliedScopeSQL(t, removed)
	assert.Equal(t, `select * from "asu_users"`, statement)
}

// TestRemoveScope_GovernsAScopeMountedLater pins that the removal is recorded even when nothing is
// mounted under the name yet: a model scope queued afterwards — the mount a statement's preparation
// performs — is skipped, the way withoutGlobalScope unsets a registration that arrives later.
func TestRemoveScope_GovernsAScopeMountedLater(t *testing.T) {
	query, ok := compiledQuery(t, &namedScopeSoftUser{}, Conditions{}).RemoveScope("nsu_scope").(*OrmBuilder)
	require.True(t, ok)

	statement, bindings, err := query.compileSelect()
	require.NoError(t, err)

	assert.NotContains(t, statement, `"name" = ?`)
	assert.Contains(t, statement, `"nsu_users"."deleted_at" is null`)
	assert.Empty(t, bindings)
}

// TestRemoveScope_LeavesClausesAlreadyWritten pins that a removal is not retroactive: OnlyTrashed
// writes its "is not null" at the call position, and removing the soft-delete scope afterwards
// neither drops that clause nor brings the default predicate back.
func TestRemoveScope_LeavesClausesAlreadyWritten(t *testing.T) {
	query, ok := compiledQuery(t, &appliedScopeUser{}, Conditions{}).
		OnlyTrashed().RemoveScope(contractsorm.SoftDeletingScope).(*OrmBuilder)
	require.True(t, ok)

	statement, _ := appliedScopeSQL(t, query)
	assert.Contains(t, statement, `"asu_users"."deleted_at" is not null`)
	assert.NotContains(t, statement, `"asu_users"."deleted_at" is null`)
}

// TestApplyScope_AScopeThatRemovesALaterScopeSkipsIt pins what happens when a scope removes another
// one while the statement is being prepared: the removal decides that the later scope does not run,
// and the clauses the earlier scope already wrote stay.
func TestApplyScope_AScopeThatRemovesALaterScopeSkipsIt(t *testing.T) {
	query := compiledQuery(t, &relUser{}, Conditions{}).
		ApplyScope("first_scope", func(q contractsorm.Query) contractsorm.Query {
			return q.Where("a_col", 1).RemoveScope("second_scope")
		}).
		ApplyScope("second_scope", func(q contractsorm.Query) contractsorm.Query { return q.Where("b_col", 2) }).(*OrmBuilder)

	statement, bindings := appliedScopeSQL(t, query)
	assert.Contains(t, statement, `where "a_col" = ?`)
	assert.NotContains(t, statement, `"b_col"`)
	assert.Equal(t, []any{1}, bindings)
}

// TestApplyScope_BelongsToTheBuilder pins ownership: Clone() copies the mounts and the copy's own
// mounts never reach the original, while a query built from the same connection — what
// Orm.Query() hands a caller — starts with none.
func TestApplyScope_BelongsToTheBuilder(t *testing.T) {
	original := compiledQuery(t, &relUser{}, Conditions{}).
		ApplyScope("first_scope", func(q contractsorm.Query) contractsorm.Query { return q.Where("a_col", 1) }).(*OrmBuilder)

	cloned, ok := original.Clone().(*OrmBuilder)
	require.True(t, ok)
	cloned = cloned.ApplyScope("second_scope", func(q contractsorm.Query) contractsorm.Query { return q.Where("b_col", 2) }).(*OrmBuilder)

	statement, bindings := appliedScopeSQL(t, original)
	assert.Contains(t, statement, `where "a_col" = ?`)
	assert.NotContains(t, statement, `"b_col"`)
	assert.Equal(t, []any{1}, bindings)

	statement, bindings = appliedScopeSQL(t, cloned)
	assert.Contains(t, statement, `where "a_col" = ? and "b_col" = ?`)
	assert.Equal(t, []any{1, 2}, bindings)

	statement, bindings = appliedScopeSQL(t, compiledQuery(t, &relUser{}, Conditions{}))
	assert.NotContains(t, statement, `"a_col"`)
	assert.Empty(t, bindings)
}

// TestApplyScope_NilMountsNothing pins the degenerate call: a nil callback has nothing to run, so it
// mounts nothing and records no removal.
func TestApplyScope_NilMountsNothing(t *testing.T) {
	query := compiledQuery(t, &relUser{}, Conditions{}).ApplyScope("noop_scope", nil).(*OrmBuilder)

	statement, _ := appliedScopeSQL(t, query)
	assert.Equal(t, `select * from "rel_users"`, statement)
}

// TestApplyScope_GroupsAnOrChain pins Eloquent's callScope grouping for a mounted scope: the
// scope's or-chain becomes its own nested where, and the chain it was appended to becomes one too —
// the grouping a model's scope gets, since both run through applyScope.
func TestApplyScope_GroupsAnOrChain(t *testing.T) {
	query := compiledQuery(t, &relUser{}, Conditions{}).
		Where("foo", "foo").OrWhere("bar", "bar").
		ApplyScope("or_scope", func(q contractsorm.Query) contractsorm.Query {
			return q.Where("approved", 1).OrWhere("should_approve", 0)
		}).(*OrmBuilder)

	statement, bindings := appliedScopeSQL(t, query)
	assert.Contains(t, statement, `where ("foo" = ? or "bar" = ?) and ("approved" = ? or "should_approve" = ?)`)
	assert.Equal(t, []any{"foo", "bar", 1, 0}, bindings)
}

// TestApplyScope_ErrorReachesTheStatement pins that a clause the scope could not render is reported
// by the statement rather than swallowed, the way a model scope's is.
func TestApplyScope_ErrorReachesTheStatement(t *testing.T) {
	query := compiledQuery(t, &relUser{}, Conditions{}).
		ApplyScope("broken_scope", func(q contractsorm.Query) contractsorm.Query {
			return q.WhereHas("Nope", func(q contractsorm.Query) contractsorm.Query { return q })
		}).(*OrmBuilder)

	_, _, err := query.compileSelect()
	assert.ErrorIs(t, err, errors.OrmRelationNotFound)
}

// TestApplyScope_ReplacesTheBuiltInSoftDeleteScope pins the other edge of the built-in name: a mount
// under it takes the place of the predicate the framework would have mounted, rather than stacking
// with it — Laravel's withGlobalScope(SoftDeletingScope::class, ...) replaces the model's
// registration under the same key.
func TestApplyScope_ReplacesTheBuiltInSoftDeleteScope(t *testing.T) {
	query := compiledQuery(t, &appliedScopeUser{}, Conditions{}).
		ApplyScope(contractsorm.SoftDeletingScope, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("name", "mine")
		}).(*OrmBuilder)

	statement, bindings := appliedScopeSQL(t, query)
	assert.Equal(t, `select * from "asu_users" where "name" = ?`, statement)
	assert.Equal(t, []any{"mine"}, bindings)
}

// TestWithTrashedAndOnlyTrashed_DropCustomSoftDeletingScope pins that WithTrashed and OnlyTrashed
// remove any scope mounted under SoftDeletingScope (matching Laravel's macro calling
// withoutGlobalScope(SoftDeletingScope::class)).
func TestWithTrashedAndOnlyTrashed_DropCustomSoftDeletingScope(t *testing.T) {
	custom := func(q contractsorm.Query) contractsorm.Query {
		return q.Where("name", "custom_sd")
	}

	withTrashed := compiledQuery(t, &appliedScopeUser{}, Conditions{}).
		ApplyScope(contractsorm.SoftDeletingScope, custom).
		WithTrashed().(*OrmBuilder)
	statement, bindings := appliedScopeSQL(t, withTrashed)
	assert.Equal(t, `select * from "asu_users"`, statement)
	assert.Empty(t, bindings)

	onlyTrashed := compiledQuery(t, &appliedScopeUser{}, Conditions{}).
		ApplyScope(contractsorm.SoftDeletingScope, custom).
		OnlyTrashed().(*OrmBuilder)
	statement, bindings = appliedScopeSQL(t, onlyTrashed)
	assert.Equal(t, `select * from "asu_users" where "asu_users"."deleted_at" is not null`, statement)
	assert.Empty(t, bindings)
}

// TestApplyScope_DoesNotPropagateToSubqueriesAndSubqueryOwnMountsWork pins that an outer builder's
// mounted scope stays on the outer query and never leaks into WhereHas / WithCount / WithExists /
// plain eager With / through eager With subqueries, while scopes mounted directly on a subquery
// callback or relation OnQuery apply inside that subquery.
func TestApplyScope_DoesNotPropagateToSubqueriesAndSubqueryOwnMountsWork(t *testing.T) {
	t.Run("WhereHas", func(t *testing.T) {
		q := newRelQueryWith(t, &relDeepOwner{}).
			ApplyScope("outer_only", func(q contractsorm.Query) contractsorm.Query {
				return q.Where("id", ">", 10)
			}).
			WhereHas("Mids", func(q contractsorm.Query) contractsorm.Query {
				return q.ApplyScope("sub_only", func(q contractsorm.Query) contractsorm.Query {
					return q.Where("id", "<", 99)
				})
			}).(*OrmBuilder)

		statement, bindings, err := q.dest(&[]relDeepOwner{}).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ? and "id" < ?) and "id" > ?`, statement)
		assert.Equal(t, []any{1, 99, 10}, bindings)
	})

	t.Run("WithCount and WithExists", func(t *testing.T) {
		q := newRelQueryWith(t, &relDeepOwner{}).
			ApplyScope("outer_only", func(q contractsorm.Query) contractsorm.Query {
				return q.Where("id", ">", 10)
			}).
			WithCount(contractsorm.RelationCount{
				Name: "Mids",
				Callback: func(q contractsorm.Query) contractsorm.Query {
					return q.ApplyScope("count_only", func(q contractsorm.Query) contractsorm.Query {
						return q.Where("id", "<", 50)
					})
				},
			}).
			WithExists("Mids").(*OrmBuilder)

		statement, bindings, err := q.dest(&[]relDeepOwner{}).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select "rel_deep_owners".*, (select count(*) from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ? and "id" < ?) as "mids_count", exists(select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ?) as "mids_exists" from "rel_deep_owners" where "id" > ?`, statement)
		assert.Equal(t, []any{1, 50, 1, 10}, bindings)
	})

	t.Run("plain eager With", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, &eagerScopeUser{})
		recorder.returnRows(`from "eager_scope_users"`, []string{"id", "name"}, []driver.Value{int64(1), "alice"})
		recorder.returnRows(`from "eager_scope_posts"`, []string{"id", "user_id", "title", "visible", "archived_at"})

		var users []eagerScopeUser
		err := q.
			ApplyScope("outer_only", func(q contractsorm.Query) contractsorm.Query {
				return q.Where("name", "alice")
			}).
			With("Posts", func(q contractsorm.Query) contractsorm.Query {
				return q.ApplyScope("child_only", func(q contractsorm.Query) contractsorm.Query {
					return q.Where("title", "hello")
				})
			}).
			Get(&users)
		require.NoError(t, err)
		require.Equal(t, 2, recorder.count())

		parentStmt := recorder.at(t, 0)
		assert.Equal(t, `select * from "eager_scope_users" where "name" = ?`, parentStmt.sql)
		assert.Equal(t, driverBindings([]any{"alice"}), parentStmt.args)

		childStmt := recorder.at(t, 1)
		assert.Equal(t, `select * from "eager_scope_posts" where "eager_scope_posts"."user_id" in (?) and "visible" = ? and "archived_at" is null and "title" = ?`, childStmt.sql)
		assert.Equal(t, driverBindings([]any{uint(1), 1, "hello"}), childStmt.args)
	})

	t.Run("through eager With", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, &eagerScopeCountry{})
		recorder.returnRows(`from "eager_scope_countries"`, []string{"id", "name"}, []driver.Value{int64(1), "US"})
		recorder.returnRows(`from "eager_scope_tusers"`, []string{"eager_scope_country_id", "id"}, []driver.Value{int64(1), int64(10)})
		recorder.returnRows(`from "eager_scope_tposts"`, []string{"id", "eager_scope_user_id", "title", "visible", "archived_at", "laravel_through_key"})

		var countries []eagerScopeCountry
		err := q.
			ApplyScope("outer_only", func(q contractsorm.Query) contractsorm.Query {
				return q.Where("name", "US")
			}).
			With("Posts", func(q contractsorm.Query) contractsorm.Query {
				return q.ApplyScope("through_child_only", func(q contractsorm.Query) contractsorm.Query {
					return q.Where("title", "news")
				})
			}).
			Get(&countries)
		require.NoError(t, err)
		require.Equal(t, 3, recorder.count())

		parentStmt := recorder.at(t, 0)
		assert.Equal(t, `select * from "eager_scope_countries" where "name" = ?`, parentStmt.sql)
		assert.Equal(t, driverBindings([]any{"US"}), parentStmt.args)

		pivotStmt := recorder.at(t, 1)
		assert.NotContains(t, pivotStmt.sql, `"name" = ?`)

		relatedStmt := recorder.at(t, 2)
		assert.Equal(t, `select "eager_scope_tposts".*, "eager_scope_tusers"."eager_scope_country_id" as "laravel_through_key" from "eager_scope_tposts" inner join "eager_scope_tusers" on "eager_scope_tusers"."id" = "eager_scope_tposts"."eager_scope_user_id" where "eager_scope_tusers"."eager_scope_country_id" in (?) and "visible" = ? and "archived_at" is null and "title" = ?`, relatedStmt.sql)
		assert.Equal(t, driverBindings([]any{uint(1), 1, "news"}), relatedStmt.args)
	})
}

// TestFirst_MountedScopeLimitSurvivesFirst pins that First / ToSql.First apply Limit(1) before
// applyScopes runs, so a mounted scope that sets its own Limit is not overwritten back to 1.
func TestFirst_MountedScopeLimitSurvivesFirst(t *testing.T) {
	q := compiledQuery(t, &relUser{}, Conditions{}).
		ApplyScope("top5", func(q contractsorm.Query) contractsorm.Query {
			return q.Limit(5)
		}).(*OrmBuilder)

	assert.Equal(t, `select * from "rel_users" limit 5`, q.ToSql().First(&relUser{}))
}

// TestRemoveAllScopes_DropsMountedAndBuiltInScopesButKeepsExplicitClauses pins the internal
// RemoveAllScopes path used by RawUpdate / Touch: every mounted scope and both built-in soft-delete
// predicates are dropped, while explicit Where / Scopes() clauses survive and a subsequent
// ApplyScope still mounts cleanly.
func TestRemoveAllScopes_DropsMountedAndBuiltInScopesButKeepsExplicitClauses(t *testing.T) {
	q := compiledQuery(t, &appliedScopeUser{}, Conditions{}).
		Where("id", 7).
		Scopes(func(q contractsorm.Query) contractsorm.Query { return q.Where("name", "kept") }).
		ApplyScope("mounted_a", func(q contractsorm.Query) contractsorm.Query { return q.Where("name", "dropped") }).(*OrmBuilder)

	unscoped := q.clone().RemoveAllScopes().(*OrmBuilder)
	statement, bindings := appliedScopeSQL(t, unscoped)
	assert.Equal(t, `select * from "asu_users" where "id" = ? and "name" = ?`, statement)
	assert.Equal(t, []any{7, "kept"}, bindings)

	// Re-mounting after RemoveAllScopes still works (no persistent wildcard poisoning).
	remounted := unscoped.clone().ApplyScope("after", func(q contractsorm.Query) contractsorm.Query {
		return q.Where("name", "new")
	}).(*OrmBuilder)
	statement, bindings = appliedScopeSQL(t, remounted)
	assert.Equal(t, `select * from "asu_users" where "id" = ? and "name" = ? and "name" = ?`, statement)
	assert.Equal(t, []any{7, "kept", "new"}, bindings)

	// The original query keeps both its built-in soft-delete predicate and its mounted scope.
	statement, bindings = appliedScopeSQL(t, q)
	assert.Equal(t, `select * from "asu_users" where "id" = ? and "name" = ? and "asu_users"."deleted_at" is null and "name" = ?`, statement)
	assert.Equal(t, []any{7, "kept", "dropped"}, bindings)
}

// TestForceDelete_SkipsAllScopesAndLeavesReceiverUnchanged pins that compileForceDelete /
// ToSql().ForceDelete() mirror Laravel's Eloquent\Builder::forceDelete (`return $this->query->delete()`):
// neither SoftDeletingScope nor mounted ApplyScope callbacks apply, explicit deferred OnlyTrashed /
// WhereHas clauses still render, and the receiver is untouched.
// Oracle (illuminate/database v12.55.1, real sqlite):
//   - onlyTrashed + withGlobalScope -> `delete from "owners" where "owners"."deleted_at" is not null`
//   - whereHas + withGlobalScope    -> `delete from "owners" where exists (select * from "mids" where ...)`
func TestForceDelete_SkipsAllScopesAndLeavesReceiverUnchanged(t *testing.T) {
	t.Run("plain where", func(t *testing.T) {
		q := compiledQuery(t, &appliedScopeUser{}, Conditions{}).
			ApplyScope("active", func(q contractsorm.Query) contractsorm.Query {
				return q.Where("name", "active")
			}).
			Where("id", 9).(*OrmBuilder)

		before := q.ToSql().Get(&[]appliedScopeUser{})
		assert.Equal(t, `delete from "asu_users" where "id" = ?`, q.ToSql().ForceDelete(&appliedScopeUser{}))
		assert.Equal(t, before, q.ToSql().Get(&[]appliedScopeUser{}))
		assert.False(t, q.conditions.withTrashed)
	})

	t.Run("keeps explicit OnlyTrashed while skipping mounted scope", func(t *testing.T) {
		q := compiledQuery(t, &appliedScopeUser{}, Conditions{}).
			ApplyScope("active", func(q contractsorm.Query) contractsorm.Query {
				return q.Where("name", "active")
			}).
			OnlyTrashed().
			Where("id", 9).(*OrmBuilder)

		before := q.ToSql().Get(&[]appliedScopeUser{})
		sql, bindings, err := q.compileForceDelete()
		require.NoError(t, err)
		assert.Equal(t, `delete from "asu_users" where "asu_users"."deleted_at" is not null and "id" = ?`, sql)
		assert.Equal(t, []any{9}, bindings)
		assert.Equal(t, `delete from "asu_users" where "asu_users"."deleted_at" is not null and "id" = ?`, q.ToSql().ForceDelete(&appliedScopeUser{}))
		assert.Equal(t, before, q.ToSql().Get(&[]appliedScopeUser{}))
		assert.False(t, q.conditions.withTrashed)
		assert.True(t, q.conditions.onlyTrashed)
	})

	t.Run("keeps explicit WhereHas while skipping outer mounted scope", func(t *testing.T) {
		q := newRelQueryWith(t, &relDeepOwner{}).
			ApplyScope("outer_only", func(q contractsorm.Query) contractsorm.Query {
				return q.Where("id", ">", 100)
			}).
			WhereHas("Mids", func(q contractsorm.Query) contractsorm.Query {
				return q.Where("id", 20)
			}).(*OrmBuilder)

		before := q.ToSql().Get(&[]relDeepOwner{})
		sql, bindings, err := q.compileForceDelete()
		require.NoError(t, err)
		assert.Equal(t, `delete from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "id" = ? and "rel_deep_mids"."deleted_at" is null and "active" = ?)`, sql)
		assert.Equal(t, []any{20, 1}, bindings)
		assert.Equal(t, before, q.ToSql().Get(&[]relDeepOwner{}))
		assert.False(t, q.conditions.withTrashed)
	})
}

// TestSaveQuietly_DoesNotMuteEventsOnReceiver pins that SaveQuietly suppresses events on a clone
// rather than leaving withoutEvents enabled on the receiver for later writes.
func TestSaveQuietly_DoesNotMuteEventsOnReceiver(t *testing.T) {
	q, _ := newRecordingRelQuery(t, &appliedScopeUser{})
	err := q.SaveQuietly(&appliedScopeUser{ID: 1, Name: "quiet"})
	require.NoError(t, err)
	assert.False(t, q.conditions.withoutEvents)
}
