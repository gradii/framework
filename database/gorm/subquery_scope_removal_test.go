package gorm

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
)

// This file pins the global-scope-removal semantics of the existence and count subqueries
// (whereHas / orWhereHas / whereDoesntHave / withCount) - the subquery-path twin of round 12's
// named-removal gate on the main path (candidate 42). Laravel runs the caller's closure on the
// subquery (Builder::has -> callScope) and merges the relation's own removals
// (addHasWhere -> mergeConstraintsFrom -> withoutGlobalScopes($from->removedScopes())), so a
// withTrashed()/onlyTrashed()/withoutGlobalScope left by either governs the related model's
// deferred global scopes inside the exists body exactly as on the main path. Before the alignment
// applyRelationScope and relationScopeQuery carried only where clauses, so a removal was dropped and
// the subquery always kept the default "is null".
//
// Oracle (illuminate/database v12.55.1, real sqlite, executed): /tmp/r13/scope_removal_probe5.php
// (callback removals G1/G2/G3/G4), /tmp/r13/scope_removal_probe6.php (relation-default OnQuery
// removals) and /tmp/r13gate/deep_probe.php (the [constraints][deleted_at][user scope] order). The
// fixtures are relDeepOwner -> relDeepMid (framework soft delete + an "active" global scope).

// subqueryScopeOwner declares the relation-default (OnQuery) forms on the rel_deep_owners table, so
// a relation's own withTrashed() / onlyTrashed() / withoutGlobalScope reaches the existence subquery.
type subqueryScopeOwner struct {
	ID   uint
	Mids []*relDeepMid `gorm:"-"`
}

func (subqueryScopeOwner) TableName() string { return "rel_deep_owners" }

func (subqueryScopeOwner) Relations() map[string]contractsorm.Relation {
	mountActive := func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.ApplyScope("active", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.Where("active", 1) })
	}
	return map[string]contractsorm.Relation{
		"Mids": contractsorm.HasMany{Related: &relDeepMid{}, ForeignKey: "owner_id", OnQuery: mountActive},
		"TrashedMids": contractsorm.HasMany{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return mountActive(q).WithTrashed() }},
		"OnlyTrashedMids": contractsorm.HasMany{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return mountActive(q).OnlyTrashed() }},
		"NamedRmMids": contractsorm.HasMany{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return mountActive(q).RemoveScope("active") }},
	}
}

func subquerySelectSQL(t *testing.T, q *OrmBuilder, dest any) string {
	t.Helper()

	sql, _, err := q.forTarget(dest).compileSelect()
	require.NoError(t, err)

	return sql
}

// WithTrashed() inside the closure drops the SoftDeletingScope, so the default "is null" is gone
// while the related model's own user scope stays - oracle probe5 G3.
func TestSubqueryScopeRemoval_CallbackWithTrashedDropsTheSoftDeletePredicate(t *testing.T) {
	q := newRelQueryWith(t, &relDeepOwner{}).WhereHas("Mids", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.WithTrashed()
	}).(*OrmBuilder)

	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "active" = ?)`, subquerySelectSQL(t, q, &[]relDeepOwner{}))
}

// OnlyTrashed() inside the closure replaces the default predicate with "is not null" - oracle G3.
func TestSubqueryScopeRemoval_CallbackOnlyTrashedEmitsIsNotNull(t *testing.T) {
	q := newRelQueryWith(t, &relDeepOwner{}).WhereHas("Mids", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.OnlyTrashed()
	}).(*OrmBuilder)

	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is not null and "active" = ?)`, subquerySelectSQL(t, q, &[]relDeepOwner{}))
}

// RemoveScope(SoftDeletingScope) inside the closure drops only that predicate - oracle G1.
func TestSubqueryScopeRemoval_CallbackRemoveScopeSoftDeleting(t *testing.T) {
	q := newRelQueryWith(t, &relDeepOwner{}).WhereHas("Mids", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.RemoveScope(contractsorm.SoftDeletingScope)
	}).(*OrmBuilder)

	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "active" = ?)`, subquerySelectSQL(t, q, &[]relDeepOwner{}))
}

// Removing both built-in soft delete and mounted scope inside the closure drops every scope - oracle G1.
func TestSubqueryScopeRemoval_CallbackRemovesBothScopes(t *testing.T) {
	q := newRelQueryWith(t, &relDeepOwner{}).WhereHas("Mids", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.RemoveScope(contractsorm.SoftDeletingScope).RemoveScope("active")
	}).(*OrmBuilder)

	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id")`, subquerySelectSQL(t, q, &[]relDeepOwner{}))
}

// RemoveScope("active") inside the closure drops only the named user scope, keeping the
// SoftDeletingScope predicate - oracle G2.
func TestSubqueryScopeRemoval_CallbackNamedUserScopeRemoval(t *testing.T) {
	q := newRelQueryWith(t, &relDeepOwner{}).WhereHas("Mids", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.RemoveScope("active")
	}).(*OrmBuilder)

	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null)`, subquerySelectSQL(t, q, &[]relDeepOwner{}))
}

// A relation's default query (OnQuery) withTrashed() reaches the existence subquery - oracle probe6.
func TestSubqueryScopeRemoval_RelationDefaultWithTrashedPropagates(t *testing.T) {
	q := newRelQueryWith(t, &subqueryScopeOwner{}).WhereHas("TrashedMids").(*OrmBuilder)

	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "active" = ?)`, subquerySelectSQL(t, q, &[]subqueryScopeOwner{}))
}

// A relation's default query (OnQuery) onlyTrashed() reaches the existence subquery - oracle probe6.
func TestSubqueryScopeRemoval_RelationDefaultOnlyTrashedPropagates(t *testing.T) {
	q := newRelQueryWith(t, &subqueryScopeOwner{}).WhereHas("OnlyTrashedMids").(*OrmBuilder)

	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is not null and "active" = ?)`, subquerySelectSQL(t, q, &[]subqueryScopeOwner{}))
}

// A relation's default query (OnQuery) withoutGlobalScope("active") drops only the named user scope
// inside the existence subquery - oracle probe6.
func TestSubqueryScopeRemoval_RelationDefaultNamedUserScopeRemoval(t *testing.T) {
	q := newRelQueryWith(t, &subqueryScopeOwner{}).WhereHas("NamedRmMids").(*OrmBuilder)

	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null)`, subquerySelectSQL(t, q, &[]subqueryScopeOwner{}))
}

// The related model's SoftDeletingScope is registered before its own user scopes (the trait boots
// first), so the default predicate sits ahead of the user scope - the order the deep-chain oracle
// probe pins (the same order the re-pinned relation_sql_test.go deep tests now assert).
func TestSubqueryScopeRemoval_SoftDeletePredicatePrecedesTheUserScope(t *testing.T) {
	q := newRelQueryWith(t, &relDeepOwner{}).WhereHas("Mids").(*OrmBuilder)

	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ?)`, subquerySelectSQL(t, q, &[]relDeepOwner{}))
}

// The aggregate (count) subquery shares the existence builder, so a withCount() closure's
// onlyTrashed() reaches the count subquery too - oracle probe5 G1 (withCount).
func TestSubqueryScopeRemoval_WithCountCallbackOnlyTrashed(t *testing.T) {
	q := newRelQueryWith(t, &relDeepOwner{}).
		WithCount(contractsorm.RelationCount{Name: "Mids", Callback: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.OnlyTrashed()
		}}).(*OrmBuilder)

	assert.Equal(t, `select "rel_deep_owners".*, (select count(*) from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is not null and "active" = ?) as "mids_count" from "rel_deep_owners"`, subquerySelectSQL(t, q, &[]relDeepOwner{}))
}

// ---------------------------------------------------------------------------
// round-13 verification: the remaining relation-API forms x removals
// ---------------------------------------------------------------------------

// relOwnerOnlyTrashed carries the relation-default onlyTrashed() under the SAME "Mids" key as
// relDeepOwner, so the string-only WithExists can reach a relation default that flips the predicate
// to "is not null".
type relOwnerOnlyTrashed struct {
	ID   uint
	Mids []*relDeepMid `gorm:"-"`
}

func (relOwnerOnlyTrashed) TableName() string { return "rel_deep_owners" }

func (relOwnerOnlyTrashed) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Mids": contractsorm.HasMany{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("active", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.Where("active", 1) }).OnlyTrashed()
			}},
	}
}

// orWhereHas carries the closure's onlyTrashed() into the exists body exactly as whereHas does -
// oracle (/tmp/r13v/probe.php and scope_removal_probe5.php G1).
func TestSubqueryScopeRemoval_OrWhereHasCarriesTheClosureRemoval(t *testing.T) {
	q := toQuery(newRelQueryWith(t, &relDeepOwner{}).Where("x", 1)).OrWhereHas("Mids", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.OnlyTrashed()
	}).(*OrmBuilder)

	assert.Equal(t, `select * from "rel_deep_owners" where "x" = ? or exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is not null and "active" = ?)`, subquerySelectSQL(t, q, &[]relDeepOwner{}))
}

// whereDoesntHave: the negation wraps the same exists body, so the removal still governs it - oracle
// /tmp/r13v/probe.php.
func TestSubqueryScopeRemoval_WhereDoesntHaveCarriesTheClosureRemoval(t *testing.T) {
	q := newRelQueryWith(t, &relDeepOwner{}).WhereDoesntHave("Mids", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.OnlyTrashed()
	}).(*OrmBuilder)
	assert.Equal(t, `select * from "rel_deep_owners" where not exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is not null and "active" = ?)`, subquerySelectSQL(t, q, &[]relDeepOwner{}))

	q2 := newRelQueryWith(t, &relDeepOwner{}).WhereDoesntHave("Mids", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.RemoveScope("active")
	}).(*OrmBuilder)
	assert.Equal(t, `select * from "rel_deep_owners" where not exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null)`, subquerySelectSQL(t, q2, &[]relDeepOwner{}))
}

// withCount: the count subquery shares the existence builder, so a closure's withTrashed() / named
// removal reaches it - oracle /tmp/r13v/probe.php withCount rows.
func TestSubqueryScopeRemoval_WithCountCarriesTheClosureRemovals(t *testing.T) {
	cases := []struct {
		name     string
		callback func(contractsorm.EngineQuery) contractsorm.EngineQuery
		want     string
	}{
		{"withTrashed", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.WithTrashed() },
			`select "rel_deep_owners".*, (select count(*) from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "active" = ?) as "mids_count" from "rel_deep_owners"`},
		{"namedRm", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.RemoveScope("active") },
			`select "rel_deep_owners".*, (select count(*) from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null) as "mids_count" from "rel_deep_owners"`},
	}

	for _, c := range cases {
		q := newRelQueryWith(t, &relDeepOwner{}).WithCount(contractsorm.RelationCount{Name: "Mids", Callback: c.callback}).(*OrmBuilder)
		assert.Equal(t, c.want, subquerySelectSQL(t, q, &[]relDeepOwner{}), c.name)
	}
}

// withExists: the existence subquery is the one WithCount builds, selected as Laravel's
// `exists(select * ...) as "alias"`, so the removals reach the inner subquery. Oracle
// (illuminate/database v12.55.1, php .claude/laravel-oracle/oracle.php /tmp/r15bd/fixtures.php) F3
// and F4.
func TestSubqueryScopeRemoval_WithExistsCarriesTheRemoval(t *testing.T) {
	q := newRelQueryWith(t, &relDeepOwner{}).WithExists("Mids").(*OrmBuilder)
	assert.Equal(t, `select "rel_deep_owners".*, exists(select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ?) as "mids_exists" from "rel_deep_owners"`, subquerySelectSQL(t, q, &[]relDeepOwner{}))

	q2 := newRelQueryWith(t, &relOwnerOnlyTrashed{}).WithExists("Mids").(*OrmBuilder)
	assert.Equal(t, `select "rel_deep_owners".*, exists(select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is not null and "active" = ?) as "mids_exists" from "rel_deep_owners"`, subquerySelectSQL(t, q2, &[]relOwnerOnlyTrashed{}))
}

// ---------------------------------------------------------------------------
// round-13 verification: the related model's user global scopes reach the ofMany aggregate
// ---------------------------------------------------------------------------

// relLatestOwner* declare a has-one latestOfMany over relDeepMid (soft delete + the "active" user
// scope), so the aggregate subquery's scopes are observable. relLatestOwnerRm / relLatestOwnerRmAll
// declare the relation's own removals (withoutGlobalScope("active") / withoutGlobalScopes()).
type relLatestOwner struct {
	ID  uint
	Mid *relDeepMid `gorm:"-"`
}

func (relLatestOwner) TableName() string { return "rel_deep_owners" }

func (relLatestOwner) Relations() map[string]contractsorm.Relation {
	active := func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.Where("active", 1) }
	return map[string]contractsorm.Relation{
		"LatestMid": contractsorm.HasOne{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("active", active).OfMany("", "")
			}},
	}
}

type relLatestOwnerRm struct {
	ID  uint
	Mid *relDeepMid `gorm:"-"`
}

func (relLatestOwnerRm) TableName() string { return "rel_deep_owners" }

func (relLatestOwnerRm) Relations() map[string]contractsorm.Relation {
	active := func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.Where("active", 1) }
	return map[string]contractsorm.Relation{
		"LatestMid": contractsorm.HasOne{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("active", active).RemoveScope("active").OfMany("", "")
			}},
	}
}

type relLatestOwnerRmAll struct {
	ID  uint
	Mid *relDeepMid `gorm:"-"`
}

func (relLatestOwnerRmAll) TableName() string { return "rel_deep_owners" }

func (relLatestOwnerRmAll) Relations() map[string]contractsorm.Relation {
	active := func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.Where("active", 1) }
	return map[string]contractsorm.Relation{
		"LatestMid": contractsorm.HasOne{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("active", active).RemoveScope("active").RemoveScope(contractsorm.SoftDeletingScope).OfMany("", "")
			}},
	}
}

// TestOneOfManyAggregate_CarriesRelatedUserScopes pins the ofMany aggregate subquery carrying the
// related model's SoftDeletingScope AND its remaining user global scopes (SoftDeletingScope first),
// the way Laravel's applyScopes folds them into the aggregate; the relation's own removals govern
// both, while a caller's closure removal reaches only the outer query. Oracle:
// /tmp/r13v/ofmany4_probe.php (default / relation-removal / relation-withoutAllScopes / caller
// onlyTrashed rows).
func TestOneOfManyAggregate_CarriesRelatedUserScopes(t *testing.T) {
	q := newRelQueryWith(t, &relLatestOwner{}).WhereHas("LatestMid").(*OrmBuilder)
	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select MAX("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null and "active" = ? group by "rel_deep_mids"."owner_id") as "latest_mid" on "latest_mid"."id_aggregate" = "rel_deep_mids"."id" and "latest_mid"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ?)`, subquerySelectSQL(t, q, &[]relLatestOwner{}))

	q2 := newRelQueryWith(t, &relLatestOwnerRm{}).WhereHas("LatestMid").(*OrmBuilder)
	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select MAX("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null group by "rel_deep_mids"."owner_id") as "latest_mid" on "latest_mid"."id_aggregate" = "rel_deep_mids"."id" and "latest_mid"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null)`, subquerySelectSQL(t, q2, &[]relLatestOwnerRm{}))

	q3 := newRelQueryWith(t, &relLatestOwnerRmAll{}).WhereHas("LatestMid").(*OrmBuilder)
	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select MAX("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" group by "rel_deep_mids"."owner_id") as "latest_mid" on "latest_mid"."id_aggregate" = "rel_deep_mids"."id" and "latest_mid"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id")`, subquerySelectSQL(t, q3, &[]relLatestOwnerRmAll{}))

	q4 := newRelQueryWith(t, &relLatestOwner{}).WhereHas("LatestMid", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.OnlyTrashed()
	}).(*OrmBuilder)
	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select MAX("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null and "active" = ? group by "rel_deep_mids"."owner_id") as "latest_mid" on "latest_mid"."id_aggregate" = "rel_deep_mids"."id" and "latest_mid"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is not null and "active" = ?)`, subquerySelectSQL(t, q4, &[]relLatestOwner{}))
}

// The lazy relation read shares oneOfManyJoin, so the aggregate carries the same scopes (oracle
// /tmp/r13v/ofmany4_probe.php `->latestMid()` row). The outer where clause composes the soft-delete
// predicate as the first applied scope, before the user scope, the order that row compiles (re-run
// in round 14; the join alias "latest_mid" vs Laravel's "latestOfMany" is a separate naming gap).
func TestOneOfManyAggregate_LazyReadCarriesRelatedUserScopes(t *testing.T) {
	q := newRelQueryWith(t, &relDeepMid{})
	rel := q.Related(&relLatestOwner{ID: 1}, "LatestMid")
	// OnQuery mounted "active" before OfMany, so both the snapshotted aggregate subquery and the
	// outer read carry the mounted scope without needing a duplicate OfMany closure.
	sql := newRelationSQL(t, rel, &[]relDeepMid{})
	assert.Contains(t, sql, `from "rel_deep_mids" where "rel_deep_mids"."owner_id" = ? and "rel_deep_mids"."owner_id" is not null and "rel_deep_mids"."deleted_at" is null and "active" = ? group by "rel_deep_mids"."owner_id"`)
	assert.True(t, strings.HasSuffix(sql, `where "rel_deep_mids"."owner_id" = ? and "rel_deep_mids"."owner_id" is not null and "rel_deep_mids"."deleted_at" is null and "active" = ?`), sql)

	q2 := newRelQueryWith(t, &relDeepMid{})
	rel2 := q2.Related(&relLatestOwnerRm{ID: 1}, "LatestMid")
	// Mounting a scope after OfMany (on the returned relation query) governs the outer read only;
	// the aggregate subquery keeps its OfMany-time snapshot (without "active").
	built2, ok := ormBuilderOf(rel2)
	require.True(t, ok)
	built2.ApplyScope("active", func(query contractsorm.EngineQuery) contractsorm.EngineQuery { return query.Where("active", 1) })
	sql2 := newRelationSQL(t, rel2, &[]relDeepMid{})
	assert.Contains(t, sql2, `from "rel_deep_mids" where "rel_deep_mids"."owner_id" = ? and "rel_deep_mids"."owner_id" is not null and "rel_deep_mids"."deleted_at" is null group by "rel_deep_mids"."owner_id"`)
	assert.True(t, strings.HasSuffix(sql2, `where "rel_deep_mids"."owner_id" = ? and "rel_deep_mids"."owner_id" is not null and "rel_deep_mids"."deleted_at" is null and "active" = ?`), sql2)
}

type relOfManySnapshotOwner struct {
	ID  uint
	Mid *relDeepMid `gorm:"-"`
}

func (relOfManySnapshotOwner) TableName() string { return "rel_deep_owners" }

func (relOfManySnapshotOwner) Relations() map[string]contractsorm.Relation {
	active := func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.Where("active", 1) }
	high := func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.Where("id", ">", 5) }
	return map[string]contractsorm.Relation{
		"LatestPreMount": contractsorm.HasOne{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("active", active).LatestOfMany()
			}},
		"OldestPreMount": contractsorm.HasOne{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("active", active).OldestOfMany()
			}},
		"LatestPostMount": contractsorm.HasOne{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.LatestOfMany().ApplyScope("active", active)
			}},
		"LatestPostRemove": contractsorm.HasOne{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("active", active).LatestOfMany().RemoveScope("active")
			}},
		"OfManyClosureRemove": contractsorm.HasOne{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("active", active).OfMany("id", "max", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.RemoveScope("active")
				})
			}},
		"OfManyClosureAdd": contractsorm.HasOne{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("active", active).OfMany("id", "max", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.ApplyScope("high", high)
				})
			}},
		"OfManyMultiLevelAdd": contractsorm.HasOne{Related: &relDeepMid{}, ForeignKey: "owner_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("active", active).OfManyColumns([]contractsorm.OfManyColumn{
					{Column: "active", Aggregate: "max"},
					{Column: "id", Aggregate: "max"},
				}, func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.ApplyScope("high", high)
				})
			}},
		"ThroughMultiLevelPreRemoveParents": contractsorm.HasOneThrough{
			Related:   &relDeepLeaf{},
			Through:   &relDeepMid{},
			FirstKey:  "owner_id",
			SecondKey: "mid_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.RemoveScope(contractsorm.SoftDeletableHasManyThrough).
					ApplyScope("active", active).
					OfManyColumns([]contractsorm.OfManyColumn{
						{Column: "a", Aggregate: "max"},
						{Column: "id", Aggregate: "max"},
					})
			},
		},
	}
}

// TestOneOfManyConfig_ScopesSnapshotAndMerge pins that setOneOfMany snapshots r.scopes
// at OfMany / LatestOfMany / OldestOfMany call time and merges them with any closure scopes or
// removals in oneOfManyJoin: pre-OfMany mounts reach every aggregate level, post-OfMany mounts and
// removals govern only the outer query, and closure ApplyScope/RemoveScope merge on top of the
// snapshot for the aggregate alone.
func TestOneOfManyConfig_ScopesSnapshotAndMerge(t *testing.T) {
	t.Run("ApplyScope before LatestOfMany reaches aggregate and outer query", func(t *testing.T) {
		q := newRelQueryWith(t, &relOfManySnapshotOwner{}).WhereHas("LatestPreMount").(*OrmBuilder)
		sql, bindings, err := q.forTarget(&[]relOfManySnapshotOwner{}).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select MAX("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null and "active" = ? group by "rel_deep_mids"."owner_id") as "latest_pre_mount" on "latest_pre_mount"."id_aggregate" = "rel_deep_mids"."id" and "latest_pre_mount"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ?)`, sql)
		assert.Equal(t, []any{1, 1}, bindings)
	})

	t.Run("ApplyScope before OldestOfMany reaches aggregate and outer query", func(t *testing.T) {
		q := newRelQueryWith(t, &relOfManySnapshotOwner{}).WhereHas("OldestPreMount").(*OrmBuilder)
		sql, bindings, err := q.forTarget(&[]relOfManySnapshotOwner{}).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select MIN("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null and "active" = ? group by "rel_deep_mids"."owner_id") as "oldest_pre_mount" on "oldest_pre_mount"."id_aggregate" = "rel_deep_mids"."id" and "oldest_pre_mount"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ?)`, sql)
		assert.Equal(t, []any{1, 1}, bindings)
	})

	t.Run("ApplyScope after LatestOfMany governs outer query only", func(t *testing.T) {
		q := newRelQueryWith(t, &relOfManySnapshotOwner{}).WhereHas("LatestPostMount").(*OrmBuilder)
		sql, bindings, err := q.forTarget(&[]relOfManySnapshotOwner{}).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select MAX("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null group by "rel_deep_mids"."owner_id") as "latest_post_mount" on "latest_post_mount"."id_aggregate" = "rel_deep_mids"."id" and "latest_post_mount"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ?)`, sql)
		assert.Equal(t, []any{1}, bindings)
	})

	t.Run("RemoveScope after LatestOfMany keeps pre-mount in aggregate and drops from outer", func(t *testing.T) {
		q := newRelQueryWith(t, &relOfManySnapshotOwner{}).WhereHas("LatestPostRemove").(*OrmBuilder)
		sql, bindings, err := q.forTarget(&[]relOfManySnapshotOwner{}).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select MAX("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null and "active" = ? group by "rel_deep_mids"."owner_id") as "latest_post_remove" on "latest_post_remove"."id_aggregate" = "rel_deep_mids"."id" and "latest_post_remove"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null)`, sql)
		assert.Equal(t, []any{1}, bindings)
	})

	t.Run("OfMany closure RemoveScope drops pre-mount from aggregate only", func(t *testing.T) {
		q := newRelQueryWith(t, &relOfManySnapshotOwner{}).WhereHas("OfManyClosureRemove").(*OrmBuilder)
		sql, bindings, err := q.forTarget(&[]relOfManySnapshotOwner{}).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select max("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null group by "rel_deep_mids"."owner_id") as "of_many_closure_remove" on "of_many_closure_remove"."id_aggregate" = "rel_deep_mids"."id" and "of_many_closure_remove"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ?)`, sql)
		assert.Equal(t, []any{1}, bindings)
	})

	t.Run("OfMany closure ApplyScope merges after pre-mount in aggregate only", func(t *testing.T) {
		q := newRelQueryWith(t, &relOfManySnapshotOwner{}).WhereHas("OfManyClosureAdd").(*OrmBuilder)
		sql, bindings, err := q.forTarget(&[]relOfManySnapshotOwner{}).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select max("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null and "active" = ? and "id" > ? group by "rel_deep_mids"."owner_id") as "of_many_closure_add" on "of_many_closure_add"."id_aggregate" = "rel_deep_mids"."id" and "of_many_closure_add"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ?)`, sql)
		assert.Equal(t, []any{1, 5, 1}, bindings)
	})

	t.Run("OfManyColumns multi-level merges pre-mount and closure ApplyScope in every aggregate level", func(t *testing.T) {
		q := newRelQueryWith(t, &relOfManySnapshotOwner{}).WhereHas("OfManyMultiLevelAdd").(*OrmBuilder)
		sql, bindings, err := q.forTarget(&[]relOfManySnapshotOwner{}).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select max("rel_deep_mids"."id") as "id_aggregate", min("rel_deep_mids"."active") as "active_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" inner join (select max("rel_deep_mids"."active") as "active_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null and "active" = ? and "id" > ? group by "rel_deep_mids"."owner_id") as "of_many_multi_level_add" on "of_many_multi_level_add"."active_aggregate" = "rel_deep_mids"."active" and "of_many_multi_level_add"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_mids"."deleted_at" is null and "active" = ? and "id" > ? group by "rel_deep_mids"."owner_id") as "of_many_multi_level_add" on "of_many_multi_level_add"."id_aggregate" = "rel_deep_mids"."id" and "of_many_multi_level_add"."active_aggregate" = "rel_deep_mids"."active" and "of_many_multi_level_add"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ?)`, sql)
		assert.Equal(t, []any{1, 5, 1, 5, 1}, bindings)
	})

	t.Run("HasOneThrough multi-level pre-OfMany RemoveScope(SoftDeletableHasManyThrough) keeps through soft delete in every aggregate level", func(t *testing.T) {
		// Oracle (illuminate/database v12.55.1, real sqlite): withTrashedParents() before
		// multi-column ofMany drops the through soft-delete predicate from the outer query
		// only; every aggregate level still filters the soft-deletable through table alongside
		// the snapshotted mounted scope.
		q := newRelQueryWith(t, &relOfManySnapshotOwner{}).WhereHas("ThroughMultiLevelPreRemoveParents").(*OrmBuilder)
		sql, bindings, err := q.forTarget(&[]relOfManySnapshotOwner{}).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_leaves" inner join "rel_deep_mids" on "rel_deep_mids"."id" = "rel_deep_leaves"."mid_id" inner join (select max("rel_deep_leaves"."id") as "id_aggregate", min("rel_deep_leaves"."a") as "a_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_leaves" inner join "rel_deep_mids" on "rel_deep_mids"."id" = "rel_deep_leaves"."mid_id" inner join (select max("rel_deep_leaves"."a") as "a_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_leaves" inner join "rel_deep_mids" on "rel_deep_mids"."id" = "rel_deep_leaves"."mid_id" where "rel_deep_leaves"."deleted_at" is null and "active" = ? and "rel_deep_mids"."deleted_at" is null group by "rel_deep_mids"."owner_id") as "through_multi_level_pre_remove_parents" on "through_multi_level_pre_remove_parents"."a_aggregate" = "rel_deep_leaves"."a" and "through_multi_level_pre_remove_parents"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_leaves"."deleted_at" is null and "active" = ? and "rel_deep_mids"."deleted_at" is null group by "rel_deep_mids"."owner_id") as "through_multi_level_pre_remove_parents" on "through_multi_level_pre_remove_parents"."id_aggregate" = "rel_deep_leaves"."id" and "through_multi_level_pre_remove_parents"."a_aggregate" = "rel_deep_leaves"."a" and "through_multi_level_pre_remove_parents"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_leaves"."deleted_at" is null and "active" = ?)`, sql)
		assert.Equal(t, []any{1, 1, 1}, bindings)
	})

	t.Run("clone isolates oneOfMany scopes and removal names", func(t *testing.T) {
		orig := newRelQueryWith(t, &relDeepMid{}).
			RemoveScope("removed_before").
			ApplyScope("active", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.Where("active", 1) }).
			LatestOfMany().(*OrmBuilder)

		cloned := orig.clone()
		require.NotNil(t, cloned.oneOfMany())
		cloned.oneOfMany().scopes[0].name = "mutated"
		cloned.oneOfMany().removals.names[0] = "mutated_removal"

		assert.Equal(t, "active", orig.oneOfMany().scopes[0].name)
		assert.Equal(t, "removed_before", orig.oneOfMany().removals.names[0])
	})
}

// withCount on an ofMany relation shares the aggregate, so the count body carries the related user
// scope too (oracle /tmp/r13v/ofmany4_probe.php withCount(latestMid) row).
func TestOneOfManyAggregate_WithCountCarriesRelatedUserScope(t *testing.T) {
	q := newRelQueryWith(t, &relLatestOwner{}).WithCount("LatestMid").(*OrmBuilder)
	assert.Equal(t, `select "rel_deep_owners".*, (select count(*) from "rel_deep_mids" inner join (select MAX("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null and "active" = ? group by "rel_deep_mids"."owner_id") as "latest_mid" on "latest_mid"."id_aggregate" = "rel_deep_mids"."id" and "latest_mid"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is null and "active" = ?) as "latest_mid_count" from "rel_deep_owners"`, subquerySelectSQL(t, q, &[]relLatestOwner{}))
}

// TestSubqueryScopeRemoval_RelationDefaultAndCallbackRemovalsMerge pins the merge of a relation's
// default-query removal with the caller closure's removal - the cross-side case the single-sided
// pins above leave open. Laravel folds the relation's removedScopes into the closure's builder
// (addHasWhere -> mergeConstraintsFrom -> withoutGlobalScopes($from->removedScopes())), so a name
// removed by the default and a trashed flag set by the closure both govern the exists body. Oracle
// (illuminate/database v12.55.1, real sqlite, /tmp/r14v/probe_combo.php): TrashedMids + callback
// withoutGlobalScope("active") drops every predicate; NamedRmMids + callback onlyTrashed keeps just
// the "is not null".
func TestSubqueryScopeRemoval_RelationDefaultAndCallbackRemovalsMerge(t *testing.T) {
	q := newRelQueryWith(t, &subqueryScopeOwner{}).WhereHas("TrashedMids", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.RemoveScope("active")
	}).(*OrmBuilder)
	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id")`, subquerySelectSQL(t, q, &[]subqueryScopeOwner{}))

	q2 := newRelQueryWith(t, &subqueryScopeOwner{}).WhereHas("NamedRmMids", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.OnlyTrashed()
	}).(*OrmBuilder)
	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "rel_deep_mids"."deleted_at" is not null)`, subquerySelectSQL(t, q2, &[]subqueryScopeOwner{}))
}

// ---------------------------------------------------------------------------
// round-13 verification: the morph existence subquery (MorphOne / MorphMany)
// ---------------------------------------------------------------------------

// subqMorphHouse is a morph related model carrying the framework soft-delete type; subqMorphOwner
// mounts the "published" scope on its morphMany relations via OnQuery.
type subqMorphHouse struct {
	ID            uint
	HouseableID   uint
	HouseableType string
	Published     int
	DeletedAt     databaseorm.DeletedAt `gorm:"column:deleted_at"`
}

func (subqMorphHouse) TableName() string { return "rel_deep_houses" }

type subqMorphOwner struct {
	ID     uint
	Houses []*subqMorphHouse `gorm:"-"`
}

func (subqMorphOwner) TableName() string { return "rel_deep_owners" }

func (subqMorphOwner) Relations() map[string]contractsorm.Relation {
	mountPublished := func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.ApplyScope("published", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.Where("published", 1) })
	}
	return map[string]contractsorm.Relation{
		"Houses": contractsorm.MorphMany{Related: &subqMorphHouse{}, Name: "houseable", OnQuery: mountPublished},
		"TrashedHouses": contractsorm.MorphMany{Related: &subqMorphHouse{}, Name: "houseable",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return mountPublished(q).WithTrashed() }},
		"NamedRmHouses": contractsorm.MorphMany{Related: &subqMorphHouse{}, Name: "houseable",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return mountPublished(q).RemoveScope("published")
			}},
	}
}

// The morph existence subquery (MorphOne/MorphMany whereHas) shares the removal logic: the related
// model's SoftDeletingScope precedes its mounted scopes, and a withTrashed()/onlyTrashed()/
// RemoveScope left by the relation's default query or the caller's closure governs both.
func TestSubqueryScopeRemoval_MorphExistenceCarriesCallerRemovals(t *testing.T) {
	cases := []struct {
		name     string
		callback func(contractsorm.EngineQuery) contractsorm.EngineQuery
		want     string
	}{
		{"default", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q },
			`select * from "rel_deep_owners" where exists (select * from "rel_deep_houses" where "rel_deep_owners"."id" = "rel_deep_houses"."houseable_id" and "rel_deep_houses"."houseable_type" = ? and "rel_deep_houses"."deleted_at" is null and "published" = ?)`},
		{"withTrashed", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.WithTrashed() },
			`select * from "rel_deep_owners" where exists (select * from "rel_deep_houses" where "rel_deep_owners"."id" = "rel_deep_houses"."houseable_id" and "rel_deep_houses"."houseable_type" = ? and "published" = ?)`},
		{"onlyTrashed", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.OnlyTrashed() },
			`select * from "rel_deep_owners" where exists (select * from "rel_deep_houses" where "rel_deep_owners"."id" = "rel_deep_houses"."houseable_id" and "rel_deep_houses"."houseable_type" = ? and "rel_deep_houses"."deleted_at" is not null and "published" = ?)`},
		{"removeBoth", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.RemoveScope(contractsorm.SoftDeletingScope).RemoveScope("published")
		},
			`select * from "rel_deep_owners" where exists (select * from "rel_deep_houses" where "rel_deep_owners"."id" = "rel_deep_houses"."houseable_id" and "rel_deep_houses"."houseable_type" = ?)`},
		{"namedRemoval", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.RemoveScope("published") },
			`select * from "rel_deep_owners" where exists (select * from "rel_deep_houses" where "rel_deep_owners"."id" = "rel_deep_houses"."houseable_id" and "rel_deep_houses"."houseable_type" = ? and "rel_deep_houses"."deleted_at" is null)`},
	}

	for _, c := range cases {
		q := newRelQueryWith(t, &subqMorphOwner{}).WhereHas("Houses", c.callback).(*OrmBuilder)
		assert.Equal(t, c.want, subquerySelectSQL(t, q, &[]subqMorphOwner{}), c.name)
	}
}

// The relation-default OnQuery removals reach the morph existence subquery the same way - oracle
// (/tmp/g13b/morph_removal_probe.php, relation-DEFAULT block).
func TestSubqueryScopeRemoval_MorphRelationDefaultRemovals(t *testing.T) {
	q := newRelQueryWith(t, &subqMorphOwner{}).WhereHas("TrashedHouses").(*OrmBuilder)
	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_houses" where "rel_deep_owners"."id" = "rel_deep_houses"."houseable_id" and "rel_deep_houses"."houseable_type" = ? and "published" = ?)`, subquerySelectSQL(t, q, &[]subqMorphOwner{}))

	q2 := newRelQueryWith(t, &subqMorphOwner{}).WhereHas("NamedRmHouses").(*OrmBuilder)
	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_houses" where "rel_deep_owners"."id" = "rel_deep_houses"."houseable_id" and "rel_deep_houses"."houseable_type" = ? and "rel_deep_houses"."deleted_at" is null)`, subquerySelectSQL(t, q2, &[]subqMorphOwner{}))
}

// The caller's existence/count closure removal does NOT reach the ofMany aggregate subquery: it
// governs the outer query only, while the relation's own OnQuery removals govern both. Oracle
// (illuminate/database v12.55.1, real sqlite, /tmp/r13v/ofmany2_probe.php): whereHas(latestPost,
// withTrashed()) keeps `deleted_at is null and "published" = ?` in the aggregate and drops the
// soft-delete predicate on the outer query only; a caller's withoutGlobalScopes() likewise leaves the
// aggregate untouched.
func TestOneOfManyAggregate_CallerRemovalReachesTheOuterQueryOnly(t *testing.T) {
	q := newRelQueryWith(t, &relLatestOwner{}).WhereHas("LatestMid", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.WithTrashed()
	}).(*OrmBuilder)
	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select MAX("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null and "active" = ? group by "rel_deep_mids"."owner_id") as "latest_mid" on "latest_mid"."id_aggregate" = "rel_deep_mids"."id" and "latest_mid"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and "active" = ?)`, subquerySelectSQL(t, q, &[]relLatestOwner{}))

	q2 := newRelQueryWith(t, &relLatestOwner{}).WhereHas("LatestMid", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.RemoveScope(contractsorm.SoftDeletingScope).RemoveScope("active")
	}).(*OrmBuilder)
	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" inner join (select MAX("rel_deep_mids"."id") as "id_aggregate", "rel_deep_mids"."owner_id" from "rel_deep_mids" where "rel_deep_mids"."deleted_at" is null and "active" = ? group by "rel_deep_mids"."owner_id") as "latest_mid" on "latest_mid"."id_aggregate" = "rel_deep_mids"."id" and "latest_mid"."owner_id" = "rel_deep_mids"."owner_id" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id")`, subquerySelectSQL(t, q2, &[]relLatestOwner{}))
}

// The outbound morph existence variant (WhereHasMorph with explicit types, which the port routes
// through compileMorphExistenceSubquery rather than the generic compileExistenceSubqueryIn) carries
// the same removals - oracle /tmp/g13b/morph_removal_probe.php.
func TestSubqueryScopeRemoval_MorphExistenceSubqueryHelperCarriesRemovals(t *testing.T) {
	cases := []struct {
		name     string
		callback func(contractsorm.EngineQuery) contractsorm.EngineQuery
		want     string
	}{
		{"default", nil,
			`select * from "rel_deep_owners" where (exists (select * from "rel_deep_houses" where "rel_deep_owners"."id" = "rel_deep_houses"."houseable_id" and "rel_deep_houses"."houseable_type" = ? and "rel_deep_houses"."deleted_at" is null and "published" = ?))`},
		{"withTrashed", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.WithTrashed() },
			`select * from "rel_deep_owners" where (exists (select * from "rel_deep_houses" where "rel_deep_owners"."id" = "rel_deep_houses"."houseable_id" and "rel_deep_houses"."houseable_type" = ? and "published" = ?))`},
		{"onlyTrashed", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.OnlyTrashed() },
			`select * from "rel_deep_owners" where (exists (select * from "rel_deep_houses" where "rel_deep_owners"."id" = "rel_deep_houses"."houseable_id" and "rel_deep_houses"."houseable_type" = ? and "rel_deep_houses"."deleted_at" is not null and "published" = ?))`},
	}

	for _, c := range cases {
		var q *OrmBuilder
		if c.callback == nil {
			q = newRelQueryWith(t, &subqMorphOwner{}).WhereHasMorph("Houses", []any{&subqMorphHouse{}}).(*OrmBuilder)
		} else {
			q = newRelQueryWith(t, &subqMorphOwner{}).WhereHasMorph("Houses", []any{&subqMorphHouse{}}, c.callback).(*OrmBuilder)
		}
		assert.Equal(t, c.want, subquerySelectSQL(t, q, &[]subqMorphOwner{}), c.name)
	}
}

// The inverse morph existence variant (HasMorph over a MorphTo) carries the type's removals inside
// its per-type BelongsTo subquery - oracle (illuminate/database v12.55.1, real sqlite,
// /tmp/g13b/inverse_morph_probe.php): default `... and "img_posts"."deleted_at" is null`;
// withTrashed drops it; onlyTrashed flips it to `is not null`.
func TestSubqueryScopeRemoval_MorphToExistenceSubqueryHelperCarriesRemovals(t *testing.T) {
	cases := []struct {
		name     string
		callback func(contractsorm.EngineQuery) contractsorm.EngineQuery
		want     string
	}{
		{"default", nil,
			`select * from "morph_images" where (("morph_images"."imageable_type" = ? and exists (select * from "rel_soft_morph_posts" where "morph_images"."imageable_id" = "rel_soft_morph_posts"."id" and "rel_soft_morph_posts"."deleted_at" is null)))`},
		{"withTrashed", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.WithTrashed() },
			`select * from "morph_images" where (("morph_images"."imageable_type" = ? and exists (select * from "rel_soft_morph_posts" where "morph_images"."imageable_id" = "rel_soft_morph_posts"."id")))`},
		{"onlyTrashed", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.OnlyTrashed() },
			`select * from "morph_images" where (("morph_images"."imageable_type" = ? and exists (select * from "rel_soft_morph_posts" where "morph_images"."imageable_id" = "rel_soft_morph_posts"."id" and "rel_soft_morph_posts"."deleted_at" is not null)))`},
	}

	for _, c := range cases {
		var q *OrmBuilder
		if c.callback == nil {
			q = newRelQueryWith(t, &morphImage{}).HasMorph("Imageable", []any{&relSoftMorphPost{}}).(*OrmBuilder)
		} else {
			q = newRelQueryWith(t, &morphImage{}).HasMorph("Imageable", []any{&relSoftMorphPost{}}, c.callback).(*OrmBuilder)
		}
		assert.Equal(t, c.want, subquerySelectSQL(t, q, &[]morphImage{}), c.name)
	}
}

// ---------------------------------------------------------------------------
// round-13 verification: a through relation's named soft-delete scope removal
// ---------------------------------------------------------------------------

// subqThroughOwner declares the relation-default forms for the tsd_countries -> tsd_posts through
// tsd_users relation (both models soft-deletable). Laravel registers the through predicate as the
// named "SoftDeletableHasManyThrough" global scope (HasOneOrManyThrough::performJoin), so - exactly
// as on the main path (applyThroughSoftDelete) - removing that name via
// RemoveScope(SoftDeletableHasManyThrough) drops it from the existence subquery, while a
// WithTrashed()/OnlyTrashed()/RemoveScope(SoftDeletingScope) call keeps it (those target the
// related model's scope alone). Oracle (illuminate/database v12.55.1, real sqlite,
// /tmp/g13b_v/probeC.php).
type subqThroughOwner struct {
	ID    uint
	Posts []*tsdPost `gorm:"-"`
}

func (subqThroughOwner) TableName() string { return "tsd_countries" }

func (subqThroughOwner) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasManyThrough{Related: &tsdPost{}, Through: &tsdUser{}, FirstKey: "country_id", SecondKey: "user_id"},
		"PostsRmThrough": contractsorm.HasManyThrough{Related: &tsdPost{}, Through: &tsdUser{}, FirstKey: "country_id", SecondKey: "user_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.RemoveScope(contractsorm.SoftDeletableHasManyThrough)
			}},
		"PostsRmAll": contractsorm.HasManyThrough{Related: &tsdPost{}, Through: &tsdUser{}, FirstKey: "country_id", SecondKey: "user_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.RemoveScope(contractsorm.SoftDeletingScope).RemoveScope(contractsorm.SoftDeletableHasManyThrough)
			}},
		"LatestPostRm": contractsorm.HasOneThrough{Related: &tsdPost{}, Through: &tsdUser{}, FirstKey: "country_id", SecondKey: "user_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.RemoveScope(contractsorm.SoftDeletableHasManyThrough).OfMany("", "")
			}},
	}
}

const subqThroughPrefix = `select * from "tsd_countries" where exists (select * from "tsd_posts" inner join "tsd_users" on "tsd_users"."id" = "tsd_posts"."user_id" where "tsd_countries"."id" = "tsd_users"."country_id"`

// TestSubqueryThroughSoftDelete_RemovalsReachTheExistenceSubquery pins the through model's named
// soft-delete predicate answering to the same removal state as the related model's: a
// SoftDeletableHasManyThrough removal drops it, the trashed flags and a SoftDeletingScope removal
// leave it.
func TestSubqueryThroughSoftDelete_RemovalsReachTheExistenceSubquery(t *testing.T) {
	related := ` and "tsd_posts"."deleted_at" is null`
	through := ` and "tsd_users"."deleted_at" is null`
	cases := []struct {
		name string
		rel  string
		cb   func(contractsorm.EngineQuery) contractsorm.EngineQuery
		want string
	}{
		{"default", "Posts", nil, subqThroughPrefix + related + through + ")"},
		{"callbackRemovesBothSoftDeletes", "Posts", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.RemoveScope(contractsorm.SoftDeletingScope).RemoveScope(contractsorm.SoftDeletableHasManyThrough)
		}, subqThroughPrefix + ")"},
		{"callbackRemovesThroughScope", "Posts", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.RemoveScope(contractsorm.SoftDeletableHasManyThrough)
		}, subqThroughPrefix + related + ")"},
		{"callbackRemovesRelatedScope", "Posts", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.RemoveScope(contractsorm.SoftDeletingScope)
		}, subqThroughPrefix + through + ")"},
		{"callbackWithTrashed", "Posts", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.WithTrashed() }, subqThroughPrefix + through + ")"},
		{"callbackOnlyTrashed", "Posts", func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.OnlyTrashed() }, subqThroughPrefix + ` and "tsd_posts"."deleted_at" is not null` + through + ")"},
		{"relationDefaultRemovesThroughScope", "PostsRmThrough", nil, subqThroughPrefix + related + ")"},
		{"relationDefaultRemovesAllScopes", "PostsRmAll", nil, subqThroughPrefix + ")"},
	}

	for _, c := range cases {
		var q *OrmBuilder
		if c.cb == nil {
			q = newRelQueryWith(t, &subqThroughOwner{}).WhereHas(c.rel).(*OrmBuilder)
		} else {
			q = newRelQueryWith(t, &subqThroughOwner{}).WhereHas(c.rel, c.cb).(*OrmBuilder)
		}
		assert.Equal(t, c.want, subquerySelectSQL(t, q, &[]subqThroughOwner{}), c.name)
	}
}

// TestSubqueryThroughSoftDelete_WithCountCarriesTheRemoval pins the count subquery sharing the
// existence builder: removing both built-in soft-delete scopes drops both predicates from the count
// body.
func TestSubqueryThroughSoftDelete_WithCountCarriesTheRemoval(t *testing.T) {
	related := ` and "tsd_posts"."deleted_at" is null`
	through := ` and "tsd_users"."deleted_at" is null`

	q := newRelQueryWith(t, &subqThroughOwner{}).WithCount("Posts").(*OrmBuilder)
	assert.Equal(t, `select "tsd_countries".*, (select count(*) from "tsd_posts" inner join "tsd_users" on "tsd_users"."id" = "tsd_posts"."user_id" where "tsd_countries"."id" = "tsd_users"."country_id"`+related+through+`) as "posts_count" from "tsd_countries"`, subquerySelectSQL(t, q, &[]subqThroughOwner{}))

	q2 := newRelQueryWith(t, &subqThroughOwner{}).WithCount(contractsorm.RelationCount{Name: "Posts", Callback: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.RemoveScope(contractsorm.SoftDeletingScope).RemoveScope(contractsorm.SoftDeletableHasManyThrough)
	}}).(*OrmBuilder)
	assert.Equal(t, `select "tsd_countries".*, (select count(*) from "tsd_posts" inner join "tsd_users" on "tsd_users"."id" = "tsd_posts"."user_id" where "tsd_countries"."id" = "tsd_users"."country_id") as "posts_count" from "tsd_countries"`, subquerySelectSQL(t, q2, &[]subqThroughOwner{}))
}

// TestOneOfManyThrough_AggregateKeepsTheThroughPredicate pins the asymmetry the oracle shows: in the
// ofMany-through AGGREGATE the through predicate survives the relation's SoftDeletableHasManyThrough
// removal (performJoin re-registers the named scope on the aggregate's fresh query), while the
// outer query's through predicate is dropped and the related predicate survives in both. Oracle
// (illuminate/database v12.55.1, real sqlite, /tmp/g13b_v/probeD.php).
func TestOneOfManyThrough_AggregateKeepsTheThroughPredicate(t *testing.T) {
	q := newRelQueryWith(t, &subqThroughOwner{}).WhereHas("LatestPostRm").(*OrmBuilder)
	assert.Equal(t, `select * from "tsd_countries" where exists (select * from "tsd_posts" inner join "tsd_users" on "tsd_users"."id" = "tsd_posts"."user_id" inner join (select MAX("tsd_posts"."id") as "id_aggregate", "tsd_users"."country_id" from "tsd_posts" inner join "tsd_users" on "tsd_users"."id" = "tsd_posts"."user_id" where "tsd_posts"."deleted_at" is null and "tsd_users"."deleted_at" is null group by "tsd_users"."country_id") as "latest_post_rm" on "latest_post_rm"."id_aggregate" = "tsd_posts"."id" and "latest_post_rm"."country_id" = "tsd_users"."country_id" where "tsd_countries"."id" = "tsd_users"."country_id" and "tsd_posts"."deleted_at" is null)`, subquerySelectSQL(t, q, &[]subqThroughOwner{}))
}

// TestSubqueryScopeRemoval_NestedRelationRemovalReachesTheLeaf pins the dotted-chain case: the
// caller's closure binds at the leaf, so its removal governs the leaf's soft-delete predicate while
// the intermediate segment keeps its own - oracle (illuminate/database v12.55.1, real sqlite,
// /tmp/g13b_v/probeA.php): `whereHas(mids.leaves, withTrashed())` drops only the leaf's predicate.
func TestSubqueryScopeRemoval_NestedRelationRemovalReachesTheLeaf(t *testing.T) {
	q := newRelQueryWith(t, &relDeepOwner{}).WhereHas("Mids.Leaves", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.WithTrashed()
	}).(*OrmBuilder)

	assert.Equal(t, `select * from "rel_deep_owners" where exists (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and exists (select * from "rel_deep_leaves" where "rel_deep_mids"."id" = "rel_deep_leaves"."mid_id") and "rel_deep_mids"."deleted_at" is null and "active" = ?)`, subquerySelectSQL(t, q, &[]relDeepOwner{}))
}
